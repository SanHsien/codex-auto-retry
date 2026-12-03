//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows"
)

func TestRound8CorruptSwitchDeadline(t *testing.T) {
	dir := t.TempDir()
	path := accountSwitchStatusPath(dir)
	if err := os.WriteFile(path, []byte(`{"outcome":"unknown","updated_at":"bad","deadline":"bad"}`), 0600); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, stale, stale); err != nil {
		t.Fatal(err)
	}
	detected := time.Now()
	if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
		t.Fatalf("stale mtime allowed dispatch on detection: %v", err)
	}
	status, _, err := loadAccountSwitchStatus(path)
	if err != nil || status.Outcome != "unknown" || status.UpdatedAt == nil || status.Deadline == nil ||
		status.UpdatedAt.Before(detected) || status.Deadline.Sub(*status.UpdatedAt) != 75*time.Second {
		t.Fatalf("expected a valid status with 75 seconds from detection: %+v, %v", status, err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRound8RestartFixture$")
	cmd.Env = append(os.Environ(), "CAR_ROUND8_RESTART_DIR="+dir, "CAR_ROUND8_DEADLINE="+status.Deadline.Format(time.RFC3339Nano))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fresh process did not honor the saved deadline: %v\n%s", err, output)
	}
}

func TestRound8RestartFixture(t *testing.T) {
	dir := os.Getenv("CAR_ROUND8_RESTART_DIR")
	if dir == "" {
		return
	}
	if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
		t.Fatalf("restart released dispatch early: %v", err)
	}
	status, _, err := loadAccountSwitchStatus(accountSwitchStatusPath(dir))
	if err != nil || status.Deadline == nil || status.Deadline.Format(time.RFC3339Nano) != os.Getenv("CAR_ROUND8_DEADLINE") {
		t.Fatalf("restart changed the saved deadline: %+v, %v", status, err)
	}
}

func TestRound8UnreadableSwitchDeadline(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "invalid\x00path")
	path := accountSwitchStatusPath(dir)
	if _, err := os.Stat(path); err == nil || os.IsNotExist(err) {
		t.Fatalf("expected a stat error other than missing file: %v", err)
	}
	synctest.Test(t, func(t *testing.T) {
		for _, advance := range []time.Duration{0, 75*time.Second - time.Nanosecond} {
			time.Sleep(advance)
			if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
				t.Fatalf("unreadable status released dispatch early: %v", err)
			}
		}
		time.Sleep(time.Nanosecond)
		for range 2 {
			if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
				t.Fatalf("unreadable status released dispatch at 75 seconds: %v", err)
			}
		}
	})
}

func TestRound8BrowserFailureKillsChild(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(dir, "release"), nil, 0600) })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRound6BrowserFixture$")
	cmd.Env = append(os.Environ(), "CAR_ROUND6_BROWSER_DIR="+dir, "CAR_ROUND6_BROWSER_MODE=failure")
	if err := launchAccountBrowserProcess(ctx, cmd, "https://example.invalid"); err == nil {
		t.Fatal("non-zero helper exit reported success")
	}
	data, err := os.ReadFile(filepath.Join(dir, "ready"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return // Windows has already removed the terminated process.
	}
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	if wait, err := windows.WaitForSingleObject(process, 1000); err != nil || wait != windows.WAIT_OBJECT_0 {
		_ = os.WriteFile(filepath.Join(dir, "release"), nil, 0600)
		_, _ = windows.WaitForSingleObject(process, 5000)
		t.Fatalf("child survived the helper's non-zero exit: %v %v", wait, err)
	}
}

func TestRound8BrowserWaitReleasesHandle(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestRound6BrowserFixture$")
	cmd.Env = append(os.Environ(), "CAR_ROUND6_BROWSER_DIR="+t.TempDir(), "CAR_ROUND6_BROWSER_MODE=child")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cleanup, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	defer windows.CloseHandle(cleanup)
	defer func() {
		_ = windows.TerminateProcess(cleanup, 1)
		_, _ = windows.WaitForSingleObject(cleanup, 5000)
	}()
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = cmd.Process.Release()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- waitAccountBrowserProcess(cmd, process, 20*time.Millisecond) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("wait did not time out while the helper was live: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("background wait did not return while the helper was live")
	}
	if _, err := windows.WaitForSingleObject(process, 0); !errors.Is(err, windows.ERROR_INVALID_HANDLE) {
		t.Fatalf("wait left its Windows handle open: %v", err)
	}
	if err := cmd.Process.Kill(); err == nil {
		t.Fatal("wait left the Go process handle usable")
	}
}
