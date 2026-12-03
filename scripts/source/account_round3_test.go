package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRound3TrayRequiresApproval(t *testing.T) {
	m, calls := isolatedAccountService(t)
	dialogs := 0
	m.accountHooks.confirm = func(context.Context, string) (bool, error) {
		dialogs++
		return false, nil
	}
	if _, err := m.switchAccountSessionFromTray(context.Background(), "user-1", "acct-biz"); err == nil || dialogs != 1 || calls.Load() != 0 {
		t.Fatalf("tray bypassed confirmation: dialogs=%d sends=%d err=%v", dialogs, calls.Load(), err)
	}
}

func TestRound3WindowMessageCannotDispatchMenuCommands(t *testing.T) {
	source, err := os.ReadFile("tray_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "case wmCommand:") {
		t.Fatal("tray window accepts commands without a native popup selection")
	}
}

type round3RPCError = struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func round3Service(t *testing.T, handler func(string, map[string]any) (any, *round3RPCError)) *managementService {
	t.Helper()
	endpoint := startMockAccountAppServer(t, handler)
	m := newManagementService(t.TempDir())
	cfg := defaultConfig()
	cfg.SharedAppServerEnabled = true
	cfg.SharedAppServerPort, _ = strconv.Atoi(strings.TrimPrefix(endpoint, "ws://127.0.0.1:"))
	if err := writeJSONAtomic(m.configPath, cfg); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomic(m.statePath, newRuntimeState()); err != nil {
		t.Fatal(err)
	}
	m.accountHooks.owned = func(context.Context, Config, bool) (func(net.Conn) error, error) { return nil, nil }
	m.accountHooks.confirm = func(context.Context, string) (bool, error) { return true, nil }
	return m
}

func TestRound3ActiveBackendTurnRefused(t *testing.T) {
	m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		switch method {
		case "thread/loaded/list":
			return map[string]any{"data": []string{"active-thread"}}, nil
		case "thread/read":
			return map[string]any{"thread": map[string]any{"id": "active-thread", "status": map[string]string{"type": "active"}}}, nil
		}
		if method == "accountSession/list" {
			return inactiveAccountFixture(), nil
		}
		t.Error("switch sent during active backend turn")
		return accountFixture(), nil
	})
	if _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); err == nil {
		t.Fatal("active backend turn did not cause refusal")
	}
}

func TestRound3QueueCannotEnterDuringSwitchSend(t *testing.T) {
	var m *managementService
	m = round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		switch method {
		case "accountSession/list":
			return inactiveAccountFixture(), nil
		case "thread/loaded/list":
			return map[string]any{"data": []string{}}, nil
		case "accountSession/switch":
			if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", time.Now()); err == nil {
				t.Error("command entered queue while switch awaited result")
			}
		}
		return accountFixture(), nil
	})
	if _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); err != nil {
		t.Fatal(err)
	}
}

func TestRound3ApprovalRejectsReplacedBackend(t *testing.T) {
	m, calls := isolatedAccountService(t)
	generation := 1
	m.accountHooks.owned = func(context.Context, Config, bool) (func(net.Conn) error, error) {
		captured := generation
		return func(net.Conn) error {
			if generation != captured {
				return errors.New("backend replaced")
			}
			return nil
		}, nil
	}
	m.accountHooks.confirm = func(context.Context, string) (bool, error) {
		generation++
		return true, nil
	}
	if _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); err == nil || calls.Load() != 0 {
		t.Fatalf("new backend inherited old approval: sends=%d err=%v", calls.Load(), err)
	}
}

func TestRound3CreationTimeRejectsNearbyIdentity(t *testing.T) {
	state := accountOwnedChild(t, "app-server", "--listen", "ws://127.0.0.1:19234")
	if !nativeAccountProcessOwned(context.Background(), state) {
		t.Fatal("fixture is not owned")
	}
	state.StartedAt = state.StartedAt.Add(time.Second)
	state.ProcessCreationTime += uint64(time.Second / (100 * time.Nanosecond))
	if nativeAccountProcessOwned(context.Background(), state) {
		t.Fatal("nearby process creation time accepted")
	}
}

func TestLegacyAccountBackendRequiresRestart(t *testing.T) {
	m, calls := isolatedAccountService(t)
	ctx := context.Background()
	cfg, err := loadOrCreateConfig(m.configPath)
	if err != nil {
		t.Fatal(err)
	}
	manager := newSharedServerManager(cfg, m.dataDir, nil)
	state := accountOwnedChild(t, "app-server", "--listen", manager.Endpoint())
	state.Endpoint = manager.Endpoint()
	if !nativeAccountProcessOwned(ctx, state) {
		t.Fatal("fixture is not owned")
	}
	state.Owner, state.Version, state.CodexHome = sharedServerOwner, appVersion, manager.codexHome
	state.ExecutableHash = accountExecutableHash(ctx, state.Executable, false)
	state.ProcessCreationTime = 0 // The older record omitted this JSON field.
	if err := writeJSONAtomic(filepath.Join(m.dataDir, "shared-server.json"), state); err != nil {
		t.Fatal(err)
	}
	m.accountHooks = defaultAccountSwitchHooks(m.dataDir)
	m.accountHooks.confirm = func(context.Context, string) (bool, error) {
		t.Error("legacy backend reached confirmation")
		return false, nil
	}

	// Check refusal at the switch entry point and guidance at account discovery,
	// which supplies the panel and MCP with the reason before a target exists.
	result, switchErr := m.switchAccountSessionFromTray(ctx, "user-1", "acct-biz")
	if result.Switched || !errors.Is(switchErr, errAccountBackendRestartRequired) {
		t.Errorf("expected actionable switch refusal, got %+v, %v", result, switchErr)
	}
	var list mcpAccountListResult
	round4CallTool(t, accountMCPSession(t, m), "list_account_sessions", nil, &list)
	if list.Available || len(list.Sessions) != 0 || list.Reason != "shared_backend_restart_required" || switchErr == nil || list.Notice != switchErr.Error() {
		t.Errorf("expected actionable MCP list refusal, got %+v", list)
	}
	for _, steps := range []string{
		"完全關閉 Codex Desktop，從系統匣選單選擇「開啟設定」，先關閉共用後端模式，確認關閉後再啟用，最後透過安全啟動入口重新開啟 Codex",
		"Close Codex Desktop completely, choose \"Open settings\" from the system tray menu, turn shared backend mode off, wait for it to stop, then turn it back on. Reopen Codex with the safe launcher",
	} {
		if !strings.Contains(list.Notice, steps) {
			t.Errorf("missing upgrade steps %q in %q", steps, list.Notice)
		}
	}
	var tray trayAccountLoader
	tray.request(true, m.listAccountSessions)
	waitTrayLoad(t, &tray)
	if entries, notice := tray.menu(); len(entries) != 0 || notice != list.Notice {
		t.Errorf("expected actionable tray list refusal, got %v, %q", entries, notice)
	}
	if calls.Load() != 0 || calls.lists.Load() != 0 {
		t.Error("legacy backend received an account RPC")
	}
}

func TestRound3MCPAndTrayHideIDs(t *testing.T) {
	m, _ := isolatedAccountService(t)
	client := accountMCPSession(t, m)
	res, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_account_sessions", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("cannot query fixture: %v", err)
	}
	body, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"user-1", "acct-biz"} {
		if strings.Contains(string(body), id) {
			t.Errorf("MCP exposed %s", id)
		}
	}
	list := AccountSessionListResult{Sessions: []AccountSession{{SessionID: "session-secret", Workspaces: []AccountWorkspace{
		{AccountID: "first-abcdefghijkl"}, {AccountID: "second-abcdefghijkl"},
	}}}}
	choices := flattenAccountWorkspaceChoices(list)
	if formatWorkspaceLabel(choices[0]) == formatWorkspaceLabel(choices[1]) {
		t.Error("colliding tray labels must be distinct")
	}
	for _, choice := range choices {
		label := formatWorkspaceLabel(choice)
		if strings.Contains(label, choice.SessionID) || strings.Contains(label, choice.AccountID) {
			t.Error("tray label exposed full ID")
		}
	}
}

func TestRound3DisconnectedOutcomeCanBeQueried(t *testing.T) {
	m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		switch method {
		case "accountSession/list":
			return inactiveAccountFixture(), nil
		case "thread/loaded/list":
			return map[string]any{"data": []string{}}, nil
		default:
			return accountTestDisconnect{}, nil
		}
	})
	m.accountHooks.timeout = 500 * time.Millisecond
	if _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); !errors.Is(err, errAccountSwitchUnconfirmed) {
		t.Fatalf("unexpected switch outcome: %v", err)
	}
	client := accountMCPSession(t, newManagementService(m.dataDir))
	res, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_account_switch_status", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("cannot query outcome from a new connection: %v", err)
	}
	body, err := json.Marshal(res.StructuredContent)
	if err != nil || !strings.Contains(string(body), "unknown") {
		t.Fatalf("lost unknown outcome: %s (%v)", body, err)
	}
}

func TestRound3DocsReflectTrayAndMCPSafety(t *testing.T) {
	security, err := os.ReadFile(filepath.Join("..", "..", "docs", "ACCOUNT_SWITCH_SECURITY.md"))
	if err != nil {
		t.Fatal(err)
	}
	changelog, err := os.ReadFile(filepath.Join("..", "..", "CHANGELOG.en.md"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(security), "Direct tray clicks are exempt") || strings.Contains(string(changelog), "blocks restartable retries") {
		t.Fatal("switch documentation still describes the bypass or overstates protection")
	}
}

func TestRound3SchedulerAndSenderShareSwitchLock(t *testing.T) {
	runner := &fakeResumeRunner{entered: make(chan struct{}), gate: make(chan struct{})}
	d := newTestDaemon(t, isolatedConfig(t.TempDir()), runner)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now().UTC()
	const threadID = "019f9dd7-2df0-73a2-a8cc-c876c28c17a9"
	d.state.Threads[threadID] = ThreadState{
		RecoveryAttempts: 1, Pending: &PendingRetry{
			EventKey: "e", FailedTurnID: "failed", Class: classServer, DueAt: now, Attempt: 1,
		},
	}
	lock, err := acquireAccountRetryLock(d.dataDir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := d.tick(ctx, now); err != nil || !d.lastScan.IsZero() || d.state.Threads[threadID].Pending == nil {
		t.Fatalf("scheduler ran under switch lock: %v", err)
	}
	jobs := d.dispatchDueLocked(now)
	if len(jobs) != 1 {
		t.Fatalf("expected one dispatchable job, got %d", len(jobs))
	}
	d.wg.Add(1)
	go d.runJob(ctx, jobs[0])
	select {
	case <-runner.entered:
		t.Fatal("sender ran under switch lock")
	case <-time.After(150 * time.Millisecond):
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runner.entered:
	case <-ctx.Done():
		t.Fatal("sender did not resume after releasing switch lock")
	}
	if allowed, err := acquireAccountRetryLock(d.dataDir, true); !errors.Is(err, errAccountRetryLockBusy) {
		if allowed != nil {
			allowed.Close()
		}
		t.Fatalf("switch was not excluded while sender was active: %v", err)
	}
	close(runner.gate)
	d.waitForJobs()
}

func TestRound3ApprovalRejectsChangedTarget(t *testing.T) {
	var updated atomic.Bool
	m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		if method == "accountSession/list" {
			fixture := inactiveAccountFixture()
			if updated.Load() {
				choice := fixture["sessions"].([]any)[0].(map[string]any)["workspaces"].([]any)[0].(map[string]any)
				choice["name"] = "Different workspace"
			}
			return fixture, nil
		}
		if method == "thread/loaded/list" {
			return map[string]any{"data": []string{}}, nil
		}
		t.Error("approval was reused for changed target")
		return accountFixture(), nil
	})
	m.accountHooks.confirm = func(context.Context, string) (bool, error) {
		updated.Store(true)
		return true, nil
	}
	if _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); err == nil {
		t.Fatal("changed target accepted")
	}
}

func TestRound3SwitchResultPersistsAfterCallerDisconnects(t *testing.T) {
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		switch method {
		case "accountSession/list":
			return inactiveAccountFixture(), nil
		case "thread/loaded/list":
			return map[string]any{"data": []string{}}, nil
		case "accountSession/switch":
			disconnect()
			return accountFixture(), nil
		default:
			t.Errorf("unexpected method %s", method)
			return nil, nil
		}
	})
	if result, err := m.switchAccountSession(ctx, "user-1", "acct-biz"); err != nil || !result.Switched {
		t.Fatalf("lost switch response after disconnect: %+v %v", result, err)
	}
	if status := newManagementService(m.dataDir).readAccountSwitchStatus(); status.Outcome != "switched" || status.UpdatedAt == nil {
		t.Fatalf("missing persisted switch result: %+v", status)
	}
}
