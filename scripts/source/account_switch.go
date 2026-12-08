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
	open    func(context.Context, string) error
	timeout time.Duration
}

var accountSwitchMutex sync.Mutex

func accountSwitchError(zh, en string) error { return errors.New(zh + " / " + en) }

const accountBackendRestartReason = "shared_backend_restart_required"

var errAccountBackendRestartRequired = accountSwitchError(
	"升級後須重啟共用後端一次才能切換帳號。請完全關閉 Codex Desktop，從系統匣選單選擇「開啟設定」，先關閉共用後端模式，確認關閉後再啟用，最後透過安全啟動入口重新開啟 Codex。",
	"Account switching needs a one-time shared backend restart after upgrading. Close Codex Desktop completely, choose \"Open settings\" from the system tray menu, turn shared backend mode off, wait for it to stop, then turn it back on. Reopen Codex with the safe launcher.",
)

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
				if err != nil || current != state || !nativeAccountProcessOwned(context.WithoutCancel(ctx), state) ||
					!accountOwnsListener(state) || !accountConnectionOwned(state, conn) {
					return errSharedServerOwnershipUnknown
				}
				return nil
			}, nil
		},
		confirm: confirmAccountSwitch,
		open:    startAccountAuthBrowser,
	}
}

func (m *managementService) switchAccountSessionFromTray(ctx context.Context, sid, aid string) (AccountSessionSwitchResult, error) {
	return m.switchAccountSession(ctx, sid, aid)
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

func (m *managementService) runAccountSwitch(ctx context.Context, matches func(accountWorkspaceChoice) bool, validateList func(AccountSessionListResult) bool) (AccountSessionSwitchResult, error) {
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
	if err := m.checkAccountDialogCooldown(time.Now()); err != nil {
		return AccountSessionSwitchResult{}, err
	}
	defer func() {
		if cooldownArmed {
			if keepCooldown || ctx.Err() != nil {
				_ = writeJSONAtomic(cooldownPath, time.Now().UTC())
			} else {
				_ = os.Remove(cooldownPath)
			}
		}
	}()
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
	if !before.SharedAppServerEnabled {
		return fail("共用後端未啟用，未切換", "Shared backend disabled; not switched")
	}
	endpoint, err := sharedAppServerEndpoint(before.SharedAppServerPort)
	if err != nil {
		return fail("共用後端連接埠無效，未切換", "Invalid shared backend port; not switched")
	}
	listCtx, stopList := context.WithTimeout(ctx, accountListTimeout)
	approvedBackend, err := m.accountHooks.owned(listCtx, before, false)
	if err != nil {
		stopList()
		if errors.Is(err, errAccountBackendRestartRequired) {
			return AccountSessionSwitchResult{}, errAccountBackendRestartRequired
		}
		return fail("無法驗證共用後端的歸屬，未切換", "Cannot verify shared backend ownership; not switched")
	}
	list, err := listAccountSessionsRPC(listCtx, endpoint, true, approvedBackend)
	stopList()
	if err == nil {
		list, err = prepareAccountTargets(list)
	}
	if validateList != nil && !validateList(list) {
		return AccountSessionSwitchResult{}, errAccountTargetExpired
	}
	if err != nil || !list.Available {
		return fail("共用後端未啟用或身分無法驗證，未切換", "Shared backend disabled or ownership unverified; not switched")
	}
	var target *accountWorkspaceChoice
	for _, choice := range flattenAccountWorkspaceChoices(list) {
		if matches(choice) {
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
	if err := writeJSONAtomic(cooldownPath, time.Now().UTC()); err != nil {
		return fail("無法儲存確認冷卻狀態，未切換", "Cannot save confirmation cooldown; not switched")
	}
	cooldownArmed = true
	keepCooldown = true
	label := accountTargetLabel(*target)
	dialogCtx, cancelDialog := context.WithTimeout(ctx, accountSwitchConfirmationTimeout)
	approved, dialogErr := m.accountHooks.confirm(dialogCtx, label)
	valid := dialogErr == nil && approved && dialogCtx.Err() == nil
	cancelDialog()
	if !valid {
		return fail("未獲 Windows 確認，未切換", "Windows confirmation not granted; not switched")
	}
	keepCooldown = false
	if ctx.Err() != nil {
		return fail("切換已取消，未切換", "Switch cancelled; not switched")
	}
	// Re-read configuration and retries after confirmation; never carry stale approval
	// across a changed endpoint or disabled shared mode.
	cfg, err := loadOrCreateConfig(m.configPath)
	if err != nil || !cfg.SharedAppServerEnabled || cfg.SharedAppServerPort != before.SharedAppServerPort {
		return fail("共用後端已停用或設定已變更，未切換", "Shared backend disabled or configuration changed; not switched")
	}
	callCtx, cancel := context.WithTimeout(ctx, accountListTimeout)
	defer cancel()
	freshBackend, err := m.accountHooks.owned(callCtx, cfg, true)
	if err != nil {
		if errors.Is(err, errAccountBackendRestartRequired) {
			return AccountSessionSwitchResult{}, errAccountBackendRestartRequired
		}
		return fail("無法重新驗證共用後端的歸屬，未切換", "Cannot revalidate shared backend ownership; not switched")
	}
	verify := func(conn net.Conn) error {
		for _, verify := range []func(net.Conn) error{approvedBackend, freshBackend} {
			if verify != nil {
				if err := verify(conn); err != nil {
					return err
				}
			}
		}
		return nil
	}

	retryLock, err := acquireAccountRetryLock(m.dataDir, true)
	if err != nil {
		return fail("重試或指令仍在執行，未切換", "Retry or command activity in progress; not switched")
	}
	defer retryLock.Close()
	if err := m.accountRetriesIdle(); err != nil {
		return AccountSessionSwitchResult{}, err
	}
	var attempt accountSwitchStatus
	result, err := switchAccountSessionRPC(ctx, endpoint, target.SessionID, target.AccountID, accountSwitchRPCOptions{
		open: m.accountHooks.open, verify: verify, prepare: callCtx, timeout: m.accountHooks.timeout,
		check: func(client *appServerRPCClient) error {
			return checkApprovedAccountTarget(callCtx, client, *target, validateList)
		},
		record: func(deadline time.Time) error {
			if validateList != nil && !validateList(list) {
				return errAccountTargetExpired
			}
			now := time.Now().UTC()
			pending := accountSwitchStatus{Outcome: "unknown", UpdatedAt: &now, Deadline: &deadline}
			if err := writeAccountSwitchStatus(m.accountSwitchStatusPath(), pending); err != nil {
				return err
			}
			attempt = pending
			return nil
		},
	})
	if attempt.UpdatedAt != nil {
		outcome := "unknown"
		switch {
		case errors.Is(err, errAccountSwitchNotSent):
			outcome = "not_sent"
		case errors.Is(err, errAccountLoginCancelled):
			outcome = "login_cancelled"
		case errors.Is(err, errAccountLoginFailed):
			outcome = "login_failed"
		case err == nil && result.Switched:
			outcome = "switched"
		}
		if outcome != "unknown" {
			attempt.Outcome, attempt.Deadline = outcome, nil
		}
		if saveErr := writeAccountSwitchStatus(m.accountSwitchStatusPath(), attempt); saveErr != nil {
			return fail("無法保存切換結果，請在 Codex 確認結果", "Could not save switch outcome; check in Codex")
		}
	}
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

// Check the same target and label on the socket that will send the switch.
// Re-list with the same refreshWorkspaceMetadata=true used for the approved
// list: without it Codex omits workspace names and non-selected workspaces,
// so the comparison could never match (live failure 2026-12-08).
func checkApprovedAccountTarget(ctx context.Context, client *appServerRPCClient, target accountWorkspaceChoice, validateList func(AccountSessionListResult) bool) error {
	var raw rawAccountSessionListResponse
	if err := client.Call(ctx, "accountSession/list", map[string]any{"refreshWorkspaceMetadata": true}, &raw); err != nil {
		return errAccountSwitchNotSent
	}
	list, err := prepareAccountTargets(decodeAccountSessionList(raw))
	if validateList != nil && !validateList(list) {
		return errAccountTargetExpired
	}
	if err != nil {
		return errAccountSwitchNotSent
	}
	for _, choice := range flattenAccountWorkspaceChoices(list) {
		if choice == target {
			return requireIdleAccountBackend(ctx, client)
		}
	}
	return accountSwitchError("已核准的切換目標已變更，未切換", "Approved target changed; not switched")
}

func requireIdleAccountBackend(ctx context.Context, client *appServerRPCClient) error {
	unverified := accountSwitchError("無法確認 Codex 沒有執行中的工作，未切換", "Cannot verify Codex has no active turns; not switched")
	params := map[string]any{"limit": 100}
	seen := map[string]bool{}
	for {
		var page struct {
			Data       []string `json:"data"`
			NextCursor string   `json:"nextCursor"`
		}
		if err := client.Call(ctx, "thread/loaded/list", params, &page); err != nil || page.Data == nil {
			return unverified
		}
		for _, id := range page.Data {
			thread, err := readAppThread(ctx, client, id)
			if err != nil || id == "" || thread.Thread == nil || thread.Thread.ID != id {
				return unverified
			}
			switch thread.Thread.Status.Type {
			case "active":
				return accountSwitchError("Codex 有執行中的工作，未切換", "A Codex turn is active; not switched")
			case "idle", "systemError", "notLoaded":
			default:
				return unverified
			}
		}
		if page.NextCursor == "" {
			return nil
		}
		if seen[page.NextCursor] {
			return unverified
		}
		seen[page.NextCursor] = true
		params["cursor"] = page.NextCursor
	}
}
