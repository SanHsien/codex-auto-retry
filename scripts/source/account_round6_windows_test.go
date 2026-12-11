//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestRound6CorruptSwitchStatus(t *testing.T) {
	for _, recoverDeadline := range []bool{false, true} {
		t.Run(fmt.Sprint(recoverDeadline), func(t *testing.T) {
			d := newTestDaemon(t, isolatedConfig(t.TempDir()), successfulRunner())
			m := newManagementService(d.dataDir)
			now := time.Now().UTC()
			deadline := now.Add(2 * time.Second)
			corrupt := `{"outcome":"unknown",`
			if recoverDeadline {
				corrupt += fmt.Sprintf(`"updated_at":%q,"deadline":%q,`, now.Format(time.RFC3339Nano), deadline.Format(time.RFC3339Nano))
			}
			path := m.accountSwitchStatusPath()
			if err := os.WriteFile(path, []byte(corrupt), 0600); err != nil {
				t.Fatal(err)
			}
			mtime := now.Add(-accountSwitchRPCTimeout - time.Second)
			if err := os.Chtimes(path, mtime, mtime); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.tick(context.Background(), now); err != nil {
				t.Fatalf("corrupt switch status stopped the daemon: %v", err)
			}
			status := m.readAccountSwitchStatus()
			if !strings.Contains(status.label("en"), "corrupt") {
				t.Errorf("status omitted the corruption reason: %+v", status)
			}
			if recoverDeadline {
				if status.Outcome != "unknown" || status.Deadline == nil || !status.Deadline.Equal(deadline) {
					t.Errorf("original window was lost: %+v", status)
				}
				if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", now); err == nil {
					t.Errorf("queue must honor the recovered deadline: %v", err)
				}
				time.Sleep(time.Until(deadline) + 10*time.Millisecond)
			} else if status.Outcome != "unknown" || status.UpdatedAt == nil || status.Deadline == nil ||
				status.Deadline.Sub(*status.UpdatedAt) != 75*time.Second {
				t.Errorf("fresh recovery window was not recorded: %+v", status)
			}
			for range 2 {
				if err := d.tick(context.Background(), time.Now()); err != nil {
					t.Fatalf("daemon could not continue: %v", err)
				}
			}
			if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", time.Now()); (err == nil) != recoverDeadline {
				t.Errorf("queue acceptance did not match the deadline: %v", err)
			}
			archives, err := filepath.Glob(path + ".corrupt-*")
			if err != nil || len(archives) != 1 {
				t.Fatalf("expected one recovery metadata file: %v %v", archives, err)
			}
			data, err := os.ReadFile(archives[0])
			var metadata struct {
				Size       int64     `json:"size"`
				ModifiedAt time.Time `json:"modified_at"`
				SHA256     string    `json:"sha256"`
			}
			if err != nil || json.Unmarshal(data, &metadata) != nil ||
				metadata.Size != info.Size() || !metadata.ModifiedAt.Equal(info.ModTime()) ||
				metadata.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(corrupt))) {
				t.Errorf("incorrect recovery metadata: %q %v", data, err)
			}
			logData, err := os.ReadFile(filepath.Join(d.dataDir, "logs", "account-switch.log"))
			if err != nil || !strings.Contains(string(logData), "recovery metadata saved") {
				t.Errorf("corruption was not logged: %q %v", logData, err)
			}
		})
	}
}

func TestRound6BrowserTimeout(t *testing.T) {
	for _, mode := range []string{"descendant", "terminate-fails"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRound6BrowserFixture$")
			cmd.Env = append(os.Environ(), "CAR_ROUND6_BROWSER_DIR="+dir, "CAR_ROUND6_BROWSER_MODE="+mode)
			if mode == "terminate-fails" {
				cmd.Cancel = func() error { return windows.ERROR_ACCESS_DENIED }
			}
			release := filepath.Join(dir, "release")
			done := make(chan struct{})
			result := make(chan error, 1)
			go func() {
				defer close(done)
				lock, err := acquireAccountRetryLock(dir, true)
				if err != nil {
					result <- err
					return
				}
				err = launchAccountBrowserProcess(ctx, cmd, "https://example.invalid")
				_ = lock.Close()
				result <- err
			}()
			defer func() {
				_ = os.WriteFile(release, nil, 0600)
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Error("fixture failed to stop after release")
				}
			}()
			var pid int
			ready := filepath.Join(dir, "ready")
			for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
				data, _ := os.ReadFile(ready)
				pid, _ = strconv.Atoi(string(data))
				if pid != 0 {
					break
				}
			}
			if pid == 0 {
				t.Fatal("fake helper did not reach the hang")
			}
			process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(process)
			cancel()
			select {
			case err := <-result:
				if err == nil {
					t.Error("cancelled helper reported success")
				}
			case <-time.After(time.Second):
				t.Fatal("failed termination held dispatch past the deadline")
			}
			if _, err := queueControlCommand(filepath.Join(dir, "commands"), commandRescanInterrupted, "", time.Now()); err != nil {
				t.Fatalf("dispatch lock was not released: %v", err)
			}
			// Job close initiates termination. Give Windows time to signal
			// the process before releasing a deliberately escaped fixture.
			if wait, err := windows.WaitForSingleObject(process, 500); err != nil || wait != windows.WAIT_OBJECT_0 {
				if err := os.WriteFile(release, nil, 0600); err != nil {
					t.Fatal(err)
				}
				if wait, err := windows.WaitForSingleObject(process, 5000); err != nil || wait != windows.WAIT_OBJECT_0 {
					t.Fatalf("helper process tree did not exit: %v %v", wait, err)
				}
				t.Error("helper process survived job close until the fixture released it")
			}
			if _, err := os.Stat(filepath.Join(dir, "acted")); !os.IsNotExist(err) {
				t.Fatalf("helper descendant acted after timeout: %v", err)
			}
		})
	}
}

func TestRound6BrowserFixture(t *testing.T) {
	dir := os.Getenv("CAR_ROUND6_BROWSER_DIR")
	if dir == "" {
		return
	}
	mode := os.Getenv("CAR_ROUND6_BROWSER_MODE")
	if mode != "child" {
		if _, err := io.ReadAll(os.Stdin); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "descendant" || mode == "success" || mode == "failure" {
		child := exec.Command(os.Args[0], "-test.run=^TestRound6BrowserFixture$")
		child.Env = append(os.Environ(), "CAR_ROUND6_BROWSER_MODE=child")
		if mode != "descendant" {
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			defer child.Process.Release()
			for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
				if data, err := os.ReadFile(filepath.Join(dir, "ready")); err == nil && string(data) == strconv.Itoa(child.Process.Pid) {
					if mode == "failure" {
						os.Exit(9)
					}
					return
				}
			}
			t.Fatal("browser child did not signal readiness")
		}
		if err := child.Run(); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(filepath.Join(dir, "ready"), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(20 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "release")); err == nil {
			if err := os.WriteFile(filepath.Join(dir, "acted"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
}
