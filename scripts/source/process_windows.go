//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	createNewConsole      = 0x00000010
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000
	stillActive           = 259
)

func hiddenInheritedConsoleAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNewConsole | createNewProcessGroup,
	}
}

func processHandleRunning(handle windows.Handle) (bool, error) {
	result, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return false, err
	}
	switch result {
	case uint32(windows.WAIT_TIMEOUT):
		return true, nil
	case windows.WAIT_OBJECT_0:
		return false, nil
	default:
		return false, fmt.Errorf("unexpected process wait result: %d", result)
	}
}

func terminateProcessHandle(ctx context.Context, handle windows.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	running, err := processHandleRunning(handle)
	if err != nil || !running {
		return err
	}
	if err := windows.TerminateProcess(handle, 1); err != nil {
		// The process can exit on its own between the wait and termination.
		if running, waitErr := processHandleRunning(handle); waitErr == nil && !running {
			return nil
		}
		return err
	}
	deadline, _ := ctx.Deadline() // Both callers bound the termination wait.
	waitMillis := max(time.Until(deadline).Milliseconds(), 0)
	result, err := windows.WaitForSingleObject(handle, uint32(waitMillis))
	if err != nil {
		return err
	}
	if result != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("waiting for process termination: result %d", result)
	}
	return nil
}

func processIsRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// Access-denied and transient query failures must be treated as live for
		// cleanup decisions. Returning false here can remove shared-server state
		// while the app-server still owns its listening socket. Only explicit
		// invalid-handle/not-found errors prove that the PID is gone.
		return !processGoneError(err)
	}
	defer windows.CloseHandle(handle)
	var exitCode uint32
	if err := windows.GetExitCodeProcess(handle, &exitCode); err != nil {
		return !processGoneError(err)
	}
	return exitCode == stillActive
}

func processGoneError(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_PARAMETER) ||
		errors.Is(err, windows.ERROR_INVALID_HANDLE) ||
		errors.Is(err, windows.ERROR_NOT_FOUND)
}

func codexDesktopRunning() bool {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return true
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if !strings.EqualFold(name, "ChatGPT.exe") && !strings.EqualFold(name, "Codex.exe") {
			continue
		}
		path, ok := processExecutablePath(entry.ProcessID)
		if isCodexDesktopProcess(name, path, ok) {
			return true
		}
	}
	return false
}

// isCodexDesktopProcess recognizes both names the Desktop main program has
// used. Codex.exe is also the name of the command-line tool and app-server, so
// it counts only in an "app" folder, as in install.ps1. If the path cannot be
// read, assume Desktop is open, so cleanup waits.
func isCodexDesktopProcess(name, path string, pathKnown bool) bool {
	switch {
	case strings.EqualFold(name, "ChatGPT.exe"):
		return !pathKnown || isCodexDesktopExecutable(path)
	case strings.EqualFold(name, "Codex.exe"):
		return !pathKnown || strings.HasSuffix(strings.ToLower(filepath.Clean(path)), `\app\codex.exe`)
	}
	return false
}

func processExecutablePath(pid uint32) (string, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(handle)
	buffer := make([]uint16, 32768)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil || size == 0 {
		return "", false
	}
	return windows.UTF16ToString(buffer[:size]), true
}

func isCodexDesktopExecutable(path string) bool {
	normalized := strings.ToLower(filepath.Clean(path))
	return strings.Contains(normalized, `\windowsapps\openai.codex_`) ||
		strings.Contains(normalized, `\openai\codex\`)
}

func processOwnsRuntime(pid int, dataDir string) bool {
	if pid <= 0 {
		return false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var exitCode uint32
	if err := windows.GetExitCodeProcess(handle, &exitCode); err != nil {
		return false
	}
	if exitCode != stillActive {
		return false
	}
	expected := filepath.Join(dataDir, "codex-auto-retry.exe")
	if _, err := os.Stat(expected); err != nil {
		return true
	}
	buffer := make([]uint16, 32768)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil || size == 0 {
		return false
	}
	actual := windows.UTF16ToString(buffer[:size])
	return strings.EqualFold(filepath.Clean(actual), filepath.Clean(expected))
}
