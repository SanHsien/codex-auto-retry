package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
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

func runSharedOwnershipChild() {
	if os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER") == "1" {
		if launched := os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_LAUNCHED"); launched != "" {
			if err := os.WriteFile(launched, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
				os.Exit(1)
			}
		}
		if gate := os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER_GATE"); gate != "" {
			for deadline := time.Now().Add(45 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(gate); err == nil {
					break
				}
				if time.Now().After(deadline) {
					os.Exit(1)
				}
			}
		}
		endpoint := os.Args[len(os.Args)-1]
		upgrader := websocket.Upgrader{}
		err := http.ListenAndServe(strings.TrimPrefix(endpoint, "ws://"), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				if len(call.ID) != 0 && conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": map[string]any{}}) != nil {
					return
				}
			}
		}))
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
	if os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_GRANDCHILD") == "1" {
		if os.Getenv("CODEX_AUTO_RETRY_OWNERSHIP_DELAY_CHILD") == "1" {
			fmt.Fprintln(os.Stdout, "ready")
			if _, err := bufio.NewReader(os.Stdin).ReadByte(); err != nil {
				return
			}
		}
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "CODEX_AUTO_RETRY_OWNERSHIP_GRANDCHILD=0")
		child.Stdin = os.Stdin
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stdout, err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stdout, child.Process.Pid)
		_ = child.Wait()
		return
	}
	_, _ = os.Stdout.WriteString("ready\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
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
		handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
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
		{"port prefix", func(s *sharedServerState) { s.Endpoint = "ws://127.0.0.1:4962" }},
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

func TestSharedServerLauncherUsesArgumentBuilder(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "shared_server_windows.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	commands := 0
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "launch" || fn.Recv == nil {
			continue
		}
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Command" {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "exec" {
				return true
			}
			commands++
			if len(call.Args) != 2 || !call.Ellipsis.IsValid() {
				t.Fatal("launcher must pass the shared argument builder result as argv")
			}
			builder, ok := call.Args[1].(*ast.CallExpr)
			if !ok {
				t.Fatal("launcher argv does not come directly from the shared builder")
			}
			id, ok := builder.Fun.(*ast.Ident)
			if !ok || id.Name != "sharedServerStartArguments" {
				t.Fatal("launcher argv does not come directly from the shared builder")
			}
			return true
		})
	}
	if commands != 1 {
		t.Fatalf("found %d launcher exec.Command calls, want 1", commands)
	}
}

func TestSharedServerCommandMatches(t *testing.T) {
	const endpoint = "ws://127.0.0.1:4962"
	launcherCommand := func(override string) string {
		return windows.ComposeCommandLine(append([]string{"C:\\Program Files\\Codex\\codex.exe"}, sharedServerStartArguments(endpoint, override)...))
	}
	base := launcherCommand("")
	encoded, err := json.Marshal(map[string]any{"command": "some path\\cmd.exe", "args": []string{"has=equals", "quote\" and slash\\"}})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "desktop-mcp.json")
	if err := os.WriteFile(configPath, []byte(fmt.Sprintf("{\"mcpServers\":{\"codex_app\":%s}}", encoded)), 0600); err != nil {
		t.Fatal(err)
	}
	override, err := codexAppMCPOverrideFromFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		command string
		want    bool
	}{
		{"launcher", base, true},
		{"launcher MCP override", launcherCommand(override), true},
		{"equals", `codex.exe "app-server" --listen=` + endpoint, false},
		{"missing value after equals", "codex.exe app-server --listen=" + endpoint + " --config", false},
		{"missing value", base + " --config", false},
		{"help", base + " --help", false},
		{"short help", base + " -h", false},
		{"version", base + " --version", false},
		{"unknown flag", base + " --other", false},
		{"unrelated override", launcherCommand("other=value"), false},
		{"invalid MCP table", launcherCommand("mcp_servers.codex_app={--help}"), false},
		{"blank command", launcherCommand(`mcp_servers.codex_app={"command"=" "}`), false},
		{"missing transport", launcherCommand(`mcp_servers.codex_app={"args"=["--help"]}`), false},
		{"compatibility field", launcherCommand(`mcp_servers.codex_app={"command"="cmd.exe","type"="stdio"}`), false},
		{"relative cwd", launcherCommand(`mcp_servers.codex_app={"command"="cmd.exe","cwd"="relative"}`), false},
		{"prefix", "codex.exe app-server --listen " + endpoint + "0", false},
		{"subcommand prefix", "codex.exe fake-app-server --listen " + endpoint, false},
		{"other subcommand", "codex.exe exec app-server --listen " + endpoint, false},
		{"config value", "codex.exe -c app-server --listen " + endpoint, false},
		{"inside quoted argument", `codex.exe exec "app-server --listen ` + endpoint + `"`, false},
		{"before subcommand", "codex.exe --listen " + endpoint + " app-server", false},
		{"different option", "codex.exe app-server --other " + endpoint, false},
		{"after separator", "codex.exe app-server -- --listen " + endpoint, false},
		{"duplicate listen", "codex.exe app-server --listen " + endpoint + " --listen " + endpoint + "0", false},
		{"not exact case", "codex.exe app-server --listen WS://127.0.0.1:4962", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sharedServerCommandMatches(tc.command, endpoint); got != tc.want {
				t.Fatalf("command match = %v, want %v", got, tc.want)
			}
		})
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
				if !errors.Is(err, errSharedServerCleanupIncomplete) {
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

func TestEnsureReplacesStaleRecordOnFreePort(t *testing.T) {
	for _, name := range []string{"reused PID", "changed hash", "removed executable", "changed hash with empty job"} {
		t.Run(name, func(t *testing.T) {
			manager := isolatedStartupManager(t)
			ctx, child := sharedOwnershipChild(t, manager.Endpoint())
			var stale sharedServerState
			if name != "changed hash with empty job" {
				stale = ownedStateFixture(t, manager, child.Executable, child.PID)
			}
			switch name {
			case "reused PID":
				stale.StartedAt = child.StartedAt.Add(-time.Minute)
			case "changed hash":
				stale.ExecutableHash = strings.Repeat("0", 64)
			case "removed executable":
				stale.Executable = filepath.Join(manager.dataDir, "removed.exe")
			case "changed hash with empty job":
				t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD", "1")
				if err := manager.start(child.Executable); err != nil {
					t.Fatal(err)
				}
				var err error
				stale, err = manager.readState()
				if err != nil {
					t.Fatal(err)
				}
				record := sharedServerCleanupRecords.byPath[manager.cleanupRecordKey()]
				if err := terminateBackendJob(ctx, record.job); err != nil {
					t.Fatal(err)
				}
				stale.ExecutableHash = strings.Repeat("0", 64)
			}
			if err := writeJSONAtomic(manager.statePath(), stale); err != nil {
				t.Fatal(err)
			}
			replacement := filepath.Join(os.Getenv("LOCALAPPDATA"), "OpenAI", "Codex", "bin", "codex.exe")
			if err := os.MkdirAll(filepath.Dir(replacement), 0o700); err != nil {
				t.Fatal(err)
			}
			image, err := os.ReadFile(child.Executable)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(replacement, image, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD", "1")
			t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER", "1")
			if err := manager.Ensure(ctx); err != nil {
				t.Fatalf("stale record blocked startup: %v", err)
			}
			state, err := manager.readState()
			if err != nil || state.PID == child.PID || state.Executable != replacement {
				t.Fatalf("replacement record = %+v, err = %v", state, err)
			}
			if !processIsRunning(child.PID) {
				t.Fatal("startup stopped the unrelated process")
			}
		})
	}
}

func TestEnsureKeepsSlowBackendWithoutReplacement(t *testing.T) {
	manager := isolatedStartupManager(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(manager.dataDir, "listen")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD", "1")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER", "1")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER_GATE", gate)
	if err := manager.start(executable); err != nil {
		t.Fatal(err)
	}
	original, err := manager.readState()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkSharedServerPort(manager.config.SharedAppServerPort); err != nil {
		t.Fatal(err)
	}
	if _, err := findCodexExecutable(); err == nil {
		t.Fatal("fixture unexpectedly has a replacement executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	gateResult := make(chan error, 1)
	timer := time.AfterFunc(750*time.Millisecond, func() {
		gateResult <- os.WriteFile(gate, nil, 0o600)
	})
	defer func() {
		if !timer.Stop() {
			if err := <-gateResult; err != nil {
				t.Error(err)
			}
		}
	}()
	if err := manager.Ensure(ctx); err != nil {
		t.Fatalf("slow backend never became ready: %v (original alive: %v)", err, processIsRunning(original.PID))
	}
	state, err := manager.readState()
	if err != nil || state.PID != original.PID || !processIsRunning(original.PID) {
		t.Fatalf("original backend was lost: original PID=%d, record PID=%d, err=%v", original.PID, state.PID, err)
	}
}

func TestEnsureStartupRecordMatrix(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type startupCase struct {
		root, image       string
		busy, replacement bool
	}
	var matrix []startupCase
	for _, root := range []string{"alive", "gone", "reused"} {
		for _, image := range []string{"present", "changed", "missing"} {
			for _, busy := range []bool{false, true} {
				for _, replacement := range []bool{false, true} {
					matrix = append(matrix, startupCase{root, image, busy, replacement})
				}
			}
		}
	}
	for _, test := range matrix {
		name := fmt.Sprintf("%s/%s/busy=%t/replacement=%t", test.root, test.image, test.busy, test.replacement)
		t.Run(name, func(t *testing.T) {
			manager := isolatedStartupManager(t)
			manager.allowAlternatePort = true
			t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD", "1")
			t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER", "1")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			verified := test.root == "alive" && test.image == "present"
			oldPort := manager.config.SharedAppServerPort
			var listener net.Listener
			if test.busy && !verified {
				listener = newTestLoopbackListener(t)
				defer listener.Close()
				oldPort = listener.Addr().(*net.TCPAddr).Port
				manager.config.SharedAppServerPort = oldPort
				manager.endpoint = fmt.Sprintf("ws://127.0.0.1:%d", oldPort)
			}

			var original sharedServerState
			switch test.root {
			case "alive", "gone":
				if !verified || !test.busy {
					t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER_GATE", filepath.Join(manager.dataDir, "old-listener"))
				}
				if err := manager.start(executable); err != nil {
					t.Fatal(err)
				}
				original, err = manager.readState()
				if err != nil {
					t.Fatal(err)
				}
				record := sharedServerCleanupRecords.byPath[manager.cleanupRecordKey()]
				if test.root == "gone" {
					handle, err := openSharedServerProcess(original.PID, 0)
					if err != nil {
						t.Fatal(err)
					}
					defer windows.CloseHandle(handle)
					if err := terminateBackendJob(ctx, record.job); err != nil {
						t.Fatal(err)
					}
					_ = windows.CloseHandle(record.job)
					delete(sharedServerCleanupRecords.byPath, manager.cleanupRecordKey())
				} else {
					// Hold a separate handle to the fixture so the test can clean it up
					// even after startup replaces its unverified record.
					handle, err := openSharedServerProcess(original.PID, windows.PROCESS_TERMINATE)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						_ = windows.TerminateProcess(handle, 1)
						_ = windows.CloseHandle(handle)
					})
				}
				t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER_GATE", "")
			case "reused":
				original = ownedStateFixture(t, manager, executable, os.Getpid())
				original.StartedAt = time.Now().Add(-time.Hour).UTC()
			}
			switch test.image {
			case "changed":
				original.ExecutableHash = strings.Repeat("0", 64)
			case "missing":
				original.Executable = filepath.Join(manager.dataDir, "removed", "codex.exe")
			}
			if err := writeJSONAtomic(manager.statePath(), original); err != nil {
				t.Fatal(err)
			}
			if test.image != "present" {
				t.Cleanup(func() {
					// The record is intentionally unverified. Release the fixture's
					// old job handle if it was never superseded.
					key := manager.cleanupRecordKey()
					record := sharedServerCleanupRecords.byPath[key]
					if record.job != 0 && record.pid == original.PID {
						_ = windows.CloseHandle(record.job)
						delete(sharedServerCleanupRecords.byPath, key)
					}
				})
			}
			var replacement string
			if test.replacement {
				replacement = writeStartupReplacement(t, executable)
			}

			err := manager.Ensure(ctx)
			got, stateErr := manager.readState()
			if stateErr != nil {
				t.Fatal(stateErr)
			}
			switch {
			case verified && test.busy:
				if err != nil || got.PID != original.PID {
					t.Fatalf("ready original not adopted: pid=%d, err=%v", got.PID, err)
				}
			case test.replacement:
				if err != nil || got.PID == original.PID || got.Executable != replacement {
					t.Fatalf("replacement did not become ready: pid=%d, err=%v", got.PID, err)
				}
				if listener != nil && endpointPort(got.Endpoint) == oldPort {
					t.Fatal("replacement used the busy old port")
				}
			default:
				if !errors.Is(err, errSharedServerUnavailable) || got != original {
					t.Fatalf("failed startup changed the original record: pid=%d, err=%v", got.PID, err)
				}
			}
			if test.root == "alive" {
				wantAlive := !verified || test.busy || !test.replacement
				if processIsRunning(original.PID) != wantAlive {
					t.Fatalf("original process alive = %t, want %t", !wantAlive, wantAlive)
				}
			}
			if listener != nil {
				connection, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second)
				if err != nil {
					t.Fatalf("old listener unavailable: %v", err)
				}
				_ = connection.Close()
			}
		})
	}
}

func TestEnsureKeepsSlowBackendWhenReplacementCannotStart(t *testing.T) {
	manager := isolatedStartupManager(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD", "1")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER", "1")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER_GATE", filepath.Join(manager.dataDir, "old-listener"))
	if err := manager.start(executable); err != nil {
		t.Fatal(err)
	}
	original, err := manager.readState()
	if err != nil {
		t.Fatal(err)
	}
	writeStartupReplacement(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := manager.Ensure(ctx); !errors.Is(err, errSharedServerUnavailable) {
		t.Fatalf("expected an unavailable replacement, got %v", err)
	}
	got, err := manager.readState()
	if err != nil || got != original || !processIsRunning(original.PID) {
		t.Fatalf("original backend was lost: pid=%d, err=%v", got.PID, err)
	}
}

func TestEnsureKeepsOriginalWhileReplacementIsUnready(t *testing.T) {
	manager := isolatedStartupManager(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD", "1")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER", "1")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER_GATE", filepath.Join(manager.dataDir, "old-listener"))
	if err := manager.start(executable); err != nil {
		t.Fatal(err)
	}
	original, err := manager.readState()
	if err != nil {
		t.Fatal(err)
	}
	writeStartupReplacement(t, executable)
	launched := filepath.Join(manager.dataDir, "candidate-started")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LAUNCHED", launched)
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER_GATE", filepath.Join(manager.dataDir, "candidate-listener"))

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	done := make(chan struct{})
	var ensureErr error
	go func() {
		defer close(done)
		ensureErr = manager.Ensure(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var candidatePID int
	for candidatePID == 0 {
		select {
		case <-done:
			t.Fatalf("Ensure returned before the replacement was ready: %v", ensureErr)
		case <-ctx.Done():
			t.Fatal("replacement never started")
		case <-ticker.C:
			if data, err := os.ReadFile(launched); err == nil {
				candidatePID, _ = strconv.Atoi(string(data))
			}
		}
	}
	if got, err := manager.readState(); err != nil || got != original || !processIsRunning(original.PID) {
		t.Fatalf("original was replaced before readiness: pid=%d, err=%v", got.PID, err)
	}
	cancel()
	<-done
	if !errors.Is(ensureErr, context.Canceled) || processIsRunning(candidatePID) {
		t.Fatalf("cancelled startup did not clean up the candidate: %v", ensureErr)
	}
	if got, err := manager.readState(); err != nil || got != original || !processIsRunning(original.PID) {
		t.Fatalf("cancelled startup lost original: pid=%d, err=%v", got.PID, err)
	}
}

func TestEnsureUsesConfiguredPortWhenOldOwnershipBecomesUnverifiable(t *testing.T) {
	manager := isolatedStartupManager(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_CHILD", "1")
	t.Setenv("CODEX_AUTO_RETRY_OWNERSHIP_LISTENER", "1")
	if err := manager.start(executable); err != nil {
		t.Fatal(err)
	}
	old, err := manager.readState()
	if err != nil {
		t.Fatal(err)
	}
	handle, err := openSharedServerProcess(old.PID, windows.PROCESS_TERMINATE)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	defer windows.TerminateProcess(handle, 1)

	port := newTestLoopbackListener(t)
	configured := port.Addr().(*net.TCPAddr).Port
	_ = port.Close()
	if err := manager.updateConfiguredPort(configured); err != nil {
		t.Fatal(err)
	}
	writeStartupReplacement(t, executable)
	getProcessTimes := ownershipGetProcessTimes
	defer func() { ownershipGetProcessTimes = getProcessTimes }()
	oldQueries := 0
	ownershipGetProcessTimes = func(handle windows.Handle, created, exited, kernel, user *windows.Filetime) error {
		pid, _ := windows.GetProcessId(handle)
		if int(pid) == old.PID {
			oldQueries++
			if oldQueries > 1 {
				return windows.ERROR_ACCESS_DENIED
			}
		}
		return getProcessTimes(handle, created, exited, kernel, user)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := manager.Ensure(ctx); err != nil {
		t.Fatalf("unverified old endpoint blocked the configured port: %v", err)
	}
	state, err := manager.readState()
	if err != nil || endpointPort(state.Endpoint) != configured || state.PID == old.PID || !processIsRunning(old.PID) {
		t.Fatalf("startup did not preserve the unverified process and switch to the configured port: pid=%d, err=%v", state.PID, err)
	}
}

func writeStartupReplacement(t *testing.T, executable string) string {
	t.Helper()
	path := filepath.Join(os.Getenv("LOCALAPPDATA"), "OpenAI", "Codex", "bin", "codex.exe")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	image := []byte("invalid executable")
	if executable != "" {
		var err error
		image, err = os.ReadFile(executable)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, image, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}
