//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

type instanceLock struct {
	handle syscall.Handle
}

func acquireInstanceLock(path string) (*instanceLock, error) {
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := syscall.CreateFile(
		pathPtr,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0,
		nil,
		syscall.OPEN_ALWAYS,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("another watchdog instance is already running: %w", err)
	}
	return &instanceLock{handle: handle}, nil
}

func (l *instanceLock) Close() error {
	if l == nil || l.handle == 0 {
		return nil
	}
	err := syscall.CloseHandle(l.handle)
	l.handle = 0
	return err
}

// Retry tick, queue writers and senders can coexist. An account switch excludes
// all of them across processes until its RPC result has been recorded.
const errAccountRetryLockBusy = windows.ERROR_LOCK_VIOLATION

func acquireAccountRetryLock(dataDir string, exclusive bool) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(dataDir, "account-retry.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	var at windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &at); err != nil {
		_ = file.Close()
		return nil, err
	}
	// Read under the OS lock so a new switch cannot race this check. The
	// persisted deadline still applies if the previous holder was killed.
	if err := checkAccountDispatchDeadline(dataDir); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

type accountSwitchMemoryDeadline struct {
	sha256   string
	deadline time.Time
}

// Keep even expired deadlines while the same damaged content remains on disk.
var accountSwitchMemoryDeadlines sync.Map // status path -> accountSwitchMemoryDeadline

func checkAccountDispatchDeadline(dataDir string) error {
	path := accountSwitchStatusPath(dataDir)
	status, metadata, err := loadAccountSwitchStatus(path)
	if err != nil {
		// Retry readers share the dispatch lock. Serialize repairs across
		// processes and reread in case another reader already repaired it.
		repair, lockErr := acquireInstanceLock(path + ".repair.lock")
		if errors.Is(lockErr, windows.ERROR_SHARING_VIOLATION) {
			return errAccountRetryLockBusy
		}
		if lockErr == nil {
			defer repair.Close()
			status, metadata, err = loadAccountSwitchStatus(path)
		}
		if err != nil {
			detectedAt := time.Now().UTC()
			missingDeadline := status.Deadline == nil
			if cached, ok := accountSwitchMemoryDeadlines.Load(path); ok {
				saved := cached.(accountSwitchMemoryDeadline)
				if saved.sha256 == metadata.SHA256 {
					if detectedAt.Before(saved.deadline) {
						return errAccountRetryLockBusy
					}
					if missingDeadline {
						return nil
					}
				}
			}
			if missingDeadline {
				deadline := detectedAt.Add(accountSwitchRPCTimeout)
				status.UpdatedAt, status.Deadline = &detectedAt, &deadline
			}
			var archiveErr error
			writeErr := lockErr
			if lockErr == nil {
				archiveErr = archiveAccountSwitchStatus(path, metadata)
				writeErr = writeJSONAtomic(path, status)
			}
			if writeErr != nil {
				saved := accountSwitchMemoryDeadline{sha256: metadata.SHA256, deadline: *status.Deadline}
				if previous, loaded := accountSwitchMemoryDeadlines.Swap(path, saved); !loaded || previous != saved {
					logAccountSwitchStatusRecovery(dataDir, archiveErr, writeErr)
				}
			} else {
				accountSwitchMemoryDeadlines.Delete(path)
				logAccountSwitchStatusRecovery(dataDir, archiveErr, nil)
			}
		}
	}
	if err == nil {
		accountSwitchMemoryDeadlines.Delete(path)
	}
	if status.Outcome == "unknown" && (status.Deadline == nil || time.Now().Before(*status.Deadline)) {
		return errAccountRetryLockBusy
	}
	return nil
}
