package main

import (
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestManagementSnapshotDoesNotRereadUnchangedState(t *testing.T) {
	service := newManagementService(t.TempDir())
	// A large, valid idle state makes a full read unambiguous in the process
	// counters even when the small config and control files are still read.
	state := `{"initialized":true}` + strings.Repeat(" ", 1<<20)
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
	snapshot()
	if read := readBytes() - before; read >= uint64(len(state)) {
		t.Fatalf("unchanged state was reread: %d bytes", read)
	}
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
