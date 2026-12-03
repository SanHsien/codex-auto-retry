//go:build windows

package main

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var ownershipRequiredProcs = []*windows.LazyProc{
	modTransportKernel32.NewProc("OpenProcess"),
	modTransportKernel32.NewProc("QueryFullProcessImageNameW"),
	modTransportKernel32.NewProc("GetProcessTimes"),
	modTransportNTDLL.NewProc("NtQueryInformationProcess"),
}

var ownershipGetProcessTimes = windows.GetProcessTimes

func (m *sharedServerManager) ownsProcess(ctx context.Context, state sharedServerState) bool {
	if ctx.Err() != nil {
		return false
	}
	handle, err := openSharedServerProcess(state.PID, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	return sharedServerProcessMatches(ctx, handle, state)
}

func openSharedServerProcess(pid int, extraAccess uint32) (windows.Handle, error) {
	if pid <= 0 || uint64(pid) > uint64(^uint32(0)) {
		return 0, windows.ERROR_INVALID_PARAMETER
	}
	return windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE|extraAccess, false, uint32(pid))
}

func sharedServerProcessMatches(ctx context.Context, handle windows.Handle, state sharedServerState) bool {
	if ctx.Err() != nil || state.StartedAt.IsZero() || state.Executable == "" || state.Endpoint == "" {
		return false
	}
	for _, proc := range ownershipRequiredProcs {
		if proc.Find() != nil {
			return false
		}
	}
	var created, exited, kernel, user windows.Filetime
	// Windows does not define the exit timestamp of a running process.
	if err := ownershipGetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil ||
		created == (windows.Filetime{}) {
		return false
	}
	if !processCreationTimeMatches(state.StartedAt, time.Unix(0, created.Nanoseconds())) {
		return false
	}
	image := processImagePath(handle)
	if image == "" || !strings.EqualFold(filepath.Clean(image), filepath.Clean(state.Executable)) {
		return false
	}
	if !sharedServerCommandMatches(processCommandLine(handle), state.Endpoint) {
		return false
	}
	running, err := processHandleRunning(handle)
	return err == nil && running && ctx.Err() == nil
}

func sharedServerCommandMatches(commandLine, endpoint string) bool {
	commandLine = strings.ToLower(commandLine)
	return strings.Contains(commandLine, "app-server") && strings.Contains(commandLine, strings.ToLower(endpoint))
}

// processCreationTimeMatches closes the PID-reuse window. A state record from
// an older release may not contain StartedAt; treating that as unowned is
// deliberately conservative because an identical Codex executable and
// command line can be started independently by the user.
func processCreationTimeMatches(startedAt, created time.Time) bool {
	return !startedAt.IsZero() && !created.IsZero() &&
		!created.Before(startedAt.Add(-sharedServerProcessStartTolerance)) &&
		!created.After(startedAt.Add(sharedServerProcessStartTolerance))
}

// Jobs outlive an individual manager. A replacement uses the original state's
// publication point, even when the previous record still exists.
type sharedServerBackendJob struct {
	pid       int
	startedAt time.Time
	handle    windows.Handle
}

var sharedServerBackendJobs = struct {
	sync.Mutex
	byPath map[string]sharedServerBackendJob
}{byPath: make(map[string]sharedServerBackendJob)}

func (m *sharedServerManager) backendRecordPath() string {
	return filepath.Join(m.dataDir, "shared-server.json")
}

func (m *sharedServerManager) recordBackendJob(state sharedServerState, handle windows.Handle) error {
	sharedServerBackendJobs.Lock()
	defer sharedServerBackendJobs.Unlock()
	if err := setBackendJobKillOnClose(handle, false); err != nil {
		return err
	}
	path := m.backendRecordPath()
	if err := writeJSONAtomic(path, state); err != nil {
		return err
	}
	key := strings.ToLower(path)
	if previous := sharedServerBackendJobs.byPath[key]; previous.handle != 0 {
		_ = windows.CloseHandle(previous.handle)
	}
	sharedServerBackendJobs.byPath[key] = sharedServerBackendJob{state.PID, state.StartedAt, handle}
	return nil
}

func (m *sharedServerManager) forgetBackendJob(state sharedServerState) {
	sharedServerBackendJobs.Lock()
	defer sharedServerBackendJobs.Unlock()
	key := strings.ToLower(m.backendRecordPath())
	job := sharedServerBackendJobs.byPath[key]
	if job.matches(state) {
		_ = windows.CloseHandle(job.handle)
		delete(sharedServerBackendJobs.byPath, key)
	}
}

func (job sharedServerBackendJob) matches(state sharedServerState) bool {
	return job.handle != 0 && job.pid == state.PID && job.startedAt.Equal(state.StartedAt)
}

// A live adopted process is terminated through the same handle used for
// verification. When the root already exited, only a retained job identifies
// its descendants without relying on a potentially reused parent PID.
func (m *sharedServerManager) terminateOwnedBackend(ctx context.Context, state sharedServerState, root windows.Handle) error {
	sharedServerBackendJobs.Lock()
	defer sharedServerBackendJobs.Unlock()
	job := sharedServerBackendJobs.byPath[strings.ToLower(m.backendRecordPath())]
	if job.matches(state) {
		if err := terminateBackendJob(ctx, job.handle); err != nil {
			return err
		}
		if root != 0 {
			return waitForProcessExit(ctx, root)
		}
		return nil
	}
	if root == 0 {
		return nil
	}
	return stopOwnedTerminate(ctx, root)
}

func openOwnedSharedServerProcess(ctx context.Context, state sharedServerState) (windows.Handle, bool) {
	handle, err := openSharedServerProcess(state.PID, windows.PROCESS_TERMINATE)
	if err != nil {
		return 0, false
	}
	if !stopOwnedOwnershipProbe(ctx, handle, state) {
		_ = windows.CloseHandle(handle)
		return 0, false
	}
	return handle, true
}

func stopUnpublishedBackend(job windows.Handle) error {
	defer windows.CloseHandle(job)
	ctx, cancel := context.WithTimeout(context.Background(), stopOwnedTerminateTimeout)
	defer cancel()
	return terminateBackendJob(ctx, job)
}
