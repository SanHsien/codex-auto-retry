//go:build windows

package main

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows"
)

func TestRound12DamageAfterUnobservedRepair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		path := accountSwitchStatusPath(dir)
		t.Cleanup(func() { accountSwitchMemoryDeadlines.Delete(path) })
		pathPointer, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		writeDamageAndPreventRepair := func(modifiedAt time.Time) func() {
			t.Helper()
			if err := os.WriteFile(path, []byte("damaged A"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, modifiedAt, modifiedAt); err != nil {
				t.Fatal(err)
			}
			handle, err := windows.CreateFile(pathPointer, windows.GENERIC_READ,
				windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
				windows.FILE_ATTRIBUTE_NORMAL, 0)
			if err != nil {
				t.Fatal(err)
			}
			return func() {
				if err := windows.CloseHandle(handle); err != nil {
					t.Error(err)
				}
			}
		}
		checkBlock := func() {
			t.Helper()
			if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
				t.Fatalf("damaged write released dispatch before 75 seconds: %v", err)
			}
		}
		checkExpired := func() {
			t.Helper()
			for range 2 {
				if err := checkAccountDispatchDeadline(dir); err != nil {
					t.Fatalf("unchanged damage did not release dispatch at 75 seconds: %v", err)
				}
			}
		}

		func() {
			defer writeDamageAndPreventRepair(time.Now())()
			checkBlock()
			time.Sleep(75 * time.Second)
			checkExpired()
		}()

		cmd := exec.Command(os.Args[0], "-test.run=^TestRound12RepairFixture$")
		cmd.Env = append(os.Environ(), "CAR_ROUND12_REPAIR_DIR="+dir)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("other process could not repair the status: %v\n%s", err, output)
		}
		// This process never reads the repaired status before A is written again.
		defer writeDamageAndPreventRepair(time.Now())()
		beforeDetection := time.Now()
		checkBlock()
		afterDetection := time.Now()
		time.Sleep(time.Until(beforeDetection.Add(75*time.Second - time.Millisecond)))
		checkBlock()
		time.Sleep(time.Until(afterDetection.Add(75 * time.Second)))
		checkExpired()
	})
}

func TestRound12RepairFixture(t *testing.T) {
	dir := os.Getenv("CAR_ROUND12_REPAIR_DIR")
	if dir == "" {
		return
	}
	if err := checkAccountDispatchDeadline(dir); !errors.Is(err, errAccountRetryLockBusy) {
		t.Fatalf("repair did not block dispatch: %v", err)
	}
	status, _, err := loadAccountSwitchStatus(accountSwitchStatusPath(dir))
	if err != nil || status.Outcome != "unknown" || status.Reason != accountSwitchStatusCorrupt {
		t.Fatalf("repair did not write a valid unknown status: %+v, %v", status, err)
	}
}

func TestRound12AccountSwitchStringsHaveNoEncodingLoss(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		files := token.NewFileSet()
		file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(value, "??") || strings.ContainsRune(value, '\uFFFD') {
				t.Errorf("%s: damaged string %q", files.Position(literal.Pos()), value)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
