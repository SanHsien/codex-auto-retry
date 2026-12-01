package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const idleRollout = "rollout-2026-12-01T10-00-00-01a22641-9d8a-7712-91e0-e2d5915c0099.jsonl"

// newStateWriteFixture counts real state writes and starts with one known rollout.
func newStateWriteFixture(t *testing.T) (d *daemon, writes *int, rollout string) {
	t.Helper()
	config := isolatedConfig(t.TempDir())
	d = newTestDaemon(t, config, successfulRunner())
	writes = new(int)
	d.writeState = func(path string, value any) error {
		*writes++
		return writeJSONAtomic(path, value)
	}
	d.state.Initialized = true
	rollout = filepath.Join(t.TempDir(), "sessions", idleRollout)
	if err := os.MkdirAll(filepath.Dir(rollout), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rollout, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return d, writes, rollout
}

func TestIdleTicksDoNotRewriteState(t *testing.T) {
	d, writes, rollout := newStateWriteFixture(t)
	root := sessionRoot{Sessions: filepath.Dir(rollout), CodexHome: filepath.Dir(filepath.Dir(rollout))}
	start := time.Now().UTC()
	step := func(offset time.Duration) {
		t.Helper()
		if _, err := scanSessions([]sessionRoot{root}, &d.state, start.Add(offset), false); err != nil {
			t.Fatal(err)
		}
		d.mu.Lock()
		err := d.persistStateLocked()
		d.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range 10 {
		step(time.Duration(i) * 2 * time.Second)
	}
	if *writes != 1 {
		t.Fatalf("ten idle scans wrote state %d times, want 1", *writes)
	}
	step(2 * time.Hour)
	if *writes != 2 {
		t.Fatalf("last_seen was not refreshed for pruning: writes=%d", *writes)
	}
	f, err := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{}\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	step(2*time.Hour + 2*time.Second)
	if *writes != 3 {
		t.Fatalf("a new offset was not saved at once: writes=%d", *writes)
	}
}

func TestStateIsRewrittenAfterFailureOrOutsideChange(t *testing.T) {
	d, writes, _ := newStateWriteFixture(t)
	save := func() error {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.persistStateLocked()
	}
	real := d.writeState
	d.writeState = func(string, any) error { *writes++; return errors.New("locked") }
	if err := save(); err == nil || !d.stateWriteDeferred {
		t.Fatalf("failed write was not reported: %v", err)
	}
	d.writeState = real
	if err := save(); err != nil || d.stateWriteDeferred || *writes != 2 {
		t.Fatalf("write was not retried after a failure: err=%v writes=%d", err, *writes)
	}
	if err := save(); err != nil || *writes != 2 {
		t.Fatalf("unchanged state was written again: err=%v writes=%d", err, *writes)
	}

	// A save that fails after a success must still be retried, even if the
	// state changes back to what is on disk.
	d.state.ProcessedEvents["pending"] = time.Now().UTC()
	d.writeState = func(string, any) error { *writes++; return errors.New("locked") }
	if err := save(); err == nil {
		t.Fatal("second failure was not reported")
	}
	delete(d.state.ProcessedEvents, "pending")
	d.writeState = real
	if err := save(); err != nil || d.stateWriteDeferred || *writes != 4 {
		t.Fatalf("deferred save did not recover: err=%v deferred=%v writes=%d", err, d.stateWriteDeferred, *writes)
	}

	if err := os.WriteFile(d.statePath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := save(); err != nil || *writes != 5 {
		t.Fatalf("a changed file was not replaced: err=%v writes=%d", err, *writes)
	}
	if err := os.Remove(d.statePath); err != nil {
		t.Fatal(err)
	}
	if err := save(); err != nil || *writes != 6 {
		t.Fatalf("a deleted file was not restored: err=%v writes=%d", err, *writes)
	}
	if _, err := os.Stat(d.statePath); err != nil {
		t.Fatal(err)
	}
}

func TestIdleDaemonTicksWriteStateOnce(t *testing.T) {
	d, writes, _ := newStateWriteFixture(t)
	start := time.Now().UTC()
	for i := range 5 {
		if err := d.tick(context.Background(), start.Add(time.Duration(i)*2*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if *writes != 1 {
		t.Fatalf("five idle ticks wrote state %d times, want 1", *writes)
	}
}
