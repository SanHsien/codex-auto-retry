package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type accountSwitchHooks struct {
	owned   func(context.Context, Config, bool) (func(net.Conn) error, error)
	confirm func(context.Context, string) (bool, error)
	open    func(string) error
}

var accountSwitchMutex sync.Mutex

func accountSwitchError(zh, en string) error { return errors.New(zh + " / " + en) }

func defaultAccountSwitchHooks(dataDir string) accountSwitchHooks {
	return accountSwitchHooks{
		owned: func(ctx context.Context, cfg Config, fresh bool) (func(net.Conn) error, error) {
			manager := newSharedServerManager(cfg, dataDir, nil)
			state, err := manager.accountOwnership(ctx, fresh)
			if err != nil {
				return nil, err
			}
			return func(conn net.Conn) error {
				current, err := manager.readState()
				if err != nil || current != state || !nativeAccountProcessOwned(ctx, state) ||
					!accountOwnsListener(state) || !accountConnectionOwned(state, conn) {
					return errSharedServerOwnershipUnknown
				}
				return ctx.Err()
			}, nil
		},
		confirm: confirmAccountSwitch,
		open:    openAccountAuthURL,
	}
}

// Tray events are direct user actions. MCP has no caller-controlled bypass.
func (m *managementService) switchAccountSessionFromTray(ctx context.Context, sid, aid string) (AccountSessionSwitchResult, error) {
	return m.runAccountSwitch(ctx, sid, aid, false)
}

func (m *managementService) accountRetriesIdle() error {
	// Do not use snapshot: it filters out retries for a stale/offline worker.
	// Missing, corrupt and null state all fail closed; loadState treats missing as empty.
	data, err := os.ReadFile(m.statePath)
	var state RuntimeState
	if err != nil || len(data) > maxRuntimeStateBytes || json.Unmarshal(data, &state) != nil || state.Version != 5 || state.Threads == nil {
		return accountSwitchError("無法讀取重試狀態，未切換", "Cannot read retry state; not switched")
	}
	for _, thread := range state.Threads {
		if thread.Pending != nil || thread.Awaiting != nil || thread.GoalStop != nil ||
			canReopenTransportRetry(thread, time.Now()) || (thread.Stopped != nil && (thread.Stopped.Reason == "codex_restart_required" || thread.Stopped.Reason == "shared_app_server_disabled")) {
			return accountSwitchError("仍有執行中或等待中的自動重試，未切換", "Automatic retries are active, awaiting or pending; not switched")
		}
	}
	entries, err := os.ReadDir(m.commandDir)
	_, statErr := os.Lstat(m.commandDir)
	if (err != nil && !os.IsNotExist(statErr)) || len(entries) != 0 {
		return accountSwitchError("仍有未處理指令或無法讀取佇列，未切換", "Unprocessed commands or unreadable queue; not switched")
	}
	status, err := os.ReadFile(m.statusPath)
	if !os.IsNotExist(err) {
		var signal struct {
			LastError string `json:"last_error"`
		}
		if err != nil || json.Unmarshal(status, &signal) != nil || signal.LastError == "state_write_deferred" {
			return accountSwitchError("重試狀態尚未儲存或無法驗證，未切換", "Retry state not saved or unverified; not switched")
		}
	}
	return nil
}

func (m *managementService) runAccountSwitch(ctx context.Context, sid, aid string, confirm bool) (AccountSessionSwitchResult, error) {
	fail := func(zh, en string) (AccountSessionSwitchResult, error) {
		return AccountSessionSwitchResult{}, accountSwitchError(zh, en)
	}
	if !accountSwitchMutex.TryLock() {
		return fail("另一個切換正在進行", "Another switch is in progress")
	}
	defer accountSwitchMutex.Unlock()
	lock, err := acquireInstanceLock(filepath.Join(m.dataDir, "account-switch.lock"))
	if err != nil {
		return fail("另一個切換正在進行，或無法取得鎖定", "Another switch is in progress or the switch lock is unavailable")
	}
	defer func() { _ = lock.Close() }()
	var cooldownArmed, keepCooldown bool
	cooldownPath := filepath.Join(m.dataDir, "account-dialog-cooldown.json")
	if confirm {
		if err := m.checkAccountDialogCooldown(time.Now()); err != nil {
			return AccountSessionSwitchResult{}, err
		}
		defer func() {
			if keepCooldown || ctx.Err() != nil {
				_ = writeJSONAtomic(cooldownPath, time.Now().UTC())
			} else if cooldownArmed {
				_ = os.Remove(cooldownPath)
			}
		}()
	}
	if err := ctx.Err(); err != nil {
		return fail("切換已取消", "Switch cancelled")
	}
	if err := m.accountRetriesIdle(); err != nil {
		return AccountSessionSwitchResult{}, err
	}
	before, err := loadOrCreateConfig(m.configPath)
	if err != nil {
		return fail("無法讀取設定，未切換", "Cannot read configuration; not switched")
	}
	list, err := m.listAccountSessions(ctx, true)
	if err != nil || !list.Available {
		return fail("共用後端未啟用或身分無法驗證，未切換", "Shared backend disabled or ownership unverified; not switched")
	}
	var target *accountWorkspaceChoice
	for _, choice := range flattenAccountWorkspaceChoices(list) {
		if choice.SessionID == sid && choice.AccountID == aid {
			c := choice
			target = &c
			break
		}
	}
	if target == nil {
		return fail("帳號與工作區不在目前清單，未切換", "Account and workspace pair is not in the current list; not switched")
	}
	if target.Active {
		return AccountSessionSwitchResult{AlreadyActive: true, Notice: "指定帳號與工作區已啟用 / The requested account and workspace are already active"}, nil
	}
	if confirm {
		if err := writeJSONAtomic(cooldownPath, time.Now().UTC()); err != nil {
			return fail("無法儲存確認冷卻狀態，未切換", "Cannot save confirmation cooldown; not switched")
		}
		cooldownArmed = true
		keepCooldown = true
		label := accountTargetLabel(*target)
		dialogCtx, cancel := context.WithTimeout(ctx, accountSwitchConfirmationTimeout)
		approved, dialogErr := m.accountHooks.confirm(dialogCtx, label)
		valid := dialogErr == nil && approved && dialogCtx.Err() == nil
		cancel()
		if !valid {
			return fail("未獲 Windows 確認，未切換", "Windows confirmation not granted; not switched")
		}
		keepCooldown = false
	}
	if ctx.Err() != nil {
		return fail("切換已取消，未切換", "Switch cancelled; not switched")
	}
	// Re-read configuration and retries after confirmation; never carry stale approval
	// across a changed endpoint or disabled shared mode.
	cfg, err := loadOrCreateConfig(m.configPath)
	if err != nil || !cfg.SharedAppServerEnabled || cfg.SharedAppServerPort != before.SharedAppServerPort {
		return fail("共用後端已停用或設定已變更，未切換", "Shared backend disabled or configuration changed; not switched")
	}
	if err := m.accountRetriesIdle(); err != nil {
		return AccountSessionSwitchResult{}, err
	}
	endpoint, err := sharedAppServerEndpoint(cfg.SharedAppServerPort)
	if err != nil {
		return fail("共用後端埠無效，未切換", "Invalid shared backend port; not switched")
	}
	callCtx, cancel := context.WithTimeout(ctx, accountListTimeout)
	defer cancel()
	verify, err := m.accountHooks.owned(callCtx, cfg, true)
	if err != nil {
		return fail("無法重新驗證共用後端身分，未切換", "Cannot revalidate shared backend ownership; not switched")
	}
	if callCtx.Err() != nil {
		return fail("切換已取消，未切換", "Switch cancelled; not switched")
	}
	// Hashing / process inspection can take time; minimize the remaining
	// scheduler race by reading retries once more immediately before dialing.
	if err := m.accountRetriesIdle(); err != nil {
		return AccountSessionSwitchResult{}, err
	}
	result, err := switchAccountSessionRPC(ctx, endpoint, sid, aid, accountSwitchRPCOptions{open: m.accountHooks.open, verify: verify, prepare: callCtx})
	if err != nil {
		keepCooldown = errors.Is(err, errAccountSwitchUnconfirmed)
		return AccountSessionSwitchResult{}, err
	}
	if result.LoginRequired {
		result.Notice = "請在瀏覽器完成登入，再於 Codex 確認工作區 / Complete browser sign-in, then check the workspace in Codex"
	} else if result.Switched {
		result.Notice = "已切換 Codex 帳號與工作區 / Switched Codex account and workspace"
	} else {
		return AccountSessionSwitchResult{}, errAccountSwitchUnconfirmed
	}
	return result, nil
}

// Called only while holding account-switch.lock. Contains no identity data.
func (m *managementService) checkAccountDialogCooldown(now time.Time) error {
	path := filepath.Join(m.dataDir, "account-dialog-cooldown.json")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	var last time.Time
	if err != nil {
		return accountSwitchError("無法讀取確認冷卻狀態，未切換", "Cannot read confirmation cooldown; not switched")
	}
	if json.Unmarshal(data, &last) != nil || last.IsZero() || last.After(now) {
		// Repair corrupt/future data to a fresh denial window, never approve now.
		_ = writeJSONAtomic(path, now.UTC())
		return accountSwitchError("確認冷卻狀態無效，請稍後重試", "Invalid confirmation cooldown; try again later")
	}
	if now.Sub(last) < time.Minute {
		return accountSwitchError("確認已取消，請等候 60 秒後重試", "Confirmation cancelled; wait 60 seconds before retrying")
	}
	return nil
}
