//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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

var procResumeBackend = modTransportNTDLL.NewProc("NtResumeProcess")

// Start suspended so the backend cannot create a child before it joins the
// job. If the manager exits during readiness checks, Windows cleans up the
// unpublished backend. Publishing clears that flag so the backend can be adopted.
func startProcessInJob(command *exec.Cmd) (windows.Handle, time.Time, error) {
	if err := procResumeBackend.Find(); err != nil {
		return 0, time.Time{}, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, time.Time{}, err
	}
	if err := setBackendJobKillOnClose(job, true); err != nil {
		_ = windows.CloseHandle(job)
		return 0, time.Time{}, err
	}
	command.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	if err := command.Start(); err != nil {
		_ = windows.CloseHandle(job)
		return 0, time.Time{}, err
	}
	abort := func(err error) (windows.Handle, time.Time, error) {
		_ = windows.CloseHandle(job)
		_ = command.Process.Kill()
		_ = command.Wait()
		return 0, time.Time{}, err
	}
	handle, err := openSharedServerProcess(command.Process.Pid, windows.PROCESS_TERMINATE|windows.PROCESS_SET_QUOTA|windows.PROCESS_SUSPEND_RESUME)
	if err != nil {
		return abort(err)
	}
	defer windows.CloseHandle(handle)
	created, err := processCreatedAt(handle)
	if err != nil {
		return abort(err)
	}
	if err := windows.AssignProcessToJobObject(job, handle); err != nil {
		return abort(err)
	}
	status, _, _ := procResumeBackend.Call(uintptr(handle))
	if status != 0 {
		return abort(windows.NTStatus(status))
	}
	return job, time.Unix(0, created).UTC(), nil
}

func setBackendJobKillOnClose(job windows.Handle, enabled bool) error {
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if enabled {
		limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	}
	_, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	return err
}

func terminateBackendJob(ctx context.Context, job windows.Handle) error {
	if err := windows.TerminateJobObject(job, 1); err != nil {
		return err
	}
	// Job handles are not signaled for explicit termination. Check accounting
	// before deleting the record so a retry cannot start over a live listener.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		active, err := backendJobActiveProcesses(job)
		if err != nil || active == 0 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func backendJobActiveProcesses(job windows.Handle) (uint32, error) {
	var accounting struct {
		UserTime, KernelTime, PeriodUserTime, PeriodKernelTime           int64
		PageFaults, TotalProcesses, ActiveProcesses, TerminatedProcesses uint32
	}
	err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
	return accounting.ActiveProcesses, err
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

type treeProcess struct {
	handle  windows.Handle
	pid     uint32
	created int64
}

// Retained handles keep the verified parent identities stable across snapshots.
func terminateVerifiedProcessTree(ctx context.Context, root windows.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pid, err := windows.GetProcessId(root)
	if err != nil {
		return err
	}
	created, err := processCreatedAt(root)
	if err != nil {
		return err
	}
	tree := []treeProcess{{handle: root, pid: pid, created: created}}
	parents := map[uint32]uint32{pid: 0}
	defer func() {
		for _, child := range tree[1:] {
			_ = windows.CloseHandle(child.handle)
		}
	}()
	if err := requireRunningTreeRoot(root); err != nil {
		return err
	}
	const maxPasses = 8
	for pass := 0; pass < maxPasses; pass++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		children, err := snapshotVerifiedTreeChildren()
		if err != nil {
			return err
		}
		before := len(tree)
		for i := 0; i < len(tree); i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			for _, childPID := range children[tree[i].pid] {
				if parentPID, seen := parents[childPID]; seen {
					if parentPID != tree[i].pid {
						return fmt.Errorf("snapshot parent changed for process %d", childPID)
					}
					continue
				}
				child, err := openVerifiedChild(tree[i], childPID)
				if err != nil {
					return fmt.Errorf("verify backend descendant %d: %w", childPID, err)
				}
				parents[childPID] = tree[i].pid
				tree = append(tree, child)
			}
		}
		running, err := processHandleRunning(root)
		if err != nil {
			return err
		}
		if !running {
			// The retained root has exited and the scan found no descendants.
			if len(tree) == 1 {
				return nil
			}
			return errors.New("backend tree root has exited")
		}
		if pass > 0 && len(tree) == before {
			break
		}
		if pass == maxPasses-1 {
			return errors.New("backend process snapshots did not stabilize")
		}
	}
	// Stop deepest descendants first. Keep the root available for retry when
	// a branch cannot be verified or stopped. Once cleanup starts, the root
	// may exit on its own in response to losing a child.
	for i := len(tree) - 1; i >= 1; i-- {
		if err := terminateProcessHandle(ctx, tree[i].handle); err != nil {
			return fmt.Errorf("stop backend process %d: %w", tree[i].pid, err)
		}
	}
	return terminateProcessHandle(ctx, root)
}

func requireRunningTreeRoot(handle windows.Handle) error {
	running, err := processHandleRunning(handle)
	if err != nil {
		return err
	}
	if !running {
		return errors.New("backend tree root has exited")
	}
	return nil
}

var snapshotVerifiedTreeChildren = snapshotProcessChildren

func snapshotProcessChildren() (map[uint32][]uint32, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	children := make(map[uint32][]uint32)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ProcessID != 0 {
			children[entry.ParentProcessID] = append(children[entry.ParentProcessID], entry.ProcessID)
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return children, nil
}

func openVerifiedChild(parent treeProcess, pid uint32) (treeProcess, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return treeProcess{}, err
	}
	child, err := verifyChildHandle(parent, pid, handle)
	if child.handle == 0 {
		_ = windows.CloseHandle(handle)
	}
	return child, err
}

func verifyChildHandle(parent treeProcess, pid uint32, handle windows.Handle) (treeProcess, error) {
	created, err := processCreatedAt(handle)
	if err != nil {
		return treeProcess{}, err
	}
	if created <= parent.created {
		return treeProcess{}, errors.New("descendant creation time does not follow its parent")
	}
	var info windows.PROCESS_BASIC_INFORMATION
	if err := windows.NtQueryInformationProcess(handle, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil); err != nil {
		return treeProcess{}, err
	}
	if info.InheritedFromUniqueProcessId != uintptr(parent.pid) {
		return treeProcess{}, errors.New("descendant parent PID changed")
	}
	return treeProcess{handle: handle, pid: pid, created: created}, nil
}

func processCreatedAt(handle windows.Handle) (int64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	if created == (windows.Filetime{}) {
		return 0, errors.New("process creation time is unavailable")
	}
	return created.Nanoseconds(), nil
}

func terminateProcessHandle(ctx context.Context, handle windows.Handle) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	running, err := processHandleRunning(handle)
	if err != nil || !running {
		return err
	}
	terminateErr := windows.TerminateProcess(handle, 1)
	if terminateErr != nil && !errors.Is(terminateErr, windows.ERROR_ACCESS_DENIED) {
		return terminateErr
	}
	// TerminateProcess can return ACCESS_DENIED while the process is already
	// exiting. Its handle may not be signaled until that exit completes.
	if err := waitForProcessExit(ctx, handle); err != nil {
		return errors.Join(terminateErr, err)
	}
	return nil
}

func waitForProcessExit(ctx context.Context, handle windows.Handle) error {
	deadline, _ := ctx.Deadline() // Cleanup and migration bound the tree wait.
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
