# 帳號切換安全邊界 / Account switch security boundaries

R-25 第八輪。真實主機驗收待完成。 / R-25 round eight. Live host acceptance is pending.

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

- 送出前先同步暫存檔，再以 Windows `MoveFileExW` 搭配 `MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH` 同目錄保存 `unknown`、嘗試時間與 75 秒期限。重試與指令佇列會在切換持鎖期間暫停。持鎖程序退出後，若狀態檔仍記錄切換未確認（`unknown`），派送會等到送出前記錄的 75 秒期限到期。舊紀錄缺少期限時，使用嘗試時間加 75 秒。若沒有狀態檔或已保存終局結果，便可恢復派送。切換狀態檔損毀或無法讀取時，若能讀出有效的原期限，就沿用該期限。否則從首次偵測起封鎖派送 75 秒，並寫入新的有效 `unknown` 狀態，讓重啟後沿用同一期限。若寫入失敗，就記錄固定訊息，並在目前程序的記憶體中保留同一封鎖期限，屆期後恢復派送。 / Before sending, the switcher syncs a temporary file and uses `MoveFileExW` with `MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH` to save `unknown`, the attempt time, and the 75-second deadline in the same directory. Retries and the command queue pause while the switch holds the lock. After the holder exits, a pending record (`unknown`) blocks dispatch until the 75-second deadline recorded before sending. If an older record has no deadline, dispatch uses the attempt time plus 75 seconds. Dispatch can resume if there is no status file or a final outcome has been saved. If the switch status is corrupt or unreadable, dispatch honors any valid saved deadline. Otherwise it blocks for 75 seconds from first detection and writes a fresh, valid `unknown` status so a restart honors the same deadline. If the write fails, the process logs a fixed message and keeps the deadline in memory until dispatch can resume.
- 瀏覽器交接只接受 `https://auth.openai.com` 的預設埠。交接失敗時立即嘗試取消已知的登入，只有 `canceled` 才確認取消，`notFound` 維持未確認。交接成功後等待相同登入 ID 的 `account/login/completed`。最後五秒用於向可再次驗證的原後端取消已知的登入，所有等待與取消共用原期限。登入結果到期仍未確認時，切換器保留 `unknown`，派送依上述狀態與期限規則判斷。登入 ID 只留在程序記憶體，若回覆遺失或持鎖程序退出，請在 Codex 檢查或取消登入。 / Browser handoff accepts only the default port on `https://auth.openai.com`. On handoff failure, the switcher immediately tries to cancel a known sign-in. Only `canceled` confirms cancellation, and `notFound` leaves it unconfirmed. After handoff it waits for `account/login/completed` with the same login ID. The final five seconds allow cancellation of a known sign-in after verifying the original backend again. Waiting and cancellation share the original deadline. If sign-in is still unconfirmed at expiration, the switcher keeps `unknown` and dispatch follows the status and deadline rules above. The login ID stays in process memory. If the reply is lost or the lock holder exits, check or cancel the sign-in in Codex.
- 瀏覽器 helper 最多等五秒，且受同一切換期限限制。交接成功後，helper 在 Windows Job 內啟動的程序都可繼續執行，包括瀏覽器或啟動器。這次交接最多只能開啟剛核准的登入頁。helper 非零退出、交接失敗、逾時或取消時，會關閉 Job 並終止其中的程序。呼叫端可直接返回，背景等待有時限，結束時釋放程序控制代碼。父程序在交接完成前退出也會觸發 Job 清理。已交給既有瀏覽器或系統代理的要求仍可能生效。面板在記錄的期限重查一次，若仍回傳 `unknown`，就顯示未確認的歷史結果。損毀狀態的隔離紀錄只保存可取得的檔案大小、修改時間與 SHA-256，對外原因僅使用固定代碼。舊版寫入的隔離檔仍可能含原始內容。 / The browser helper waits at most five seconds within the switch deadline. After a successful handoff, any process the helper started in the Windows job can continue running, including a browser or launcher. The handoff can at most open the sign-in page for the login just approved. A non-zero helper exit, handoff failure, timeout, or cancellation closes the job and terminates its processes. The caller can return promptly, and the bounded background wait releases the process handles when it ends. Parent exit during handoff also triggers job cleanup. Requests handed to an existing browser or system broker may still take effect. The panel re-queries at the recorded deadline and shows an unconfirmed historical result if the response is still `unknown`. Recovery records contain only the available file size, modification time, and SHA-256. Public reasons use fixed codes. Recovery archives written by earlier builds may still contain raw content.

## 剩餘邊界 / Remaining boundaries

外部 Codex 用戶端可在最後一次活動查詢後開始工作，因為公開 RPC 沒有提供原子式的「閒置才切換」。作業系統的程序與連線驗證是當下快照。確認視窗的安全性依賴 Windows 互動式桌面；已控制 shell 或桌面的程式仍可操作桌面。正式主機相容性待維護者驗收。 / External Codex clients can start work after the final activity check because the public RPC does not expose an atomic idle-only switch. OS process and socket checks are snapshots. Confirmation relies on the interactive Windows desktop. Software that controls the shell or desktop can still operate it. Live host compatibility awaits maintainer acceptance.

上游協定 / Upstream protocol. [Workspace switching](https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md#workspace-switching-experimental) · [Thread protocol](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/thread.rs) · [Login cancellation](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/account.rs)

CI 的原生登錄檔驗收使用獨立的 HKCU 測試子鍵。預設測試用記憶體替代登錄檔。 / Native CI registry checks use an isolated HKCU subkey. The default tests use in-memory registry writes.
