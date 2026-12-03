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
	return launchAccountBrowserProcess(ctx, exec.CommandContext(ctx, executable, accountBrowserHelperMode), authURL)
}

func launchAccountBrowserProcess(ctx context.Context, cmd *exec.Cmd, authURL string) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	// An actual browser started by the shell can outlive a successful helper.
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer input.Close()
	if err := cmd.Start(); err != nil {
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
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	writeErr := json.NewEncoder(input).Encode(authURL)
	_ = input.Close()
	waitErr := cmd.Wait()
	if writeErr != nil {
		return writeErr
	}
	return waitErr
}

func runAccountBrowserHelper() bool {
	var authURL string
	return json.NewDecoder(os.Stdin).Decode(&authURL) == nil && openAccountAuthURL(authURL) == nil
}
