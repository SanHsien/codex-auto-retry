package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func writeMockLoginCompletion(conn *websocket.Conn, id string, success bool) {
	_ = conn.WriteJSON(map[string]any{
		"jsonrpc": "2.0", "method": "account/login/completed",
		"params": map[string]any{"loginId": id, "success": success, "error": nil},
	})
}

func TestRound4BrowserHandoffBlocksDispatch(t *testing.T) {
	allowCompletion := make(chan struct{})
	release := sync.OnceFunc(func() { close(allowCompletion) })
	defer release()
	browserOpened := make(chan struct{})
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		switch method {
		case "accountSession/list":
			return inactiveAccountFixture(), nil
		case "thread/loaded/list":
			return map[string]any{"data": []string{}}, nil
		case "accountSession/switch":
			return accountTestLogin{id: "test-login", after: func(conn *websocket.Conn) {
				writeMockLoginCompletion(conn, "unrelated-login", true)
				<-allowCompletion
				writeMockLoginCompletion(conn, "test-login", true)
			}}, nil
		default:
			t.Errorf("unexpected method %s", method)
			return nil, nil
		}
	})
	m.accountHooks.open = func(context.Context, string) error { close(browserOpened); return nil }
	result := make(chan error, 1)
	go func() {
		_, err := m.switchAccountSession(ctx, "user-1", "acct-biz")
		result <- err
	}()
	select {
	case <-browserOpened:
	case <-time.After(5 * time.Second):
		t.Fatal("mock browser was not launched")
	}
	select {
	case err := <-result:
		t.Fatalf("switch returned before matching login completion: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	disconnect()
	if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", time.Now()); err == nil {
		t.Error("command entered the queue during browser login")
	}
	if lock, err := acquireAccountRetryLock(m.dataDir, false); !errors.Is(err, errAccountRetryLockBusy) {
		if lock != nil {
			lock.Close()
		}
		t.Errorf("retry lock available during browser login: %v", err)
	}
	release()
	select {
	case err := <-result:
		if err != nil || m.readAccountSwitchStatus().Outcome != "switched" {
			t.Fatalf("matching login completion was not saved: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("switch did not finish")
	}
	if lock, err := acquireAccountRetryLock(m.dataDir, false); err != nil {
		t.Fatalf("retry lock still held after completion: %v", err)
	} else {
		lock.Close()
	}
}

func TestRound4HungBrowserLauncherReleasesLocks(t *testing.T) {
	started := make(chan struct{})
	m := round4CancelFixture(t)
	m.accountHooks.timeout = 400 * time.Millisecond
	m.accountHooks.open = func(ctx context.Context, _ string) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		_, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz")
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("mock browser was not launched")
	}
	select {
	case err := <-result:
		if !errors.Is(err, errAccountLoginCancelled) {
			t.Fatalf("hung launch did not cancel login: %v", err)
		}
		lock, err := acquireAccountRetryLock(m.dataDir, false)
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
		switchLock, err := acquireInstanceLock(filepath.Join(m.dataDir, "account-switch.lock"))
		if err != nil {
			t.Fatal(err)
		}
		switchLock.Close()
	case <-time.After(3 * time.Second):
		t.Fatal("blocked browser launch held the switch locks")
	}
}

func TestRound4BrowserTerminalResultsReleaseDispatch(t *testing.T) {
	for _, tc := range []struct {
		name, outcome string
		terminal      error
		event         func(*websocket.Conn)
	}{
		{"failed", "login_failed", errAccountLoginFailed, func(conn *websocket.Conn) {
			writeMockLoginCompletion(conn, "test-login", false)
		}},
		{"timed out", "unknown_historical", errAccountSwitchUnconfirmed, func(*websocket.Conn) {}},
		{"backend disconnected", "unknown_historical", errAccountSwitchUnconfirmed, func(conn *websocket.Conn) {
			_ = conn.Close()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
				switch method {
				case "accountSession/list":
					return inactiveAccountFixture(), nil
				case "thread/loaded/list":
					return map[string]any{"data": []string{}}, nil
				case "accountSession/switch":
					return accountTestLogin{id: "test-login", after: tc.event}, nil
				case "account/login/cancel":
					return map[string]string{"status": "canceled"}, nil
				}
				t.Errorf("unexpected method %s", method)
				return nil, nil
			})
			m.accountHooks.timeout = 400 * time.Millisecond
			m.accountHooks.open = func(context.Context, string) error { return nil }
			started := time.Now()
			_, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz")
			if !errors.Is(err, tc.terminal) || m.readAccountSwitchStatus().Outcome != tc.outcome {
				t.Fatalf("wrong terminal result: %v, status %+v", err, m.readAccountSwitchStatus())
			}
			if tc.terminal == errAccountSwitchUnconfirmed && time.Since(started) < m.accountHooks.timeout {
				t.Fatal("released dispatch before the login window expired")
			}
			lock, err := acquireAccountRetryLock(m.dataDir, false)
			if err != nil {
				t.Fatalf("dispatch remained blocked: %v", err)
			}
			lock.Close()
		})
	}
}

func round4CancelFixture(t *testing.T) *managementService {
	t.Helper()
	return round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		switch method {
		case "accountSession/list":
			return inactiveAccountFixture(), nil
		case "thread/loaded/list":
			return map[string]any{"data": []string{}}, nil
		case "accountSession/switch":
			return map[string]any{"loginId": "test-login", "authUrl": "https://auth.openai.com/authorize?state=mock"}, nil
		case "account/login/cancel":
			return map[string]string{"status": "canceled"}, nil
		}
		t.Errorf("unexpected method %s", method)
		return nil, nil
	})
}

func TestRound4CancellationPersists(t *testing.T) {
	m := round4CancelFixture(t)
	m.accountHooks.open = func(context.Context, string) error { return errors.New("mock browser failure") }
	if _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); err == nil {
		t.Fatal("canceled switch succeeded")
	}
	client := accountMCPSession(t, newManagementService(m.dataDir))
	var status accountSwitchStatus
	round4CallTool(t, client, "get_account_switch_status", nil, &status)
	if status.Outcome != "login_cancelled" || status.UpdatedAt == nil {
		t.Fatalf("cancellation was not persisted: %+v", status)
	}
}

func round4CallTool(t *testing.T, client *mcp.ClientSession, name string, args map[string]any, output any) {
	t.Helper()
	resp, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || resp.IsError {
		t.Fatalf("%s: %v, result %v", name, err, resp)
	}
	encoded, err := json.Marshal(resp.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, output); err != nil {
		t.Fatal(err)
	}
}

func TestRound4MCPRejectsReusedAndStaleTargets(t *testing.T) {
	for _, scenario := range []string{"reuse", "changed list"} {
		t.Run(scenario, func(t *testing.T) {
			var changed atomic.Bool
			var sends atomic.Int32
			m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
				switch method {
				case "accountSession/list":
					fixture := inactiveAccountFixture()
					if changed.Load() {
						session := fixture["sessions"].([]any)[0].(map[string]any)
						workspaces := session["workspaces"].([]any)
						session["workspaces"] = append(workspaces, map[string]any{"accountId": "added-workspace"})
					}
					return fixture, nil
				case "thread/loaded/list":
					return map[string]any{"data": []string{}}, nil
				case "accountSession/switch":
					sends.Add(1)
					return accountFixture(), nil
				}
				t.Errorf("unexpected method %s", method)
				return nil, nil
			})
			client := accountMCPSession(t, m)
			var list mcpAccountListResult
			round4CallTool(t, client, "list_account_sessions", nil, &list)
			target := list.Sessions[0].Workspaces[0].Target
			args := map[string]any{"target": target}
			if scenario == "reuse" {
				var result mcpAccountSwitchResult
				round4CallTool(t, client, "switch_account_session", args, &result)
				if !result.Switched || sends.Load() != 1 {
					t.Fatalf("expected a successful first switch: %+v", result)
				}
			} else {
				changed.Store(true)
			}
			before := sends.Load()
			resp, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "switch_account_session", Arguments: args})
			if err != nil || !resp.IsError || sends.Load() != before {
				t.Fatalf("%s accepted: sends=%d, error=%v, result=%v", scenario, sends.Load(), err, resp)
			}
		})
	}
}

func TestRound4StaleUnknownIsHistorical(t *testing.T) {
	m := newManagementService(t.TempDir())
	old := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	if err := writeJSONAtomic(m.accountSwitchStatusPath(), accountSwitchStatus{Outcome: "unknown", UpdatedAt: &old}); err != nil {
		t.Fatal(err)
	}
	status := m.readAccountSwitchStatus()
	if status.Outcome == "unknown" || status.UpdatedAt == nil || !status.UpdatedAt.Equal(old) {
		t.Fatalf("stale unknown still presented as current: %+v", status)
	}
	if !strings.Contains(status.label("en"), "Previous") {
		t.Fatalf("historical outcome has an unexpected label: %s", status.label("en"))
	}
	now := time.Now().UTC()
	if err := writeJSONAtomic(m.accountSwitchStatusPath(), accountSwitchStatus{Outcome: "unknown", UpdatedAt: &now}); err != nil {
		t.Fatal(err)
	}
	if status := m.readAccountSwitchStatus(); status.Outcome != "unknown" {
		t.Fatalf("fresh unknown was not preserved: %+v", status)
	}
}

func TestRound4MCPAccountTargetExpiry(t *testing.T) {
	var targets mcpAccountTargets
	now := time.Now()
	list := AccountSessionListResult{Available: true, Sessions: []AccountSession{
		{SessionID: "session", Workspaces: []AccountWorkspace{{AccountID: "workspace"}}},
	}}
	first, err := targets.issue(list, now)
	if err != nil {
		t.Fatal(err)
	}
	expiring := first.Sessions[0].Workspaces[0].Target
	if targets.consume(expiring, now.Add(mcpAccountTargetTTL)) != nil {
		t.Fatal("accepted handle at its expiry boundary")
	}
	refreshed, err := targets.issue(list, now.Add(mcpAccountTargetTTL))
	if err != nil {
		t.Fatal(err)
	}
	if targets.consume(expiring, now.Add(mcpAccountTargetTTL)) != nil {
		t.Fatal("refresh revived an expired handle")
	}
	if targets.consume(refreshed.Sessions[0].Workspaces[0].Target, now.Add(mcpAccountTargetTTL)) == nil {
		t.Fatal("fresh handle was rejected")
	}
}

func TestRound4ChangelogsDiscloseSwitchLimits(t *testing.T) {
	for _, tc := range []struct{ file, race, pending string }{
		{"CHANGELOG.md", "原子", "維護者在場"},
		{"CHANGELOG.en.md", "atomic", "maintainer-present"},
	} {
		body, err := os.ReadFile(filepath.Join("..", "..", tc.file))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), tc.race) || !strings.Contains(string(body), tc.pending) {
			t.Errorf("%s omits a switch limitation", tc.file)
		}
	}
}
