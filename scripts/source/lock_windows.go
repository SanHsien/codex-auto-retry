//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

func checkAccountDispatchDeadline(dataDir string) error {
	data, err := os.ReadFile(accountSwitchStatusPath(dataDir))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var status accountSwitchStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return err
	}
	if status.Outcome == "unknown" && status.Deadline != nil && time.Now().Before(*status.Deadline) {
		return errAccountRetryLockBusy
	}
	return nil
}
