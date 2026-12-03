//go:build windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const accountBrowserHelperMode = "account-browser-helper"

func startAccountAuthBrowser(ctx context.Context, authURL string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	return launchAccountBrowserProcess(ctx, exec.Command(executable, accountBrowserHelperMode), authURL)
}

func launchAccountBrowserProcess(ctx context.Context, cmd *exec.Cmd, authURL string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer input.Close()
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// The helper cannot see the URL until it is in the kill-on-close job.
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		// Even if assigning or killing the helper fails, it has no URL.
		if process != 0 {
			_ = windows.CloseHandle(process)
		}
		_ = cmd.Process.Kill()
		_ = cmd.Process.Release()
		return err
	}
	waitLimit := accountBrowserLaunchTimeout
	if deadline, ok := ctx.Deadline(); ok {
		waitLimit = time.Until(deadline)
	}
	done := make(chan error, 1)
	go func() { done <- waitAccountBrowserProcess(cmd, process, waitLimit) }()
	written := make(chan error, 1)
	go func() {
		err := json.NewEncoder(input).Encode(authURL)
		_ = input.Close()
		written <- err
	}()
	for written != nil || done != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-written:
			if err != nil {
				return err
			}
			written = nil
		case err := <-done:
			if err != nil {
				return err
			}
			done = nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A successful handoff can leave a browser or launcher running in the job.
	limits.BasicLimitInformation.LimitFlags = 0
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	return err
}

func waitAccountBrowserProcess(cmd *exec.Cmd, process windows.Handle, limit time.Duration) error {
	defer windows.CloseHandle(process)
	defer cmd.Process.Release()
	// Keep the native wait finite even if a caller supplies a very long deadline.
	millis := min(int64(windows.INFINITE)-1, max(0, limit.Milliseconds()))
	wait, err := windows.WaitForSingleObject(process, uint32(millis))
	if err != nil {
		return err
	}
	switch wait {
	case windows.WAIT_OBJECT_0:
		// The helper has exited, so Wait can collect its exit status.
		return cmd.Wait()
	case uint32(windows.WAIT_TIMEOUT):
		return context.DeadlineExceeded
	default:
		return fmt.Errorf("unexpected browser helper wait result: %d", wait)
	}
}

func runAccountBrowserHelper() bool {
	var authURL string
	return json.NewDecoder(os.Stdin).Decode(&authURL) == nil && openAccountAuthURL(authURL) == nil
}
