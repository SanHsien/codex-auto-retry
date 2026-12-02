# 帳號切換安全邊界 / Account switch security boundaries

R-25 第四輪。真實主機驗收待完成。 / R-25 round four. Live host acceptance is pending.

```text
Tray popup selection / Panel through MCP
  -> Windows IDOK on the interactive desktop
  -> Exclusive retry coordination lock
  -> Same backend and target + retry queue + loaded thread status
  -> Persist unknown -> send once -> immediate outcome or browser handoff
  -> Match login completion or reach timeout -> persist outcome -> release lock
```

## 確認與後端 / Confirmation and backend

- 系統匣只分派原生 `TrackPopupMenu` 的回傳值，使用 `TPM_RETURNCMD | TPM_NONOTIFY`。視窗程式不處理 `WM_COMMAND`。面板工具與系統匣使用同一個 Windows 確認，預設取消，僅 `IDOK` 放行。確認限 30 秒，遭拒、逾時或取消後共用 60 秒冷卻。 / The tray dispatches the native `TrackPopupMenu` return value with `TPM_RETURNCMD | TPM_NONOTIFY`. Its window procedure ignores `WM_COMMAND`. Panel and tray use the same 30-second Windows confirmation on the interactive desktop. Cancel is the default, with a shared 60-second cooldown after denial, cancellation, or timeout. Only `IDOK` approves.
- 確認繫結初次清單的 PID、Windows 精確建立時間與目標。送出時核對程序映像、可執行檔雜湊、命令列、監聽及已連線 socket 的程序身分，並重新取得同一目標。沒有精確建立時間的舊後端記錄無法授權切換。 / Approval binds the PID, exact Windows creation time, and target from the initial list. The switcher verifies the executable image and hash, command line, listener, and connected socket ownership and rereads the target. Older backend records require a managed backend restart to obtain exact creation time.
- 送出前先取得與重試排程、指令佇列及派送共用的跨程序鎖，持有至切換與登入結果寫入完成。另查詢已載入的 thread 狀態，活動中、未知或查詢失敗均拒絕送出。 / A cross-process lock coordinates the retry scheduler, queue, sender, and switcher through the terminal switch or sign-in outcome write. The switcher reads the status of loaded threads and refuses to send on active, unknown, or unreadable status.

## MCP 可見資料 / MCP data

- `list_account_sessions` 回傳可用性、固定原因碼、帳號與工作區編號、工作區類型、啟用旗標與切換代號。HMAC 代號綁定工作區與當次清單，在同一 MCP 程序內只能使用一次，兩分鐘後到期。期限涵蓋在面板選擇目標的時間，原生確認另有時限。重新整理或驗證時發現清單變更，會讓舊代號失效。即使 host 無視工具可見性，資料範圍仍相同。 / The list returns availability, a fixed reason code, ordinal account and workspace labels, workspace kind, active flags, and target handles. Each HMAC handle binds a workspace to the issued list, is single-use in the current MCP process, and expires after two minutes. This allows time to select a workspace in the panel. The native confirmation has a separate timeout. Refreshing the list or detecting a change during validation invalidates the old handles. The payload is the same when the host ignores app-only visibility.
- MCP 回應及 schema 省略原始 session 與 account ID、ID 末碼、電子郵件、名稱、登入 URL 和登入 ID。系統匣與原生對話框可顯示經清理的帳號／工作區名稱與類型，以及長 ID 的唯一末 12 碼。短 ID 和末碼碰撞使用清單內工作區編號。無名稱時用中性標籤。 / MCP payloads and schemas omit session IDs, account IDs, their suffixes, emails, names, sign-in URLs, and login IDs. Tray and native prompts can show sanitized names and kind plus the unique last 12 characters of a long ID. Short IDs and suffix collisions use a workspace ordinal. Missing names use neutral labels.

## 斷線與結果 / Disconnects and outcomes

- 送出前先同步暫存檔，再以 Windows `MoveFileExW` 搭配 `MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH` 同目錄替換紀錄。資料只有結果碼與時間。先記為 `unknown`，即使 MCP 斷線也等候終局結果。若最終寫入失敗，仍可查到初始紀錄。75 秒後，未更新的 `unknown` 顯示為帶原始時間的歷史結果。 / Before sending, the switcher syncs a temporary file and replaces the status in the same directory with `MoveFileExW` and `MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH`. The record holds only an outcome code and timestamp. It starts as `unknown` and is updated even if MCP disconnects. If the final write fails, the initial record remains. After 75 seconds an unchanged `unknown` is shown as a historical result with its original timestamp.
- 只開啟 `https://auth.openai.com` 的預設埠。瀏覽器啟動最多等五秒。無法交接時若有登入 ID，會呼叫 `account/login/cancel`，最多等五秒，收到 `canceled` 才記為取消。若啟動逾時且無法確認取消，維持派送封鎖到整體時限。成功交接後等待同一登入 ID 的 `account/login/completed`。RPC 和瀏覽器登入共用 75 秒時限。逾時結果請回 Codex 確認。 / Only the default port on `https://auth.openai.com` is opened. Browser launch has a five-second timeout. If handoff fails and a login ID is available, cancellation has a five-second timeout and only `canceled` confirms it. If launch times out and cancellation cannot be confirmed, dispatch stays blocked until the overall deadline. After handoff, the switcher waits for `account/login/completed` with the same login ID. The switch RPC and browser sign-in share a 75-second window. Check Codex for the result after a timeout.

## 剩餘邊界 / Remaining boundaries

外部 Codex 用戶端可在最後一次活動查詢後開始工作，因為公開 RPC 沒有提供原子式的「閒置才切換」。作業系統的程序與連線驗證是當下快照。確認視窗的安全性依賴 Windows 互動式桌面；已控制 shell 或桌面的程式仍可操作桌面。正式主機相容性待維護者驗收。 / External Codex clients can start work after the final activity check because the public RPC does not expose an atomic idle-only switch. OS process and socket checks are snapshots. Confirmation relies on the interactive Windows desktop. Software that controls the shell or desktop can still operate it. Live host compatibility awaits maintainer acceptance.

上游協定 / Upstream protocol. [Workspace switching](https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md#workspace-switching-experimental) · [Thread protocol](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/thread.rs) · [Login cancellation](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/account.rs)

CI 的原生登錄檔驗收使用獨立的 HKCU 測試子鍵。預設測試用記憶體替代登錄檔。 / Native CI registry checks use an isolated HKCU subkey. The default tests use in-memory registry writes.
