//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// countExecutableReads replaces the full-file hash with a counting wrapper and
// starts the test with an empty cache.
func countExecutableReads(t *testing.T) func() int {
	t.Helper()
	original := hashExecutableFile
	var mu sync.Mutex
	reads := 0
	resetExecutableHashCache()
	hashExecutableFile = func(file *os.File) string {
		mu.Lock()
		reads++
		mu.Unlock()
		return original(file)
	}
	t.Cleanup(func() {
		hashExecutableFile = original
		resetExecutableHashCache()
	})
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return reads
	}
}

func writeExecutableFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestExecutableHashRereadsWhenFileIDIsUnavailable(t *testing.T) {
	reads := countExecutableReads(t)
	path := filepath.Join(t.TempDir(), "backend.exe")
	writeExecutableFixture(t, path, "old")
	old := cachedExecutableHash(path)
	if old == "" || cachedExecutableHash(path) != old || reads() != 1 {
		t.Fatal("failed to prime the executable hash cache")
	}

	query := queryFileInformation
	t.Cleanup(func() { queryFileInformation = query })
	queryFileInformation = func(handle windows.Handle, class uint32, out *byte, size uint32) error {
		if class == windows.FileIdInfo {
			return windows.ERROR_NOT_SUPPORTED
		}
		return query(handle, class, out, size)
	}
	writeExecutableFixture(t, path, "new")
	want := executableHash(path)
	before := reads()
	if got := cachedExecutableHash(path); got != want || got == old || reads() != before+1 {
		t.Fatalf("file-ID failure reused a stale hash: got %q, want %q, full reads %d", got, want, reads())
	}
}

func ownedStateFixture(t *testing.T, manager *sharedServerManager, executable string, pid int) sharedServerState {
	t.Helper()
	state := sharedServerState{
		PID:            pid,
		Endpoint:       manager.Endpoint(),
		CodexHome:      manager.codexHome,
		Executable:     executable,
		ExecutableHash: executableHash(executable),
		Owner:          sharedServerOwner,
		Version:        appVersion,
	}
	if err := writeJSONAtomic(filepath.Join(manager.dataDir, "shared-server.json"), state); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestDeferredCleanupDoesNotRereadUnchangedExecutable(t *testing.T) {
	dataDir := t.TempDir()
	manager := newSharedServerManager(defaultConfig(), dataDir, nil)
	manager.desktopRunning = func() bool { return true }
	executable := filepath.Join(dataDir, "codex.exe")
	writeExecutableFixture(t, executable, "codex")
	state := ownedStateFixture(t, manager, executable, os.Getpid())

	reads := countExecutableReads(t)
	for range 5 {
		if err := manager.CleanupIfUnused(context.Background()); !errors.Is(err, errSharedServerMigrationDeferred) {
			t.Fatalf("cleanup was not deferred: %v", err)
		}
		// The controller check repeats this check while shared mode is enabled.
		if !manager.sharedServerStateOwnedByPlugin(state) {
			t.Fatal("owned state was rejected")
		}
	}
	if got := reads(); got != 1 {
		t.Fatalf("unchanged executable was read %d times, want 1", got)
	}
}

func TestCachedExecutableHashDetectsChangesWithRestoredTimestamps(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, path string){
		"rewritten in place": func(t *testing.T, path string) {
			writeExecutableFixture(t, path, "other")
		},
		"replaced by rename": func(t *testing.T, path string) {
			replacement := path + ".new"
			writeExecutableFixture(t, replacement, "other")
			if err := os.Rename(replacement, path); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "codex.exe")
			writeExecutableFixture(t, path, "codex")
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			countExecutableReads(t)
			before := cachedExecutableHash(path)
			time.Sleep(20 * time.Millisecond)
			change(t, path)
			// Same size and same modification time: only the file identity or
			// its change time can reveal the new content.
			if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			after := cachedExecutableHash(path)
			if before == "" || after == before || after != executableHash(path) {
				t.Fatalf("stale hash after change: before=%q after=%q", before, after)
			}
		})
	}
}

func TestExecutableHashFailureIsNotCached(t *testing.T) {
	reads := countExecutableReads(t)
	path := filepath.Join(t.TempDir(), "codex.exe")
	if got := cachedExecutableHash(path); got != "" {
		t.Fatalf("missing executable produced hash %q", got)
	}
	writeExecutableFixture(t, path, "codex")
	counting := hashExecutableFile
	hashExecutableFile = func(*os.File) string { return "" }
	if got := cachedExecutableHash(path); got != "" {
		t.Fatalf("failed read produced hash %q", got)
	}
	hashExecutableFile = counting
	if got := cachedExecutableHash(path); got == "" || reads() != 1 {
		t.Fatalf("failure was cached: hash=%q reads=%d", got, reads())
	}
}

func TestTerminationCheckIgnoresCachedExecutableHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex.exe")
	writeExecutableFixture(t, path, "codex")
	reads := countExecutableReads(t)
	state := sharedServerState{Executable: path, ExecutableHash: cachedExecutableHash(path)}
	if !executableMatchesNow(state) || reads() != 2 {
		t.Fatalf("termination check did not reread the file: reads=%d", reads())
	}
	state.ExecutableHash = "different"
	if executableMatchesNow(state) {
		t.Fatal("termination check accepted a different executable")
	}
	if executableMatchesNow(sharedServerState{Executable: filepath.Join(filepath.Dir(path), "missing.exe")}) {
		t.Fatal("termination check accepted a missing executable and empty hash")
	}
}

func TestConcurrentExecutableHashChecksShareOneRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex.exe")
	writeExecutableFixture(t, path, "codex")
	reads := countExecutableReads(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if cachedExecutableHash(path) == "" {
				t.Error("hash was empty")
			}
		})
	}
	wg.Wait()
	if got := reads(); got != 1 {
		t.Fatalf("concurrent checks read the file %d times, want 1", got)
	}
}

func TestStopOwnedRereadsExecutableBeforeTermination(t *testing.T) {
	for name, tc := range map[string]struct {
		fresh      string
		wantErr    error
		terminated int
	}{
		"matching executable":   {fresh: "recorded", terminated: 1},
		"mismatched executable": {fresh: "changed", wantErr: errSharedServerOwnershipUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			manager := newSharedServerManager(defaultConfig(), dataDir, nil)
			manager.desktopRunning = func() bool { return false }
			executable := filepath.Join(dataDir, "codex.exe")
			writeExecutableFixture(t, executable, "codex")

			countExecutableReads(t)
			hashExecutableFile = func(*os.File) string { return "recorded" }
			state := ownedStateFixture(t, manager, executable, os.Getpid())
			state.StartedAt = time.Now().UTC()
			statePath := filepath.Join(dataDir, "shared-server.json")
			if err := writeJSONAtomic(statePath, state); err != nil {
				t.Fatal(err)
			}

			originalProbe, originalTerminate := stopOwnedOwnershipProbe, stopOwnedTerminate
			t.Cleanup(func() {
				stopOwnedOwnershipProbe, stopOwnedTerminate = originalProbe, originalTerminate
			})
			stopOwnedOwnershipProbe = func(context.Context, windows.Handle, sharedServerState) bool {
				return true
			}
			terminated := 0
			stopOwnedTerminate = func(context.Context, windows.Handle) error {
				terminated++
				return nil
			}

			// Fill the cache with the recorded hash, then make a reread differ.
			if !manager.sharedServerStateOwnedForCleanup(state) {
				t.Fatal("owned state was rejected")
			}
			reads := 0
			hashExecutableFile = func(*os.File) string {
				reads++
				return tc.fresh
			}
			if err := manager.StopOwned(context.Background()); !errors.Is(err, tc.wantErr) {
				t.Fatalf("StopOwned error = %v, want %v", err, tc.wantErr)
			}
			if terminated != tc.terminated || reads != 1 {
				t.Fatalf("terminated=%d reads=%d, want %d and 1", terminated, reads, tc.terminated)
			}
			_, statErr := os.Stat(statePath)
			if stateKept := statErr == nil; stateKept != (tc.wantErr != nil) {
				t.Fatalf("state kept = %v after error %v", stateKept, tc.wantErr)
			}
			if tc.wantErr == nil {
				return
			}
			// Later ticks stop at the cached check after one refresh.
			for range 3 {
				if err := manager.StopOwned(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if terminated != 0 || reads != 2 {
				t.Fatalf("after mismatch: terminated=%d reads=%d, want 0 and 2", terminated, reads)
			}
		})
	}
}

func TestExecutableChangedWhileHashingIsNotCached(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex.exe")
	writeExecutableFixture(t, path, "codex")
	reads := countExecutableReads(t)
	counting := hashExecutableFile
	hashExecutableFile = func(file *os.File) string {
		hash := counting(file)
		writeExecutableFixture(t, path, "changed while reading")
		return hash
	}
	stale := cachedExecutableHash(path)
	hashExecutableFile = counting
	if got := cachedExecutableHash(path); got == stale || got != executableHash(path) || reads() != 3 {
		t.Fatalf("hash from a changing file was reused: stale=%q got=%q reads=%d", stale, got, reads())
	}
}

func TestFileIdentityUsesFullVolumeSerialAndFileID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex.exe")
	writeExecutableFixture(t, path, "codex")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	query := queryFileInformation
	t.Cleanup(func() { queryFileInformation = query })
	var id fileIDInfo
	queryFileInformation = func(handle windows.Handle, class uint32, out *byte, size uint32) error {
		if class != windows.FileIdInfo {
			return query(handle, class, out, size)
		}
		if size != 24 {
			t.Fatalf("FILE_ID_INFO buffer size = %d, want 24", size)
		}
		*(*fileIDInfo)(unsafe.Pointer(out)) = id
		return nil
	}
	get := func() fileIdentity {
		t.Helper()
		identity, err := readFileIdentity(file)
		if err != nil {
			t.Fatal(err)
		}
		return identity
	}
	original := get()
	id.FileID[15] = 1
	differentID := get()
	if differentID == original {
		t.Fatal("high bits of the file ID were ignored")
	}
	id.VolumeSerialNumber = 1 << 40
	if get() == differentID {
		t.Fatal("high bits of the volume serial were ignored")
	}
}
