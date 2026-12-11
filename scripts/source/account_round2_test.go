package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/sys/windows"
)

func accountOwnedChild(t *testing.T, args ...string) sharedServerState {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), "CAR_ACCOUNT_CHILD=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stdin.Close(); _ = cmd.Wait() })
	ready := make(chan bool, 1)
	go func() { ready <- bufio.NewScanner(stdout).Scan() }()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("child not ready")
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("child timeout")
	}
	created, err := startedAccountProcessCreationTime(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	return sharedServerState{PID: cmd.Process.Pid, Executable: exe, StartedAt: started, ProcessCreationTime: created, Endpoint: "ws://127.0.0.1:19234"}
}

func TestAccountNativeOwnershipChild(t *testing.T) {
	for _, args := range [][]string{
		{"app-server", "--listen", "ws://127.0.0.1:19234"},
		{"app-server", "--listen=ws://127.0.0.1:19234"},
		{"fake-app-server", "--listen", "ws://127.0.0.1:19234"},
		{"app-server", "--listen", "ws://127.0.0.1:192340"},
		{"app-server", "--other", "ws://127.0.0.1:19234"},
		{"app-server", "--listen", "ws://127.0.0.1:19234", "--listen", "ws://evil"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			state := accountOwnedChild(t, args...)
			start := time.Now()
			got := accountProcessOwned(context.Background(), &sharedServerManager{}, state)
			elapsed := time.Since(start)
			want := args[0] == "app-server" && len(args) <= 3 && !strings.Contains(strings.Join(args, " "), "192340") && !strings.Contains(strings.Join(args, " "), "--other")
			if got != want {
				t.Errorf("owned=%v want=%v", got, want)
			}
			t.Logf("native child ownership: %s", elapsed)
			if elapsed > 300*time.Millisecond {
				t.Errorf("ownership too slow: %s", elapsed)
			}
			state.ProcessCreationTime -= uint64(time.Hour / (100 * time.Nanosecond))
			if accountProcessOwned(context.Background(), &sharedServerManager{}, state) {
				t.Error("accepted old PID identity")
			}
			state.ProcessCreationTime, _ = startedAccountProcessCreationTime(state.PID)
			state.Executable = filepath.Join(t.TempDir(), "other.exe")
			if accountProcessOwned(context.Background(), &sharedServerManager{}, state) {
				t.Error("accepted other image")
			}
		})
	}
}

func TestTrayAccountMenuNeverLoadsSynchronously(t *testing.T) {
	data, err := os.ReadFile("tray_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	menu := strings.Split(strings.Split(string(data), "func (a *trayApp) showMenu() {")[1], "func appendTrayMenu")[0]
	if strings.Contains(menu, "listAccountSessions(") || strings.Contains(menu, "service.snapshot(") || strings.Contains(menu, "1500*time.Millisecond") {
		t.Fatal("menu performs blocking account load")
	}
}

func waitTrayLoad(t *testing.T, l *trayAccountLoader) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		loading := l.loading
		l.mu.Unlock()
		if !loading {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("tray background load did not complete")
}

func TestTrayAccountBackgroundLoadingAndStableIDs(t *testing.T) {
	state := accountOwnedChild(t, "app-server", "--listen", "ws://127.0.0.1:19234")
	var l trayAccountLoader
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	load := func(ctx context.Context, _ bool) (AccountSessionListResult, error) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return AccountSessionListResult{}, ctx.Err()
		}
		// Exercise the production native reader from the actual background loader.
		if !nativeAccountProcessOwned(ctx, state) {
			return AccountSessionListResult{}, errors.New("child ownership")
		}
		return decodeAccountSessionList(rawAccountSessionListResponse{Sessions: []rawAccountSession{{SessionID: "s", Workspaces: []rawAccountWorkspace{{AccountID: "a"}}}}}), nil
	}
	before := time.Now()
	l.request(true, load)
	if time.Since(before) > 100*time.Millisecond {
		t.Fatal("UI waited for load")
	}
	<-started
	entries, status := l.menu()
	if len(entries) != 0 || !strings.Contains(status, "loading") {
		t.Fatal("missing loading placeholder")
	}
	for i := 0; i < 20; i++ {
		l.request(true, load)
	}
	if calls.Load() != 1 {
		t.Fatal("more than one load")
	}
	close(release)
	waitTrayLoad(t, &l)
	entries, status = l.menu()
	if len(entries) != 1 || status != "ready" {
		t.Fatal("missing result")
	}
	oldID := entries[0].id
	if c, ok := l.resolve(oldID); !ok || c.AccountID != "a" {
		t.Fatal("missing command")
	}
	l.request(false, load)
	if _, ok := l.resolve(oldID); ok {
		t.Fatal("disabled mode kept cached choice")
	}
	next := func(context.Context, bool) (AccountSessionListResult, error) {
		return decodeAccountSessionList(rawAccountSessionListResponse{Sessions: []rawAccountSession{{SessionID: "s", Workspaces: []rawAccountWorkspace{{AccountID: "b"}}}}}), nil
	}
	l.request(true, next)
	waitTrayLoad(t, &l)
	entries, _ = l.menu()
	if len(entries) != 1 || entries[0].id == oldID {
		t.Fatal("old menu ID reassigned")
	}
	if _, ok := l.resolve(oldID); ok {
		t.Fatal("stale command accepted")
	}
	l.mu.Lock()
	l.retryAt = time.Time{}
	l.mu.Unlock()
	l.request(true, func(context.Context, bool) (AccountSessionListResult, error) {
		return AccountSessionListResult{}, errors.New("unavailable")
	})
	waitTrayLoad(t, &l)
	entries, status = l.menu()
	if len(entries) != 0 || !strings.Contains(status, "unavailable") {
		t.Fatal("failed load kept choices")
	}
	if _, ok := l.resolve(oldID); ok {
		t.Fatal("failed load kept old command")
	}
	l.request(true, load) // Backoff must prevent another load.
	if calls.Load() != 1 {
		t.Fatal("failure ignored backoff")
	}
}

func TestTrayDisabledIgnoresLateAccountLoad(t *testing.T) {
	var l trayAccountLoader
	release := make(chan struct{})
	load := func(context.Context, bool) (AccountSessionListResult, error) {
		<-release
		return decodeAccountSessionList(rawAccountSessionListResponse{Sessions: []rawAccountSession{{SessionID: "s", Workspaces: []rawAccountWorkspace{{AccountID: "a"}}}}}), nil
	}
	l.request(true, load)
	l.request(false, load)
	l.request(true, load)
	close(release)
	waitTrayLoad(t, &l)
	entries, _ := l.menu()
	if len(entries) != 0 {
		t.Fatal("late result restored disabled cache")
	}
}

func TestAccountListHasColdHashBudget(t *testing.T) {
	m, _ := isolatedAccountService(t)
	m.accountHooks.owned = func(ctx context.Context, _ Config, _ bool) (func(net.Conn) error, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 40*time.Second || time.Until(deadline) > 45*time.Second {
			t.Error("cold hash has no realistic bounded budget")
		}
		return nil, nil
	}
	if _, err := m.listAccountSessions(context.Background(), true); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchAbandonedLoginCancellation(t *testing.T) {
	for _, name := range []string{"unsafe", "missing_url", "malformed_url", "malformed_sessions", "disconnected", "open_failure", "caller_cancelled", "cancel_failed", "no_id", "no_id_valid_url", "good"} {
		t.Run(name, func(t *testing.T) {
			m, _ := isolatedAccountService(t)
			var switches, cancels atomic.Int32
			m.accountHooks.timeout = time.Second
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			endpoint := startMockAccountAppServer(t, func(method string, params map[string]any) (any, *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}) {
				if method == "accountSession/list" {
					return inactiveAccountFixture(), nil
				}
				if method == "thread/loaded/list" {
					return map[string]any{"data": []string{}}, nil
				}
				if method == "account/login/cancel" {
					cancels.Add(1)
					if params["loginId"] != "secret-login-id" || len(params) != 1 {
						t.Error("invalid cancel parameters")
					}
					if name == "cancel_failed" {
						return nil, &struct {
							Code    int    `json:"code"`
							Message string `json:"message"`
						}{-1, "secret-login-id"}
					}
					return map[string]any{"status": "canceled"}, nil
				}
				if method != "accountSession/switch" {
					t.Error("unexpected method")
				}
				switches.Add(1)
				if name == "disconnected" {
					return accountTestDisconnect{}, nil
				}
				if name == "good" {
					return accountTestLogin{id: "secret-login-id", after: func(conn *websocket.Conn) {
						writeMockLoginCompletion(conn, "secret-login-id", true)
					}}, nil
				}
				if name == "caller_cancelled" {
					cancel()
					time.Sleep(50 * time.Millisecond)
				}
				url, id := "https://auth.openai.com/?state=secret-oauth", "secret-login-id"
				if name == "unsafe" {
					url = "https://evil.example/?secret-oauth"
				}
				if name == "missing_url" {
					return map[string]any{"loginId": id}, nil
				}
				if name == "malformed_url" {
					return map[string]any{"loginId": id, "authUrl": 42}, nil
				}
				if name == "malformed_sessions" {
					return map[string]any{"loginId": id, "sessions": 42}, nil
				}
				if name == "no_id" || name == "no_id_valid_url" {
					id = ""
				}
				if name == "no_id" {
					url = ""
				}
				return map[string]any{"loginId": id, "authUrl": url}, nil
			})
			cfg, _ := loadOrCreateConfig(m.configPath)
			cfg.SharedAppServerPort, _ = strconv.Atoi(strings.TrimPrefix(endpoint, "ws://127.0.0.1:"))
			_ = writeJSONAtomic(m.configPath, cfg)
			opens := 0
			m.accountHooks.open = func(context.Context, string) error {
				opens++
				if name == "open_failure" || name == "cancel_failed" {
					return errors.New("secret-oauth")
				}
				return nil
			}
			result, err := m.switchAccountSession(ctx, "user-1", "acct-biz")
			if switches.Load() != 1 {
				t.Fatal("switch not sent exactly once")
			}
			wantCancel := name != "good" && name != "no_id" && name != "no_id_valid_url" && name != "disconnected"
			if (cancels.Load() == 1) != wantCancel {
				t.Errorf("cancel count=%d", cancels.Load())
			}
			if name != "good" && err == nil {
				t.Error("abandoned login accepted")
			}
			if name == "good" && (err != nil || opens != 1 || !result.Switched || result.LoginRequired) {
				t.Error("good login failed")
			}
			raw, _ := json.Marshal(result)
			out := string(raw) + fmt.Sprint(err)
			for _, secret := range []string{"secret-login-id", "secret-oauth", "auth_url", "login_id"} {
				if strings.Contains(out, secret) {
					t.Error("secret in result/error")
				}
			}
			if (name == "cancel_failed" || name == "no_id" || name == "no_id_valid_url" || name == "disconnected") && !strings.Contains(out, "unfinished login") {
				t.Error("missing unfinished login warning")
			}
		})
	}
}

func TestSwitchCancelledBeforeSend(t *testing.T) {
	m, calls := isolatedAccountService(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := m.switchAccountSession(ctx, "user-1", "acct-biz")
	if err == nil || calls.Load() != 0 {
		t.Fatal("cancelled caller sent switch")
	}
}

func TestSwitchRejectsRestartableStateAndQueuedCommands(t *testing.T) {
	for _, name := range []string{"restart", "future", "quota_reset", "command", "temp_command", "directory", "unreadable_commands", "deferred", "missing_status"} {
		t.Run(name, func(t *testing.T) {
			m, _ := isolatedAccountService(t)
			st := newRuntimeState()
			switch name {
			case "restart", "future", "quota_reset":
				at := time.Now()
				if name == "future" {
					at = at.Add(time.Hour)
				}
				thread := ThreadState{Stopped: &StoppedRetry{Reason: "codex_restart_required", FailedAt: at}}
				if name == "quota_reset" {
					thread.Stopped.FailedAt = at.Add(-24 * time.Hour)
					thread.QuotaResetAt = at.Add(time.Hour)
				}
				st.Threads["t"] = thread
				if err := writeJSONAtomic(m.statePath, st); err != nil {
					t.Fatal(err)
				}
			case "command", "temp_command", "directory":
				if err := os.MkdirAll(m.commandDir, 0700); err != nil {
					t.Fatal(err)
				}
				if name == "directory" {
					_ = os.Mkdir(filepath.Join(m.commandDir, "in-progress"), 0700)
				} else {
					_ = os.WriteFile(filepath.Join(m.commandDir, name+".tmp"), []byte("{}"), 0600)
				}
			case "unreadable_commands":
				_ = os.WriteFile(m.commandDir, []byte("not a directory"), 0600)
			case "deferred":
				_ = writeJSONAtomic(m.statusPath, map[string]any{"last_error": "state_write_deferred"})
			}
			err := m.accountRetriesIdle()
			if (err == nil) != (name == "missing_status") {
				t.Fatalf("guard=%v", err)
			}
		})
	}
}

func TestSwitchAllowsExpiredTransportStops(t *testing.T) {
	for _, reason := range []string{"codex_restart_required", "shared_app_server_disabled"} {
		t.Run(reason, func(t *testing.T) {
			m, calls := isolatedAccountService(t)
			at := time.Now().Add(-24 * time.Hour)
			st := newRuntimeState()
			st.Threads["t"] = ThreadState{
				LastStartedTurnID: "failed-turn",
				Stopped:           &StoppedRetry{Reason: reason, FailedAt: at, FailedTurnID: "failed-turn"},
			}
			if err := writeJSONAtomic(m.statePath, st); err != nil {
				t.Fatal(err)
			}
			result, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz")
			if err != nil || !result.Switched || calls.Load() != 1 {
				t.Fatalf("switch result=%+v calls=%d err=%v", result, calls.Load(), err)
			}
		})
	}
}

func TestSwitchLabelsDisambiguateAndSanitize(t *testing.T) {
	a := accountWorkspaceChoice{SessionID: "s", AccountID: "account-111111111111", Kind: "workspace", Name: "same"}
	b := a
	b.AccountID = "account-222222222222"
	if formatWorkspaceLabel(a) == formatWorkspaceLabel(b) {
		t.Error("same names indistinguishable")
	}
	got := safeAccountLabel("  A\t \nB\u0301\u0488\u3164\u115f\u1160\uffa0\u2800 \"fake | separator\"  ")
	if got != `A B \"fake | separator\"` {
		t.Errorf("unsafe name: %q", got)
	}
	if len([]rune(safeAccountLabel(strings.Repeat("x", 200)))) > 64 {
		t.Error("name over 64 runes")
	}
}

func TestNativeConfirmationUsesOKCancel(t *testing.T) {
	data, err := os.ReadFile("account_switch_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "result == 6") || strings.Contains(string(data), "0x10000") {
		t.Fatal("Yes shortcut or SETFOREGROUND still enabled")
	}
}

func TestAccountNativeOwnershipMatchesPluginLaunch(t *testing.T) {
	state := accountOwnedChild(t, sharedServerStartArguments("ws://127.0.0.1:19234", "mcp_servers.test.value=\"fake\"")...)
	if !nativeAccountProcessOwned(context.Background(), state) {
		t.Fatal("native ownership rejected the plugin's actual launch arguments")
	}
}

func TestAccountDialogUsesCheckedThread(t *testing.T) {
	oldDesktop, oldDialog := accountInteractiveDesktop, accountNativeDialog
	t.Cleanup(func() { accountInteractiveDesktop, accountNativeDialog = oldDesktop, oldDialog })
	var checked uint32
	accountInteractiveDesktop = func() bool { checked = windows.GetCurrentThreadId(); return true }
	accountNativeDialog = func(message string, _ time.Duration) (bool, error) {
		if checked != windows.GetCurrentThreadId() || !strings.Contains(message, "按取消不會切換") || !strings.Contains(message, "Cancel means no switch") {
			return false, errors.New("dialog lost its checked thread or cancel instructions")
		}
		return true, nil
	}
	if ok, err := confirmAccountSwitch(context.Background(), "fake target"); err != nil || !ok {
		t.Fatalf("approval=%v error=%v", ok, err)
	}
}

func TestMCPAccountDialogCooldownPersistsAndRecovers(t *testing.T) {
	m, calls := isolatedAccountService(t)
	dialogs := 0
	m.accountHooks.confirm = func(context.Context, string) (bool, error) { dialogs++; return false, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := m.switchAccountSession(ctx, "user-1", "acct-biz"); err == nil {
		t.Fatal("decline accepted")
	}
	other := newManagementService(m.dataDir)
	other.accountHooks = m.accountHooks
	if _, err := other.switchAccountSession(ctx, "user-1", "acct-biz"); err == nil || dialogs != 1 {
		t.Fatal("new service bypassed cooldown")
	}
	if _, err := other.switchAccountSessionFromTray(ctx, "user-1", "acct-biz"); err == nil || calls.Load() != 0 || dialogs != 1 {
		t.Fatal("tray bypassed shared confirmation cooldown")
	}
	path := filepath.Join(m.dataDir, "account-dialog-cooldown.json")
	for _, content := range []string{"garbage", `"2999-01-01T00:00:00Z"`} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		if err := other.checkAccountDialogCooldown(now); err == nil {
			t.Error("invalid timestamp allowed")
		}
		if err := other.checkAccountDialogCooldown(now.Add(time.Minute + time.Second)); err != nil {
			t.Error("cooldown did not recover")
		}
	}
}

func TestAccountSocketOwnershipUsesConnectedTuple(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	state := sharedServerState{PID: os.Getpid(), Endpoint: "ws://" + listener.Addr().String()}
	if !accountOwnsListener(state) || !accountConnectionOwned(state, client) {
		t.Fatal("real test socket ownership not proven")
	}
	state.PID++
	if accountOwnsListener(state) || accountConnectionOwned(state, client) {
		t.Fatal("foreign PID accepted")
	}
}

func TestSwitchTargetSuffixCollisionsAndInvalidIDs(t *testing.T) {
	first := AccountWorkspace{AccountID: "first-123456789012", Name: "Same", Kind: "workspace"}
	second := AccountWorkspace{AccountID: "second-123456789012", Name: "Same", Kind: "workspace"}
	result := AccountSessionListResult{Sessions: []AccountSession{{SessionID: "session", Workspaces: []AccountWorkspace{first, second}}}}
	ready, err := prepareAccountTargets(result)
	if err != nil || ready.Sessions[0].Workspaces[0].Identifier == first.AccountID || ready.Sessions[0].Workspaces[1].Identifier == second.AccountID || ready.Sessions[0].Workspaces[0].Identifier == ready.Sessions[0].Workspaces[1].Identifier {
		t.Fatal("duplicate suffix did not show full IDs")
	}
	for _, id := range []string{" first-123456789012", "first-123456789012\u3164", first.AccountID} {
		result.Sessions[0].Workspaces[1].AccountID = id
		if _, err := prepareAccountTargets(result); err == nil {
			t.Error("invalid or ambiguous target accepted")
		}
	}
}

func TestAccountConfirmationFlagsAndResult(t *testing.T) {
	if got := accountConfirmationFlags(); got != 0x40131 {
		t.Fatalf("flags=%#x", got)
	}
	for _, result := range []uintptr{0, 1, 2, 6, 7, 32000, 65535} {
		ok, err := accountConfirmationResult(result)
		if ok != (result == 1) || (err != nil) != (result == 0) {
			t.Errorf("result %d approval=%v err=%v", result, ok, err)
		}
	}
}

func TestSwitchCancellationAtConnectionVerification(t *testing.T) {
	m, calls := isolatedAccountService(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.accountHooks.owned = func(_ context.Context, _ Config, fresh bool) (func(net.Conn) error, error) {
		if !fresh {
			return nil, nil
		}
		return func(net.Conn) error { cancel(); return nil }, nil
	}
	if _, err := m.switchAccountSession(ctx, "user-1", "acct-biz"); !errors.Is(err, errAccountSwitchNotSent) || calls.Load() != 0 {
		t.Fatalf("cancellation during dial: switches=%d err=%v", calls.Load(), err)
	}
}

func TestAccountConnectionHookRefusalSendsNoRPC(t *testing.T) {
	m, calls := isolatedAccountService(t)
	m.accountHooks.owned = func(context.Context, Config, bool) (func(net.Conn) error, error) {
		return func(net.Conn) error { return errSharedServerOwnershipUnknown }, nil
	}
	if _, err := m.listAccountSessions(context.Background(), true); err == nil || calls.lists.Load() != 0 {
		t.Fatal("connection verification did not prevent the list request")
	}
}

func TestMaskedAccountKindsUseOnlyTrustedValues(t *testing.T) {
	masked := publicAccountList([]byte("test"), AccountSessionListResult{Sessions: []AccountSession{{Workspaces: []AccountWorkspace{{Kind: "personal"}, {Kind: "workspace"}, {Kind: "workspace "}, {Kind: "other"}}}}}).Sessions
	for i, want := range []string{"personal", "workspace", "", ""} {
		if got := masked[0].Workspaces[i].Kind; got != want {
			t.Errorf("kind %d = %q", i, got)
		}
	}
}

func TestAccountHashCancellationDoesNotWaitForCacheOwner(t *testing.T) {
	file := filepath.Join(t.TempDir(), "fake.exe")
	if err := os.WriteFile(file, []byte("fake"), 0600); err != nil {
		t.Fatal(err)
	}
	executableHashCache.Lock()
	defer executableHashCache.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	result := make(chan string, 1)
	go func() { result <- accountExecutableHash(ctx, file, false) }()
	select {
	case hash := <-result:
		if hash != "" || ctx.Err() == nil {
			t.Error("account hash returned while the cache was held")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled account hash waited for the cache owner")
	}
}
