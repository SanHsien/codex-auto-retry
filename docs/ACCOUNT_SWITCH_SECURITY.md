# 帳號切換安全邊界 / Account switch security boundaries

R-25 第六輪。真實主機驗收待完成。 / R-25 round six. Live host acceptance is pending.

```text
Tray popup selection / Panel through MCP
  -> Windows IDOK on the interactive desktop
  -> Exclusive retry coordination lock
  -> Same backend and target + retry queue + loaded thread status
  -> Persist unknown + deadline -> send once
     |-- Known outcome -> persist outcome -> release lock
     `-- Unconfirmed -> bounded cancellation if possible -> deadline -> release
                            Holder exits -> next daemon honors saved deadline
```

## 確認與後端 / Confirmation and backend

- 系統匣只分派原生 `TrackPopupMenu` 的回傳值，使用 `TPM_RETURNCMD | TPM_NONOTIFY`。視窗程式不處理 `WM_COMMAND`。面板工具與系統匣使用同一個 Windows 確認，預設取消，僅 `IDOK` 放行。確認限 30 秒，遭拒、逾時或取消後共用 60 秒冷卻。 / The tray dispatches the native `TrackPopupMenu` return value with `TPM_RETURNCMD | TPM_NONOTIFY`. Its window procedure ignores `WM_COMMAND`. Panel and tray use the same 30-second Windows confirmation on the interactive desktop. Cancel is the default, with a shared 60-second cooldown after denial, cancellation, or timeout. Only `IDOK` approves.
- 確認繫結初次清單的 PID、Windows 精確建立時間與目標。送出時核對程序映像、可執行檔雜湊、命令列、監聽及已連線 socket 的程序身分，並重新取得同一目標。沒有精確建立時間的舊後端記錄無法授權切換。 / Approval binds the PID, exact Windows creation time, and target from the initial list. The switcher verifies the executable image and hash, command line, listener, and connected socket ownership and rereads the target. Older backend records require a managed backend restart to obtain exact creation time.
- 送出前先取得與重試排程、指令佇列及派送共用的跨程序鎖。另查詢已載入的 thread 狀態，活動中、未知或查詢失敗均拒絕送出。 / Before sending, the switcher takes the cross-process lock shared by the retry scheduler, queue, and sender. It reads the status of loaded threads and refuses to send on active, unknown, or unreadable status.

## MCP 可見資料 / MCP data

- `list_account_sessions` 回傳可用性、固定原因碼、帳號與工作區編號、工作區類型、啟用旗標與切換代號。HMAC 代號綁定工作區與當次清單，在同一 MCP 程序內只能使用一次，兩分鐘後到期。期限涵蓋在面板選擇目標的時間，原生確認另有時限。重新整理或驗證時發現清單變更，會讓舊代號失效。即使 host 無視工具可見性，資料範圍仍相同。 / The list returns availability, a fixed reason code, ordinal account and workspace labels, workspace kind, active flags, and target handles. Each HMAC handle binds a workspace to the issued list, is single-use in the current MCP process, and expires after two minutes. This allows time to select a workspace in the panel. The native confirmation has a separate timeout. Refreshing the list or detecting a change during validation invalidates the old handles. The payload is the same when the host ignores app-only visibility.
- MCP 回應及 schema 省略原始 session 與 account ID、ID 末碼、電子郵件、名稱、登入 URL 和登入 ID。系統匣與原生對話框可顯示經清理的帳號／工作區名稱與類型，以及長 ID 的唯一末 12 碼。短 ID 和末碼碰撞使用清單內工作區編號。無名稱時用中性標籤。 / MCP payloads and schemas omit session IDs, account IDs, their suffixes, emails, names, sign-in URLs, and login IDs. Tray and native prompts can show sanitized names and kind plus the unique last 12 characters of a long ID. Short IDs and suffix collisions use a workspace ordinal. Missing names use neutral labels.

## 斷線與結果 / Disconnects and outcomes

- 送出前先同步暫存檔，再以 Windows `MoveFileExW` 搭配 `MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH` 同目錄保存 `unknown`、嘗試時間與 75 秒期限。重試與指令佇列維持封鎖，直到完成、取消或失敗結果已保存，或原期限到期。即使失去 MCP 連線、切換回覆或登入通知，期限也不變。持鎖程序退出後，新守護程式與佇列仍讀取並遵守原期限。若最終寫入失敗，初始紀錄仍有效。 / Before sending, the switcher syncs a temporary file and uses `MoveFileExW` with `MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH` to save `unknown`, the attempt time, and the 75-second deadline in the same directory. Retries and the command queue stay blocked until completion, cancellation, or failure is saved, or the original deadline expires. Losing the MCP connection, switch reply, or sign-in notification preserves the deadline. A new daemon and queue writers still check that deadline after the lock holder exits. If the final write fails, the initial record still applies.
- 瀏覽器交接只接受 `https://auth.openai.com` 的預設埠。交接失敗時立即嘗試取消已知的登入，只有 `canceled` 才確認取消，`notFound` 維持未確認。交接成功後等待相同登入 ID 的 `account/login/completed`。最後五秒用於向可再次驗證的原後端取消已知的登入，所有等待與取消共用原期限。走到期限時，先保留 `unknown` 再解除封鎖。登入 ID 只留在程序記憶體，若回覆遺失或持鎖程序退出，請在 Codex 檢查或取消登入。 / Browser handoff accepts only the default port on `https://auth.openai.com`. On handoff failure, the switcher immediately tries to cancel a known sign-in. Only `canceled` confirms cancellation, and `notFound` leaves it unconfirmed. After handoff it waits for `account/login/completed` with the same login ID. The final five seconds allow cancellation of a known sign-in after verifying the original backend again. Waiting and cancellation share the original deadline. At expiration, dispatch resumes with `unknown` persisted. The login ID stays in process memory. If the reply is lost or the lock holder exits, check or cancel the sign-in in Codex.
- 瀏覽器 helper 最多等五秒，且受同一切換期限限制。交接返回或父程序退出時關閉不可脫離的 Windows Job，終止其中的 helper 與子孫程序。逾時後呼叫端不等待程序退出才返回。交給既有瀏覽器或系統代理的要求仍可能生效。面板依原期限重查一次，若仍回傳 `unknown`（例如面板時鐘超前），就以原嘗試時間顯示未確認的歷史結果。損毀或無法讀取的狀態檔會盡可能隔離保存，原因會記錄並顯示。派送遵守可讀出的原期限，找不到期限就立即恢復。 / The browser helper waits at most five seconds within the same switch deadline. On return or parent exit the Windows job closes and terminates the helper and its descendants. The job prevents breakaway. On timeout the caller returns without waiting for process exit. Requests handed to an existing browser or system broker may still take effect. The panel re-queries once at the recorded deadline and shows an unconfirmed historical result with the original attempt time if the reply is still `unknown`, for example when the panel clock is ahead. A corrupt or unreadable switch status is quarantined when possible, and the reason is logged and displayed. Dispatch observes any recoverable original deadline and resumes immediately when there is none.

## 剩餘邊界 / Remaining boundaries

外部 Codex 用戶端可在最後一次活動查詢後開始工作，因為公開 RPC 沒有提供原子式的「閒置才切換」。作業系統的程序與連線驗證是當下快照。確認視窗的安全性依賴 Windows 互動式桌面；已控制 shell 或桌面的程式仍可操作桌面。正式主機相容性待維護者驗收。 / External Codex clients can start work after the final activity check because the public RPC does not expose an atomic idle-only switch. OS process and socket checks are snapshots. Confirmation relies on the interactive Windows desktop. Software that controls the shell or desktop can still operate it. Live host compatibility awaits maintainer acceptance.

上游協定 / Upstream protocol. [Workspace switching](https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md#workspace-switching-experimental) · [Thread protocol](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/thread.rs) · [Login cancellation](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/account.rs)

CI 的原生登錄檔驗收使用獨立的 HKCU 測試子鍵。預設測試用記憶體替代登錄檔。 / Native CI registry checks use an isolated HKCU subkey. The default tests use in-memory registry writes.
