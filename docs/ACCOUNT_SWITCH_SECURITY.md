# 帳號切換安全邊界 / Account switch security boundaries

R-25 第二輪，尚未安裝或驗證真實主機。 / R-25 round two. Live installation and host acceptance are pending.

```text
panel / MCP -> Windows OK or Cancel (30 s) -> verified target
tray click -------------------------------> verified target
             retry checks -> fresh ownership -> check the connected socket
             -> send once -> verify result / open sign-in / cancel abandoned sign-in
```

切換會先確認重試狀態、取得目前帳號清單並核對配對，才可能要求確認。確認後重查設定及重試狀態，再重新計算執行檔雜湊，連線前第三次檢查重試。程序內及跨程序排他鎖涵蓋整個操作。共用模式關閉、目標不唯一或已啟用時，都不會送出切換。清單查詢與送出前準備各限 45 秒，切換請求限 75 秒，取消登入另限 5 秒。

Switching checks retries and resolves the exact pair from the current list before requesting confirmation. After approval it rechecks configuration and retries, hashes the executable again and checks retry state a third time before connecting. Process and cross-process locks cover the operation. Disabled mode, an ambiguous target or an already active target sends no switch request. The list and pre-send preparation each have a 45-second budget. The switch call has 75 seconds and login cancellation has its own 5-second budget.

- **程序與連線 / Process and connection.** 帳號路徑從同一個 Win32 程序 handle 讀路徑、建立時間與命令列，核對 `app-server` 和精確的 `--listen`。監聽表若有其他 PID 使用同一埠就拒絕，並在送出帳號指令前核對已連線 socket 的伺服器端 PID。 / The account path reads image path, creation time and command line from the same Win32 process handle. It checks the exact subcommand and listen endpoint, rejects a competing listener on the port and checks the connected socket's server PID before account RPCs.
- **確認與目標 / Confirmation and target.** Windows 確認在接收輸入的同一執行緒桌面顯示。預設「取消」，只有 OK 同意。拒絕、取消或逾時後，MCP 會使用共用冷卻檔阻擋新對話框 60 秒。系統匣直接點選免重複確認。視窗分行引用帳號與工作區，固定種類及 ID 末 12 碼，末碼重複時顯示完整 ID。面板和系統匣沿用同一識別碼，面板遮罩名稱。 / The dialog runs on the same thread desktop that receives input. Cancel is the default and OK alone authorizes switching. MCP uses a shared 60-second dialog cooldown after denial, cancellation or timeout. Direct tray clicks are exempt. Confirmation shows quoted account and workspace lines, a fixed type, and the last 12 ID characters or the full ID on suffix collision. The panel and tray use the same identifier. The panel masks names.
- **重試狀態 / Retry state.** 執行中、等待中、可能自動重開的重試、未處理的指令或無法讀取的佇列都會阻擋。`state.json` 必須可讀且有效。`status.json` 的 `state_write_deferred` 也會阻擋，缺少 `status.json` 時仍可切換。守護程式在放開鎖做慢速查詢前先儲存重試狀態。 / Active, pending, awaiting or potentially reopenable retries and pending or unreadable command queues block switching. `state.json` must be readable and valid. A `state_write_deferred` signal in `status.json` also blocks, and a missing `status.json` is allowed. The daemon saves retry state before releasing its lock for slow probes.
- **取消與未確認結果 / Cancellation and unknown outcomes.** 送出前遵循呼叫端取消，MCP 斷線也取消。送出後在獨立期限內等結果，絕不自動重送。只把 `https://auth.openai.com` 預設埠交給 Windows 開啟。如果網址缺失、不安全、無法開啟或呼叫端已取消，使用同一連線與登入 ID 取消登入。無法確認取消時會提示使用者到 Codex 檢查。URL 和登入 ID 不進回傳資料、MCP schema 或日誌。 / Before send, cancellation and MCP disconnect stop the operation. After send the reply is awaited with a detached deadline and the request is never retried. Windows opens only `https://auth.openai.com` on the default port. Missing or unsafe URLs, browser handoff failure and caller cancellation trigger a login cancellation on the same connection when an ID is available. If cancellation cannot be confirmed, check in Codex. The URL and login ID stay out of returned data, the MCP schema and logs.

## CI 登錄檔驗證 / CI registry verification

CI 的原生驗收會寫入並清理獨立的 HKCU\Software 測試子鍵。預設測試套件以記憶體替代登錄檔寫入。 / Native CI checks write and clean up an isolated HKCU\Software test subkey. The default suite uses in-memory registry writes.

## 協定與來源 / Protocol and sources

- MCP 工具限 app 可見，服務端仍強制 Windows 確認。 / The tools are app-only. Windows confirmation is enforced by the server. [MCP Apps specification](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx) · [OpenAI Apps SDK](https://developers.openai.com/apps-sdk/reference/)
- `accountSession/list` 和 `accountSession/switch` 是上游實驗 RPC。`account/login/cancel` 接受 `{ "loginId": "…" }`，回 `status: "canceled"` 才確認成功。 / The account session RPCs are experimental. Login cancellation uses `loginId` and is confirmed only by `status: "canceled"`. [Official app-server workspace switching](https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md#workspace-switching-experimental) · [Official cancel request and response types](https://github.com/openai/codex/blob/main/codex-rs/app-server-protocol/src/protocol/v2/account.rs#L2511-L2548)
- 上游瀏覽器登入等待時間可達 10 分鐘。 / Upstream browser sign-in can wait up to 10 minutes. [Official account processor](https://github.com/openai/codex/blob/main/codex-rs/app-server/src/request_processors/account_processor.rs) · [Official login issuer](https://github.com/openai/codex/blob/main/codex-rs/login/src/server.rs)

## 剩餘風險 / Remaining risks

確認對話框無法防止已控制 shell 或桌面的模型。守護程式與切換沒有共用交易鎖。最後一次狀態檢查後，仍可能新增指令、排程或派送重試；狀態與狀態訊號也可能同時寫入失敗。連線驗證是當下的作業系統快照。斷線或逾時後，Codex 可能已切換或正等待登入。外部登入期間不持有切換鎖。實驗 RPC 與已安裝主機的相容性仍待驗收。

The dialog does not protect against a model that already controls the shell or desktop. The retry scheduler and switch do not share a transaction lock. A command or retry can be queued or dispatched after the final state check, and both state and its status signal can fail to write. Connection verification reflects an OS snapshot. Codex may already have switched or may still be waiting for login after a disconnect or deadline. The lock is released during external sign-in. Compatibility with the installed host remains unverified.
