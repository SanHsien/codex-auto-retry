package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sourceTestThread = "019f9d5d-9c82-75b1-b7c0-20a658af0501"

func writeSourceRollout(t *testing.T, firstLine string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout-2026-12-02T07-00-00-"+sourceTestThread+".jsonl")
	writeRolloutLines(t, path, []byte(firstLine))
	return path
}

func sessionMetaLine(source string) string {
	return fmt.Sprintf(`{"type":"session_meta","payload":{"originator":"Codex Desktop","base_instructions":%q,"source":%s}}`+"\n",
		strings.Repeat("x", 30_000), source)
}

func TestScriptedRunIsNotRetriedAfterItsProcessHasGone(t *testing.T) {
	for name, tc := range map[string]struct {
		firstLine string
		retried   bool
	}{
		"codex exec":             {sessionMetaLine(`"exec"`), false},
		"Desktop conversation":   {sessionMetaLine(`"vscode"`), true},
		"interactive CLI":        {sessionMetaLine(`"cli"`), true},
		"subagent":               {sessionMetaLine(`{"subagent":{"thread_spawn":{}}}`), true},
		"no source":              {`{"type":"session_meta","payload":{}}` + "\n", true},
		"not a metadata record":  {`{"type":"event_msg","payload":{"source":"exec"}}` + "\n", true},
		"incomplete first line":  {strings.TrimSuffix(sessionMetaLine(`"exec"`), "\n"), true},
		"oversized first line":   {`{"type":"session_meta","payload":{"source":"exec","x":"` + strings.Repeat("x", maxSessionMetaBytes) + `"}}` + "\n", true},
		"first line not JSON":    {"exec\n", true},
		"later line says exec":   {sessionMetaLine(`"vscode"`) + sessionMetaLine(`"exec"`), true},
		"later line says vscode": {sessionMetaLine(`"exec"`) + sessionMetaLine(`"vscode"`), false},
	} {
		t.Run(name, func(t *testing.T) {
			d := newTestDaemon(t, isolatedConfig(filepath.Join(t.TempDir(), ".codex")), successfulRunner())
			now := time.Now().UTC()
			item := failureScannedEvent(sourceTestThread, "failed-turn", now)
			item.RolloutPath = writeSourceRollout(t, tc.firstLine)
			d.scheduleFailureLocked(item, "event", now, ThreadState{}, 1, 1, now, false)
			thread := d.state.Threads[sourceTestThread]
			if (thread.Pending != nil) != tc.retried {
				t.Fatalf("pending=%v, want retried=%v", thread.Pending != nil, tc.retried)
			}
			if thread.Stopped != nil {
				t.Fatalf("a skipped run was left in the queue: %+v", thread.Stopped)
			}
		})
	}
}

func TestMissingRolloutKeepsTheRetry(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.jsonl")
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("test needs a missing file")
	}
	for _, path := range []string{"", missing} {
		d := newTestDaemon(t, isolatedConfig(filepath.Join(t.TempDir(), ".codex")), successfulRunner())
		now := time.Now().UTC()
		item := failureScannedEvent(sourceTestThread, "failed-turn", now)
		item.RolloutPath = path
		d.scheduleFailureLocked(item, "event", now, ThreadState{}, 1, 1, now, false)
		if d.state.Threads[sourceTestThread].Pending == nil {
			t.Fatalf("a retry was dropped because %q could not be read", path)
		}
	}
}

func TestFailedScriptedRetryDoesNotStartAnotherOne(t *testing.T) {
	d := newTestDaemon(t, isolatedConfig(filepath.Join(t.TempDir(), ".codex")), successfulRunner())
	now := time.Now().UTC()
	item := failureScannedEvent(sourceTestThread, "retry-turn", now)
	item.RolloutPath = writeSourceRollout(t, sessionMetaLine(`"exec"`))
	thread := ThreadState{
		RecoveryAttempts: 1, ConsecutiveRetries: 1, RecoveryStartedAt: now.Add(-time.Minute),
		Awaiting: &AwaitingRetry{RetryTurnID: "retry-turn", Attempt: 1, ConsecutiveRetry: 1},
	}
	d.handleTaskCompleteLocked(item, "event", now, thread)
	thread = d.state.Threads[sourceTestThread]
	if thread.Pending != nil || thread.Awaiting != nil || thread.RecoveryAttempts != 0 {
		t.Fatalf("a failed scripted retry was queued again: %+v", thread)
	}
}

func TestLostScriptedRetryIsNotRescheduled(t *testing.T) {
	for source, retried := range map[string]bool{`"exec"`: false, `"vscode"`: true} {
		d := newTestDaemon(t, isolatedConfig(filepath.Join(t.TempDir(), ".codex")), successfulRunner())
		now := time.Now().UTC()
		for name, attempt := range map[string]int{"another attempt left": 1, "limit reached": 15} {
			thread := ThreadState{
				GoalStatus: "active",
				Awaiting: &AwaitingRetry{
					FailedAt: now, RetryTurnID: "retry-turn", Class: classEmptyResponse, StartedAt: now,
					Attempt: attempt, MaxAttempts: 15, ConsecutiveRetry: 1, MaxConsecutive: 5,
					RolloutPath: writeSourceRollout(t, sessionMetaLine(source)),
				},
			}
			d.advanceInactiveAwaitingLocked(sourceTestThread, thread, now, "unloaded")
			got := d.state.Threads[sourceTestThread]
			if kept := got.Pending != nil || got.Stopped != nil || got.GoalStop != nil; got.Awaiting != nil || kept != retried {
				t.Fatalf("source=%s, %s: kept=%v, want %v: %+v", source, name, kept, retried, got)
			}
		}
	}
}

func TestStartupClearsAutomaticRetriesSavedForScriptedRuns(t *testing.T) {
	now := time.Now().UTC()
	blocked := true
	for name, build := range map[string]func(path string) ThreadState{
		"pending quota wait": func(path string) ThreadState {
			return ThreadState{Pending: &PendingRetry{FailedAt: now, Class: classRateLimit, DueAt: now.Add(96 * time.Hour), RolloutPath: path}}
		},
		"dispatch not acknowledged": func(path string) ThreadState {
			return ThreadState{Awaiting: &AwaitingRetry{FailedAt: now, RolloutPath: path}}
		},
		"stop that could reopen": func(path string) ThreadState {
			return ThreadState{LastStartedTurnID: "failed-turn", Stopped: &StoppedRetry{
				FailedTurnID: "failed-turn", FailedAt: now, Reason: "shared_app_server_disabled",
				TransportBlocked: &blocked, RolloutPath: path,
			}}
		},
	} {
		for source, kept := range map[string]bool{`"exec"`: false, `"vscode"`: true} {
			d := newTestDaemon(t, isolatedConfig(filepath.Join(t.TempDir(), ".codex")), successfulRunner())
			d.state.Threads[sourceTestThread] = build(writeSourceRollout(t, sessionMetaLine(source)))
			d.reconcileStartupState(now)
			got := d.state.Threads[sourceTestThread]
			if (got.Pending != nil || got.Stopped != nil) != kept || got.Awaiting != nil {
				t.Errorf("%s, source=%s: want kept=%v, got %+v", name, source, kept, got)
			}
		}
	}
}

func TestStartupKeepsScriptedWorkThatNeedsNoAutomaticRetry(t *testing.T) {
	now := time.Now().UTC()
	path := writeSourceRollout(t, sessionMetaLine(`"exec"`))
	d := newTestDaemon(t, isolatedConfig(filepath.Join(t.TempDir(), ".codex")), successfulRunner())
	d.state.Threads["running"] = ThreadState{Awaiting: &AwaitingRetry{RetryTurnID: "retry-turn", RolloutPath: path}}
	d.state.Threads["listed"] = ThreadState{Stopped: &StoppedRetry{FailedAt: now, Reason: stopReasonInterruptedDetected, RolloutPath: path}}
	d.reconcileStartupState(now)
	if d.state.Threads["running"].Awaiting == nil || d.state.Threads["listed"].Stopped == nil {
		t.Fatalf("startup removed a running turn or a task that needs a manual restart: %+v", d.state.Threads)
	}
}

func TestSkippedScriptedRunCanBeFoundAndRestartedByHand(t *testing.T) {
	codexHome := filepath.Join(t.TempDir(), ".codex")
	d := newTestDaemon(t, isolatedConfig(codexHome), successfulRunner())
	now := time.Now().UTC()
	path := filepath.Join(codexHome, "sessions", "2026", "12", "02", "rollout-2026-12-02T07-00-00-"+sourceTestThread+".jsonl")
	item := failureScannedEvent(sourceTestThread, "failed-turn", now.Add(-time.Minute))
	item.RolloutPath = path
	writeRolloutLines(t, path, []byte(sessionMetaLine(`"exec"`)),
		makeEventLine(t, now.Add(-time.Minute).Format(time.RFC3339Nano), "task_complete", "failed-turn", "HTTP 503 Service Unavailable"))
	d.scheduleFailureLocked(item, "event", now, ThreadState{}, 1, 1, now, false)
	if found := d.rescanInterruptedLocked(now); found != 1 {
		t.Fatalf("rescan found %d tasks, want 1", found)
	}
	d.applyControlCommandLocked(ControlCommand{Version: currentControlVersion, Action: commandRestartRetry, ThreadID: sourceTestThread, CreatedAt: now}, now)
	if d.state.Threads[sourceTestThread].Pending == nil {
		t.Fatal("a manual restart did not queue the task")
	}
}
