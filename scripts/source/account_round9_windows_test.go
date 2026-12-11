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

func TestRound9NewCorruptionGetsFreshMemoryDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		path := accountSwitchStatusPath(dir)
		t.Cleanup(func() { accountSwitchMemoryDeadlines.Delete(path) })
		writeStatus := func(contents string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
		}
		writeStatus("first damaged record")
		pathPointer, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		// Allow reads and in-place writes while preventing atomic replacement.
		handle, err := windows.CreateFile(pathPointer, windows.GENERIC_READ,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
			windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(handle)

		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("first corruption did not block dispatch: %v", err)
		}
		if _, _, err := loadAccountSwitchStatus(path); err == nil {
			t.Fatal("fixture did not prevent the recovery write")
		}
		time.Sleep(75 * time.Second)
		if err := checkAccountDispatchDeadline(dir); err != nil {
			t.Fatalf("first corruption kept dispatch blocked after expiry: %v", err)
		}

		writeStatus(`{"outcome":"unknown","updated_at":"2000-01-01T00:01:15Z"}`)
		writeStatus("later damaged record")
		detectedAt := time.Now()
		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("new corruption reused the expired deadline: %v", err)
		}
		time.Sleep(time.Until(detectedAt.Add(75*time.Second - time.Nanosecond)))
		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("new corruption released dispatch before 75 seconds: %v", err)
		}
		time.Sleep(time.Nanosecond)
		if err := checkAccountDispatchDeadline(dir); err != nil {
			t.Fatalf("new corruption kept dispatch blocked after 75 seconds: %v", err)
		}
	})
}
