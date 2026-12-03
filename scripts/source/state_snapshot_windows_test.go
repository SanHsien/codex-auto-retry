package main

import (
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestManagementSnapshotDoesNotRereadUnchangedState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		testManagementSnapshotIdleReads(t)
	})
}

func testManagementSnapshotIdleReads(t *testing.T) {
	service := newManagementService(t.TempDir())
	// A large, valid idle state makes a full read unambiguous in the process
	// counters even when the small config and control files are still read.
	const header = `{"initialized":true}`
	state := header + strings.Repeat(" ", 3_460_000-len(header))
	if err := os.WriteFile(service.statePath, []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := func() {
		t.Helper()
		if _, err := service.snapshot(time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	snapshot()
	readBytes := func() uint64 {
		t.Helper()
		var counters [6]uint64
		getCounters := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessIoCounters")
		ok, _, err := getCounters.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&counters[0])))
		if ok == 0 {
			t.Fatal(err)
		}
		return counters[3]
	}
	before := readBytes()
	var fullReadTicks []int
	const seconds = 120
	for tick := 1; tick <= seconds; tick++ {
		time.Sleep(time.Second)
		start := readBytes()
		snapshot()
		if readBytes()-start >= uint64(len(state)) {
			fullReadTicks = append(fullReadTicks, tick)
		}
	}
	t.Logf("synthetic idle snapshots: %.2f B/s over %d one-second ticks, full reads at %v", float64(readBytes()-before)/seconds, seconds, fullReadTicks)
	if len(fullReadTicks) != 2 || fullReadTicks[0] != 60 || fullReadTicks[1] != 120 {
		t.Fatalf("unchanged state full reads at %v, want [60 120]", fullReadTicks)
	}
}

func TestManagementSnapshotRefreshesMappedRewriteWithinMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := newManagementService(t.TempDir())
		const first = "00000000-0000-4000-8000-000000000001"
		const second = "00000000-0000-4000-8000-000000000002"
		state := newRuntimeState()
		state.Threads[first] = ThreadState{Stopped: &StoppedRetry{Reason: stopReasonUserCancelled, StoppedAt: time.Now()}}
		if err := writeRuntimeStateAtomic(service.statePath, state); err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(service.statePath)
		if err != nil {
			t.Fatal(err)
		}
		replacement := []byte(strings.ReplaceAll(string(original), first, second))
		file, err := os.OpenFile(service.statePath, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		identity := func() fileIdentity {
			t.Helper()
			value, err := readFileIdentity(file)
			if err != nil || value.changeTime == 0 {
				t.Fatalf("read cacheable file identity: %+v, %v", value, err)
			}
			return value
		}
		check := func(want string) {
			t.Helper()
			snapshot, err := service.snapshot(time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Retries) != 1 || snapshot.Retries[0].ThreadID != want {
				t.Fatalf("snapshot retries = %+v, want %q", snapshot.Retries, want)
			}
		}
		mapping, err := windows.CreateFileMapping(windows.Handle(file.Fd()), nil, windows.PAGE_READWRITE, 0, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(mapping)
		before := identity()
		check(first)
		view, err := windows.MapViewOfFile(mapping, windows.FILE_MAP_WRITE, 0, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.UnmapViewOfFile(view)
		copyView := windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlMoveMemory")
		copyView.Call(view, uintptr(unsafe.Pointer(&replacement[0])), uintptr(len(replacement)))
		if err := windows.FlushViewOfFile(view, 0); err != nil {
			t.Fatal(err)
		}
		if after := identity(); after != before {
			t.Fatalf("mapped rewrite changed identity: before=%+v after=%+v", before, after)
		}
		time.Sleep(59 * time.Second)
		check(first)
		time.Sleep(time.Second)
		check(second)
	})
}

func TestManagementSnapshotRefreshesChangedState(t *testing.T) {
	service := newManagementService(t.TempDir())
	now := time.Now().UTC()
	state := func(id string) RuntimeState {
		value := newRuntimeState()
		value.Threads[id] = ThreadState{Stopped: &StoppedRetry{Reason: stopReasonUserCancelled, StoppedAt: now}}
		return value
	}
	check := func(id string) {
		t.Helper()
		snapshot, err := service.snapshot(now)
		if err != nil {
			t.Fatal(err)
		}
		if id == "" && len(snapshot.Retries) == 0 {
			return
		}
		if len(snapshot.Retries) != 1 || snapshot.Retries[0].ThreadID != id {
			t.Fatalf("snapshot retries = %+v, want %q", snapshot.Retries, id)
		}
	}
	const first = "00000000-0000-4000-8000-000000000001"
	const second = "00000000-0000-4000-8000-000000000002"
	const third = "00000000-0000-4000-8000-000000000003"
	if err := writeRuntimeStateAtomic(service.statePath, state(first)); err != nil {
		t.Fatal(err)
	}
	check(first)
	info, err := os.Stat(service.statePath)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := os.ReadFile(service.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(service.statePath, []byte(strings.ReplaceAll(string(initial), first, second)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(service.statePath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(second)
	if err := writeRuntimeStateAtomic(service.statePath, state(third)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(service.statePath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(third)
	if err := os.WriteFile(service.statePath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.snapshot(now); err == nil {
		t.Fatal("a corrupt replacement was hidden by the cache")
	}
	if err := os.Remove(service.statePath); err != nil {
		t.Fatal(err)
	}
	check("")
	if err := writeRuntimeStateAtomic(service.statePath, state(first)); err != nil {
		t.Fatal(err)
	}
	check(first)
}

func TestManagementSnapshotRereadsWhenFileIDIsUnavailable(t *testing.T) {
	path := newManagementService(t.TempDir()).statePath
	if err := os.WriteFile(path, []byte(`{"initialized":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var cache stateSnapshotCache
	if _, err := cache.loadThreads(path); err != nil || cache.threads == nil {
		t.Fatalf("could not prime snapshot cache: %v", err)
	}
	query := queryFileInformation
	t.Cleanup(func() { queryFileInformation = query })
	queryFileInformation = func(handle windows.Handle, class uint32, out *byte, size uint32) error {
		if class == windows.FileIdInfo {
			return windows.ERROR_ACCESS_DENIED
		}
		return query(handle, class, out, size)
	}
	cache.threads["stale"] = ThreadState{}
	threads, err := cache.loadThreads(path)
	if err != nil || len(threads) != 0 || cache.threads != nil {
		t.Fatalf("unconfirmed identity reused or repopulated cache: threads=%v cached=%v err=%v", threads, cache.threads, err)
	}
}
