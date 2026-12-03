//go:build windows

package main

import (
	"errors"
	"os"
	"testing"
	"testing/synctest"
	"time"
)

func TestRound11DamageAfterSuccessfulRepair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		path := accountSwitchStatusPath(dir)
		t.Cleanup(func() { accountSwitchMemoryDeadlines.Delete(path) })
		writeDamage := func() {
			t.Helper()
			if err := os.WriteFile(path, []byte("damaged A"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		writeDamage()
		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("first detection released dispatch: %v", err)
		}
		if _, ok := accountSwitchMemoryDeadlines.Load(path); ok {
			t.Error("successful repair retained the damage history")
		}
		status, _, err := loadAccountSwitchStatus(path)
		if err != nil || status.Outcome != "unknown" {
			t.Fatalf("recovery did not write a valid unknown status: %+v, %v", status, err)
		}
		time.Sleep(76 * time.Second)
		if err := checkAccountDispatchDeadline(dir); err != nil {
			t.Fatalf("repaired status did not release dispatch: %v", err)
		}
		writeDamage()
		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("same damage after recovery released dispatch: %v", err)
		}
		time.Sleep(75*time.Second - time.Millisecond)
		if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
			t.Fatalf("second block ended before 75 seconds: %v", err)
		}
		time.Sleep(time.Millisecond)
		if err := checkAccountDispatchDeadline(dir); err != nil {
			t.Fatalf("second block did not end at 75 seconds: %v", err)
		}
	})
}

func TestRound11ValidStatusClearsDamageHistory(t *testing.T) {
	for _, name := range []string{"write", "read"} {
		t.Run(name, func(t *testing.T) {
			path := accountSwitchStatusPath(t.TempDir())
			now := time.Now()
			status := accountSwitchStatus{Outcome: "not_sent", UpdatedAt: &now}
			if name == "read" {
				if err := writeJSONAtomic(path, status); err != nil {
					t.Fatal(err)
				}
			}
			history := &accountSwitchDeadlineHistory{}
			history.remember(accountSwitchDamageKey{sha256: "A"}, now)
			history.remember(accountSwitchDamageKey{sha256: "B"}, now)
			accountSwitchMemoryDeadlines.Store(path, history)
			t.Cleanup(func() { accountSwitchMemoryDeadlines.Delete(path) })

			if name == "write" {
				if err := writeAccountSwitchStatus(path, status); err != nil {
					t.Fatal(err)
				}
			} else if _, _, err := loadAccountSwitchStatus(path); err != nil {
				t.Fatal(err)
			}
			if _, ok := accountSwitchMemoryDeadlines.Load(path); ok {
				t.Fatal("valid status retained the damage history")
			}
		})
	}
}
