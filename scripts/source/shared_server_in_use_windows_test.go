//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestCodexDesktopProcessIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, process, path string
		known, want         bool
	}{
		{"store ChatGPT", "ChatGPT.exe", `C:\Program Files\WindowsApps\OpenAI.Codex_26.1\app\ChatGPT.exe`, true, true},
		{"store Codex", "Codex.exe", `C:\Program Files\WindowsApps\OpenAI.Codex_26.1\app\Codex.exe`, true, true},
		{"lower-case Codex", "codex.exe", `c:\program files\windowsapps\openai.codex_26.1\app\codex.exe`, true, true},
		{"command-line tool or app-server", "codex.exe", `C:\Users\me\AppData\Local\OpenAI\Codex\bin\05cc\codex.exe`, true, false},
		{"npm command-line tool", "codex.exe", `C:\Users\me\AppData\Roaming\npm\node_modules\@openai\codex\codex.exe`, true, false},
		{"other ChatGPT", "ChatGPT.exe", `C:\Other\ChatGPT.exe`, true, false},
		{"unreadable ChatGPT", "ChatGPT.exe", "", false, true},
		{"unreadable Codex", "Codex.exe", "", false, true},
		{"unrelated", "node.exe", `C:\x\app\codex.exe`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isCodexDesktopProcess(tc.process, tc.path, tc.known); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestConnectionsIncludeClient(t *testing.T) {
	const port, server, self = 49621, 100, 200
	conn := func(pid uint32, address string, remotePort int) transportConnection {
		return transportConnection{OwningProcess: pid, RemoteAddress: address, RemotePort: remotePort}
	}
	for name, tc := range map[string]struct {
		connection transportConnection
		want       bool
	}{
		"other client":      {conn(300, "127.0.0.1", port), true},
		"own health check":  {conn(self, "127.0.0.1", port), false},
		"server":            {conn(server, "127.0.0.1", port), false},
		"server's own side": {conn(server, "127.0.0.1", 60000), false},
		"different port":    {conn(300, "127.0.0.1", port+1), false},
		"different address": {conn(300, "10.0.0.1", port), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := connectionsIncludeClient([]transportConnection{tc.connection}, port, server, self); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

type stopFixture struct {
	manager    *sharedServerManager
	statePath  string
	desktop    bool
	clients    bool
	clientsErr error
	probes     int
	onProbe    func()
	terminated int
	onStop     func(context.Context)
}

// newStopFixture records a server whose PID is this test process. Ownership
// always passes, and termination is only counted, never performed.
func newStopFixture(t *testing.T) *stopFixture {
	t.Helper()
	dataDir := t.TempDir()
	f := &stopFixture{
		manager:   newSharedServerManager(defaultConfig(), dataDir, nil),
		statePath: filepath.Join(dataDir, "shared-server.json"),
	}
	f.manager.desktopRunning = func() bool { return f.desktop }
	executable := filepath.Join(dataDir, "codex.exe")
	writeExecutableFixture(t, executable, "codex")
	resetExecutableHashCache()
	state := ownedStateFixture(t, f.manager, executable, os.Getpid())
	state.StartedAt = time.Now().UTC()
	if err := writeJSONAtomic(f.statePath, state); err != nil {
		t.Fatal(err)
	}
	probe, terminate, clients := stopOwnedOwnershipProbe, stopOwnedTerminate, sharedServerHasClients
	t.Cleanup(func() {
		stopOwnedOwnershipProbe, stopOwnedTerminate, sharedServerHasClients = probe, terminate, clients
		resetExecutableHashCache()
	})
	stopOwnedOwnershipProbe = func(context.Context, windows.Handle, sharedServerState) bool {
		f.probes++
		if f.onProbe != nil {
			f.onProbe()
		}
		return true
	}
	stopOwnedTerminate = func(ctx context.Context, _ windows.Handle) error {
		f.terminated++
		if f.onStop != nil {
			f.onStop(ctx)
		}
		return nil
	}
	sharedServerHasClients = func(port, pid int) (bool, error) {
		if port != endpointPort(f.manager.Endpoint()) || pid != os.Getpid() {
			t.Errorf("client check used port=%d pid=%d", port, pid)
		}
		return f.clients, f.clientsErr
	}
	return f
}

func TestStopOwnedKeepsServerInUse(t *testing.T) {
	for name, tc := range map[string]struct {
		before, duringChecks func(*stopFixture)
		probes               int
	}{
		"client connected":        {before: func(f *stopFixture) { f.clients = true }},
		"connections unreadable":  {before: func(f *stopFixture) { f.clientsErr = errors.New("unavailable") }},
		"Desktop open":            {before: func(f *stopFixture) { f.desktop = true }},
		"client joins in checks":  {duringChecks: func(f *stopFixture) { f.clients = true }, probes: 1},
		"Desktop opens in checks": {duringChecks: func(f *stopFixture) { f.desktop = true }, probes: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStopFixture(t)
			if tc.before != nil {
				tc.before(f)
				// The full cleanup must also stop before its first PowerShell check.
				if err := f.manager.CleanupIfUnused(context.Background()); !errors.Is(err, errSharedServerMigrationDeferred) {
					t.Fatalf("cleanup error = %v, want deferred", err)
				}
			} else {
				f.onProbe = func() { tc.duringChecks(f) }
			}
			if err := f.manager.StopOwned(context.Background()); !errors.Is(err, errSharedServerMigrationDeferred) {
				t.Fatalf("stop error = %v, want deferred", err)
			}
			if f.terminated != 0 || f.probes != tc.probes {
				t.Fatalf("terminated=%d probes=%d, want 0 and %d", f.terminated, f.probes, tc.probes)
			}
			if _, err := os.Stat(f.statePath); err != nil {
				t.Fatalf("state was removed: %v", err)
			}
		})
	}
}

func TestStopOwnedCancelledDuringChecksDoesNotTerminate(t *testing.T) {
	f := newStopFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.onProbe = cancel
	if err := f.manager.StopOwned(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("stop error = %v, want cancelled", err)
	}
	if f.terminated != 0 {
		t.Fatal("cancelled cleanup terminated the server")
	}
}

func TestStopOwnedReportsExclusiveRecordReadFailure(t *testing.T) {
	f := newStopFixture(t)
	stateHandle, err := windows.CreateFile(windows.StringToUTF16Ptr(f.statePath), windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, stop := range []func(context.Context) error{f.manager.StopOwned, f.manager.CleanupIfUnused} {
		err := stop(context.Background())
		if !errors.Is(err, errSharedServerCleanupIncomplete) || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Errorf("blocked read = %v, want incomplete with sharing violation", err)
		}
	}
	_ = windows.CloseHandle(stateHandle)
	if f.probes != 0 || f.terminated != 0 {
		t.Fatal("unreadable state authorized a process operation")
	}
	if _, err := os.Stat(f.statePath); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.StopOwned(context.Background()); err != nil {
		t.Fatalf("cleanup after release: %v", err)
	}
	if f.terminated != 1 {
		t.Fatalf("terminations = %d, want 1", f.terminated)
	}
}

func TestStopOwnedReportsStateRemovalFailure(t *testing.T) {
	f := newStopFixture(t)
	stateHandle, err := windows.CreateFile(windows.StringToUTF16Ptr(f.statePath), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = f.manager.StopOwned(context.Background())
	_ = windows.CloseHandle(stateHandle)
	if !errors.Is(err, errSharedServerCleanupIncomplete) || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("blocked deletion = %v, want incomplete with sharing violation", err)
	}
	if _, err := os.Stat(f.statePath); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.StopOwned(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.terminated != 1 {
		t.Fatalf("record removal retry repeated termination %d times", f.terminated)
	}
	if _, err := os.Stat(f.statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("record removal retry left the record: %v", err)
	}
}

func TestStopOwnedFinishesTerminationOnceStarted(t *testing.T) {
	f := newStopFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.onStop = func(terminateCtx context.Context) {
		cancel()
		deadline, ok := terminateCtx.Deadline()
		if terminateCtx.Err() != nil || !ok || time.Until(deadline) > stopOwnedTerminateTimeout {
			t.Errorf("termination needs its own short limit: err=%v deadline=%v", terminateCtx.Err(), ok)
		}
	}
	if err := f.manager.StopOwned(ctx); err != nil {
		t.Fatal(err)
	}
	if f.terminated != 1 {
		t.Fatalf("terminated %d times, want 1", f.terminated)
	}
	if _, err := os.Stat(f.statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state was kept after termination: %v", err)
	}
}

func TestDisabledCleanupRecoversLockedRecordAlongsideScanError(t *testing.T) {
	f := newStopFixture(t)
	config := isolatedConfig(t.TempDir())
	config.SharedAppServerEnabled = false
	lockedRecord, err := windows.CreateFile(windows.StringToUTF16Ptr(f.statePath), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if lockedRecord != 0 {
			_ = windows.CloseHandle(lockedRecord)
		}
	}()
	runner := &cleanupRunner{fakeResumeRunner: successfulRunner()}
	runner.onCleanup = func(ctx context.Context) {
		runner.cleanupErr = f.manager.StopOwned(ctx)
	}
	d := newTestDaemon(t, config, runner)
	now := time.Now().UTC()
	const scanError = "scan synthetic sessions: scan unavailable"
	tickAt := func(offset time.Duration) StatusSnapshot {
		t.Helper()
		// Inject the error at the same boundary as the session scanner in tick.
		d.lastError = scanError
		d.reconcileSharedBackendCleanup(context.Background(), now.Add(offset))
		if err := d.writeStatusLocked(true, 1); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(d.dataDir, "status.json"))
		if err != nil {
			t.Fatal(err)
		}
		var status StatusSnapshot
		if err := json.Unmarshal(data, &status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	for _, offset := range []time.Duration{0, 2 * time.Minute, 5 * time.Minute} {
		tickAt(offset)
		if !errors.Is(runner.cleanupErr, windows.ERROR_SHARING_VIOLATION) {
			t.Fatalf("cleanup at +%v = %v, want sharing violation", offset, runner.cleanupErr)
		}
	}
	status := tickAt(6 * time.Minute)
	if !strings.Contains(status.LastError, scanError) || !strings.Contains(status.LastError, "shared_app_server_cleanup_incomplete") {
		t.Errorf("status should show the scan and cleanup errors: %q", status.LastError)
	}
	if err := windows.CloseHandle(lockedRecord); err != nil {
		t.Fatal(err)
	}
	lockedRecord = 0
	tickAt(14 * time.Minute)
	if runner.cleanupCalls != 3 {
		t.Errorf("cleanup retried during long backoff: calls=%d", runner.cleanupCalls)
	}
	status = tickAt(16 * time.Minute)
	if _, err := os.Stat(f.statePath); !errors.Is(err, os.ErrNotExist) || runner.cleanupCalls != 4 || f.terminated != 1 {
		t.Errorf("cleanup did not recover after unlock: calls=%d, terminations=%d, stat=%v", runner.cleanupCalls, f.terminated, err)
	}
	if !strings.Contains(status.LastError, scanError) || strings.Contains(status.LastError, "shared_app_server_cleanup") {
		t.Errorf("status should retain only the scan error after recovery: %q", status.LastError)
	}
}
