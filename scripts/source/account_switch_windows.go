//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const accountSwitchConfirmationTimeout = 30 * time.Second

var accountInteractiveDesktop = hasAccountInteractiveDesktop
var accountNativeDialog = accountMessageBox
var accountProcessOwned = func(ctx context.Context, m *sharedServerManager, state sharedServerState) bool {
	return m.ownsProcess(ctx, state)
}
var accountListenerOwned = accountOwnsListener

// Unlike ValidateOwned this never adopts state, probes, changes environment,
// or starts/stops anything. Frequent lists use R-24's cached file identity/hash.
func (m *sharedServerManager) validateAccountOwnership(ctx context.Context, fresh bool) error {
	state, err := m.readState()
	if err != nil {
		return err
	}
	if state.Owner != sharedServerOwner || state.Version == "" || !filepath.IsAbs(state.CodexHome) || !filepath.IsAbs(state.Executable) || !validSharedServerEndpoint(state.Endpoint, m.config.SharedAppServerPort) || !m.SupportsHome(state.CodexHome) {
		return errSharedServerOwnershipUnknown
	}
	hash := cachedExecutableHash
	if fresh {
		hash = executableHash
	}
	if state.ExecutableHash == "" || hash(state.Executable) != state.ExecutableHash || !accountProcessOwned(ctx, m, state) || !accountListenerOwned(state) {
		return errSharedServerOwnershipUnknown
	}
	return ctx.Err()
}

// A matching command line alone does not prove who owns the listening socket.
func accountOwnsListener(state sharedServerState) bool {
	if procGetExtendedTCPTable.Find() != nil {
		return false
	}
	var size uint32
	for attempt := 0; attempt < 3; attempt++ {
		table := make([]byte, size)
		var ptr uintptr
		if len(table) > 0 {
			ptr = uintptr(unsafe.Pointer(&table[0]))
		}
		result, _, _ := procGetExtendedTCPTable.Call(ptr, uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPIDAll, 0)
		if result == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if result != 0 {
			return false
		}
		return accountListenerTableOwned(table, state.PID, endpointPort(state.Endpoint))
	}
	return false
}

func accountListenerTableOwned(table []byte, pid, port int) bool {
	if len(table) < 4 || pid <= 0 || port <= 0 {
		return false
	}
	count := int(binary.LittleEndian.Uint32(table))
	if count > (len(table)-4)/tcpRowOwnerPIDSize {
		return false
	}
	for i := 0; i < count; i++ {
		row := table[4+i*tcpRowOwnerPIDSize:]
		if binary.LittleEndian.Uint32(row) == 2 && row[4] == 127 && row[5] == 0 && row[6] == 0 && row[7] == 1 && int(row[8])<<8|int(row[9]) == port && int(binary.LittleEndian.Uint32(row[20:])) == pid {
			return true
		}
	}
	return false
}

func hasAccountInteractiveDesktop() bool {
	user32 := windows.NewLazySystemDLL("user32.dll")
	open := user32.NewProc("OpenInputDesktop")
	closeDesktop := user32.NewProc("CloseDesktop")
	info := user32.NewProc("GetUserObjectInformationW")
	if open.Find() != nil || closeDesktop.Find() != nil || info.Find() != nil {
		return false
	}
	desktop, _, _ := open.Call(0, 0, 1) // DESKTOP_READOBJECTS, no desktop switching
	if desktop == 0 {
		return false
	}
	defer closeDesktop.Call(desktop)
	var receivesInput uint32
	var needed uint32
	ok, _, _ := info.Call(desktop, 6, uintptr(unsafe.Pointer(&receivesInput)), unsafe.Sizeof(receivesInput), uintptr(unsafe.Pointer(&needed))) // UOI_IO
	return ok != 0 && receivesInput != 0
}

func confirmAccountSwitch(ctx context.Context, label string) (bool, error) {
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
	message := fmt.Sprintf("切換 Codex 帳號與工作區？\n目標帳號 | 工作區：%[1]s\n後續工作將使用此身分、計費與資料邊界。\n\nSwitch Codex account and workspace?\nTarget account | workspace: %[1]s\nLater work will use this identity, billing and data boundary.", label)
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
	// YES/NO/CANCEL, default button 2 (No), foreground. Native timeout destroys
	// the dialog before returning. No unbounded fallback or detached goroutine.
	result, _, _ := proc.Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), 0x3|0x100|0x30|0x10000, 0, uintptr(timeout.Milliseconds()))
	if result == 0 {
		return false, errors.New("native confirmation failed")
	}
	return result == 6, nil // only IDYES, never timeout (32000), No or Cancel
}

func openAccountAuthURL(raw string) error {
	if !isSafeExternalAuthURL(raw) {
		return errors.New("unsafe auth URL")
	}
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", raw)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
