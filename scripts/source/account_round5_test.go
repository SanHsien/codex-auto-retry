package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRound5UnconfirmedSwitchKeepsDispatchBlocked(t *testing.T) {
	for _, scenario := range []string{"lost reply", "launch failed", "lost notification", "no completion"} {
		t.Run(scenario, func(t *testing.T) {
			const limit = 600 * time.Millisecond
			var cancels atomic.Int32
			var pending atomic.Bool
			sent := make(chan struct{}, 1)
			m := round3Service(t, func(method string, params map[string]any) (any, *round3RPCError) {
				switch method {
				case "accountSession/list":
					return inactiveAccountFixture(), nil
				case "thread/loaded/list":
					return map[string]any{"data": []string{}}, nil
				case "accountSession/switch":
					pending.Store(scenario == "no completion")
					sent <- struct{}{}
					if scenario == "lost reply" {
						return accountTestDisconnect{}, nil
					}
					return accountTestLogin{id: "test-login", after: func(conn *websocket.Conn) {
						if scenario == "lost notification" {
							_ = conn.Close()
						}
					}}, nil
				case "account/login/cancel":
					if params["loginId"] != "test-login" {
						t.Error("wrong login ID")
					}
					cancels.Add(1)
					if scenario == "no completion" {
						pending.Store(false)
						time.Sleep(time.Second) // The backend never answers before the deadline.
						return map[string]string{"status": "canceled"}, nil
					}
					return map[string]string{"status": "notFound"}, nil
				default:
					t.Errorf("unexpected method %s", method)
					return nil, nil
				}
			})
			m.accountHooks.timeout = limit
			m.accountHooks.open = func(context.Context, string) error {
				if scenario == "launch failed" {
					return errors.New("mock launch failure")
				}
				return nil
			}
			done := make(chan error, 1)
			go func() {
				_, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz")
				done <- err
			}()
			select {
			case <-sent:
			case <-time.After(5 * time.Second):
				t.Fatal("switch did not reach fake backend")
			}
			initial := m.readAccountSwitchStatus()
			if initial.Deadline == nil {
				t.Fatal("switch was sent without saving its deadline")
			}
			select {
			case err := <-done:
				t.Fatalf("switch released dispatch early: %v", err)
			case <-time.After(limit / 2):
			}
			if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", time.Now()); err == nil {
				t.Error("queue accepted a command during an unconfirmed switch")
			}
			select {
			case err := <-done:
				if !errors.Is(err, errAccountSwitchUnconfirmed) || time.Now().Before(*initial.Deadline) {
					t.Errorf("unexpected result for saved deadline %s: %v", initial.Deadline, err)
				}
			case <-time.After(time.Until(initial.Deadline.Add(2 * time.Second))):
				t.Fatal("switch added another timeout after its deadline")
			}
			wantCancels := int32(1)
			if scenario == "lost reply" {
				wantCancels = 0
			}
			if cancels.Load() != wantCancels {
				t.Errorf("cancel calls = %d, want %d", cancels.Load(), wantCancels)
			}
			if pending.Load() {
				t.Error("fake backend login was still pending after the deadline")
			}
			final := m.readAccountSwitchStatus()
			if final.Outcome != "unknown_historical" || final.UpdatedAt == nil || initial.UpdatedAt == nil ||
				!final.UpdatedAt.Equal(*initial.UpdatedAt) {
				t.Errorf("deadline outcome = %+v, initial = %+v", final, initial)
			}
			if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", time.Now()); err != nil {
				t.Errorf("queue remained blocked: %v", err)
			}
		})
	}
}

func TestRound5SecondSwitchAfterHungLauncher(t *testing.T) {
	var switches atomic.Int32
	m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		switch method {
		case "accountSession/list":
			return inactiveAccountFixture(), nil
		case "thread/loaded/list":
			return map[string]any{"data": []string{}}, nil
		case "accountSession/switch":
			attempt := switches.Add(1)
			return accountTestLogin{id: "test-login", after: func(conn *websocket.Conn) {
				if attempt == 2 {
					writeMockLoginCompletion(conn, "test-login", true)
				}
			}}, nil
		case "account/login/cancel":
			return map[string]string{"status": "canceled"}, nil
		default:
			t.Errorf("unexpected method %s", method)
			return nil, nil
		}
	})
	// Leave enough time to start a second Windows test process on a loaded host.
	m.accountHooks.timeout = 12 * time.Second
	dir := t.TempDir()
	var calls int
	m.accountHooks.open = func(ctx context.Context, authURL string) error {
		calls++
		if calls == 1 {
			shortCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			ctx = shortCtx
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRound5BrowserChild$")
		cmd.Env = append(os.Environ(), "CAR_TEST_BROWSER_DIR="+dir)
		return launchAccountBrowserProcess(ctx, cmd, authURL)
	}
	ctx := context.Background()
	if _, err := m.switchAccountSession(ctx, "user-1", "acct-biz"); !errors.Is(err, errAccountLoginCancelled) {
		t.Fatalf("expected confirmed cancellation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "started")); err != nil {
		t.Fatalf("first child did not reach the hang: %v", err)
	}
	if result, err := m.switchAccountSession(ctx, "user-1", "acct-biz"); err != nil || !result.Switched {
		t.Fatalf("second helper did not successfully hand off: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "second-open")); err != nil {
		t.Fatalf("first launch prevented the second launch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stale-open")); !os.IsNotExist(err) {
		t.Fatalf("old helper opened a page after its timeout: %v", err)
	}
}

func TestRound5CancellationVerificationSharesDeadline(t *testing.T) {
	const limit = 750 * time.Millisecond
	var sent atomic.Bool
	verifying := make(chan struct{})
	release := make(chan struct{})
	m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		switch method {
		case "accountSession/list":
			return inactiveAccountFixture(), nil
		case "thread/loaded/list":
			return map[string]any{"data": []string{}}, nil
		case "accountSession/switch":
			sent.Store(true)
			return accountTestLogin{id: "test-login", after: func(conn *websocket.Conn) { _ = conn.Close() }}, nil
		default:
			t.Errorf("unexpected method after losing the verified connection: %s", method)
			return nil, nil
		}
	})
	m.accountHooks.timeout = limit
	m.accountHooks.open = func(context.Context, string) error { return nil }
	m.accountHooks.owned = func(context.Context, Config, bool) (func(net.Conn) error, error) {
		return func(net.Conn) error {
			if sent.Load() {
				close(verifying)
				<-release
				return errors.New("original backend could not be verified")
			}
			return nil
		}, nil
	}
	done := make(chan error, 1)
	finished := make(chan struct{})
	defer func() {
		close(release)
		<-finished
	}()
	go func() {
		defer close(finished)
		_, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz")
		done <- err
	}()
	select {
	case <-verifying:
	case <-time.After(5 * time.Second):
		t.Fatal("did not attempt to verify the cancellation connection")
	}
	select {
	case err := <-done:
		if !errors.Is(err, errAccountSwitchUnconfirmed) {
			t.Fatalf("unexpected switch outcome: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation verification held dispatch past the overall deadline")
	}
}

func TestRound5BrowserChild(t *testing.T) {
	dir := os.Getenv("CAR_TEST_BROWSER_DIR")
	if dir == "" {
		return
	}
	if input, err := io.ReadAll(os.Stdin); err != nil || len(input) == 0 {
		t.Fatal("no fake launch input")
	}
	started := filepath.Join(dir, "started")
	if _, err := os.Stat(started); os.IsNotExist(err) {
		if err := os.WriteFile(started, nil, 0600); err != nil {
			t.Fatal(err)
		}
		for {
			if _, err := os.Stat(filepath.Join(dir, "second-open")); err == nil {
				if err := os.WriteFile(filepath.Join(dir, "stale-open"), nil, 0600); err != nil {
					t.Fatal(err)
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "second-open"), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRound5DaemonRestartAfterSwitchHolderExits(t *testing.T) {
	sent := make(chan struct{}, 1)
	m := round3Service(t, func(method string, _ map[string]any) (any, *round3RPCError) {
		switch method {
		case "accountSession/list":
			return inactiveAccountFixture(), nil
		case "thread/loaded/list":
			return map[string]any{"data": []string{}}, nil
		case "accountSession/switch":
			sent <- struct{}{}
			return accountTestDisconnect{}, nil
		default:
			t.Errorf("unexpected method %s", method)
			return nil, nil
		}
	})
	cmd := exec.Command(os.Args[0], "-test.run=^TestRound5SwitchHolderChild$")
	cmd.Env = append(os.Environ(), "CAR_TEST_SWITCH_HOLDER_DIR="+m.dataDir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("child did not start fake switch")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	status := m.readAccountSwitchStatus()
	if status.Outcome != "unknown" || status.Deadline == nil {
		t.Fatalf("missing persisted switch window: %+v", status)
	}
	cfg, err := loadOrCreateConfig(m.configPath)
	if err != nil {
		t.Fatal(err)
	}
	d, err := newDaemon(cfg, m.dataDir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", time.Now()); err == nil {
		t.Error("queue accepted a command after the switch holder exited")
	}
	ctx, cancel := context.WithDeadline(context.Background(), status.Deadline.Add(time.Second))
	defer cancel()
	lock, err := d.waitAccountRetryLock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if time.Now().Before(*status.Deadline) {
		t.Fatal("new daemon could dispatch before the persisted deadline")
	}
	if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", time.Now()); err != nil {
		t.Errorf("queue did not recover after the persisted deadline: %v", err)
	}
}

func TestRound5SwitchHolderChild(t *testing.T) {
	dir := os.Getenv("CAR_TEST_SWITCH_HOLDER_DIR")
	if dir == "" {
		return
	}
	m := newManagementService(dir)
	m.accountHooks.timeout = 2 * time.Second
	m.accountHooks.owned = func(context.Context, Config, bool) (func(net.Conn) error, error) { return nil, nil }
	m.accountHooks.confirm = func(context.Context, string) (bool, error) { return true, nil }
	if _, err := m.switchAccountSession(context.Background(), "user-1", "acct-biz"); !errors.Is(err, errAccountSwitchUnconfirmed) {
		t.Fatalf("unexpected child result: %v", err)
	}
}
