//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const accountSwitchConfirmationTimeout = 30 * time.Second

var accountInteractiveDesktop = hasAccountInteractiveDesktop
var accountNativeDialog = accountMessageBox
var accountProcessOwned = func(ctx context.Context, m *sharedServerManager, state sharedServerState) bool {
	return nativeAccountProcessOwned(ctx, state)
}
var accountListenerOwned = accountOwnsListener

// Unlike ValidateOwned this never adopts state, probes, changes environment,
// or starts/stops anything. Frequent lists use R-24's cached file identity/hash.
func (m *sharedServerManager) accountOwnership(ctx context.Context, fresh bool) (sharedServerState, error) {
	state, err := m.readState()
	if err != nil {
		return sharedServerState{}, err
	}
	if state.Owner != sharedServerOwner || state.Version == "" || !filepath.IsAbs(state.CodexHome) || !filepath.IsAbs(state.Executable) || !validSharedServerEndpoint(state.Endpoint, m.config.SharedAppServerPort) || !m.SupportsHome(state.CodexHome) {
		return sharedServerState{}, errSharedServerOwnershipUnknown
	}
	if state.ProcessCreationTime == 0 {
		return sharedServerState{}, errAccountBackendRestartRequired
	}
	if state.ExecutableHash == "" || accountExecutableHash(ctx, state.Executable, fresh) != state.ExecutableHash || !accountProcessOwned(ctx, m, state) || !accountListenerOwned(state) {
		return sharedServerState{}, errSharedServerOwnershipUnknown
	}
	return state, ctx.Err()
}

// A matching command line alone does not prove who owns the listening socket.
func accountOwnsListener(state sharedServerState) bool {
	port := endpointPort(state.Endpoint)
	v4 := accountTCPTable(windows.AF_INET)
	return accountListenerTableOwned(v4, state.PID, port) &&
		accountIPv6ListenersUncontested(accountTCPTable(windows.AF_INET6), state.PID, port)
}

func accountTCPTable(family int) []byte {
	if procGetExtendedTCPTable.Find() != nil {
		return nil
	}
	size := uint32(65536)
	for attempt := 0; attempt < 3 && size >= 4; attempt++ {
		table := make([]byte, size)
		result, _, _ := procGetExtendedTCPTable.Call(uintptr(unsafe.Pointer(&table[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), tcpTableOwnerPIDAll, 0)
		if result == 0 {
			return table
		}
		if result != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil
		}
	}
	return nil
}

func accountIPv6ListenersUncontested(table []byte, pid, port int) bool {
	const rowSize = 56 // MIB_TCP6ROW_OWNER_PID
	if len(table) < 4 || pid <= 0 || port <= 0 {
		return false
	}
	count := int(binary.LittleEndian.Uint32(table))
	if count > (len(table)-4)/rowSize {
		return false
	}
	for i := 0; i < count; i++ {
		row := table[4+i*rowSize:]
		if binary.LittleEndian.Uint32(row[48:]) == 2 && int(row[20])<<8|int(row[21]) == port && int(binary.LittleEndian.Uint32(row[52:])) != pid {
			return false
		}
	}
	return true
}

func accountListenerTableOwned(table []byte, pid, port int) bool {
	if len(table) < 4 || pid <= 0 || port <= 0 {
		return false
	}
	count := int(binary.LittleEndian.Uint32(table))
	if count > (len(table)-4)/tcpRowOwnerPIDSize {
		return false
	}
	found := false
	for i := 0; i < count; i++ {
		row := table[4+i*tcpRowOwnerPIDSize:]
		if binary.LittleEndian.Uint32(row) != 2 || int(row[8])<<8|int(row[9]) != port {
			continue
		}
		if int(binary.LittleEndian.Uint32(row[20:])) != pid {
			return false
		}
		if row[4] == 127 && row[5] == 0 && row[6] == 0 && row[7] == 1 {
			found = true
		}
	}
	return found
}

func hasAccountInteractiveDesktop() bool {
	user32 := windows.NewLazySystemDLL("user32.dll")
	threadDesktop := user32.NewProc("GetThreadDesktop")
	info := user32.NewProc("GetUserObjectInformationW")
	if threadDesktop.Find() != nil || info.Find() != nil {
		return false
	}
	desktop, _, _ := threadDesktop.Call(uintptr(windows.GetCurrentThreadId()))
	if desktop == 0 {
		return false
	}
	// GetThreadDesktop returns a borrowed handle. Do not close it.

	var receivesInput uint32
	var needed uint32
	ok, _, _ := info.Call(desktop, 6, uintptr(unsafe.Pointer(&receivesInput)), unsafe.Sizeof(receivesInput), uintptr(unsafe.Pointer(&needed))) // UOI_IO
	return ok != 0 && receivesInput != 0
}

func confirmAccountSwitch(ctx context.Context, label string) (bool, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if !accountInteractiveDesktop() {
		return false, errors.New("no interactive desktop")
	}
	timeout := accountSwitchConfirmationTimeout
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < timeout {
		timeout = time.Until(deadline)
	}
	if timeout < time.Millisecond {
		return false, context.DeadlineExceeded
	}
	message := fmt.Sprintf("切換 Codex 帳號與工作區？\n%[1]s\n後續工作將使用此身分、計費與資料邊界。按取消不會切換。\n\nSwitch Codex account and workspace?\n%[1]s\nLater work will use this identity, billing and data boundary. Cancel means no switch.", label)
	approved, err := accountNativeDialog(message, timeout)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return approved, err
}

func accountMessageBox(message string, timeout time.Duration) (bool, error) {
	title, err := windows.UTF16PtrFromString("確認切換 / Confirm switch — Codex Auto Retry")
	if err != nil {
		return false, err
	}
	body, err := windows.UTF16PtrFromString(message)
	if err != nil {
		return false, err
	}
	proc := windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxTimeoutW")
	if err := proc.Find(); err != nil {
		return false, err
	}
	result, _, _ := proc.Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), accountConfirmationFlags(), 0, uintptr(timeout.Milliseconds()))
	return accountConfirmationResult(result)
}

func accountConfirmationFlags() uintptr { return 0x1 | 0x100 | 0x30 | 0x40000 } // OK/Cancel, default Cancel, warning, TOPMOST.
func accountConfirmationResult(result uintptr) (bool, error) {
	if result == 0 {
		return false, errors.New("native confirmation failed")
	}
	return result == 1, nil // IDOK only. Timeout, Yes, No and every unknown result deny.
}

func openAccountAuthURL(raw string) error {
	if !isSafeExternalAuthURL(raw) {
		return errors.New("unsafe auth URL")
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, err := windows.UTF16PtrFromString(raw)
	if err != nil {
		return errors.New("cannot open sign-in page")
	}
	proc := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteW")
	if proc.Find() != nil {
		return errors.New("cannot open sign-in page")
	}
	result, _, _ := proc.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, 1)
	if result <= 32 {
		return errors.New("cannot open sign-in page")
	}
	return nil
}

// Account-only reader. All identity fields come from this one handle, never
// separate PID lookups. Shared termination/recovery checks remain unchanged.
func nativeAccountProcessOwned(ctx context.Context, state sharedServerState) bool {
	if ctx.Err() != nil || state.PID <= 0 {
		return false
	}
	for _, p := range []*windows.LazyProc{
		modTransportKernel32.NewProc("OpenProcess"), modTransportKernel32.NewProc("QueryFullProcessImageNameW"),
		modTransportKernel32.NewProc("GetProcessTimes"), modTransportNTDLL.NewProc("NtQueryInformationProcess"),
	} {
		if p.Find() != nil {
			return false
		}
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(state.PID))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	path := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(path))
	if windows.QueryFullProcessImageName(h, 0, &path[0], &size) != nil || size == 0 {
		return false
	}
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return false
	}
	command := processCommandLine(h)
	args, err := windows.DecomposeCommandLine(command)
	if err != nil || !accountAppServerArguments(args, state.Endpoint) {
		return false
	}
	return ctx.Err() == nil &&
		strings.EqualFold(filepath.Clean(windows.UTF16ToString(path[:size])), filepath.Clean(state.Executable)) &&
		state.ProcessCreationTime != 0 && state.ProcessCreationTime == accountFiletime(created)
}

// Only call this while retaining the os.Process handle returned by Start.
func startedAccountProcessCreationTime(pid int) (uint64, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return accountFiletime(created), nil
}

func accountFiletime(value windows.Filetime) uint64 {
	return uint64(value.HighDateTime)<<32 | uint64(value.LowDateTime)
}

func accountAppServerArguments(args []string, endpoint string) bool {
	// The plugin places a global -c override before the subcommand.
	i := 1
	for i+1 < len(args) && args[i] == "-c" && !strings.HasPrefix(args[i+1], "-") {
		i += 2
	}
	if i >= len(args) || args[i] != "app-server" {
		return false
	}
	listens := 0
	for i++; i < len(args); i++ {
		switch {
		case args[i] == "--analytics-default-enabled":
		case args[i] == "-c":
			i++
			if i >= len(args) || strings.HasPrefix(args[i], "-") {
				return false
			}
		case args[i] == "--listen":
			i++
			if i >= len(args) || args[i] != endpoint {
				return false
			}
			listens++
		case args[i] == "--listen="+endpoint:
			listens++
		default:
			return false
		}
	}
	return listens == 1
}

func accountConnectionOwned(state sharedServerState, conn net.Conn) bool {
	local, ok := conn.LocalAddr().(*net.TCPAddr)
	if !ok || !local.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		return false
	}
	remote, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok || !remote.IP.Equal(net.IPv4(127, 0, 0, 1)) || remote.Port != endpointPort(state.Endpoint) {
		return false
	}
	return accountServerConnectionTableOwned(accountTCPTable(windows.AF_INET), state.PID, remote.Port, local.Port)
}

func accountServerConnectionTableOwned(table []byte, pid, serverPort, clientPort int) bool {
	if len(table) < 4 {
		return false
	}
	count := int(binary.LittleEndian.Uint32(table))
	if count > (len(table)-4)/tcpRowOwnerPIDSize {
		return false
	}
	found := false
	for i := 0; i < count; i++ {
		r := table[4+i*tcpRowOwnerPIDSize:]
		if binary.LittleEndian.Uint32(r) != mibTCPStateEstablished || int(r[8])<<8|int(r[9]) != serverPort || int(r[16])<<8|int(r[17]) != clientPort {
			continue
		}
		if r[4] != 127 || r[5] != 0 || r[6] != 0 || r[7] != 1 || r[12] != 127 || r[13] != 0 || r[14] != 0 || r[15] != 1 {
			continue
		}
		if int(binary.LittleEndian.Uint32(r[20:])) != pid {
			return false
		}
		found = true
	}
	return found
}
