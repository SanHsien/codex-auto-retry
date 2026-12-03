//go:build windows

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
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
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		return err
	}
	// The helper cannot see the URL until it is in the kill-on-close job.
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		_ = windows.CloseHandle(process)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		// Even if assigning or killing the helper fails, it has no URL.
		_ = input.Close()
		go func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}()
		return err
	}
	done := make(chan error, 1)
	go func() {
		writeErr := json.NewEncoder(input).Encode(authURL)
		_ = input.Close()
		waitErr := cmd.Wait()
		if writeErr != nil {
			done <- writeErr
			return
		}
		done <- waitErr
	}()
	select {
	case <-ctx.Done():
		// Returning closes the job immediately. Reaping the process is
		// asynchronous, so failed termination cannot hold dispatch.
		return ctx.Err()
	case err := <-done:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Shell may have started a browser directly in the job. Preserve
		// that browser when the helper has finished its handoff.
		limits.BasicLimitInformation.LimitFlags = 0
		if _, clearErr := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); clearErr != nil {
			return clearErr
		}
		return err
	}
}

func runAccountBrowserHelper() bool {
	var authURL string
	return json.NewDecoder(os.Stdin).Decode(&authURL) == nil && openAccountAuthURL(authURL) == nil
}
