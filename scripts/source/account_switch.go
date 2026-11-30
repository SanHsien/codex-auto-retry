package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type accountSwitchHooks struct {
	owned   func(context.Context, Config, bool) error
	confirm func(context.Context, string) (bool, error)
	open    func(string) error
}

var accountSwitchMutex sync.Mutex

func accountSwitchError(zh, en string) error { return errors.New(zh + " / " + en) }

func defaultAccountSwitchHooks(dataDir string) accountSwitchHooks {
	return accountSwitchHooks{
		owned: func(ctx context.Context, cfg Config, fresh bool) error {
			return newSharedServerManager(cfg, dataDir, nil).validateAccountOwnership(ctx, fresh)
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
		if thread.Pending != nil || thread.Awaiting != nil || thread.GoalStop != nil {
			return accountSwitchError("仍有執行中或等待中的自動重試，未切換", "Automatic retries are active, awaiting or pending; not switched")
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
	if confirm {
		identity := safeAccountLabel(target.Email)
		if identity == "" {
			identity = safeAccountLabel(target.DisplayName)
		}
		if identity == "" {
			identity = safeAccountLabel(target.SessionID)
		}
		workspace := safeAccountLabel(target.Name)
		if workspace == "" {
			workspace = safeAccountLabel(target.Kind + " " + target.AccountID)
		}
		if identity == "" || workspace == "" {
			return fail("目標身分無法辨識，未切換", "Target identity is unreadable; not switched")
		}
		label := identity + " | " + workspace
		dialogCtx, cancel := context.WithTimeout(ctx, accountSwitchConfirmationTimeout)
		approved, dialogErr := m.accountHooks.confirm(dialogCtx, label)
		valid := dialogErr == nil && approved && dialogCtx.Err() == nil
		cancel()
		if !valid {
			return fail("未獲 Windows 確認，未切換", "Windows confirmation not granted; not switched")
		}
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
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := m.accountHooks.owned(callCtx, cfg, true); err != nil {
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
	result, err := switchAccountSessionRPC(callCtx, endpoint, sid, aid)
	if err != nil {
		return fail("無法確認切換結果，請在 Codex 檢查", "Switch outcome unconfirmed; check in Codex")
	}
	if result.LoginRequired {
		// Defense in depth: no unsafe URL can escape this service boundary.
		if !isSafeExternalAuthURL(result.AuthURL) {
			return fail("登入網址不安全，請在 Codex 檢查", "Unsafe sign-in URL; check in Codex")
		}
		if ctx.Err() != nil {
			return fail("切換已取消，請在 Codex 檢查", "Switch cancelled; check in Codex")
		}
		if err := m.accountHooks.open(result.AuthURL); err != nil {
			return fail("無法開啟登入頁，請在 Codex 檢查", "Cannot open sign-in page; check in Codex")
		}
		result.Notice = "請在瀏覽器完成登入，再於 Codex 確認工作區 / Complete browser sign-in, then check the workspace in Codex"
	} else if result.Switched {
		result.Notice = "已切換 Codex 帳號與工作區 / Switched Codex account and workspace"
	} else {
		result.Notice = "切換結果未確認，請在 Codex 檢查 / Switch outcome unconfirmed; check in Codex"
	}
	// Do not pass browser credentials to any caller, including MCP text content.
	result.AuthURL = ""
	result.LoginID = ""
	return result, nil
}
