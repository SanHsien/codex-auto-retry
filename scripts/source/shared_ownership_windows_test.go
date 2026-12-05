package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/sys/windows"
)

const ownershipFixtureLifetime = 15 * time.Second
const ownershipFixtureProcessAccess = windows.SYNCHRONIZE | windows.PROCESS_QUERY_LIMITED_INFORMATION

func runSharedOwnershipChild() {
	if os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER") == "1" {
		endpoint := os.Args[len(os.Args)-1]
		upgrader := websocket.Upgrader{}
		stall := os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_STALL_INITIALIZE") == "1"
		server := &http.Server{Addr: strings.TrimPrefix(endpoint, "ws://")}
		if stall {
			server.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
				// Abortively close all test sockets, including the raw TCP
				// probes, so they cannot hold the port after replacement.
				_ = conn.(*net.TCPConn).SetLinger(0)
				return ctx
			}
		}
		server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			for {
				var call struct {
					ID json.RawMessage
				}
				if conn.ReadJSON(&call) != nil {
					return
				}
				if stall {
					return
				}
				if len(call.ID) != 0 && conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": map[string]any{}}) != nil {
					return
				}
			}
		})
		err := server.ListenAndServe()
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if path := os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_JOB_PID_PATH"); path != "" {
		if path == "child" {
			time.Sleep(20 * time.Second)
			return
		}
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "CODEX_AUTO_RETRY_OWNERSHIP_JOB_PID_PATH=child")
		if err := child.Start(); err != nil {
			os.Exit(1)
		}
		if err := os.WriteFile(path, []byte(strconv.Itoa(child.Process.Pid)), 0600); err != nil {
			_ = child.Process.Kill()
			os.Exit(1)
		}
		return
	}
	exitEvent := os.Getenv(ownershipExitEvent)
	if os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_GRANDCHILD") == "1" {
		if os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_DELAY_CHILD") == "1" {
			fmt.Fprintln(os.Stdout, "ready")
			if _, err := bufio.NewReader(os.Stdin).ReadByte(); err != nil {
				return
			}
		}
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "CODEX_AUTO_RETRY_OWNERSHIP_GRANDCHILD=0")
		if exitEvent == "" {
			child.Stdin = os.Stdin
		} else {
			child.Env = append(child.Env, ownershipExitEvent+"="+os.Getenv(ownershipChildExitEvent), ownershipExitDelay+"=")
		}
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stdout, err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stdout, child.Process.Pid)
		if exitEvent == "" {
			_ = child.Wait()
		} else {
			_ = child.Process.Release()
			waitForOwnershipExitEvent(exitEvent)
		}
		return
	}
	_, _ = os.Stdout.WriteString("ready\n")
	if exitEvent == "" {
		_, _ = io.Copy(io.Discard, os.Stdin)
	} else {
		waitForOwnershipExitEvent(exitEvent)
	}
}

func waitForOwnershipExitEvent(name string) {
	event, err := windows.OpenEvent(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(name))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer windows.CloseHandle(event)
	if status, err := windows.WaitForSingleObject(event, uint32(ownershipFixtureLifetime/time.Millisecond)); err != nil || status != windows.WAIT_OBJECT_0 {
		fmt.Fprintf(os.Stderr, "fixture event wait = %d, %v\n", status, err)
		os.Exit(1)
	}
	if delay, _ := time.ParseDuration(os.Getenv(ownershipExitDelay)); delay > 0 {
		time.Sleep(delay)
	}
}

func sharedOwnershipChild(t *testing.T, endpoint string) (context.Context, sharedServerState) {
	t.Helper()
	return startSharedOwnershipChild(t, endpoint, nil)
}

func startSharedOwnershipChild(t *testing.T, endpoint string, grandchild *windows.Handle, trigger ...*func()) (context.Context, sharedServerState) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), ownershipFixtureLifetime)
	t.Cleanup(cancel)
	child := exec.CommandContext(ctx, executable, sharedServerStartArguments(endpoint, "")...)
	child.Env = append(os.Environ(), "CODEX_AUTO_RETRY_OWNERSHIP_CHILD=1")
	if grandchild != nil {
		child.Env = append(child.Env, "CODEX_AUTO_RETRY_OWNERSHIP_GRANDCHILD=1")
	}
	if len(trigger) != 0 {
		child.Env = append(child.Env, "CODEX_AUTO_RETRY_OWNERSHIP_DELAY_CHILD=1")
	}
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = input.Close(); _ = child.Wait() })
	reader := bufio.NewReader(output)
	readLine := func() string {
		t.Helper()
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("ownership child failed to start: %q, %v", line, err)
		}
		return strings.TrimSpace(line)
	}
	readGrandchild := func() {
		t.Helper()
		line := readLine()
		pid, err := strconv.Atoi(line)
		if err != nil || pid <= 0 {
			t.Fatalf("grandchild failed to start: %q", line)
		}
		handle, err := windows.OpenProcess(ownershipFixtureProcessAccess, false, uint32(pid))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = input.Close()
			_, _ = windows.WaitForSingleObject(handle, 5000)
			_ = windows.CloseHandle(handle)
		})
		*grandchild = handle
	}
	switch {
	case len(trigger) != 0:
		if line := readLine(); line != "ready" {
			t.Fatalf("ownership child failed to start: %q", line)
		}
		*trigger[0] = func() {
			if _, err := input.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			readGrandchild()
		}
	case grandchild != nil:
		readGrandchild()
	default:
		if line := readLine(); line != "ready" {
			t.Fatalf("ownership child failed to start: %q", line)
		}
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(child.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	return ctx, sharedServerState{
		PID: child.Process.Pid, Executable: executable, Endpoint: endpoint,
		StartedAt: time.Unix(0, created.Nanoseconds()),
	}
}

func TestSharedOwnershipDoesNotStartPowerShell(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "powershell-started")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_TEST_SHELL", marker)
	ctx, state := sharedOwnershipChild(t, "ws://127.0.0.1:49620")
	config := defaultConfig()
	config.PowerShellExecutable = state.Executable
	manager := newSharedServerManager(config, t.TempDir(), nil)
	owned := manager.ownsProcess(ctx, state)
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ownership started the configured PowerShell executable: %v", err)
	}
	if !owned {
		t.Fatal("valid shared backend was rejected")
	}

	for _, test := range []struct {
		name   string
		mutate func(*sharedServerState)
	}{
		{"extended path alias", func(s *sharedServerState) { s.Executable = `\\?\` + s.Executable }},
		{"wrong image", func(s *sharedServerState) { s.Executable += ".other" }},
		{"wrong creation time", func(s *sharedServerState) { s.StartedAt = s.StartedAt.Add(16 * time.Second) }},
		{"wrong command line endpoint", func(s *sharedServerState) { s.Endpoint += "/other" }},
		{"unreadable process", func(s *sharedServerState) { s.PID = 0 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			unowned := state
			test.mutate(&unowned)
			if manager.ownsProcess(ctx, unowned) {
				t.Fatal("unverified process was treated as owned")
			}
		})
	}
	t.Run("unavailable creation time API", func(t *testing.T) {
		procs := ownershipRequiredProcs
		t.Cleanup(func() { ownershipRequiredProcs = procs })
		ownershipRequiredProcs = []*windows.LazyProc{modTransportKernel32.NewProc("GetProcessTimesDoesNotExist")}
		if manager.ownsProcess(ctx, state) {
			t.Fatal("ownership confirmed without a creation time API")
		}
	})
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if manager.ownsProcess(cancelled, state) {
		t.Fatal("ownership confirmed after cancellation")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ownership started the configured PowerShell executable: %v", err)
	}
}

func TestSharedOwnershipIgnoresUndefinedExitTime(t *testing.T) {
	ctx, state := sharedOwnershipChild(t, "ws://127.0.0.1:49620")
	getTimes := ownershipGetProcessTimes
	t.Cleanup(func() { ownershipGetProcessTimes = getTimes })
	ownershipGetProcessTimes = func(h windows.Handle, created, exited, kernel, user *windows.Filetime) error {
		err := getTimes(h, created, exited, kernel, user)
		exited.LowDateTime = 1
		return err
	}
	manager := newSharedServerManager(defaultConfig(), t.TempDir(), nil)
	if !manager.ownsProcess(ctx, state) {
		t.Fatal("undefined exit time rejected a running backend")
	}
}

func TestStopOwnedTerminatesGrandchild(t *testing.T) {
	listener := newTestLoopbackListener(t)
	defer listener.Close()
	config := defaultConfig()
	config.SharedAppServerPort = listener.Addr().(*net.TCPAddr).Port
	manager := newSharedServerManager(config, t.TempDir(), nil)
	var grandchild windows.Handle
	ctx, child := startSharedOwnershipChild(t, manager.Endpoint(), &grandchild)
	state := ownedStateFixture(t, manager, child.Executable, child.PID)
	state.StartedAt = child.StartedAt
	if err := writeJSONAtomic(filepath.Join(manager.dataDir, "shared-server.json"), state); err != nil {
		t.Fatal(err)
	}
	if err := manager.StopOwned(ctx); err != nil {
		t.Fatal(err)
	}
	if status, err := windows.WaitForSingleObject(grandchild, 0); err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("grandchild survived cleanup: wait status=%d, err=%v", status, err)
	}
}

func TestSharedServerMigrationUsesVerifiedHandle(t *testing.T) {
	fake := newFakeAppServer(t, "019fa94e-0103-7183-b405-36bd307b6db7")
	config := defaultConfig()
	config.SharedAppServerPort = endpointPort(fake.endpoint())
	manager := newSharedServerManager(config, t.TempDir(), nil)
	ctx, child := sharedOwnershipChild(t, manager.Endpoint())
	state := ownedStateFixture(t, manager, child.Executable, child.PID)
	state.StartedAt = child.StartedAt
	if err := writeJSONAtomic(filepath.Join(manager.dataDir, "shared-server.json"), state); err != nil {
		t.Fatal(err)
	}
	verify, terminate := stopOwnedOwnershipProbe, stopOwnedTerminate
	t.Cleanup(func() { stopOwnedOwnershipProbe, stopOwnedTerminate = verify, terminate })
	var verified windows.Handle
	stopOwnedOwnershipProbe = func(ctx context.Context, handle windows.Handle, state sharedServerState) bool {
		if !verify(ctx, handle, state) {
			return false
		}
		verified = handle
		return true
	}
	stopped := errors.New("test stopped before backend restart")
	stopOwnedTerminate = func(_ context.Context, handle windows.Handle) error {
		if verified == 0 || handle != verified {
			t.Fatalf("migration termination handle %v differs from verified handle %v", handle, verified)
		}
		return stopped
	}
	if err := manager.migrateLegacyLaunch(ctx); !errors.Is(err, stopped) {
		t.Fatalf("migration did not reach verified termination: %v", err)
	}
}

func TestStopOwnedTerminatesWithoutTaskkill(t *testing.T) {
	tmp := t.TempDir()
	marker := filepath.Join(tmp, "taskkill-started")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_TEST_TASKKILL", marker)
	t.Setenv("PATH", tmp+string(os.PathListSeparator)+os.Getenv("PATH"))
	config := defaultConfig()
	config.SharedAppServerPort = 49620
	manager := newSharedServerManager(config, tmp, nil)
	ctx, state := sharedOwnershipChild(t, manager.Endpoint())
	exe, err := os.ReadFile(state.Executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "taskkill.exe"), exe, 0o600); err != nil {
		t.Fatal(err)
	}
	state.ExecutableHash = executableHash(state.Executable)
	state.Owner, state.Version, state.CodexHome = sharedServerOwner, appVersion, manager.codexHome
	statePath := filepath.Join(tmp, "shared-server.json")
	if err := writeJSONAtomic(statePath, state); err != nil {
		t.Fatal(err)
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(state.PID))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	verify, terminate := stopOwnedOwnershipProbe, stopOwnedTerminate
	t.Cleanup(func() { stopOwnedOwnershipProbe, stopOwnedTerminate = verify, terminate })
	var verifiedHandle windows.Handle
	stopOwnedOwnershipProbe = func(ctx context.Context, handle windows.Handle, state sharedServerState) bool {
		if !verify(ctx, handle, state) {
			return false
		}
		verifiedHandle = handle
		return true
	}
	stopOwnedTerminate = func(ctx context.Context, handle windows.Handle) error {
		if verifiedHandle == 0 || handle != verifiedHandle {
			t.Fatalf("termination handle %v differs from verified handle %v", handle, verifiedHandle)
		}
		return terminate(ctx, handle)
	}
	stopErr := manager.StopOwned(ctx)
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cleanup used PID-based taskkill: %v", err)
	}
	if stopErr != nil {
		t.Fatal(stopErr)
	}
	if status, err := windows.WaitForSingleObject(handle, 0); err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("verified child is still running: wait status=%d, err=%v", status, err)
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state was not removed after termination: %v", err)
	}
}

func TestStopOwnedJobKillsGrandchildAfterRootExits(t *testing.T) {
	listener := newTestLoopbackListener(t)
	defer listener.Close()
	config := defaultConfig()
	config.SharedAppServerPort = listener.Addr().(*net.TCPAddr).Port
	dataDir := t.TempDir()
	manager := newSharedServerManager(config, dataDir, nil)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pidPath := filepath.Join(dataDir, "grandchild.pid")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD", "1")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_JOB_PID_PATH", pidPath)
	if err := manager.start(executable); err != nil {
		t.Fatal(err)
	}
	state, err := manager.readState()
	if err != nil {
		t.Fatal(err)
	}
	root, err := openSharedServerProcess(state.PID, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(root)
	if result, err := windows.WaitForSingleObject(root, 5000); err != nil || result != windows.WAIT_OBJECT_0 {
		t.Fatalf("root did not exit: %d, %v", result, err)
	}
	data, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	child, err := openSharedServerProcess(pid, windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(child)
	defer windows.TerminateProcess(child, 1)
	if running, err := processHandleRunning(child); !running || err != nil {
		t.Fatalf("grandchild did not survive its root: %v, %v", running, err)
	}
	// Stop can be called by a different manager in the same process.
	if err := newSharedServerManager(config, dataDir, nil).StopOwned(context.Background()); err != nil {
		t.Fatal(err)
	}
	if result, err := windows.WaitForSingleObject(child, 5000); err != nil || result != windows.WAIT_OBJECT_0 {
		t.Fatalf("grandchild survived job cleanup: %d, %v", result, err)
	}
}

func TestStopOwnedWhenAdoptedRootExitsDuringEmptyScan(t *testing.T) {
	testStopOwnedWhenAdoptedRootExits(t, false)
}

func TestStopOwnedWhenAdoptedRootExitsBeforeFirstSnapshot(t *testing.T) {
	testStopOwnedWhenAdoptedRootExits(t, true)
}

func testStopOwnedWhenAdoptedRootExits(t *testing.T, beforeSnapshot bool) {
	t.Helper()
	manager := isolatedStartupManager(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, executable, sharedServerStartArguments(manager.Endpoint(), "")...)
	child.Env = append(os.Environ(), "CODEX_AUTO_RETRY_OWNERSHIP_CHILD=1")
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = input.Close()
		if child.ProcessState == nil {
			_ = child.Wait()
		}
	}()
	state := ownedStateFixture(t, manager, executable, child.Process.Pid)
	state.StartedAt = time.Now().UTC()
	statePath := filepath.Join(manager.dataDir, "shared-server.json")
	if err := writeJSONAtomic(statePath, state); err != nil {
		t.Fatal(err)
	}
	exitRoot := func() {
		t.Helper()
		if err := input.Close(); err != nil {
			t.Fatal(err)
		}
		if err := child.Wait(); err != nil {
			t.Fatalf("test backend failed to exit on stdin EOF: %v", err)
		}
	}
	if beforeSnapshot {
		terminate := stopOwnedTerminate
		t.Cleanup(func() { stopOwnedTerminate = terminate })
		stopOwnedTerminate = func(ctx context.Context, root windows.Handle) error {
			// StopOwned passes the verified handle before taking any snapshot.
			exitRoot()
			return terminate(ctx, root)
		}
	}
	snapshot := snapshotVerifiedTreeChildren
	t.Cleanup(func() { snapshotVerifiedTreeChildren = snapshot })
	scanned := false
	snapshotVerifiedTreeChildren = func() (map[uint32][]uint32, error) {
		children, err := snapshot()
		if err != nil || scanned {
			return children, err
		}
		scanned = true
		if len(children[uint32(state.PID)]) != 0 {
			t.Fatal("test backend unexpectedly has descendants")
		}
		if !beforeSnapshot {
			exitRoot()
		}
		return children, nil
	}
	if err := manager.StopOwned(ctx); err != nil {
		t.Fatal(err)
	}
	if !scanned {
		t.Fatal("cleanup did not reach descendant scan")
	}
	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state was not removed after root exited: %v", err)
	}
}

const adoptedTreeExitDeadline = 400 * time.Millisecond

const (
	ownershipExitEvent      = "CODEX_AUTO_RETRY_OWNERSHIP_EXIT_EVENT"
	ownershipChildExitEvent = "CODEX_AUTO_RETRY_OWNERSHIP_CHILD_EXIT_EVENT"
	ownershipExitDelay      = "CODEX_AUTO_RETRY_OWNERSHIP_EXIT_DELAY"
)

func newOwnershipExitEvent(t *testing.T, env string) windows.Handle {
	t.Helper()
	id, err := windows.GenerateGUID()
	if err != nil {
		t.Fatal(err)
	}
	name := "CodexAutoRetryTest-" + id.String()
	event, err := windows.CreateEvent(nil, 1, 0, windows.StringToUTF16Ptr(name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(event) })
	t.Setenv(env, name)
	return event
}

func signalOwnershipFixtureExit(t *testing.T, event, process windows.Handle) {
	t.Helper()
	if running, err := processHandleRunning(process); err != nil || !running {
		t.Fatalf("fixture running before exit = %v, %v", running, err)
	}
	if err := windows.SetEvent(event); err != nil {
		t.Fatal(err)
	}
	// The worker has its own lifetime guard. Its exit is a synchronization
	// point for the test, outside the cleanup deadline being tested.
	if status, err := windows.WaitForSingleObject(process, windows.INFINITE); err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("fixture exit = %d, %v", status, err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(process, &code); err != nil || code != 0 {
		t.Fatalf("fixture exit code = %d, %v", code, err)
	}
}

func TestAdoptedTreeFixtureExitSignalsAreIndependent(t *testing.T) {
	manager := isolatedStartupManager(t)
	// A fixture can be slow to exit even after consuming its signal.
	t.Setenv(ownershipExitDelay, "5250ms")
	rootExit := newOwnershipExitEvent(t, ownershipExitEvent)
	childExit := newOwnershipExitEvent(t, ownershipChildExitEvent)
	defer windows.SetEvent(rootExit)
	defer windows.SetEvent(childExit)
	var child windows.Handle
	_, backend := startSharedOwnershipChild(t, manager.Endpoint(), &child)
	root, err := windows.OpenProcess(ownershipFixtureProcessAccess, false, uint32(backend.PID))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(root)

	signalOwnershipFixtureExit(t, rootExit, root)
	if running, err := processHandleRunning(child); err != nil || !running {
		t.Fatalf("descendant running after root exit = %v, %v", running, err)
	}
	signalOwnershipFixtureExit(t, childExit, child)
}

func TestStopOwnedAdoptedTreeExitMatrix(t *testing.T) {
	rows := []struct {
		name       string
		rootExits  bool
		child      bool
		childExits bool
		wantClean  bool
	}{
		{"root-alive/no-descendant", false, false, false, false},
		{"root-alive/all-descendants-exited", false, true, true, false},
		{"root-alive/one-descendant-alive", false, true, false, false},
		{"root-exited/no-descendant", true, false, false, true},
		{"root-exited/all-descendants-exited", true, true, true, true},
		{"root-exited/one-descendant-alive", true, true, false, false},
	}
	for _, phase := range []string{"before-first-snapshot", "during-scan", "after-scan"} {
		for _, row := range rows {
			t.Run(phase+"/"+row.name, func(t *testing.T) {
				var descendant *windows.Handle
				var childHandle windows.Handle
				if row.child {
					descendant = &childHandle
				}
				testAdoptedTreeExit(t, phase, row.rootExits, descendant, row.childExits, row.wantClean, nil)
			})
		}
	}
}

func TestStopOwnedAdoptedTreeExitWithSlowFixtureScan(t *testing.T) {
	var child windows.Handle
	testAdoptedTreeExit(t, "during-scan", true, &child, true, true, func() {
		// Delay the fixture's first scan past the cleanup budget.
		time.Sleep(adoptedTreeExitDeadline)
	})
}

func testAdoptedTreeExit(t *testing.T, phase string, rootExits bool, descendant *windows.Handle, childExits, wantClean bool, beforeFirstScan func()) {
	t.Helper()
	manager := isolatedStartupManager(t)
	rootExit := newOwnershipExitEvent(t, ownershipExitEvent)
	defer windows.SetEvent(rootExit)
	var childExit windows.Handle
	if descendant != nil {
		childExit = newOwnershipExitEvent(t, ownershipChildExitEvent)
		defer windows.SetEvent(childExit)
	}
	ctx, backend := startSharedOwnershipChild(t, manager.Endpoint(), descendant)
	state := ownedStateFixture(t, manager, backend.Executable, backend.PID)
	state.StartedAt = backend.StartedAt
	statePath := filepath.Join(manager.dataDir, "shared-server.json")
	if err := writeJSONAtomic(statePath, state); err != nil {
		t.Fatal(err)
	}
	rootPID := uint32(backend.PID)
	root, err := windows.OpenProcess(ownershipFixtureProcessAccess, false, rootPID)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(root)
	children := make(map[uint32][]uint32)
	var child windows.Handle
	var childPID uint32
	if descendant != nil {
		// Use the worker's retained handle. A system-wide snapshot can
		// include an orphan whose original parent had this root's PID.
		child = *descendant
		childPID, err = windows.GetProcessId(child)
		if err != nil {
			t.Fatal(err)
		}
	}
	transitioned := false
	transition := func() {
		transitioned = true
		if rootExits {
			signalOwnershipFixtureExit(t, rootExit, root)
		}
		if childExits {
			signalOwnershipFixtureExit(t, childExit, child)
		}
	}
	snapshot, terminate, stop := snapshotVerifiedTreeChildren, terminateTreeProcess, stopOwnedTerminate
	defer func() {
		snapshotVerifiedTreeChildren, terminateTreeProcess, stopOwnedTerminate = snapshot, terminate, stop
	}()
	passes := 0
	snapshotVerifiedTreeChildren = func() (map[uint32][]uint32, error) {
		passes++
		if passes == 1 && beforeFirstScan != nil {
			beforeFirstScan()
		}
		if child != 0 && passes == 1 {
			children[rootPID] = []uint32{childPID}
		}
		if passes == 2 {
			// The first pass retained the child, even though it disappears
			// from subsequent snapshots after exit.
			delete(children, rootPID)
			if phase == "during-scan" {
				transition()
			}
		}
		return children, nil
	}
	// The tree walk and its hooks are synchronous. Measure the wait only
	// after the fixture's scheduled exits have signaled their handles.
	var cleanupCtx struct{ context.Context }
	var cancel context.CancelFunc
	defer func() {
		if cancel != nil {
			cancel()
		}
	}()
	terminateTreeProcess = func(handle windows.Handle, _ uint32) error {
		pid, err := windows.GetProcessId(handle)
		if err != nil || (pid != rootPID && pid != childPID) {
			t.Fatalf("termination attempted on unexpected process %d: %v", pid, err)
		}
		if phase == "after-scan" && !transitioned {
			if passes < 2 {
				t.Fatal("termination started before the rescan")
			}
			transition()
		}
		if cancel == nil {
			cleanupCtx.Context, cancel = context.WithTimeout(cleanupCtx.Context, adoptedTreeExitDeadline)
		}
		// Simulate termination being denied. Only the scheduled exits will
		// signal their handles, so the other rows must reach the deadline.
		return windows.ERROR_ACCESS_DENIED
	}
	stopOwnedTerminate = func(ctx context.Context, root windows.Handle) error {
		cleanupCtx.Context = context.WithoutCancel(ctx)
		if phase == "before-first-snapshot" {
			transition()
		}
		return stop(&cleanupCtx, root)
	}

	err = manager.StopOwned(ctx)
	var remaining time.Duration
	if cancel != nil {
		deadline, _ := cleanupCtx.Deadline()
		remaining = time.Until(deadline)
	}
	_, statErr := os.Stat(statePath)
	if wantClean {
		if err != nil || !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("cleanup = %v, record = %v, want success and record removal", err, statErr)
		}
	} else if err == nil || statErr != nil || cancel == nil || remaining > time.Millisecond {
		t.Fatalf("cleanup = %v, record = %v, deadline remaining = %s; want failure at deadline and retained record",
			err, statErr, remaining)
	}
	if !transitioned || passes == 0 {
		t.Fatal("cleanup did not exercise the scheduled transition and scan")
	}
	if running, err := processHandleRunning(root); err != nil || running == rootExits {
		t.Fatalf("root running = %v, %v, want %v", running, err, !rootExits)
	}
	if child != 0 {
		if running, err := processHandleRunning(child); err != nil || running == childExits {
			t.Fatalf("descendant running = %v, %v, want %v", running, err, !childExits)
		}
	}
}

func TestStopOwnedRescansVerifiedTree(t *testing.T) {
	for _, unverifiable := range []bool{false, true} {
		name := "late child"
		if unverifiable {
			name = "unverifiable branch"
		}
		t.Run(name, func(t *testing.T) {
			listener := newTestLoopbackListener(t)
			defer listener.Close()
			config := defaultConfig()
			config.SharedAppServerPort = listener.Addr().(*net.TCPAddr).Port
			manager := newSharedServerManager(config, t.TempDir(), nil)
			var grandchild windows.Handle
			var spawn func()
			ctx, child := startSharedOwnershipChild(t, manager.Endpoint(), &grandchild, &spawn)
			state := ownedStateFixture(t, manager, child.Executable, child.PID)
			state.StartedAt = child.StartedAt
			statePath := filepath.Join(manager.dataDir, "shared-server.json")
			if err := writeJSONAtomic(statePath, state); err != nil {
				t.Fatal(err)
			}
			snapshot := snapshotVerifiedTreeChildren
			t.Cleanup(func() { snapshotVerifiedTreeChildren = snapshot })
			var unrelated sharedServerState
			if unverifiable {
				_, unrelated = sharedOwnershipChild(t, manager.Endpoint())
			}
			passes := 0
			snapshotVerifiedTreeChildren = func() (map[uint32][]uint32, error) {
				passes++
				children, err := snapshot()
				if err != nil {
					return nil, err
				}
				pid := uint32(state.PID)
				if passes == 1 && !unverifiable {
					spawn()
				}
				if unverifiable {
					children[pid] = append(children[pid], uint32(unrelated.PID))
				}
				return children, nil
			}
			err := manager.StopOwned(ctx)
			if unverifiable {
				if err == nil {
					t.Fatalf("unverifiable branch cleanup = %v, want incomplete", err)
				}
				if !processIsRunning(unrelated.PID) {
					t.Fatal("cleanup stopped a process it could not verify")
				}
				if _, err := os.Stat(statePath); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if status, err := windows.WaitForSingleObject(grandchild, 0); err != nil || status != windows.WAIT_OBJECT_0 {
				t.Fatalf("grandchild survived %d snapshot passes: %d, %v", passes, status, err)
			}
		})
	}
}

func isolatedStartupManager(t *testing.T) *sharedServerManager {
	t.Helper()
	root := t.TempDir()
	for _, key := range []string{"USERPROFILE", "CODEX_HOME", "LOCALAPPDATA", "APPDATA", "CODEX_ELECTRON_BUNDLED_PLUGINS_RESOURCES_PATH"} {
		t.Setenv(key, filepath.Join(root, key))
	}
	listener := newTestLoopbackListener(t)
	config := defaultConfig()
	config.SharedAppServerPort = listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	manager := newSharedServerManager(config, root, nil)
	manager.desktopRunning = func() bool { return false }
	t.Cleanup(func() {
		if err := manager.StopOwned(context.Background()); err != nil && !errors.Is(err, errSharedServerOwnershipUnknown) {
			t.Error(err)
		}
	})
	return manager
}

func installRound8Replacement(t *testing.T, executable string) string {
	t.Helper()
	replacement := filepath.Join(os.Getenv("LOCALAPPDATA"), "OpenAI", "Codex", "bin", "codex.exe")
	if err := os.MkdirAll(filepath.Dir(replacement), 0o700); err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(replacement, image, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD", "1")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER", "1")
	return replacement
}

func TestEnsureRestoresOriginalStalledBackendDecisions(t *testing.T) {
	for _, busy := range []bool{false, true} {
		name := "replace in place"
		if busy {
			name = "defer before alternate startup"
		}
		t.Run(name, func(t *testing.T) {
			manager := isolatedStartupManager(t)
			manager.allowAlternatePort = busy
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			replacement := installRound8Replacement(t, executable)
			t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_STALL_INITIALIZE", "1")
			if err := manager.start(executable); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_STALL_INITIALIZE", "")
			original, err := manager.readState()
			if err != nil {
				t.Fatal(err)
			}
			root, err := openSharedServerProcess(original.PID, windows.PROCESS_TERMINATE)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = windows.TerminateProcess(root, 1)
				_ = windows.CloseHandle(root)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			for {
				conn, err := net.DialTimeout("tcp4", strings.TrimPrefix(original.Endpoint, "ws://"), 100*time.Millisecond)
				if err == nil {
					_ = conn.Close()
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("isolated old listener did not start")
				case <-time.After(20 * time.Millisecond):
				}
			}
			hasClients := sharedServerHasClients
			defer func() { sharedServerHasClients = hasClients }()
			sharedServerHasClients = func(_, pid int) (bool, error) { return busy && pid == original.PID, nil }
			err = manager.Ensure(ctx)
			got, readErr := manager.readState()
			if readErr != nil {
				t.Fatalf("Ensure returned %v, then reading the record failed: %v", err, readErr)
			}
			if busy {
				if !errors.Is(err, errSharedServerMigrationDeferred) || got != original || !processIsRunning(original.PID) {
					t.Fatalf("want deferred cleanup with original backend, got PID %d and %v", got.PID, err)
				}
				return
			}
			if err != nil || got.Executable != replacement || got.Endpoint != original.Endpoint || processIsRunning(original.PID) {
				t.Fatalf("want replacement on original port and original stopped, got PID %d and %v", got.PID, err)
			}
		})
	}
}

func TestMigrationUsesReplacementWhenOldImageIsMissing(t *testing.T) {
	manager := isolatedStartupManager(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	_, child := sharedOwnershipChild(t, manager.Endpoint())
	replacement := installRound8Replacement(t, executable)
	stale := ownedStateFixture(t, manager, executable, child.PID)
	stale.Executable = filepath.Join(manager.dataDir, "missing.exe")
	stale.StartedAt = child.StartedAt
	if err := writeJSONAtomic(manager.backendRecordPath(), stale); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := manager.migrateLegacyLaunch(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := manager.readState()
	if err != nil || got.Executable != replacement || got.Endpoint != stale.Endpoint || !processIsRunning(child.PID) {
		t.Fatalf("want replacement and original PID untouched, got PID %d and %v", got.PID, err)
	}
}
