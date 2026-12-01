package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"
)

// The metadata line includes the base instructions, so it can be tens of
// kilobytes long.
const maxSessionMetaBytes = 1 << 20

// rolloutIsScriptedRun reports whether `codex exec` started the task. That
// process exits when its turn fails, so nothing would receive the result of an
// automatic retry. Only the first line is read. If it cannot be read, the
// answer is false, so a real conversation never loses its retry.
//
// Do not use the originator: codex exec can report "Codex Desktop" there too.
func rolloutIsScriptedRun(path string) bool {
	if path == "" {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	line, err := bufio.NewReader(io.LimitReader(file, maxSessionMetaBytes)).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) || len(line) == 0 || line[len(line)-1] != '\n' {
		return false
	}
	var record struct {
		Type    string `json:"type"`
		Payload struct {
			// Subagents store an object here instead of a string.
			Source json.RawMessage `json:"source"`
		} `json:"payload"`
	}
	return json.Unmarshal(line, &record) == nil && record.Type == "session_meta" && string(record.Payload.Source) == `"exec"`
}

// skipScriptedRunLocked drops the retry state of a scripted run and reports
// whether it did. Manual restarts do not pass through here when they are sent.
func (d *daemon) skipScriptedRunLocked(threadID, rolloutPath string, thread ThreadState) bool {
	if !rolloutIsScriptedRun(rolloutPath) {
		return false
	}
	d.resetRetryStateLocked(threadID, thread)
	d.logger.Printf("retry skipped thread=%s reason=scripted_run", shortThreadID(threadID))
	return true
}

// automaticRetryRollout returns the session file of a saved retry that could
// still start a turn by itself. It returns "" for a turn that has already
// started and for a stop that only the user can restart.
func automaticRetryRollout(thread ThreadState, now time.Time) string {
	switch {
	case thread.Pending != nil:
		return thread.Pending.RolloutPath
	case thread.Awaiting != nil && thread.Awaiting.RetryTurnID == "":
		return thread.Awaiting.RolloutPath
	case canReopenTransportRetry(thread, now):
		return thread.Stopped.RolloutPath
	default:
		return ""
	}
}
