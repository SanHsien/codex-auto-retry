//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/windows"
)

func TestRound7CorruptSwitchDeadline(t *testing.T) {
	for _, source := range []string{"updated_at", "mtime", "expired mtime"} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			m := newManagementService(t.TempDir())
			holder := exec.Command(os.Args[0], "-test.run=^TestRound7SwitchHolderFixture$")
			holder.Env = append(os.Environ(), "CAR_ROUND7_SWITCH_HOLDER_DIR="+m.dataDir)
			stdout, err := holder.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := holder.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if holder.ProcessState == nil {
					_ = holder.Process.Kill()
					_ = holder.Wait()
				}
			}()
			ready := make(chan error, 1)
			go func() {
				var marker byte
				_, err := fmt.Fscanf(stdout, "%c", &marker)
				ready <- err
			}()
			select {
			case err := <-ready:
				if err != nil {
					t.Fatalf("mock switch holder did not start: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("mock switch holder did not signal readiness")
			}

			deadline := time.Now().UTC().Add(12 * time.Second)
			if source == "expired mtime" {
				deadline = time.Now().UTC().Add(-time.Second)
			}
			attempt := deadline.Add(-accountSwitchRPCTimeout)
			corrupt := `{"outcome":"unknown",`
			if source == "updated_at" {
				corrupt += fmt.Sprintf(`"updated_at":%q,`, attempt.Format(time.RFC3339Nano))
			}
			path := m.accountSwitchStatusPath()
			if err := os.WriteFile(path, []byte(corrupt), 0600); err != nil {
				t.Fatal(err)
			}
			mtime := attempt
			if source == "updated_at" {
				// Give the fallback a different deadline to check precedence.
				mtime = time.Now().UTC()
			}
			if err := os.Chtimes(path, mtime, mtime); err != nil {
				t.Fatal(err)
			}
			// The login is still pending when its lock holder exits.
			if err := holder.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			_ = holder.Wait()
			if source != "expired mtime" {
				if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", time.Now()); err == nil {
					t.Fatal("queue accepted a command before the recovered deadline")
				}
				status := m.readAccountSwitchStatus()
				if status.Deadline == nil || status.Deadline.Sub(deadline).Abs() > time.Microsecond {
					t.Fatalf("wrong recovered deadline: %+v", status)
				}
				time.Sleep(time.Until(deadline) + 10*time.Millisecond)
			}
			if _, err := queueControlCommand(m.commandDir, commandRescanInterrupted, "", time.Now()); err != nil {
				t.Fatalf("queue rejected a command after the recovered deadline: %v", err)
			}
		})
	}
}

func TestRound7SwitchHolderFixture(t *testing.T) {
	dir := os.Getenv("CAR_ROUND7_SWITCH_HOLDER_DIR")
	if dir == "" {
		return
	}
	lock, err := acquireAccountRetryLock(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	fmt.Print("R")
	time.Sleep(10 * time.Second)
}

func TestRound7SwitchStatusDataBoundary(t *testing.T) {
	const id = "019f9d5d-9c82-75b1-b7c0-20a658af0423"
	for _, corrupt := range []bool{false, true} {
		t.Run(fmt.Sprint(corrupt), func(t *testing.T) {
			m := newManagementService(t.TempDir())
			path := m.accountSwitchStatusPath()
			now := time.Now().UTC()
			record := fmt.Sprintf(`{"outcome":"switched","updated_at":%q,"reason":%q}`, now.Format(time.RFC3339Nano), id)
			if corrupt {
				record = record[:len(record)-1] + `,"account_id":"` + id
			}
			if err := os.WriteFile(path, []byte(record), 0600); err != nil {
				t.Fatal(err)
			}
			// Exercise both status readers before the dispatch path repairs the file.
			checkPublicStatus := func() {
				status, err := json.Marshal(m.readAccountSwitchStatus())
				if err != nil || strings.Contains(string(status), id) {
					t.Errorf("status exposed source data or failed to encode: %v", err)
				}
				client := accountMCPSession(t, m)
				res, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_account_switch_status"})
				if err != nil || res.IsError {
					t.Fatalf("MCP status failed: %v", err)
				}
				wire, err := json.Marshal(res)
				if err != nil || strings.Contains(string(wire), id) {
					t.Errorf("MCP exposed source data or failed to encode: %v", err)
				}
				want := "switch_status_unknown_reason"
				if corrupt {
					want = accountSwitchStatusCorrupt
				}
				if m.readAccountSwitchStatus().Reason != want {
					t.Errorf("expected fixed reason %q", want)
				}
			}
			checkPublicStatus()
			if err := checkAccountDispatchDeadline(m.dataDir); err != nil && !errors.Is(err, errAccountRetryLockBusy) {
				t.Fatal(err)
			}
			if corrupt {
				checkPublicStatus()
				archives, err := filepath.Glob(path + ".corrupt-*")
				if err != nil || len(archives) != 1 {
					t.Fatalf("expected one recovery record: %v %v", archives, err)
				}
				for _, file := range []string{archives[0], path, filepath.Join(m.dataDir, "logs", "account-switch.log")} {
					data, err := os.ReadFile(file)
					if err != nil || strings.Contains(string(data), id) {
						t.Errorf("%s exposed source data or failed to read: %v", filepath.Base(file), err)
					}
				}
			}
		})
	}
}

func TestRound7BrowserSuccessKeepsChild(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(dir, "release"), nil, 0600) })
	// The self-spawned test binaries can start slowly on a loaded Windows host.
	// This test exercises successful handoff; the timeout test cancels separately.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRound6BrowserFixture$")
	cmd.Env = append(os.Environ(), "CAR_ROUND6_BROWSER_DIR="+dir, "CAR_ROUND6_BROWSER_MODE=success")
	if err := launchAccountBrowserProcess(ctx, cmd, "https://example.invalid"); err != nil {
		t.Fatalf("mock handoff failed: %v", err)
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
	if err != nil {
		t.Fatalf("browser child did not survive handoff: %v", err)
	}
	defer windows.CloseHandle(process)
	if wait, err := windows.WaitForSingleObject(process, 200); err != nil || wait != uint32(windows.WAIT_TIMEOUT) {
		t.Errorf("browser child did not survive handoff: %v %v", wait, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if wait, err := windows.WaitForSingleObject(process, 5000); err != nil || wait != windows.WAIT_OBJECT_0 {
		t.Errorf("browser fixture did not exit after release: %v %v", wait, err)
	}
}
