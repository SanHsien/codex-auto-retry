package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func runSharedOwnershipChild() {
	_, _ = os.Stdout.WriteString("ready\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func sharedOwnershipChild(t *testing.T, endpoint string) (context.Context, sharedServerState) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	child := exec.CommandContext(ctx, executable, sharedServerStartArguments(endpoint, "")...)
	child.Env = append(os.Environ(), "CODEX_AUTO_RETRY_OWNERSHIP_CHILD=1")
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = input.Close(); _ = child.Wait() })
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("ownership child failed to start: %q, %v", line, err)
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(child.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	return ctx, sharedServerState{
		PID: child.Process.Pid, Executable: executable, Endpoint: endpoint,
		StartedAt: time.Unix(0, created.Nanoseconds()),
	}
}

func TestSharedOwnershipDoesNotStartPowerShell(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "powershell-started")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_TEST_SHELL", marker)
	ctx, state := sharedOwnershipChild(t, "ws://127.0.0.1:49620")
	config := defaultConfig()
	config.PowerShellExecutable = state.Executable
	manager := newSharedServerManager(config, t.TempDir(), nil)
	owned := manager.ownsProcess(ctx, state)
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ownership started the configured PowerShell executable: %v", err)
	}
	if !owned {
		t.Fatal("valid shared backend was rejected")
	}

	for _, test := range []struct {
		name   string
		mutate func(*sharedServerState)
	}{
		{"port prefix", func(s *sharedServerState) { s.Endpoint = "ws://127.0.0.1:4962" }},
		{"extended path alias", func(s *sharedServerState) { s.Executable = `\\?\` + s.Executable }},
		{"wrong image", func(s *sharedServerState) { s.Executable += ".other" }},
		{"wrong creation time", func(s *sharedServerState) { s.StartedAt = s.StartedAt.Add(16 * time.Second) }},
		{"wrong command line endpoint", func(s *sharedServerState) { s.Endpoint += "/other" }},
		{"unreadable process", func(s *sharedServerState) { s.PID = 0 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			unowned := state
			test.mutate(&unowned)
			if manager.ownsProcess(ctx, unowned) {
				t.Fatal("unverified process was treated as owned")
			}
		})
	}
	t.Run("unavailable creation time API", func(t *testing.T) {
		procs := ownershipRequiredProcs
		t.Cleanup(func() { ownershipRequiredProcs = procs })
		ownershipRequiredProcs = []*windows.LazyProc{modTransportKernel32.NewProc("GetProcessTimesDoesNotExist")}
		if manager.ownsProcess(ctx, state) {
			t.Fatal("ownership confirmed without a creation time API")
		}
	})
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if manager.ownsProcess(cancelled, state) {
		t.Fatal("ownership confirmed after cancellation")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ownership started the configured PowerShell executable: %v", err)
	}
}

func TestSharedOwnershipIgnoresUndefinedExitTime(t *testing.T) {
	ctx, state := sharedOwnershipChild(t, "ws://127.0.0.1:49620")
	getTimes := ownershipGetProcessTimes
	t.Cleanup(func() { ownershipGetProcessTimes = getTimes })
	ownershipGetProcessTimes = func(h windows.Handle, created, exited, kernel, user *windows.Filetime) error {
		err := getTimes(h, created, exited, kernel, user)
		exited.LowDateTime = 1
		return err
	}
	manager := newSharedServerManager(defaultConfig(), t.TempDir(), nil)
	if !manager.ownsProcess(ctx, state) {
		t.Fatal("undefined exit time rejected a running backend")
	}
}

func TestSharedServerCommandMatches(t *testing.T) {
	const endpoint = "ws://127.0.0.1:4962"
	for _, tc := range []struct {
		name    string
		command string
		want    bool
	}{
		{"separate", `"C:\Program Files\Codex\codex.exe" -c "key=\"some value\"" app-server --listen "` + endpoint + `"`, true},
		{"equals", `codex.exe "app-server" --listen=` + endpoint, true},
		{"prefix", "codex.exe app-server --listen " + endpoint + "0", false},
		{"subcommand prefix", "codex.exe fake-app-server --listen " + endpoint, false},
		{"other subcommand", "codex.exe exec app-server --listen " + endpoint, false},
		{"config value", "codex.exe -c app-server --listen " + endpoint, false},
		{"inside quoted argument", `codex.exe exec "app-server --listen ` + endpoint + `"`, false},
		{"before subcommand", "codex.exe --listen " + endpoint + " app-server", false},
		{"different option", "codex.exe app-server --other " + endpoint, false},
		{"after separator", "codex.exe app-server -- --listen " + endpoint, false},
		{"duplicate listen", "codex.exe app-server --listen " + endpoint + " --listen " + endpoint + "0", false},
		{"not exact case", "codex.exe app-server --listen WS://127.0.0.1:4962", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sharedServerCommandMatches(tc.command, endpoint); got != tc.want {
				t.Fatalf("command match = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStopOwnedTerminatesWithoutTaskkill(t *testing.T) {
	tmp := t.TempDir()
	marker := filepath.Join(tmp, "taskkill-started")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_TEST_TASKKILL", marker)
	t.Setenv("PATH", tmp+string(os.PathListSeparator)+os.Getenv("PATH"))
	config := defaultConfig()
	config.SharedAppServerPort = 49620
	manager := newSharedServerManager(config, tmp, nil)
	ctx, state := sharedOwnershipChild(t, manager.Endpoint())
	exe, err := os.ReadFile(state.Executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "taskkill.exe"), exe, 0o600); err != nil {
		t.Fatal(err)
	}
	state.ExecutableHash = executableHash(state.Executable)
	state.Owner, state.Version, state.CodexHome = sharedServerOwner, appVersion, manager.codexHome
	statePath := filepath.Join(tmp, "shared-server.json")
	if err := writeJSONAtomic(statePath, state); err != nil {
		t.Fatal(err)
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(state.PID))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	verify, terminate := stopOwnedOwnershipProbe, stopOwnedTerminate
	t.Cleanup(func() { stopOwnedOwnershipProbe, stopOwnedTerminate = verify, terminate })
	var verifiedHandle windows.Handle
	stopOwnedOwnershipProbe = func(ctx context.Context, handle windows.Handle, state sharedServerState) bool {
		if !verify(ctx, handle, state) {
			return false
		}
		verifiedHandle = handle
		return true
	}
	stopOwnedTerminate = func(ctx context.Context, handle windows.Handle) error {
		if verifiedHandle == 0 || handle != verifiedHandle {
			t.Fatalf("termination handle %v differs from verified handle %v", handle, verifiedHandle)
		}
		return terminate(ctx, handle)
	}
	stopErr := manager.StopOwned(ctx)
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cleanup used PID-based taskkill: %v", err)
	}
	if stopErr != nil {
		t.Fatal(stopErr)
	}
	if status, err := windows.WaitForSingleObject(handle, 0); err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("verified child is still running: wait status=%d, err=%v", status, err)
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state was not removed after termination: %v", err)
	}
}
