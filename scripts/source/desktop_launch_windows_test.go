//go:build windows

package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSafeLauncherRequiresRPCInitialization(t *testing.T) {
	powerShell, err := resolvePowerShellExecutable("")
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs(filepath.Join("..", "launch-codex.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"healthy", "stalled", "error", "oversized"} {
		t.Run(scenario, func(t *testing.T) {
			upgrader := websocket.Upgrader{}
			received := make(chan string, 1)
			release := make(chan struct{})
			defer close(release)
			server := newTestLoopbackServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				var request struct{ Method string }
				if conn.ReadJSON(&request) != nil {
					return
				}
				received <- request.Method
				switch scenario {
				case "healthy":
					_ = conn.WriteJSON(map[string]any{"id": 1, "result": map[string]any{"userAgent": "test"}})
				case "error":
					_ = conn.WriteJSON(map[string]any{"id": 1, "error": map[string]any{"code": -1}})
				case "oversized":
					_ = conn.WriteMessage(websocket.TextMessage, []byte(strings.Repeat("x", 70000)))
				}
				// Leave the peer open until the test has checked the result.
				<-release
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cmd := exec.CommandContext(ctx, powerShell, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", ". $env:LAUNCH_PROBE_SCRIPT; [Console]::Write((Test-CodexLaunchWebSocket $env:LAUNCH_PROBE_ENDPOINT))")
			cmd.Env = append(os.Environ(), "LAUNCH_PROBE_SCRIPT="+script, "LAUNCH_PROBE_ENDPOINT=ws"+strings.TrimPrefix(server.URL, "http"))
			cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
			var output bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &output
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			finished := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				defer close(finished)
				done <- cmd.Wait()
			}()
			defer func() {
				cancel()
				<-finished
			}()
			startup := time.NewTimer(45 * time.Second)
			defer startup.Stop()
			var method string
			select {
			case method = <-received:
			case err := <-done:
				// The reply may already have arrived before this goroutine ran.
				select {
				case method = <-received:
					done <- err
				default:
					t.Fatalf("probe exited before sending initialize: %q (%v)", output.String(), err)
				}
			case <-startup.C:
				t.Fatal("PowerShell did not send initialize before the startup deadline")
			}
			if method != "initialize" {
				t.Fatalf("unexpected RPC method %q", method)
			}
			var err error
			select {
			case err = <-done:
			case <-time.After(6 * time.Second):
				t.Fatal("probe hung after sending initialize")
			}
			want := "False"
			if scenario == "healthy" {
				want = "True"
			}
			if err != nil || strings.TrimSpace(output.String()) != want {
				t.Fatalf("probe %s: %s %v", scenario, output.String(), err)
			}
		})
	}
}

func TestReadinessRetiresLegacyRouteWithoutKillingActiveBackend(t *testing.T) {
	for _, poisoned := range []bool{false, true} {
		dataDir := t.TempDir()
		manager := newSharedServerManager(defaultConfig(), dataDir, nil)
		manager.desktopRunning = func() bool { return true }
		backup := sharedEnvironmentBackup{SchemaVersion: 1, Name: sharedAppServerEnvironmentName, InstalledValue: manager.Endpoint()}
		if poisoned {
			backup.PreviousPresent = true
			backup.PreviousValue = backup.InstalledValue
		}
		if err := writeJSONAtomic(filepath.Join(dataDir, "environment-backup.json"), backup); err != nil {
			t.Fatal(err)
		}
		if err := writeUserEnvironment(sharedAppServerEnvironmentName, manager.Endpoint()); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := manager.EnsureOwnedEnvironment(context.Background()); err != nil {
				t.Fatal(err)
			}
			value, present, err := readUserEnvironment(sharedAppServerEnvironmentName)
			if err != nil || present || value != "" {
				t.Fatalf("route resurrected: %s %v %v", value, present, err)
			}
		}
	}
}

func TestUnknownDesktopTransportCannotDispatch(t *testing.T) {
	controller := &sharedAppServerController{server: staticSharedServer{}, checker: staticDesktopChecker{state: desktopUnknown}}
	_, allowed, _, err := controller.preflight(context.Background(), false)
	if allowed || err != nil {
		t.Fatalf("unproven connection allowed dispatch: %v %v", allowed, err)
	}
	state, err := controller.Readiness(context.Background())
	if err != nil || state != "codex_app_not_ready" {
		t.Fatalf("unexpected readiness: %s %v", state, err)
	}
}
