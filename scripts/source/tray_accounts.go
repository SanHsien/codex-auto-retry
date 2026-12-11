package main

import (
	"context"
	"sync"
	"time"
)

// Includes a cold 400 MB executable hash, ownership and account metadata.
const accountListTimeout = 45 * time.Second

type trayAccountEntry struct {
	id     uint16
	choice accountWorkspaceChoice
}
type trayAccountKey struct{ session, account string }

type trayAccountLoader struct {
	mu         sync.Mutex
	loading    bool
	enabled    bool
	generation uint64
	next       uint32
	ids        map[trayAccountKey]uint16
	entries    []trayAccountEntry
	notice     string
	retryAt    time.Time
	cancel     context.CancelFunc
}

func (l *trayAccountLoader) request(enabled bool, load func(context.Context, bool) (AccountSessionListResult, error)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !enabled {
		if l.enabled {
			l.generation++
			if l.cancel != nil {
				l.cancel()
			}
		}
		l.enabled = false
		l.entries = nil
		l.notice = ""
		l.retryAt = time.Time{}
		return
	}
	l.enabled = true
	if l.loading || time.Now().Before(l.retryAt) {
		return
	}
	l.loading = true
	generation := l.generation
	ctx, cancel := context.WithTimeout(context.Background(), accountListTimeout)
	l.cancel = cancel
	go func() {
		result, err := load(ctx, true)
		cancel()
		l.mu.Lock()
		defer l.mu.Unlock()
		l.loading = false
		l.cancel = nil
		if generation != l.generation || !l.enabled {
			return
		}
		l.entries = nil
		l.notice = result.Notice
		l.retryAt = time.Now().Add(time.Minute)
		if err != nil || !result.Available {
			return
		}
		if l.ids == nil {
			l.ids = make(map[trayAccountKey]uint16)
			l.next = menuAccountSwitchBase
		}
		for _, choice := range flattenAccountWorkspaceChoices(result) {
			key := trayAccountKey{choice.SessionID, choice.AccountID}
			id, ok := l.ids[key]
			if !ok {
				if l.next > 65535 {
					continue
				}
				id = uint16(l.next)
				l.next++
				l.ids[key] = id
			}
			l.entries = append(l.entries, trayAccountEntry{id, choice})
			if len(l.entries) == menuAccountSwitchMax {
				break
			}
		}
	}()
}

func (l *trayAccountLoader) menu() ([]trayAccountEntry, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.enabled {
		return nil, "無法使用 / unavailable"
	}
	entries := append([]trayAccountEntry(nil), l.entries...)
	if l.loading {
		return entries, "載入中 / loading"
	}
	if len(entries) == 0 {
		if l.notice != "" {
			return nil, l.notice
		}
		return nil, "無法使用 / unavailable"
	}
	return entries, "ready"
}

func (l *trayAccountLoader) resolve(id uint16) (accountWorkspaceChoice, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.enabled {
		for _, entry := range l.entries {
			if entry.id == id {
				return entry.choice, true
			}
		}
	}
	return accountWorkspaceChoice{}, false
}
