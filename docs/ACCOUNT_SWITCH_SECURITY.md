# 帳號切換安全邊界 / Account switch security boundaries

R-25 第三輪。真實主機驗收待完成。 / R-25 round three. Live host acceptance is pending.

```text
Tray popup selection / Panel through MCP
  -> Windows IDOK on the interactive desktop
  -> Exclusive retry coordination lock
  -> Same backend and target + retry queue + loaded thread status
  -> Persist unknown -> send once -> persist outcome
```

## 確認與後端 / Confirmation and backend

- 系統匣只分派原生 `TrackPopupMenu` 的回傳值，使用 `TPM_RETURNCMD | TPM_NONOTIFY`。視窗程式不處理 `WM_COMMAND`。面板工具與系統匣使用同一個 Windows 確認，預設取消，僅 `IDOK` 放行。確認限 30 秒，遭拒、逾時或取消後共用 60 秒冷卻。 / The tray dispatches the native `TrackPopupMenu` return value with `TPM_RETURNCMD | TPM_NONOTIFY`. Its window procedure ignores `WM_COMMAND`. Panel and tray use the same 30-second Windows confirmation on the interactive desktop. Cancel is the default, with a shared 60-second cooldown after denial, cancellation, or timeout. Only `IDOK` approves.
- 確認繫結初次清單的 PID、Windows 精確建立時間與目標。送出時核對程序映像、可執行檔雜湊、命令列、監聽及已連線 socket 的程序身分，並重新取得同一目標。沒有精確建立時間的舊後端記錄無法授權切換。 / Approval binds the PID, exact Windows creation time, and target from the initial list. The switcher verifies the executable image and hash, command line, listener, and connected socket ownership and rereads the target. Older backend records require a managed backend restart to obtain exact creation time.
- 送出前先取得與重試排程、指令佇列及派送共用的跨程序鎖，持有至回覆處理與結果寫入完成。另查詢已載入的 thread 狀態，活動中、未知或查詢失敗均拒絕送出。 / A cross-process lock coordinates the retry scheduler, queue, sender, and switcher through the response and outcome write. The switcher reads the status of loaded threads and refuses to send on active, unknown, or unreadable status.

## MCP 可見資料 / MCP data

- `list_account_sessions` 回傳可用性、固定原因碼、帳號與工作區編號、工作區類型、啟用旗標，以及此 MCP 程序有效的切換代號。 `switch_account_session` 接收該代號並回傳已切換、已啟用或需登入旗標和固定提示。 `get_account_switch_status` 回傳上次可查詢的結果碼與時間。即使 host 無視工具可見性，資料範圍仍相同。 / The list returns availability, a fixed reason code, ordinal account and workspace labels, workspace kind, active flags, and target handles valid in the current MCP process. The switch tool accepts a handle and returns outcome flags and a fixed notice. The status tool returns the last recorded outcome code and its timestamp. These payloads are the same when the host ignores app-only visibility.
- MCP 回應及 schema 省略原始 session 與 account ID、ID 末碼、電子郵件、名稱、登入 URL 和登入 ID。系統匣與原生對話框可顯示經清理的帳號／工作區名稱與類型，以及長 ID 的唯一末 12 碼。短 ID 和末碼碰撞使用清單內工作區編號。無名稱時用中性標籤。 / MCP payloads and schemas omit session IDs, account IDs, their suffixes, emails, names, sign-in URLs, and login IDs. Tray and native prompts can show sanitized names and kind plus the unique last 12 characters of a long ID. Short IDs and suffix collisions use a workspace ordinal. Missing names use neutral labels.

## 斷線與結果 / Disconnects and outcomes

- 傳送前原子寫入最新紀錄，初始結果為 `unknown`。送出後即使 MCP 斷線仍等候回覆，至多 75 秒。程式不重送。若最後一次寫入失敗，可查到先前寫入的未知結果。紀錄只含結果碼與時間。 / Before writing the RPC, the switcher atomically records `unknown`. It awaits the reply for up to 75 seconds after sending even if MCP disconnects. It sends once. The initial unknown record remains if the result write fails. The record holds only an outcome code and timestamp.
- 只開啟 `https://auth.openai.com` 的預設埠。如果登入 URL 不可用、無法打開或呼叫端取消，持有登入 ID 時使用 `account/login/cancel`，最多等待 5 秒。只有 `canceled` 確認已取消。若回覆遺失、缺少登入 ID 或取消結果不可確認，結果保持未知，請在 Codex 檢查是否有待完成的登入。瀏覽器接手後顯示等待使用者確認。 / Only the default port on `https://auth.openai.com` is opened. When browser handoff fails or the caller cancels, the switcher calls `account/login/cancel` for up to five seconds if a login ID arrived. Only `canceled` confirms cancellation. A lost reply, missing ID, or unconfirmed cancellation leaves an unknown result. Check for pending sign-in in Codex. Browser handoff is recorded as awaiting user confirmation.

## 剩餘邊界 / Remaining boundaries

外部 Codex 用戶端可在最後一次活動查詢後開始工作，因為公開 RPC 沒有提供原子式的「閒置才切換」。作業系統的程序與連線驗證是當下快照。確認視窗的安全性依賴 Windows 互動式桌面；已控制 shell 或桌面的程式仍可操作桌面。正式主機相容性待維護者驗收。 / External Codex clients can start work after the final activity check because the public RPC does not expose an atomic idle-only switch. OS process and socket checks are snapshots. Confirmation relies on the interactive Windows desktop. Software that controls the shell or desktop can still operate it. Live host compatibility awaits maintainer acceptance.

上游協定 / Upstream protocol. [Workspace switching](https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md#workspace-switching-experimental) · [Thread protocol](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/thread.rs) · [Login cancellation](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/account.rs)

CI 的原生登錄檔驗收使用獨立的 HKCU 測試子鍵。預設測試用記憶體替代登錄檔。 / Native CI registry checks use an isolated HKCU subkey. The default tests use in-memory registry writes.
