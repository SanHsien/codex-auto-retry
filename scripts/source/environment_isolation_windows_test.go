//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

// Namespaced marker only; registry reads/writes are replaced by a memory map.
const testEnvironmentRoot = `Software\codex-auto-retry-tests`

// liveTestEnvironmentPrefix covers every name Go tests and PowerShell smoke
// tests generate (CODEX_AUTO_RETRY_TEST_*, CODEX_AUTO_RETRY_ENV_TEST_*).
const liveTestEnvironmentPrefix = "CODEX_AUTO_RETRY_"

// Even an interrupted test suite must never change the live Desktop route or
// leave values behind in the live user environment.
func TestMain(m *testing.M) {
	if os.Getenv("CAR_ACCOUNT_CHILD") == "1" {
		fmt.Println("ready")
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
		os.Exit(0)
	}
	// All defaults (including session discovery) resolve inside the test tree.
	// These are process-local variables, never user/system environment settings.
	home, homeErr := os.MkdirTemp(os.TempDir(), "car-unit-home-")
	if homeErr != nil {
		fmt.Fprintln(os.Stderr, homeErr)
		os.Exit(1)
	}
	for key, value := range map[string]string{"USERPROFILE": home, "CODEX_HOME": filepath.Join(home, ".codex"), "LOCALAPPDATA": filepath.Join(home, "local"), "APPDATA": filepath.Join(home, "roaming"), "CODEX_AUTO_RETRY_LIVE_ROLLOUT": "", "CODEX_AUTO_RETRY_WINDOW_SMOKE": ""} {
		if err := os.Setenv(key, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	id := fmt.Sprintf("%d_%d", os.Getpid(), time.Now().UnixNano())
	sharedAppServerEnvironmentName = "CODEX_AUTO_RETRY_TEST_" + id
	before, err := liveTestEnvironmentNames()
	if err != nil {
		fmt.Fprintln(os.Stderr, "live user environment could not be read:", err)
		os.Exit(1)
	}
	userEnvironmentSubKey = testEnvironmentRoot + `\` + id
	broadcastEnvironmentChange = func() {}
	// Entirely in-process: even scratch registry writes are unnecessary.
	var mu sync.Mutex
	values := map[string]string{}
	readUserEnvironment = func(name string) (string, bool, error) {
		mu.Lock()
		defer mu.Unlock()
		v, ok := values[name]
		return v, ok, nil
	}
	writeUserEnvironment = func(name, value string) error {
		mu.Lock()
		defer mu.Unlock()
		values[name] = value
		return nil
	}
	restoreUserEnvironment = func(name, value string, present bool) error {
		mu.Lock()
		defer mu.Unlock()
		if present {
			values[name] = value
		} else {
			delete(values, name)
		}
		return nil
	}
	if os.Getenv("CODEX_AUTO_RETRY_CI_NATIVE_PROBES") != "1" {
		desktopRunningProbe = func() bool { return false }
		codexDesktopRunning = func() bool { return false }
	}

	code := m.Run()

	after, err := liveTestEnvironmentNames()
	if err != nil {
		fmt.Fprintln(os.Stderr, "live user environment could not be re-read:", err)
		code = 1
	}
	var leaked []string
	for name := range after {
		if !before[name] {
			leaked = append(leaked, name)
		}
	}
	if len(leaked) > 0 {
		sort.Strings(leaked)
		fmt.Fprintln(os.Stderr, "tests leaked values into the live HKCU\\Environment:", strings.Join(leaked, ", "))
		code = 1
	}
	if err := os.RemoveAll(home); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

// liveTestEnvironmentNames reads the real user environment key directly, not
// through userEnvironmentSubKey, so the leak check cannot be redirected.
func liveTestEnvironmentNames() (map[string]bool, error) {
	names := map[string]bool{}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return names, nil
	}
	if err != nil {
		return nil, err
	}
	defer key.Close()
	all, err := key.ReadValueNames(-1)
	if err != nil {
		return nil, err
	}
	for _, name := range all {
		if strings.HasPrefix(strings.ToUpper(name), liveTestEnvironmentPrefix) {
			names[name] = true
		}
	}
	return names, nil
}

func TestUserEnvironmentIsIsolatedDuringTests(t *testing.T) {
	if !strings.HasPrefix(userEnvironmentSubKey, testEnvironmentRoot+`\`) {
		t.Fatalf("tests use the live user environment key %q", userEnvironmentSubKey)
	}
	name := fmt.Sprintf("CODEX_AUTO_RETRY_TEST_ISOLATION_%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = restoreUserEnvironment(name, "", false) })
	if err := writeUserEnvironment(name, "ws://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	live, err := liveTestEnvironmentNames()
	if err != nil {
		t.Fatal(err)
	}
	if live[name] {
		t.Fatal("writeUserEnvironment reached the live HKCU\\Environment")
	}
}

func TestPersistentProductionRouteCannotBePublished(t *testing.T) {
	for _, name := range []string{"CODEX_APP_SERVER_WS_URL", "codex_app_server_ws_url"} {
		if _, err := setOwnedSharedEnvironmentNamed(t.TempDir(), name, "ws://127.0.0.1:49622"); err == nil {
			t.Fatal("production routing publication was not rejected")
		}
	}
}

func TestRealRegistryEnvironmentFunctionsUseScratchKey(t *testing.T) {
	if os.Getenv("CODEX_AUTO_RETRY_CI_NATIVE_PROBES") != "1" {
		t.Skip("isolated CI runner required for scratch HKCU writes")
	}
	previous := userEnvironmentSubKey
	key := fmt.Sprintf(`Software\CodexAutoRetryTest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	userEnvironmentSubKey = key
	t.Cleanup(func() {
		userEnvironmentSubKey = previous
		if err := registry.DeleteKey(registry.CURRENT_USER, key); err != nil && !errors.Is(err, registry.ErrNotExist) {
			t.Error(err)
		}
	})
	const name = "scratch"
	check := func(want string, present bool) {
		t.Helper()
		got, exists, err := readRegistryUserEnvironment(name)
		if err != nil || got != want || exists != present {
			t.Fatalf("registry scratch read: value=%q present=%v err=%v", got, exists, err)
		}
	}
	check("", false)
	if err := writeRegistryUserEnvironment(name, "first"); err != nil {
		t.Fatal(err)
	}
	check("first", true)
	if err := restoreRegistryUserEnvironment(name, "restored", true); err != nil {
		t.Fatal(err)
	}
	check("restored", true)
	if err := restoreRegistryUserEnvironment(name, "", false); err != nil {
		t.Fatal(err)
	}
	check("", false)
}
