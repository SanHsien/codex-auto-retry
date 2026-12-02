package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestSharedOwnershipChild(t *testing.T) {
	if os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD") != "1" {
		return
	}
	_, _ = os.Stdout.WriteString("ready\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestSharedOwnershipDoesNotStartPowerShell(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	endpoint := "ws://" + listener.Addr().String()
	marker := filepath.Join(t.TempDir(), "powershell-started")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_TEST_SHELL", marker)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestSharedOwnershipChild$", "--", "app-server", endpoint)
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
	config := defaultConfig()
	config.PowerShellExecutable = executable
	manager := newSharedServerManager(config, t.TempDir(), nil)
	state := sharedServerState{
		PID: child.Process.Pid, Executable: executable, Endpoint: endpoint,
		StartedAt: time.Unix(0, created.Nanoseconds()),
	}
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
