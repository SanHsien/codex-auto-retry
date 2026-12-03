//go:build windows

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

const (
	sharedServerLaunchMode            = "hidden_inherited_console_v1"
	sharedServerProcessStartTolerance = 15 * time.Second
	sharedServerStartupTimeout        = 12 * time.Second
)

var desktopRunningProbe = codexDesktopRunning

var (
	errSharedServerUnavailable       = errors.New("shared Codex app-server is unavailable")
	errSharedServerCleanupIncomplete = errors.New("shared Codex app-server cleanup incomplete")
	errSharedServerCleanupReadFailed = errors.New("cannot confirm shared Codex app-server cleanup record")
	errSharedServerOwnershipUnknown  = errors.New("shared Codex app-server ownership could not be verified")
	errSharedServerPortConflict      = errors.New("shared Codex app-server port is occupied")
	errSharedServerPortReserved      = errors.New("shared Codex app-server port is reserved by Windows")
	errSharedServerMigrationDeferred = errors.New("shared Codex app-server migration is waiting for Codex to close")
)

type sharedServerState struct {
	PID            int       `json:"pid"`
	Endpoint       string    `json:"endpoint"`
	CodexHome      string    `json:"codex_home"`
	Executable     string    `json:"executable"`
	ExecutableHash string    `json:"executable_hash"`
	MCPConfigHash  string    `json:"mcp_config_hash,omitempty"`
	Owner          string    `json:"owner"`
	Version        string    `json:"version"`
	StartedAt      time.Time `json:"started_at"`
	LaunchMode     string    `json:"launch_mode,omitempty"`
}

type sharedServerCleanupRecord struct {
	pid       int
	startedAt time.Time
	job       windows.Handle
	complete  bool
}

// Several managers can operate on the same data directory in one process.
var sharedServerCleanupRecords = struct {
	sync.Mutex
	byPath map[string]sharedServerCleanupRecord
}{byPath: make(map[string]sharedServerCleanupRecord)}

func (m *sharedServerManager) statePath() string {
	return filepath.Join(m.dataDir, "shared-server.json")
}

func (m *sharedServerManager) cleanupRecordKey() string {
	return strings.ToLower(m.statePath())
}

type sharedServerManager struct {
	config             Config
	dataDir            string
	logger             *safeLogger
	endpoint           string
	codexHome          string
	mu                 sync.Mutex
	migrationOnce      sync.Once
	desktopRunning     func() bool
	allowAlternatePort bool
}

// A running server survives a watchdog upgrade. Its plugin ownership is
// established by the durable owner marker, loopback endpoint, Codex home,
// executable hash, and live command line, rather than by the plugin version.
// This lets the new watchdog adopt its own old server instead of reporting a
// false port conflict during login.
func (m *sharedServerManager) sharedServerStateOwnedByPlugin(state sharedServerState) bool {
	return m.sharedServerStateOwnedForCleanup(state) &&
		endpointPort(state.Endpoint) == m.config.SharedAppServerPort
}

func (m *sharedServerManager) sharedServerStateOwnedForCleanup(state sharedServerState) bool {
	return sharedServerHasOwnerMarker(state) && state.ExecutableHash == cachedExecutableHash(state.Executable)
}

func sharedServerHasOwnerMarker(state sharedServerState) bool {
	return state.Owner == sharedServerOwner && strings.TrimSpace(state.Version) != "" &&
		validSharedServerEndpoint(state.Endpoint, endpointPort(state.Endpoint)) &&
		filepath.IsAbs(state.CodexHome) && state.Executable != "" && state.ExecutableHash != ""
}

func (m *sharedServerManager) adoptSharedServerState(state *sharedServerState) error {
	if state == nil || state.Version == appVersion {
		return nil
	}
	state.Version = appVersion
	return writeJSONAtomic(filepath.Join(m.dataDir, "shared-server.json"), state)
}

func newSharedServerManager(config Config, dataDir string, logger *safeLogger) *sharedServerManager {
	home, _ := os.UserHomeDir()
	codexHome := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	return &sharedServerManager{
		config:         config,
		dataDir:        dataDir,
		logger:         logger,
		endpoint:       fmt.Sprintf("ws://127.0.0.1:%d", config.SharedAppServerPort),
		codexHome:      expandPath(codexHome),
		desktopRunning: desktopRunningProbe,
	}
}

func (m *sharedServerManager) desktopIsRunning() bool {
	if m != nil && m.desktopRunning != nil {
		return m.desktopRunning()
	}
	return codexDesktopRunning()
}

func (m *sharedServerManager) Endpoint() string {
	return m.endpoint
}

func (m *sharedServerManager) SupportsHome(value string) bool {
	return strings.EqualFold(filepath.Clean(value), m.codexHome)
}

func (m *sharedServerManager) Ensure(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	sharedServerCleanupRecords.Lock()
	defer sharedServerCleanupRecords.Unlock()
	m.refreshConfiguredPort()
	_, desiredMCPConfigHash, err := loadCodexAppMCPOverride()
	if err != nil {
		return fmt.Errorf("%w: codex_app MCP configuration: %v", errSharedAppServerConfigInvalid, err)
	}
	// Prefer a verified backend even when the saved preference points to a
	// different port. After a watchdog restart it may still be starting.
	previous, stateErr := m.readState()
	verified := stateErr == nil && m.verifiedStartupBackend(ctx, previous)
	port := m.config.SharedAppServerPort
	if verified {
		oldPort := endpointPort(previous.Endpoint)
		if err := m.waitForSharedServer(ctx, previous); err == nil && m.verifiedStartupBackend(ctx, previous) {
			if err := m.updateConfiguredPort(oldPort); err != nil {
				return err
			}
			if err := m.adoptSharedServerState(&previous); err != nil {
				return fmt.Errorf("adopt shared app-server state: %w", err)
			}
			if m.sharedServerNeedsMigration(previous, desiredMCPConfigHash) {
				m.scheduleLaunchMigration()
			}
			return nil
		}
		verified = m.verifiedStartupBackend(ctx, previous)
		if verified {
			if m.desktopIsRunning() {
				return errSharedServerMigrationDeferred
			}
			port = oldPort
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkSharedServerPort(port); err != nil {
		if !errors.Is(err, errSharedServerPortConflict) && !errors.Is(err, errSharedServerPortReserved) {
			return err
		}
		if !m.allowAlternatePort {
			return err
		}
		alternate, selectErr := selectAvailableSharedServerPort(port)
		if selectErr != nil {
			return err
		}
		port = alternate
	}
	executable, err := findCodexExecutable()
	if err != nil {
		return fmt.Errorf("%w: %v", errSharedServerUnavailable, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	state, job, err := m.launch(executable, fmt.Sprintf("ws://127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("%w: %v", errSharedServerUnavailable, err)
	}
	abort := func(err error) error {
		return errors.Join(err, stopUnpublishedBackend(job))
	}
	if err := m.waitForSharedServer(ctx, state); err != nil {
		return abort(err)
	}
	if !m.verifiedStartupBackend(ctx, state) {
		return abort(errSharedServerUnavailable)
	}
	key := m.cleanupRecordKey()
	oldRecord := sharedServerCleanupRecords.byPath[key]
	oldPort := m.config.SharedAppServerPort
	if err := m.updateConfiguredPort(port); err != nil {
		return abort(err)
	}
	if err := m.publishBackend(state, job); err != nil {
		return abort(errors.Join(err, m.updateConfiguredPort(oldPort)))
	}
	if port != oldPort && m.logger != nil {
		m.logger.Printf("shared app-server selected alternate port=%d previous_port=%d", port, oldPort)
	}
	// Revalidate before retiring the original. Publishing first keeps the
	// ready replacement available even when the old process can't be stopped.
	if oldRecord.job != 0 {
		defer windows.CloseHandle(oldRecord.job)
	}
	if verified && m.verifiedStartupBackend(ctx, previous) {
		if oldRecord.pid != previous.PID || !oldRecord.startedAt.Equal(previous.StartedAt) {
			oldRecord = sharedServerCleanupRecord{}
		}
		if err := m.terminateRecordedBackend(ctx, previous, oldRecord); err != nil && m.logger != nil {
			m.logger.Printf("shared app-server original backend retained: %v", err)
		}
	}
	return nil
}

func (m *sharedServerManager) verifiedStartupBackend(ctx context.Context, state sharedServerState) bool {
	return m.SupportsHome(state.CodexHome) && m.sharedServerStateOwnedForCleanup(state) && m.ownsProcess(ctx, state)
}

func (m *sharedServerManager) waitForSharedServer(ctx context.Context, state sharedServerState) error {
	startupCtx, cancel := context.WithTimeout(ctx, sharedServerStartupTimeout)
	defer cancel()
	for startupCtx.Err() == nil {
		probeCtx, cancelProbe := context.WithTimeout(startupCtx, 2*time.Second)
		err := probeSharedServer(probeCtx, state.Endpoint)
		cancelProbe()
		if err == nil && sharedServerOwnsListener(endpointPort(state.Endpoint), state.PID) {
			return nil
		}
		select {
		case <-startupCtx.Done():
		case <-time.After(150 * time.Millisecond):
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return errSharedServerUnavailable
}

func (m *sharedServerManager) refreshConfiguredPort() {
	if m == nil || strings.TrimSpace(m.dataDir) == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(m.dataDir, "config.json"))
	if err != nil {
		return
	}
	var stored struct {
		SharedAppServerPort int `json:"shared_app_server_port"`
	}
	if json.Unmarshal(data, &stored) != nil || stored.SharedAppServerPort < 1024 || stored.SharedAppServerPort > 65535 ||
		stored.SharedAppServerPort == m.config.SharedAppServerPort {
		return
	}
	m.config.SharedAppServerPort = stored.SharedAppServerPort
	m.endpoint = fmt.Sprintf("ws://127.0.0.1:%d", stored.SharedAppServerPort)
}

// selectAvailableSharedServerPort chooses a loopback port without touching the
// process currently occupying the preferred one. The short deterministic scan
// keeps configuration stable across restarts while allowing an orphaned port
// from an older release to be bypassed safely.
func selectAvailableSharedServerPort(preferred int) (int, error) {
	if preferred < 1024 || preferred > 65535 {
		return 0, fmt.Errorf("invalid shared app-server port: %d", preferred)
	}
	for offset := 0; offset <= 256; offset++ {
		candidate := preferred + offset
		if candidate > 65535 {
			candidate = 1024 + (candidate - 65536)
		}
		if err := checkSharedServerPort(candidate); err == nil {
			return candidate, nil
		}
	}
	return 0, errors.New("no available loopback app-server port was found")
}

func (m *sharedServerManager) updateConfiguredPort(port int) error {
	if m == nil || port == m.config.SharedAppServerPort {
		return nil
	}
	configPath := filepath.Join(m.dataDir, "config.json")
	if _, err := updateConfigFile(configPath, func(config *Config) error {
		config.SharedAppServerPort = port
		return nil
	}); err != nil {
		return fmt.Errorf("save selected shared app-server port: %w", err)
	}
	m.config.SharedAppServerPort = port
	m.endpoint = fmt.Sprintf("ws://127.0.0.1:%d", port)
	return nil
}

func checkSharedServerPort(port int) error {
	address := fmt.Sprintf("127.0.0.1:%d", port)
	listener, err := net.Listen("tcp4", address)
	if err == nil {
		return listener.Close()
	}
	if isWindowsPortReservedError(err) {
		return fmt.Errorf("%w: port=%d", errSharedServerPortReserved, port)
	}
	if isWindowsPortOccupiedError(err) {
		return fmt.Errorf("%w: port=%d", errSharedServerPortConflict, port)
	}
	return fmt.Errorf("%w: %v", errSharedServerUnavailable, err)
}

func isWindowsPortReservedError(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) && errno == syscall.Errno(10013) {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "access permissions") || strings.Contains(message, "access is denied")
}

func isWindowsPortOccupiedError(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == syscall.Errno(10048)
}

func (m *sharedServerManager) scheduleLaunchMigration() {
	m.migrationOnce.Do(func() {
		if m.logger != nil {
			m.logger.Printf("shared app-server console migration scheduled")
		}
		go m.waitForDesktopExitAndMigrate()
	})
}

func (m *sharedServerManager) waitForDesktopExitAndMigrate() {
	for {
		if m.desktopIsRunning() {
			time.Sleep(250 * time.Millisecond)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err := m.migrateLegacyLaunch(ctx)
		cancel()
		if err == nil {
			if m.logger != nil {
				m.logger.Printf("shared app-server console migration completed")
			}
			return
		}
		if !errors.Is(err, errSharedServerMigrationDeferred) && m.logger != nil {
			m.logger.Printf("shared app-server console migration delayed category=server_migration")
		}
		time.Sleep(2 * time.Second)
	}
}

func (m *sharedServerManager) migrateLegacyLaunch(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	state, err := m.readState()
	if err != nil {
		return err
	}
	_, desiredMCPConfigHash, err := loadCodexAppMCPOverride()
	if err != nil {
		return fmt.Errorf("%w: %v", errSharedAppServerConfigInvalid, err)
	}
	if !m.sharedServerNeedsMigration(state, desiredMCPConfigHash) {
		return nil
	}
	if m.desktopIsRunning() {
		return errSharedServerMigrationDeferred
	}
	if !m.sharedServerStateOwnedForCleanup(state) ||
		!validSharedServerEndpoint(state.Endpoint, m.config.SharedAppServerPort) ||
		!m.SupportsHome(state.CodexHome) {
		return errSharedServerPortConflict
	}
	executable := state.Executable
	if info, statErr := os.Stat(executable); statErr != nil || info.IsDir() {
		executable, err = findCodexExecutable()
		if err != nil {
			return err
		}
	}
	hash := executableHash(executable)
	if hash == "" {
		return errors.New("Codex executable hash could not be verified")
	}
	if err := m.StopOwned(ctx); err != nil {
		return err
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		connection, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", m.config.SharedAppServerPort), 200*time.Millisecond)
		if dialErr != nil {
			break
		}
		_ = connection.Close()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	connection, dialErr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", m.config.SharedAppServerPort), 200*time.Millisecond)
	if dialErr == nil {
		_ = connection.Close()
		return errSharedServerPortConflict
	}
	return m.start(executable)
}

func (m *sharedServerManager) readState() (sharedServerState, error) {
	data, err := os.ReadFile(m.statePath())
	if err != nil {
		return sharedServerState{}, err
	}
	var state sharedServerState
	if err := json.Unmarshal(data, &state); err != nil {
		return sharedServerState{}, err
	}
	if state.PID <= 0 || state.Executable == "" || state.Endpoint == "" {
		return sharedServerState{}, errors.New("invalid shared app-server state")
	}
	return state, nil
}

var ownershipRequiredProcs = []*windows.LazyProc{
	modTransportKernel32.NewProc("OpenProcess"),
	modTransportKernel32.NewProc("QueryFullProcessImageNameW"),
	modTransportKernel32.NewProc("GetProcessTimes"),
	modTransportNTDLL.NewProc("NtQueryInformationProcess"),
}

var ownershipGetProcessTimes = windows.GetProcessTimes

func (m *sharedServerManager) ownsProcess(ctx context.Context, state sharedServerState) bool {
	if ctx.Err() != nil {
		return false
	}
	handle, err := openSharedServerProcess(state.PID, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	return sharedServerProcessMatches(ctx, handle, state)
}

func openSharedServerProcess(pid int, extraAccess uint32) (windows.Handle, error) {
	if pid <= 0 || uint64(pid) > uint64(^uint32(0)) {
		return 0, windows.ERROR_INVALID_PARAMETER
	}
	return windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE|extraAccess, false, uint32(pid))
}

func sharedServerProcessMatches(ctx context.Context, handle windows.Handle, state sharedServerState) bool {
	if ctx.Err() != nil || state.StartedAt.IsZero() || state.Executable == "" || state.Endpoint == "" {
		return false
	}
	for _, proc := range ownershipRequiredProcs {
		if proc.Find() != nil {
			return false
		}
	}
	var created, exited, kernel, user windows.Filetime
	// Windows does not define the exit timestamp of a running process.
	if err := ownershipGetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil ||
		created == (windows.Filetime{}) {
		return false
	}
	if !processCreationTimeMatches(state.StartedAt, time.Unix(0, created.Nanoseconds())) {
		return false
	}
	image := processImagePath(handle)
	if image == "" || !strings.EqualFold(filepath.Clean(image), filepath.Clean(state.Executable)) {
		return false
	}
	if !sharedServerCommandMatches(processCommandLine(handle), state.Endpoint) {
		return false
	}
	running, err := processHandleRunning(handle)
	return err == nil && running && ctx.Err() == nil
}

func sharedServerCommandMatches(commandLine, endpoint string) bool {
	args, err := windows.DecomposeCommandLine(commandLine)
	if err != nil || len(args) == 0 {
		return false
	}
	args = args[1:] // The executable image is checked separately by handle.
	base := sharedServerStartArguments(endpoint, "")
	if slices.Equal(args, base) {
		return true
	}
	if len(args) != len(base)+2 {
		return false
	}
	override := args[len(args)-3] // The optional -c value precedes --listen.
	return isGeneratedCodexAppMCPOverride(override) &&
		slices.Equal(args, sharedServerStartArguments(endpoint, override))
}

// processCreationTimeMatches closes the PID-reuse window. A state record from
// an older release may not contain StartedAt; treating that as unowned is
// deliberately conservative because an identical Codex executable and
// command line can be started independently by the user.
func processCreationTimeMatches(startedAt, created time.Time) bool {
	return !startedAt.IsZero() && !created.IsZero() &&
		!created.Before(startedAt.Add(-sharedServerProcessStartTolerance)) &&
		!created.After(startedAt.Add(sharedServerProcessStartTolerance))
}

func (m *sharedServerManager) probe(ctx context.Context) error {
	return probeSharedServer(ctx, m.endpoint)
}

func probeSharedServer(ctx context.Context, endpoint string) error {
	client, err := dialAppServerRPC(ctx, endpoint)
	if err != nil {
		return err
	}
	return client.Close()
}

// PrivateMemoryBytes is monitor-only. It verifies the durable ownership
// record and live command line before reading the Codex app-server's private
// bytes; it never terminates or reconfigures that process.
func (m *sharedServerManager) PrivateMemoryBytes(ctx context.Context) (uint64, error) {
	if m == nil {
		return 0, errSharedServerUnavailable
	}
	state, err := m.readState()
	if err != nil {
		return 0, err
	}
	if !m.sharedServerStateOwnedForCleanup(state) || !m.ownsProcess(ctx, state) {
		return 0, errSharedServerOwnershipUnknown
	}
	return processPrivateBytes(state.PID)
}

func (m *sharedServerManager) start(executable string) error {
	sharedServerCleanupRecords.Lock()
	defer sharedServerCleanupRecords.Unlock()
	if _, err := os.Lstat(m.statePath()); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: previous shared-server record is still present or unreadable", errSharedServerCleanupIncomplete)
	}
	state, job, err := m.launch(executable, m.endpoint)
	if err != nil {
		return err
	}
	if err := m.publishBackend(state, job); err != nil {
		return errors.Join(err, stopUnpublishedBackend(job))
	}
	return nil
}

func (m *sharedServerManager) launch(executable, endpoint string) (sharedServerState, windows.Handle, error) {
	if info, err := os.Stat(executable); err != nil || info.IsDir() {
		return sharedServerState{}, 0, errors.New("Codex executable is missing")
	}
	hash := executableHash(executable)
	if hash == "" {
		return sharedServerState{}, 0, errors.New("Codex executable hash could not be verified")
	}
	mcpOverride, mcpConfigHash, err := loadCodexAppMCPOverride()
	if err != nil {
		return sharedServerState{}, 0, fmt.Errorf("%w: %v", errSharedAppServerConfigInvalid, err)
	}
	command := exec.Command(executable, sharedServerStartArguments(endpoint, mcpOverride)...)
	command.Env = replaceEnvironmentValue(os.Environ(), "CODEX_HOME", m.codexHome)
	command.Stdin = nil
	devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return sharedServerState{}, 0, err
	}
	defer devNull.Close()
	command.Stdout = devNull
	command.Stderr = devNull
	command.SysProcAttr = hiddenInheritedConsoleAttributes()
	job, startedAt, err := startProcessInJob(command)
	if err != nil {
		return sharedServerState{}, 0, err
	}
	pid := command.Process.Pid
	state := sharedServerState{
		PID: pid, Endpoint: endpoint, CodexHome: m.codexHome,
		Executable: executable, Owner: sharedServerOwner, Version: appVersion,
		ExecutableHash: hash, MCPConfigHash: mcpConfigHash,
		StartedAt: startedAt, LaunchMode: sharedServerLaunchMode,
	}
	if err := command.Process.Release(); err != nil {
		return sharedServerState{}, 0, errors.Join(err, stopUnpublishedBackend(job))
	}
	return state, job, nil
}

func stopUnpublishedBackend(job windows.Handle) error {
	defer windows.CloseHandle(job)
	ctx, cancel := context.WithTimeout(context.Background(), stopOwnedTerminateTimeout)
	defer cancel()
	return terminateBackendJob(ctx, job)
}

// The caller holds sharedServerCleanupRecords while replacing a record.
func (m *sharedServerManager) publishBackend(state sharedServerState, job windows.Handle) error {
	if err := setBackendJobKillOnClose(job, false); err != nil {
		return err
	}
	if err := writeJSONAtomic(m.statePath(), state); err != nil {
		return err
	}
	sharedServerCleanupRecords.byPath[m.cleanupRecordKey()] = sharedServerCleanupRecord{
		pid: state.PID, startedAt: state.StartedAt, job: job,
	}
	if m.logger != nil {
		m.logger.Printf("shared app-server started pid=%d port=%d", state.PID, endpointPort(state.Endpoint))
	}
	return nil
}

// sharedServerStartArguments keeps the app-server command line in one place so
// its ordering can be tested without launching a second Codex process. The
// Desktop app uses the same global -c override after the app-server command.
func sharedServerStartArguments(endpoint, mcpOverride string) []string {
	arguments := []string{
		"-c", "features.code_mode_host=true",
		"app-server", "--analytics-default-enabled",
	}
	if strings.TrimSpace(mcpOverride) != "" {
		arguments = append(arguments, "-c", mcpOverride)
	}
	return append(arguments, "--listen", endpoint)
}

func (m *sharedServerManager) sharedServerNeedsMigration(state sharedServerState, desiredMCPConfigHash string) bool {
	return state.LaunchMode != sharedServerLaunchMode || state.MCPConfigHash != desiredMCPConfigHash
}

// executableHash always reads the whole file. Periodic checks use
// cachedExecutableHash, because codex.exe is about 400 MB.
func executableHash(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	return hashExecutableFile(file)
}

func hashFileContents(file *os.File) string {
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return ""
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func findCodexExecutable() (string, error) {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData != "" {
		root := filepath.Join(localAppData, "OpenAI", "Codex", "bin")
		var candidates []string
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && strings.EqualFold(entry.Name(), "codex.exe") {
				candidates = append(candidates, path)
			}
			return nil
		})
		sort.Slice(candidates, func(i, j int) bool {
			left, _ := os.Stat(candidates[i])
			right, _ := os.Stat(candidates[j])
			if left == nil || right == nil {
				return candidates[i] > candidates[j]
			}
			return left.ModTime().After(right.ModTime())
		})
		if len(candidates) > 0 {
			return candidates[0], nil
		}
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		root := filepath.Join(appData, "npm", "node_modules", "@openai", "codex")
		var candidate string
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if candidate == "" && err == nil && !entry.IsDir() && strings.EqualFold(entry.Name(), "codex.exe") {
				candidate = path
			}
			return nil
		})
		if candidate != "" {
			return candidate, nil
		}
	}
	return "", errors.New("Codex CLI executable was not found")
}

func replaceEnvironmentValue(environment []string, key, value string) []string {
	prefix := strings.ToLower(key) + "="
	result := make([]string, 0, len(environment)+1)
	for _, item := range environment {
		if strings.HasPrefix(strings.ToLower(item), prefix) {
			continue
		}
		result = append(result, item)
	}
	return append(result, key+"="+value)
}

func validSharedServerEndpoint(raw string, expectedPort int) bool {
	if expectedPort < 1024 || expectedPort > 65535 {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "ws" || parsed.User != nil || parsed.Path != "" {
		return false
	}
	return parsed.Hostname() == "127.0.0.1" && parsed.Port() == fmt.Sprint(expectedPort)
}
