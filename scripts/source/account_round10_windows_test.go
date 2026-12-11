//go:build windows

package main

import (
	"errors"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows"
)

func TestRound10UnreadableStatusBlocksUntilReadable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		path := accountSwitchStatusPath(dir)
		t.Cleanup(func() { accountSwitchMemoryDeadlines.Delete(path) })
		if err := os.WriteFile(path, []byte("damaged A"), 0600); err != nil {
			t.Fatal(err)
		}
		pathPointer, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		handle, err := windows.CreateFile(pathPointer, windows.GENERIC_WRITE, 0, nil,
			windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if handle != 0 {
				_ = windows.CloseHandle(handle)
			}
		}()

		requireBlocked := func(stage string) {
			t.Helper()
			if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
				t.Errorf("%s released dispatch: %v", stage, err)
			}
		}
		if _, _, err := loadAccountSwitchStatus(path); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Fatalf("fixture did not prevent reading the file: %v", err)
		}
		requireBlocked("unreadable A")
		time.Sleep(76 * time.Second)
		requireBlocked("unreadable A after 75 seconds")
		var written uint32
		if err := windows.WriteFile(handle, []byte("damaged B"), &written, nil); err != nil || written != 9 {
			t.Fatalf("replace A with unreadable B: wrote %d bytes, %v", written, err)
		}
		requireBlocked("unreadable B")
		reason := (&managementService{dataDir: dir}).readAccountSwitchStatus().Reason
		if reason != "switch_status_unreadable" {
			t.Errorf("public status did not identify the read failure: %q", reason)
		}
		if _, exists := accountSwitchMemoryDeadlines.Load(path); exists {
			t.Error("read failure entered the damaged-content cache")
		}

		if err := windows.CloseHandle(handle); err != nil {
			t.Fatal(err)
		}
		handle = 0
		deadline := time.Now().Add(time.Second)
		status := accountSwitchStatus{Outcome: "unknown", UpdatedAt: &deadline, Deadline: &deadline}
		if err := writeJSONAtomic(path, status); err != nil {
			t.Fatal(err)
		}
		requireBlocked("readable pending status before its deadline")
		time.Sleep(time.Second)
		if err := checkAccountDispatchDeadline(dir); err != nil {
			t.Fatalf("readable pending status did not release dispatch at its deadline: %v", err)
		}
	})
}

func TestRound10RewrittenCorruptionGetsFreshDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		path := accountSwitchStatusPath(dir)
		t.Cleanup(func() { accountSwitchMemoryDeadlines.Delete(path) })
		modifiedAt := time.Now()
		writeStatus := func(contents string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
			modifiedAt = modifiedAt.Add(time.Second)
			if err := os.Chtimes(path, modifiedAt, modifiedAt); err != nil {
				t.Fatal(err)
			}
		}
		writeStatus("damaged A")
		pathPointer, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		// Permit reads and in-place writes while denying atomic replacement.
		handle, err := windows.CreateFile(pathPointer, windows.GENERIC_READ,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
			windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(handle)

		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("damaged A did not block dispatch: %v", err)
		}
		time.Sleep(75 * time.Second)
		writeStatus("damaged B")
		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("damaged B did not get a new block: %v", err)
		}
		writeStatus("damaged A")
		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("rewritten A reused its expired block after B: %v", err)
		}
		writeStatus("damaged B")
		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("damaged B lost its unexpired block: %v", err)
		}
	})
}
