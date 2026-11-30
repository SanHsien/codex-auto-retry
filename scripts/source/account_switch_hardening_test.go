package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAuthURLExactHost(t *testing.T) {
	for _, u := range []string{"https://evil.example/login", "https://auth.openai.com.evil.example", "https://user@auth.openai.com/", "https://auth.openai.com:8443/", "https://auth.openai.com./", "https://127.0.0.1/", "https://[::1]/", "https://xn--openai-9jg.com/", "https://auth.openaі.com/", "http://auth.openai.com/", "javascript:alert(1)", "https://sub.auth.openai.com/", "https://auth.openai.com:/"} {
		t.Run(u, func(t *testing.T) {
			if isSafeExternalAuthURL(u) {
				t.Fatal("accepted unsafe URL")
			}
		})
	}
	for _, u := range []string{"https://auth.openai.com/authorize", "https://auth.openai.com:443/authorize"} {
		if !isSafeExternalAuthURL(u) {
			t.Fatal("rejected allowed host")
		}
	}
}

func accountFixture() map[string]any {
	return map[string]any{"activeSessionId": "user-1", "sessions": []any{map[string]any{
		"sessionId": "user-1", "email": "owner@example.com", "displayName": "Secret Person", "isActive": true,
		"selectedWorkspaceAccountId": "acct-biz", "workspaces": []any{map[string]any{"accountId": "acct-biz", "name": "Trusted\n\u202e workspace", "kind": "workspace"}},
	}}}
}

type accountRPCCalls struct {
	atomic.Int32
	lists atomic.Int32
}

func isolatedAccountService(t *testing.T) (*managementService, *accountRPCCalls) {
	t.Helper()
	calls := &accountRPCCalls{}
	endpoint := startMockAccountAppServer(t, func(method string, _ map[string]any) (any, *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}) {
		if method == "accountSession/switch" {
			calls.Add(1)
		}
		if method == "accountSession/list" {
			calls.lists.Add(1)
		}
		return accountFixture(), nil
	})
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
	m.accountHooks.owned = func(context.Context, Config, bool) error { return nil }
	m.accountHooks.confirm = func(context.Context, string) (bool, error) { return true, nil }
	m.accountHooks.open = func(string) error { t.Fatal("unexpected browser"); return nil }
	return m, calls
}

func TestMCPSwitchAlwaysConfirms(t *testing.T) {
	for _, name := range []string{"decline", "timeout", "cancel", "error", "approve", "no_bypass"} {
		t.Run(name, func(t *testing.T) {
			m, calls := isolatedAccountService(t)
			dialogs := 0
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m.accountHooks.confirm = func(c context.Context, label string) (bool, error) {
				dialogs++
				if !strings.Contains(label, "owner@example.com") || !strings.Contains(label, "Trusted workspace") || strings.ContainsAny(label, "\n\r\u202e") {
					t.Fatal("untrusted dialog label")
				}
				switch name {
				case "decline", "no_bypass":
					return false, nil
				case "timeout":
					return false, context.DeadlineExceeded
				case "cancel":
					cancel()
					return true, nil
				case "error":
					return false, errors.New("secret-dialog-error")
				}
				return true, nil
			}
			if name == "cancel" {
				// Cancel the service context synchronously. Do not race the MCP
				// client's cancellation notification against an RPC on another goroutine.
				_, err := m.switchAccountSession(ctx, "user-1", "acct-biz")
				if err == nil || calls.Load() != 0 || dialogs != 1 {
					t.Fatal("cancelled confirmation sent a switch RPC")
				}
				return
			}
			session := accountMCPSession(t, m)
			args := map[string]any{"session_id": "user-1", "account_id": "acct-biz"}
			if name == "no_bypass" {
				args["confirmed"] = true
				args["skip_confirmation"] = true
			}
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "switch_account_session", Arguments: args})
			if name == "approve" {
				if err != nil || res.IsError || calls.Load() != 1 || dialogs != 1 {
					t.Fatalf("approval failed: %v %+v", err, res)
				}
			} else if calls.Load() != 0 {
				t.Fatal("switch RPC without approval")
			}
		})
	}
}

func accountMCPSession(t *testing.T, m *managementService) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	server, err := newManagementMCPServer(m).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestAccountMCPMetadataAndPrivacy(t *testing.T) {
	m, _ := isolatedAccountService(t)
	session := accountMCPSession(t, m)
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, tool := range tools.Tools {
		if tool.Name != "switch_account_session" && tool.Name != "list_account_sessions" {
			continue
		}
		found++
		raw, _ := json.Marshal(tool.Meta)
		if !strings.Contains(string(raw), `"visibility":["app"]`) || !strings.Contains(string(raw), `"openai/visibility":"private"`) || strings.Contains(string(raw), `"model"`) {
			t.Fatalf("unsafe metadata: %s", raw)
		}
		if tool.Name == "switch_account_session" && (tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint || tool.Annotations.IdempotentHint || tool.Annotations.OpenWorldHint == nil || !*tool.Annotations.OpenWorldHint) {
			t.Fatal("unsafe annotations")
		}
	}
	if found != 2 {
		t.Fatal("account tools missing")
	}
	for _, name := range []string{"list_account_sessions", "switch_account_session"} {
		args := map[string]any{}
		if name == "switch_account_session" {
			args = map[string]any{"session_id": "user-1", "account_id": "acct-biz"}
		}
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError {
			t.Fatal("account tool unexpectedly rejected")
		}
		raw, _ := json.Marshal(result)
		for _, secret := range []string{"owner@example.com", "Secret Person", "Trusted", "auth_url", "login_id"} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("MCP leaked %s", secret)
			}
		}
	}
}

func TestSwitchServiceGuards(t *testing.T) {
	for _, name := range []string{"shared_off", "unknown_session", "unknown_account", "ownership_before", "ownership_after", "pending", "awaiting", "active", "unreadable", "corrupt", "missing", "null_state", "retry_during_confirmation", "port_changed", "tray_ownership", "tray_retry", "tray_success"} {
		t.Run(name, func(t *testing.T) {
			m, calls := isolatedAccountService(t)
			dialogs := 0
			checks := 0
			m.accountHooks.owned = func(_ context.Context, _ Config, fresh bool) error {
				checks++
				if checks == 1 && fresh {
					t.Fatal("list should use cached hash")
				}
				if name == "ownership_before" || name == "tray_ownership" || (name == "ownership_after" && fresh) {
					return errors.New("private-owner-error")
				}
				return nil
			}
			writeRetry := func(kind string) {
				st := newRuntimeState()
				th := ThreadState{}
				if kind == "pending" {
					th.Pending = &PendingRetry{}
				} else {
					th.Awaiting = &AwaitingRetry{}
					if kind == "active" {
						th.Awaiting.StartedAt = time.Now()
					}
				}
				st.Threads["test"] = th
				if err := writeJSONAtomic(m.statePath, st); err != nil {
					t.Fatal(err)
				}
			}
			m.accountHooks.confirm = func(context.Context, string) (bool, error) {
				dialogs++
				if name == "retry_during_confirmation" {
					writeRetry("pending")
				}
				if name == "port_changed" {
					cfg, _ := loadOrCreateConfig(m.configPath)
					cfg.SharedAppServerPort++
					_ = writeJSONAtomic(m.configPath, cfg)
				}
				return true, nil
			}
			sid, aid := "user-1", "acct-biz"
			switch name {
			case "shared_off":
				cfg := defaultConfig()
				_ = writeJSONAtomic(m.configPath, cfg)
			case "unknown_session":
				sid = "other"
			case "unknown_account":
				aid = "other"
			case "pending", "awaiting", "active":
				writeRetry(name)
			case "tray_retry":
				writeRetry("pending")
			case "unreadable":
				if err := os.Remove(m.statePath); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(m.statePath, 0700); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				_ = os.WriteFile(m.statePath, []byte("{"), 0600)
			case "null_state":
				_ = os.WriteFile(m.statePath, []byte("null"), 0600)
			case "missing":
				_ = os.Remove(m.statePath)
			}
			var err error
			if strings.HasPrefix(name, "tray_") {
				_, err = m.switchAccountSessionFromTray(context.Background(), sid, aid)
			} else {
				_, err = m.switchAccountSession(context.Background(), sid, aid)
			}
			if name == "tray_success" {
				if err != nil || calls.Load() != 1 || dialogs != 0 {
					t.Fatal("tray did not use direct action")
				}
				return
			}
			if err == nil || calls.Load() != 0 {
				t.Fatalf("guard failed: err=%v calls=%d", err, calls.Load())
			}
			lock, lockErr := acquireInstanceLock(filepath.Join(m.dataDir, "account-switch.lock"))
			if lockErr != nil {
				t.Fatal("lock leaked on refusal")
			}
			_ = lock.Close()
			if name == "ownership_after" && dialogs != 1 {
				t.Fatal("missing post-confirm ownership check")
			}
		})
	}
}

func TestListRefusesUnownedEndpoint(t *testing.T) {
	m, calls := isolatedAccountService(t)
	m.accountHooks.owned = func(context.Context, Config, bool) error { return errors.New("no owner") }
	res, err := m.listAccountSessions(context.Background(), true)
	if err == nil || res.Available || len(res.Sessions) > 0 || calls.Load() != 0 || calls.lists.Load() != 0 {
		t.Fatal("unowned list permitted")
	}
}

func TestSwitchRejectsConcurrentRequest(t *testing.T) {
	m, calls := isolatedAccountService(t)
	other := newManagementService(m.dataDir)
	other.accountHooks = m.accountHooks
	entered, release := make(chan struct{}), make(chan struct{})
	m.accountHooks.confirm = func(context.Context, string) (bool, error) { close(entered); <-release; return true, nil }
	done := make(chan error, 1)
	go func() { _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); done <- err }()
	<-entered
	_, err := other.switchAccountSessionFromTray(context.Background(), "user-1", "acct-biz")
	close(release)
	first := <-done
	if err == nil || first != nil || calls.Load() != 1 {
		t.Fatalf("concurrent switch queued: %v %v %d", err, first, calls.Load())
	}
}

func TestSwitchCrossProcessLock(t *testing.T) {
	if path := os.Getenv("CAR_SWITCH_LOCK_HELPER"); path != "" {
		_, err := newManagementService(filepath.Dir(path)).switchAccountSessionFromTray(context.Background(), "user-1", "acct-biz")
		if err == nil || !strings.Contains(err.Error(), "Another switch") {
			os.Exit(2)
		}
		os.Exit(0)
	}
	m, calls := isolatedAccountService(t)
	m.accountHooks.confirm = func(context.Context, string) (bool, error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSwitchCrossProcessLock$")
		cmd.Env = append(os.Environ(), "CAR_SWITCH_LOCK_HELPER="+filepath.Join(m.dataDir, "account-switch.lock"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child acquired lock: %v %s", err, out)
		}
		return true, nil
	}
	if _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("switch failed")
	}
	lock, err := acquireInstanceLock(filepath.Join(m.dataDir, "account-switch.lock"))
	if err != nil {
		t.Fatal("lock leaked")
	}
	_ = lock.Close()
}

func TestSwitchLabelSanitization(t *testing.T) {
	label := safeAccountLabel("\n\x00\u202e\u2066\u200f" + strings.Repeat("x", 500))
	if len([]rune(label)) > 120 || strings.ContainsAny(label, "\n\x00\u202e\u2066\u200f") {
		t.Fatal("unsafe label")
	}
}

func TestSwitchConfirmationUsesReadableFallbacks(t *testing.T) {
	m, calls := isolatedAccountService(t)
	fixture := accountFixture()
	session := fixture["sessions"].([]any)[0].(map[string]any)
	session["email"] = "\u202e\n"
	session["displayName"] = "\x00"
	session["workspaces"].([]any)[0].(map[string]any)["name"] = "\u2066\n"
	endpoint := startMockAccountAppServer(t, func(method string, _ map[string]any) (any, *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}) {
		if method == "accountSession/switch" {
			calls.Add(1)
		}
		return fixture, nil
	})
	cfg, _ := loadOrCreateConfig(m.configPath)
	cfg.SharedAppServerPort, _ = strconv.Atoi(strings.TrimPrefix(endpoint, "ws://127.0.0.1:"))
	_ = writeJSONAtomic(m.configPath, cfg)
	m.accountHooks.confirm = func(_ context.Context, label string) (bool, error) {
		return strings.Contains(label, "user-1") && strings.Contains(label, "acct-biz"), nil
	}
	if _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); err != nil || calls.Load() != 1 {
		t.Fatalf("unreadable identity did not fall back to trusted IDs: %v", err)
	}
}

func TestAccountOwnershipReadOnlyAndHashPolicy(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "fake-codex.exe")
	if err := os.WriteFile(exe, []byte("fake executable"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := defaultConfig()
	cfg.SharedAppServerPort = 19234
	manager := newSharedServerManager(cfg, dir, nil)
	manager.codexHome = filepath.Join(dir, "home")
	state := sharedServerState{PID: 123, Endpoint: "ws://127.0.0.1:19234", CodexHome: manager.codexHome, Executable: exe, ExecutableHash: executableHash(exe), Owner: sharedServerOwner, Version: "old-version", StartedAt: time.Now()}
	path := filepath.Join(dir, "shared-server.json")
	_ = writeJSONAtomic(path, state)
	before, _ := os.ReadFile(path)
	savedProcess, savedListener, savedHash := accountProcessOwned, accountListenerOwned, hashExecutableFile
	t.Cleanup(func() {
		accountProcessOwned = savedProcess
		accountListenerOwned = savedListener
		hashExecutableFile = savedHash
		resetExecutableHashCache()
	})
	accountProcessOwned = func(context.Context, *sharedServerManager, sharedServerState) bool { return true }
	accountListenerOwned = func(sharedServerState) bool { return true }
	reads := 0
	hashExecutableFile = func(f *os.File) string { reads++; return savedHash(f) }
	resetExecutableHashCache()
	for i := 0; i < 3; i++ {
		if err := manager.validateAccountOwnership(context.Background(), false); err != nil {
			t.Fatal(err)
		}
	}
	if reads != 1 {
		t.Fatalf("frequent list hash reads=%d", reads)
	}
	if err := manager.validateAccountOwnership(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if reads != 2 {
		t.Fatal("switch did not rehash")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("ownership check adopted/migrated state")
	}
	for _, name := range []string{"owner", "endpoint", "home", "hash", "process", "listener"} {
		t.Run(name, func(t *testing.T) {
			bad := state
			switch name {
			case "owner":
				bad.Owner = "other"
			case "endpoint":
				bad.Endpoint = "ws://127.0.0.1:19235"
			case "home":
				bad.CodexHome = filepath.Join(dir, "other-home")
			case "hash":
				bad.ExecutableHash = "invalid"
			case "process":
				accountProcessOwned = func(context.Context, *sharedServerManager, sharedServerState) bool { return false }
			case "listener":
				accountListenerOwned = func(sharedServerState) bool { return false }
			}
			_ = writeJSONAtomic(path, bad)
			if err := manager.validateAccountOwnership(context.Background(), false); err == nil {
				t.Fatal("invalid ownership accepted")
			}
			accountProcessOwned = func(context.Context, *sharedServerManager, sharedServerState) bool { return true }
			accountListenerOwned = func(sharedServerState) bool { return true }
		})
	}
}

func TestAccountListenerRequiresExactPIDAndEndpoint(t *testing.T) {
	table := make([]byte, 28)
	binary.LittleEndian.PutUint32(table, 1)
	row := table[4:]
	binary.LittleEndian.PutUint32(row, 2)
	row[4] = 127
	row[7] = 1
	row[8] = 0x4b
	row[9] = 0x22
	binary.LittleEndian.PutUint32(row[20:], 123)
	if !accountListenerTableOwned(table, 123, 19234) || accountListenerTableOwned(table, 124, 19234) || accountListenerTableOwned(table, 123, 19235) || accountListenerTableOwned(table[:10], 123, 19234) {
		t.Fatal("listener identity not enforced")
	}
}

func TestNativeConfirmationFailsClosedWithoutRealDialog(t *testing.T) {
	savedDesktop, savedDialog := accountInteractiveDesktop, accountNativeDialog
	t.Cleanup(func() { accountInteractiveDesktop = savedDesktop; accountNativeDialog = savedDialog })
	for _, name := range []string{"no_desktop", "cancelled", "timeout", "dialog_error", "closed", "approve", "cancel_during"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			accountInteractiveDesktop = func() bool { return name != "no_desktop" }
			accountNativeDialog = func(message string, d time.Duration) (bool, error) {
				calls++
				if !strings.Contains(message, "Switch Codex") || !strings.Contains(message, "切換 Codex") || !strings.Contains(message, "trusted target") || d > accountSwitchConfirmationTimeout {
					t.Fatal("unsafe native prompt")
				}
				if name == "dialog_error" {
					return false, errors.New("failure")
				}
				if name == "cancel_during" {
					cancel()
					return true, nil
				}
				return name == "approve", nil
			}
			if name == "cancelled" {
				cancel()
			}
			if name == "timeout" {
				var stop context.CancelFunc
				ctx, stop = context.WithDeadline(ctx, time.Unix(1, 0))
				defer stop()
			}
			approved, _ := confirmAccountSwitch(ctx, "trusted target")
			if approved != (name == "approve") {
				t.Fatal("native confirmation failed open")
			}
			if (name == "no_desktop" || name == "cancelled" || name == "timeout") && calls != 0 {
				t.Fatal("dialog opened despite unavailable context/desktop")
			}
		})
	}
}

func TestMCPAuthSecretsNeverReturned(t *testing.T) {
	for _, target := range []string{"https://auth.openai.com/login?state=private-token", "https://evil.example/?secret=private-token"} {
		t.Run(target, func(t *testing.T) {
			m, _ := isolatedAccountService(t)
			opened := 0
			endpoint := startMockAccountAppServer(t, func(method string, _ map[string]any) (any, *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}) {
				if method == "accountSession/list" {
					return accountFixture(), nil
				}
				return map[string]any{"loginId": "private-login", "authUrl": target}, nil
			})
			cfg, _ := loadOrCreateConfig(m.configPath)
			cfg.SharedAppServerPort, _ = strconv.Atoi(strings.TrimPrefix(endpoint, "ws://127.0.0.1:"))
			_ = writeJSONAtomic(m.configPath, cfg)
			m.accountHooks.open = func(url string) error {
				opened++
				if url != target {
					t.Fatal("wrong URL")
				}
				return nil
			}
			session := accountMCPSession(t, m)
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "switch_account_session", Arguments: map[string]any{"session_id": "user-1", "account_id": "acct-biz"}})
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(result)
			for _, secret := range []string{"auth_url", "login_id", "private-token", "private-login", "owner@example.com", "Secret Person"} {
				if strings.Contains(string(raw), secret) {
					t.Fatal("MCP leaked secret")
				}
			}
			if isSafeExternalAuthURL(target) {
				if opened != 1 || result.IsError {
					t.Fatal("approved login not opened")
				}
			} else if opened != 0 || !result.IsError {
				t.Fatal("unsafe URL not blocked")
			}
			_ = filepath.WalkDir(m.dataDir, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !d.IsDir() && strings.HasSuffix(path, ".log") {
					data, _ := os.ReadFile(path)
					if strings.Contains(string(data), "private-") {
						t.Fatal("log leaked secret")
					}
				}
				return nil
			})
		})
	}
}

func TestSwitchResponseRequiresEvidence(t *testing.T) {
	for name, response := range map[string]any{
		"null": nil, "empty": map[string]any{}, "mismatch": map[string]any{"activeSessionId": "other"},
		"workspace_mismatch": map[string]any{"activeSessionId": "user-1", "sessions": []any{map[string]any{"sessionId": "user-1", "isActive": true, "selectedWorkspaceAccountId": "other", "workspaces": []any{map[string]any{"accountId": "acct-biz"}}}}},
		"unsafe_url":         map[string]any{"authUrl": "https://evil.example/?secret=do-not-log"},
	} {
		t.Run(name, func(t *testing.T) {
			endpoint := startMockAccountAppServer(t, func(string, map[string]any) (any, *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}) {
				return response, nil
			})
			got, _ := switchAccountSessionRPC(context.Background(), endpoint, "user-1", "acct-biz")
			if got.Switched || (got.AuthURL != "" && !isSafeExternalAuthURL(got.AuthURL)) {
				t.Fatal("unproven success or unsafe URL")
			}
		})
	}
}
