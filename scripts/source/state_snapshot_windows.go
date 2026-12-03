package main

import (
	"errors"
	"io"
	"os"
	"time"
)

const stateSnapshotMaxAge = 60 * time.Second

// The management service owns this cache under its mutex. Snapshots only
// need the thread rows; retry actions still read the live state separately.
type stateSnapshotCache struct {
	identity     fileIdentity
	threads      map[string]ThreadState
	lastFullRead time.Time
}

func (c *stateSnapshotCache) loadThreads(path string) (map[string]ThreadState, error) {
	file, err := os.Open(path)
	if err != nil {
		*c = stateSnapshotCache{}
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	before, identityErr := readFileIdentity(file)
	canCache := identityErr == nil && before.changeTime != 0
	now := time.Now()
	// A memory-mapped rewrite can leave all the file identity fields intact.
	if canCache && c.threads != nil && c.identity == before && now.Sub(c.lastFullRead) < stateSnapshotMaxAge {
		_ = file.Close()
		return c.threads, nil
	}
	*c = stateSnapshotCache{}
	data, err := io.ReadAll(file)
	if err == nil && canCache {
		after, err := readFileIdentity(file)
		canCache = err == nil && before == after
	}
	_ = file.Close()
	if err != nil {
		return nil, err
	}
	state, err := decodeRuntimeState(data)
	if err != nil {
		return nil, err
	}
	if canCache {
		c.identity = before
		c.threads = state.Threads
		c.lastFullRead = now
	}
	return state.Threads, nil
}
