# Repository review（Windows-only）

- Review date: 2026-10-03
- Review baseline: `867da682d1863c4d4eb142aab3078aca4df8e0f3`
- Remediation: 同日 fork-local overlay（不回貢）
- Upstream reviewed through: `867da682d1863c4d4eb142aab3078aca4df8e0f3`
- Primary environment: Windows 11、PowerShell、Go 1.23+、Node.js v22+、Python 3.10+（本機 gate）
- Status: 維護骨架與產品相依環境全面可用。已完成建立 Windows 原生門禁與驗收。

## 結論

這個 fork 適合作為 Windows 本機、給 Agent 維護的 Codex 自動續跑與可靠性守護線。產品行為跟隨 `sybxxx/codex-auto-retry` `867da68`，再加上本線維護骨架：繁體中文維護文件、Windows 原生一鍵門禁（`tools/dev_check.ps1`）、每週上游水位追蹤（commit、PR、issue）以及每月依賴新鮮度檢查。

本 repo 的維護依賴（`pytest`、`ruff`）與 Go / Node / PowerShell 執行環境皆已完整梳理並通過 Windows 原生環境驗證。在 Windows 環境下執行腳本時，門禁與工具腳本全面注入 `$env:PYTHONUTF8 = "1"`，避免預設 ANSI/CP950 編碼解碼 UTF-8 文件失敗。

## 本輪實證

### 審查當下（`867da68`）

```text
git rev-parse HEAD
→ 867da682d1863c4d4eb142aab3078aca4df8e0f3

gh repo set-default --view
→ SanHsien/codex-auto-retry
```

實查結果：
- 上游 repository 為 `sybxxx/codex-auto-retry`，採 MIT License。
- 上游 PR 水位為 `#0`，Issue 水位為 `#0`。
- 上游已有 Windows CI 工作流程（`ci.yml`），且包含多項 PowerShell smoke tests。
- 維護工具無 `os.system`／`shell=True`／`eval(`／`exec(`。

## 已修 findings

| ID | 嚴重度 | 做了什麼 |
|---|---|---|
| R-01 | P2 | `.gitignore` 加入 `.env`、`.venv`、`upstream-review-report.md`、`dependency-freshness-report.md`、`.ruff_cache/`、`.pytest_cache/` |
| R-02 | P2 | 建立獨立維護測試目錄 `tools/tests/` 與獨立 `tools/pytest.ini`，隔離維護測試 |
| R-03 | P2 | 建立 `FORK.md`、`NOTICE.md`、`AGENTS.md`，寫明對外邊界與安全性 |
| R-04 | P2 | 建立 `.cursor/rules/no-upstream-pr.mdc`，防止誤向上游開 PR |
| R-05 | P3 | 建立雙語說明與鏡像，主檔 `README.md`（繁中）與 `README.en.md`（英文）互聯，移除簡體中文與非 Windows 程式碼 |
| R-06 | P1 | `scripts/build-release.ps1` 打包清單仍列 `README_zh.md`（fork 改名後已不存在），發佈檔打不出來、CI 最後一步必紅；改列 `README.md`、`README.en.md`，加 `test_release_payload_entries_exist`（`51285a1`，2026-10-03） |
| R-07 | P1 | 刪除 `*_nonwindows.go` 後未重建，`scripts/build-info.json` 來源雜湊與內附執行檔不符，`Assert-CodexBuildProvenance` 會擋打包；已用 `scripts/build.ps1` 重建（`51285a1`，2026-10-03） |
| R-08 | P2 | 在原始碼 `release\windows\` 直接跑 `安装.cmd` 只回報「not a valid release」，看不出原因；`deploy.ps1` 改為指出缺 `release-manifest.json` 與正確做法，README 補從原始碼安裝步驟（`51285a1`，2026-10-03） |
| R-09 | P3 | `docs/project-map.md` 仍列已刪的非 Windows 檔案、`.gitignore` 留有 `.DS_Store`；已清除並加 `test_fork_is_windows_only`（`51285a1`，2026-10-03） |
| R-10 | P2 | 產品介面、安裝提示與 `release/windows/` 入口檔名仍是上游簡體中文；以 `tools/convert_zh_hant.py` 轉為繁體並同步改打包／驗證腳本的檔名常數，加 `test_product_strings_are_traditional_chinese`（`17c944d`，2026-10-03） |
| R-11 | P3 | 只能下載壓縮檔再找入口檔安裝；新增單檔安裝程式 `scripts/installer/`，`release-test.ps1` 驗證其內容與壓縮檔一致（`17c944d`，2026-10-03） |
| R-12 | P1 | 全新安裝的前置檢查列出全部市集，Codex 設定裡任何一個失效的無關市集都會讓安裝以 `configuration_error` 中止（維護者實機遇到）；`deploy.ps1`、`uninstall-release.ps1` 改為退回只列本外掛的市集，`installer-cli-smoke-test.ps1` 加兩個情境（`b0d225f`，2026-10-03） |
| R-13 | P3 | 用單檔安裝程式安裝的人無法開啟啟動管理員（入口只在壓縮檔裡）；新增 `setup.exe -startup-manager`；`assets/` 截圖以 `tools/capture_screenshots.ps1` 重拍為繁體（`177de48`，2026-10-03） |
| R-14 | P3 | 執行檔只能靠參數切換功能、檔名帶 `-setup` 易誤會成只能安裝；改名並在雙擊時顯示操作選單，刪除資料需輸入 Y 確認（`0ad4be8`，2026-10-03） |
| R-15 | P2 | 啟動管理員與安全啟動的錯誤視窗只有英文；啟動管理員加繁中／英文切換（共用 `ui-language.json`），兩個錯誤視窗改繁中（`0ad4be8`，2026-10-03） |
| R-16 | P2 | 英文使用者只看得到中文介面與錯誤訊息，版本號用 `-fork.N` 尾碼；改為整套中英雙語（可切換或並列）、版本號改為 1.0.0（`72e7641`、`0117a72`，2026-10-04） |
| R-17 | P2 | 設定視窗只顯示任務 ID；取消等待中的重試會直接刪除且無法再偵測到；改為顯示標題、取消後保留 24 小時可重新開始、加入重新偵測中斷任務（`184275d`、`bee25b4`、`20084ec`，2026-10-05） |
| R-18 | P2 | 從 PowerShell 7 終端機執行安裝執行檔或 `.cmd`，Windows PowerShell 5.1 繼承 7 的 `PSModulePath` 而找不到 `Get-FileHash`，安裝在驗證發佈檔時失敗；啟動前清掉該變數。另修共用後端冒煙測試清理暫存資料夾時偶發 EPERM（真機實測發現，2026-10-08） |
| R-19 | P2 | Go 測試直接讀寫真實 `HKCU\Environment`；`TestOwnedSharedEnvironmentRestoresMissingEndpoint` 重新賦值清理閉包捕捉的 `present`，清理時寫入空值而非刪除，每跑一次留一個 `CODEX_AUTO_RETRY_TEST_<nanos>`（維護者電腦累積 33 個）。登錄路徑與環境變更廣播改為可替換，`TestMain` 改用專屬測試子鍵並在結束後刪除，真實 `HKCU\Environment` 多出任何 `CODEX_AUTO_RETRY_*` 就讓套件失敗；閉包問題一併修正（`ae5d007`，2026-11-15） |
| R-20 | P2 | 心跳逾時寫死成 `max(4×輪詢, 15 秒)`，掃描比輪詢慢時（2026-11-21 真實 host 實測間隔 25～50 秒），面板、MCP 與啟動管理員在 worker 活著時回 `running=false`、`heartbeat_stale=true`，並藏起等待中與執行中的任務。worker 改寫出實測心跳間隔 `scan_interval_ms`，逾時改為 4 個實測週期（至少 15 秒，`management.go` 的 `heartbeatStaleAfter`、`startup-manager.ps1` 的 `Get-HeartbeatMaxAge`）。順帶查出並修掉 `last_scan_at` 倒退：`daemon.run` 用 `time.Ticker` 的排定時間當「現在」，前一輪超時後那個值已過時；改用 `time.Now()`。新版尚未安裝到維護者電腦，見 `ROADMAP.md`（`bf059f6`，2026-11-21） |
| R-21 | P2 | `stoppedRetryIsVisible` 的「故障太舊」判斷從 `FailedAt` 起算，等額度超過 1 小時才停止的任務一停止就從面板消失；等額度的任務改從 `QuotaResetAt` 起算，停止後的顯示期間不變（`bf059f6`，2026-11-21） |
| R-22 | P2 | Codex Desktop `26.1117` 改由 NodeService 子行程（`ChatGPT.exe --type=utility --utility-sub-type=node.mojom.NodeService`）啟動 `codex.exe app-server`，`desktopTransportScript` 只認主行程的直接子行程，回 `unknown`，`preflight` 因此不檢查官方 IPC，狀態把 Desktop 傳輸說成無法證明。改為也接受這個子行程，條件是父行程為已驗證的主行程、執行檔路徑相同；它底下的 app-server 才算 Desktop 的，它連到共用埠也算 Desktop 的連線。測試用這台機器實抓的 `26.1117.4957.0` 行程樹（先紅後綠）與 10 個必須維持 `unknown` 的情形。修好後這台機器的判斷由 `unknown` 變成 `legacy_stdio`，但 `recovery_mode` 仍是 `none`：新版 Desktop 沒有官方 IPC 路由，見「未解風險」。已重建 `scripts/bin`（`ebaf23b`，2026-11-22）。**已安裝 2026-11-23**（連同 R-23，兩個 exe `BEF7DEB6…31B7`，共用後端模式），在 `26.1117.4957.0` 上實測連到共用埠的正是這個 NodeService host，`controller_state=ready`、`recovery_mode=shared_websocket`，見 `docs/DECISIONS.md`「2026-11-23」 |
| R-23 | P2 | 傳輸判斷（原 `desktopTransportScript`，PowerShell 的 `Get-CimInstance Win32_Process`＋`Get-NetTCPConnection`）在維護者電腦上一次 5～15 秒，上限 20 秒（`desktopTransportCheckTimeout`），正式流程 4 次逾時 3 次，回報 `controller_timeout`。量到時間幾乎都在 PowerShell 啟動（0.7～1.0 秒）、WMI（不篩選 1.3～1.6 秒、篩選後仍 0.9 秒）與載入 NetTCPIP 模組（`Get-NetTCPConnection` 第一次 3.6 秒）。改用 Win32 直接讀：`CreateToolhelp32Snapshot`，只對 `ChatGPT.exe`／`Codex.exe` 讀執行檔路徑與命令列（`ProcessCommandLineInformation`），有主行程才讀 `GetExtendedTcpTable`；R-22 的身分條件照搬進 `classifyDesktopTransport`，原本 25 個 fixture 情形期望值不變。這台機器傳輸判斷 p50／p95 由 5.57／8.18 秒降到 27／32 毫秒，`Readiness` 由 6.34／13.53 秒降到 34／37 毫秒，各 10 次 0 逾時；`TestDesktopTransportLiveProbeStaysFarBelowTimeout` 要求每次 1 秒內；第二輪改為 CI 測試步驟以 `CODEX_AUTO_RETRY_CI_NATIVE_PROBES=1` 明確啟用，允許沒有 Desktop 的 runner。覆核補修 H1：查詢前先對用到的 Win32 進入點 `Find()`，找不到 DLL 或函式時回錯誤（傳輸當成 `unknown`），不再在 goroutine 裡 panic 讓守護程式結束；goroutine 也會 `recover`（`c83793e`，2026-11-22）。已重建 `scripts/bin`（`729e008`，2026-11-22）。**已安裝 2026-11-23**，安裝後連看 5 分鐘 `controller_state` 都是 `ready`，沒有再出現 `controller_timeout` |
| R-24 | P1 | 守護程式長時間大量讀取。`sharedServerStateOwnedForCleanup` 每次都會重算約 408 MB 的 `codex.exe` 雜湊。共用模式關閉且 Codex 還開著時，`tick` → `CleanupIfUnused` 每輪算兩次（實測間隔約 5.6 秒）；共用模式開啟時，`controllerRestartReady` → `Ensure`＋`EnsureOwnedEnvironment` 約每 10 秒算兩次。2026-11-30 在維護者電腦以 Restart Manager 取樣，40 次中有 35 次正開著執行中的 `codex.exe`，受檢的大型對話紀錄與 sqlite 都是 0 次；累計讀取超過 1 TB（I/O 計數，含快取）。改為快取一筆雜湊，以磁碟區、檔案 ID、大小、`LastWriteTime` 與 `ChangeTime` 判斷檔案是否變動。讀取失敗或讀取期間有變動就不快取，並行檢查共用同一次讀取。`StopOwned` 終止程序前會重新讀取確認，不符時清掉快取。無快取的版本測到 5 輪讀取 15 次，修正後為 1 次。用真實的 `codex.exe` 模擬 5 輪關閉模式的檢查，讀取量由 3,893 MB 降到 389 MB（只有第一次讀取），時間由 19.8 秒降到 0.5 秒。暫時移除終止前的檢查後，`TestStopOwnedRereadsExecutableBeforeTermination` 會失敗。獨立審查判定可合併。大量讀取可能拖慢 `ownsProcess` 的 PowerShell 檢查，進而誤報 `shared_app_server_port_conflict` 或記憶體取樣失敗；日誌沒有逾時原因，尚未證實。已重建 `scripts/bin`（2026-11-30，與本列同一提交）。**已安裝 2026-12-01**，實測見 R-26。`environment` 與 `safe-disable` 冒煙測試會改動目前使用者的環境變數，當時有 Codex 工作在執行，因此沒有在本機跑 |
| R-25 | P1 | 帳號與工作區切換（`79bb539`）沒有獨立審查就安裝到維護者電腦。補審發現，模型可透過 MCP 直接切換；程式也沒有確認連線埠上的後端，登入網址則只檢查是否為 https。維護者於 2026-12-01 同意先暫時移除，並和 R-24 一起安裝。已還原 `79bb539` 在 `scripts/source` 的所有修改；和它的前一個提交 `4ea12e8` 相比，原始碼只多了 R-24 的 4 個檔案。補強第一輪在分支 `codex/switch-hardening`（`303eaf7`），審查認為還有 5 項必修；當時預定完成補強後再重新加入。已重建 `scripts/bin`（2026-12-01，與本列同一提交）。**移除切換器的版本已安裝 2026-12-01**；該版 MCP 的工具清單沒有帳號工具。沒有查這個功能過去是否遭濫用。帳號／工作區切換信任邊界。第一輪 `303eaf7`（2026-11-30），第二輪 `f4ddb30`（2026-12-02）。獨立審查在 `f4ddb30` 給出 FIX。第三輪（2026-12-03，修復提交 `13ba52e`）統一原生確認、移除 WM_COMMAND 分派、共用重試協調鎖、查詢後端工作、以精確建立時間繫結後端與目標、移除 MCP 原始識別碼，並記錄送出結果與登入未知狀態。見 [帳號切換安全邊界](docs/ACCOUNT_SWITCH_SECURITY.md)。**補強後的切換器已在本分支恢復，尚未安裝，待維護者在場實測** |
| R-26 | P1 | 共用模式關閉且 Codex 已關閉時，`reconcileSharedBackendCleanup` 只給清理 2 秒。`CleanupIfUnused` 會在 `ownedLegacyEndpoints` 和 `StopOwned` 各做一次 PowerShell 身分檢查。2026-12-01 在維護者電腦上用相同查詢測 5 次，每次約 1.0～1.3 秒，兩次就可能超過 2 秒；已安裝的舊版還會在同一段時間內重算 `codex.exe` 雜湊（R-24）。日誌從 17:50 起有 178 次 `ownership_unknown`；15 秒內量到 6 個 PowerShell 子程序，平均讀取 371 MB/秒。日誌沒有記錄逾時原因，因此逾時是依程式和量測推論。清理上限改為 20 秒，失敗後等 60 秒再試；Codex 還開著而延後清理時，不受這個等待時間影響。獨立審查先指出兩項安裝前必修：`codexDesktopRunning` 不認得 `Codex.exe`，而清理能完成後，就可能關掉桌面版正在用的後端；`tick` 也可能卡住 20 秒，超過安裝程式的 12 秒等待。現在只把位於 `app` 資料夾的 `Codex.exe` 視為桌面版；桌面版開著、其他程序仍連到後端連線埠，或讀不到連線表時，都會延後清理，終止前再檢查一次。清理期間如果出現 `stop.signal` 或恢復要求，約 100 毫秒內就會取消；開始執行 `taskkill` 後，另有 5 秒上限。複審判定可合併。拿掉 15 項保護時，測試先抓到 14 項；漏掉的是提前延後，補強測試後也抓到了。`TestDisabledSharedBackendCleanupHasTimeForBothOwnershipChecks` 與 `TestDisabledSharedBackendCleanupBacksOffAfterFailure` 在修正前失敗、修正後通過。已重建 `scripts/bin`（2026-12-01，與本列同一提交）。**已安裝 2026-12-01 19:28**（`005becd`，兩個 exe `6C5C1667…`）。共用模式關閉、Codex 也關閉時，舊版 30 秒平均每秒讀取 470.1 MB、啟動 13 個 PowerShell、使用 19.4 秒 CPU；新版 331 秒平均每秒讀取 2.97 MB、沒有啟動 PowerShell、使用 24.0 秒 CPU。Codex 從一般捷徑開啟後，另測 331 秒，平均每秒讀取 2.96 MB、寫入 1.48 MB，PowerShell 0 次，日誌沒有新錯誤。舊版留下、沒人使用的 app-server（PID 9704）和它的紀錄，在換版後已消失。量測期間沒有本工具啟動的 app-server，共用模式開啟時尚未測試 |
| R-27 | P2 | R-26 安裝後仍平均每秒讀取約 3 MB、寫入約 1.5 MB。`scanSessionDirectory` 每輪都會更新沒有變動的游標 `LastSeen`，所以每約 2 秒就會重寫約 3 MB 的 `state.json`，並執行 `Sync`。依此估算的寫入量與實測相符，換算一天約 128 GB；剩餘的讀取來源尚未逐項確認。現在偏移沒有變動時，`LastSeen` 最多每小時更新一次。`persistStateLocked` 會比對內容雜湊，以及上次成功寫入後的檔案大小和修改時間，三者都沒變才略過。每次寫入前會先清除比對紀錄，所以寫入失敗後一定會重試。新增的 3 項測試在修正前都失敗：10 次閒置掃描寫了 10 次，修正後只寫 1 次。另測新偏移立即寫入、失敗後重試，以及檔案遭修改或刪除後重新寫入。獨立審查判定可合併。**已安裝 2026-12-01 20:01**（`f5bb850`，兩個 exe `AA100EA6…`）。共用模式和 Codex 都關閉時，安裝前 30 秒平均每秒寫入 1.48 MB；安裝後 125 秒顯示為 0.000 MB，`state.json` 沒有重寫。每秒約 2.9 MB 的讀取沒有減少，來源未查。接著先暫停自動重試，再開啟共用模式，由維護者用安全啟動器開啟 Codex。桌面版全程連著本工具啟動的後端，狀態為 `ready`／`shared_websocket`；330 秒平均每秒讀取 2.95 MB（10 秒平均最高 3.20 MB）、寫入 0.001 MB，使用 27.0 秒 CPU，日誌沒有新錯誤。啟動 100 個 PowerShell，約每 3.3 秒一次，來自共用模式的定期身分檢查。測試期間，Codex Web GPT 也在執行，但沒有連到這個後端。**關閉共用模式的延後清理已實測通過（2026-12-01 21:16～22:17）**：桌面版開著時關閉共用模式，管理介面回覆 `migration is waiting for Codex to close`，後端保留。先後觀察 180 秒、595 秒，以及到桌面版關閉前的 2756 秒，守護程式都沒有啟動子程序，也沒有新日誌；前兩次觀察結束時，桌面版仍連著後端。桌面版於 22:16:22 關閉，約 4 秒後後端結束，`shared-server.json` 已刪除。清理時啟動 2 個 PowerShell 和 1 個 `taskkill`，之後 90 秒沒有再啟動，日誌也沒有 `ownership_unknown`。沒有實測只剩其他程式（例如命令列工具）連線的情況，這部分只有自動測試 |
| R-28 | P2 | 自動接續了 `codex exec` 任務。2026-12-02 ai-inbox 排程審查 `01a233b2…` 遇到 429，審查程式在 06:46 結束；07:08 Codex 連上共用後端後，守護程式仍接續這個對話，結果沒有程式接收，只會消耗額度。已修正（2026-12-02，`63867c5`）：對話檔第一行 `session_meta` 的 `source` 是 `exec` 就不自動接續，讀不到時照舊重試。第一版只擋了失敗後的排程。獨立審查實測發現，回合中途消失時和舊版存下的重試仍會送出，所以這兩處也補上判斷和測試；新增的防護測試在修正前都會失敗。不看 `originator`：本機有 155 個 `exec` 對話標成 `Codex Desktop`，查過都是腳本執行的。啟動時的清理也會清掉還沒送出的手動重新開始，因為存檔裡分不出來，已寫進 CHANGELOG。**尚未安裝** |
| R-29 | P2 | 管理狀態在確認磁碟區、128 位元檔案 ID、大小、修改時間與變更時間一致時，重用 `state.json` 的任務資料。讀取前後核對檔案身分。此前隔離量測在 2,000 份合成對話、約 3.46 MB 狀態檔下，關／開共用模式的總讀取量分別為 3,433,761 → 1,990 與 3,444,910 → 2,044 B/s，`state.json` 降至 0 B/s。程序所有權以 Windows 控制代碼核對存活、映像路徑、建立時間 ±15 秒與既有的命令列判定。清理啟動器建立的後端使用留存的 Job Object，採用的後端使用已驗證控制代碼與有界後代快照。守護程式重啟後無法取得先前的 Job 控制代碼，最後一次快照後出生的後代可能存活。第七次審查（0949fb9）隔離重現固定埠的後端未完成 initialize 時無法替換、延後停止卻另啟一個後端。讀碼另發現遷移可能因舊執行檔遺失而卡住，或在未見監聽時先停止舊後端，以及變更紀錄的保證未涵蓋守護程式前置閘門。RPC 取消若與成功回覆交錯也可能讓下次呼叫斷線。第八輪（6e63294，2026-12-03）恢復 `origin/main` 的探測、選埠與延後判斷，保留原生所有權和閒置讀取修正，撤回依賴新清理語意的 X3 退避與狀態、RPC 取消改動和啟動保證。第八次審查（0e68070）確認探測、選埠與延後判斷與 `origin/main` 逐段相同，重現採用的根程序在無後代掃描期間退出仍中止清理，以及同長度的記憶體映射改寫後快照持續使用舊資料。第九輪（4d39630，2026-12-03）確認已驗證的根控制代碼顯示退出且掃描無後代時成功清理，並在距上次完整讀取達 60 秒後的首次快照重讀。3.46 MB 合成狀態每秒取樣一次，程序讀取量由 808 增至 58,475 B/s，120 秒內在第 60、120 秒重讀。啟動須建立 Job、指派並恢復暫停的程序，並記錄核心建立時間，`origin/main` 直接啟動並記錄當下時間。持有已發布的 Job 時，根程序退出後仍能終止成員，`origin/main` 此時只移除紀錄。PowerShell/CIM 不可用時原生查詢可接受後端，程序讀取或同步權限不足時則可能拒絕 CIM 可驗證的後端。第九次審查（0295782）確認 C1、C2，並重現根程序在驗證後、第一份快照前退出時，`StopOwned` 仍回傳錯誤並保留紀錄。第十輪（8b39d5a，2026-12-03）移除快照前的存活限制，沿用掃描後對已驗證根控制代碼的檢查。根程序退出且掃描未驗證到後代時，`StopOwned` 成功並嘗試刪除紀錄，與 `origin/main` 對已退出 PID 的結果一致。檔案系統若拒絕 `FileIdInfo` 但支援舊版查詢，每次驗證都會重讀整個執行檔計算雜湊，`origin/main` 在相同條件下可重用雜湊。第九次審查引用注入 `ERROR_NOT_SUPPORTED` 的測試，實際 SMB 2.x 磁碟尚未驗證。60 秒限制快照查詢可重用快取的時間，停止取樣的畫面可能顯示舊資料更久。第十次審查（`e347856`）重現先前快照已驗證後代、第二次掃描時根及後代均已退出，卻仍因曾掃到後代而回報失敗。隔離測試中，`origin/main` 的終止函式對同一個已退出 PID 回傳成功，呼叫端因此移除紀錄。審查也確認兩個 CHANGELOG 的 `FileIdInfo` 整檔重讀、60 秒快取範圍及路線圖的實測待辦，未確認新的所有權、啟動、遷移或閒置 I/O 必修回歸。第十一輪修正（2026-12-03，`39967ad`）統一判定。已驗證的根控制代碼與本次清理中每個曾驗證的後代控制代碼都收到退出訊號時，`StopOwned` 成功，後代為零也適用。清理成功後會嘗試刪除 `shared-server.json`，並沿用 `origin/main` 的做法忽略刪除錯誤，因此紀錄檔可能仍在。期限到了仍有已驗證程序存活時，清理失敗並保留紀錄。若下次呼叫時根程序已退出且沒有保留的 Job，兩版都可能移除紀錄並留下孤兒程序。**尚未安裝，正式環境改後數據未量測** |

- **R-29 第十一次審查（`0b00e85`）**：未確認新增的程式阻擋項。隔離測試以禁止刪除共享的控制代碼開啟 `shared-server.json`，根程序退出後，`StopOwned` 回傳成功，紀錄檔仍在。已知限制：採用後端的後代程序若在快照後、開啟控制代碼前退出，且根程序仍存活，清理會在期限屆滿後回報驗證失敗，保留根程序及紀錄。隔離測試已重現，與 `origin/main` 的行為差異尚未證實。
- **R-29 第十二輪文件修正（2026-12-03）**：更新架構文件的原生所有權檢查與 Job Object 說明，並在兩份變更紀錄與 R-29 說明 `StopOwned` 清理成功後只會嘗試刪除紀錄檔。
- **R-29 矩陣穩定性修正（2026-12-04，`4fdc715`）**：原始矩陣在強制終止合成程序後等待退出逾時。根程序與後代改用各自的 Windows 事件接收退出要求，測試透過保留的控制代碼同步程序退出並核對退出碼。後代 PID 直接取自該控制代碼，避免全系統快照出現多個同父 PID 候選而誤判。另一個隔離回歸測試延遲第一份後代快照，重現測試的 400 ms 期限在安排程序退出前屆滿。矩陣改在掃描與預定退出完成、第一次嘗試終止程序時開始計算這段等待期限。18 格仍檢查清理結果、紀錄檔及程序存活狀態。
- **切換確認後必定失敗（2026-12-08 實機發現，修正 commit 見本行所在提交）**：按下 Windows 確認後，送出前的檢查以 `refreshWorkspaceMetadata=false` 重列帳號，Codex 此時不回工作區名稱與未選取的工作區，與核准時（`true`）的清單永遠對不上；MCP 回「切換代號無效」，系統匣回「已核准的切換目標已變更」，真切換一次都無法完成。改為兩次列表都用 `true`，新增兩個回歸測試（直接呼叫與 MCP 代號路徑），舊程式皆紅。

## 未解風險

R-25 第三次獨立審查（`5e0f890`）判定 FIX，確認 S1、S3、S4 已修。第四輪修復（2026-12-03，`8448458`）將本工具的派送鎖延長到瀏覽器登入有終局結果或逾時（U1），限制 shell 啟動等待（U2），將 MCP HMAC 代號綁定清單、改為單次使用並設定兩分鐘效期（U3），保存已確認的取消（U4），將逾期未知結果顯示為帶時間的歷史紀錄並以 Windows 寫透式替換寫入（U5），雙語變更紀錄補列協定限制與待驗收事項（U6）。

R-25 第四次獨立審查（`52adaa4`）判定 FIX，確認 U3 單次代號與 U4 取消結果已修。第五輪修復（2026-12-03，`9e684ce`）讓遺失切換回覆、啟動失敗且取消回 `notFound`、遺失登入通知與持鎖程序退出時，仍採用狀態檔中可讀出的原派送期限，逾時取消使用同一期限並保留未知結果（U1）；以可終止的瀏覽器 helper 隔離卡住的啟動（U2）；保留原嘗試時間並在期限到期時重新查詢（U5）；同步雙語 README、變更紀錄與安全文件（U6）。

R-25 第五次獨立審查（`76caf6f`）判定 FIX。第六輪修復（2026-12-03，`65d3a3c`）讓守護程式在狀態損毀後繼續運作、用 Windows Job 限制 helper 的逾時程序樹，並在面板時鐘超前時顯示未確認的歷史結果。

R-25 第六次獨立審查（`e40b88a`）判定 FIX。第七輪（2026-12-03，`dad0d0f`）修復對外狀態資料邊界、加入損毀期限回復，並在交接返回後保留 Job 內啟動的瀏覽器。

R-25 第七次獨立審查（`9c4bf03`）判定 FIX，確認 A2 已修，重現舊修改時間造成提早派送及成功交接後啟動器存活，並指出非零退出也會保留 Job 內程序、背景等待可能無限期持有控制代碼。第八輪修復（2026-12-03，`d864018`）。切換狀態檔損毀或無法讀取時，若能讀出有效的原期限，就沿用該期限。第八輪新增 75 秒期限與寫回機制，寫入失敗時以路徑保留記憶體期限。舊版寫入的隔離檔仍可能含原始內容。交接成功後，helper 在 Windows Job 內啟動的程序都可繼續執行，包括瀏覽器或啟動器。這次交接最多只能開啟剛核准的登入頁。helper 非零退出、交接失敗、逾時或取消時，會關閉 Job 並終止其中的程序。呼叫端可直接返回，背景等待有時限，結束時釋放程序控制代碼。已交給既有瀏覽器或系統代理的請求仍可能生效。雙語 README、CHANGELOG 與安全文件同步記錄此邊界。

R-25 第八次獨立審查（`a77e16b`）判定 FIX，接受 B2，並確認 B1 仍有提早派送的缺口。第九輪修復（2026-12-03，`5a354b5`）改以可讀損毀內容的 SHA-256 區分記憶體期限，並同步文件。B2 接受的限制。呼叫端可直接返回，背景等待執行緒獨占程序控制代碼，並在有時限的等待結束時釋放。若 Job 在 helper 的 `Start` 前建立或設定失敗，已開啟的 stdin 讀端由 Go 回收。

R-25 第九次獨立審查（`d59d703`）判定 FIX。D1 重現 Windows 獨占鎖下不可讀的 A 與 B 共用已到期的空雜湊期限，並指出可讀損毀的 A 在 B 之後重現時會重新封鎖。第十輪修復（2026-12-03，`0ffeba2`）。切換狀態檔可讀但損毀時，沿用仍能解析出的有效期限。缺少有效期限時，從首次偵測該內容起封鎖派送 75 秒，並嘗試寫回有效的 `unknown` 狀態，讓重啟後沿用同一期限。寫回失敗時會記錄固定訊息，狀態會顯示損毀原因。每次成功寫入或讀到有效狀態（含修復寫回的 `unknown`），就清除該狀態檔的全部損毀期限快取。兩次有效狀態之間，程序按 SHA-256 以八筆 FIFO 保留損毀期限（含已到期的期限）。A 在 B 之後重現時，若 A 的雜湊仍在快取內，就沿用 A 的期限，且命中不改變淘汰順序。新雜湊或已被淘汰、清除的雜湊再次出現時，若沒有可沿用的有效期限，就從這次偵測起封鎖 75 秒。若寫回失敗且守護程式重啟，記憶體期限會遺失，重啟後仍損毀且無有效期限的內容會重新封鎖 75 秒。切換狀態檔讀取失敗（如共用違規、存取遭拒或 I/O 錯誤）時，會持續封鎖派送並在狀態顯示原因，每次派送檢查都重新讀取。讀取失敗期間不套用 75 秒期限，也不使用空雜湊。恢復可讀後依正常規則處理，包括沿用有效期限或套用可讀損毀內容的規則。雙語 README、CHANGELOG 與安全文件已同步。

R-25 第十次獨立審查（`8b39437`）判定 FIX，確認不可讀分支與面板行為，重現修復成功後相同損毀仍沿用舊期限而提早放行（F1）。第十一輪修復（2026-12-03，`68d8866`）在有效狀態成功寫入或讀取時清空快取，並驗證本程序清空快取後，相同損毀重現且無有效原期限時，從新偵測起封鎖 75 秒。

R-25 第十一次獨立審查（`da0897c`）判定 FIX。F1 重現另一程序修復狀態後，本程序讀到修復前，相同損毀重寫卻沿用已到期的期限。F2 確認繁中系統匣和切換結果含問號亂碼。第十二輪修復（2026-12-03，`bda9542`）。可讀損毀先沿用可解析的有效期限。兩次有效狀態之間，程序以 SHA-256、檔案最後寫入時間與大小為鍵，用八筆 FIFO 保留損毀期限（含已到期的期限）。三項都相符且鍵仍在快取時，沿用原期限，期限已到則放行。相同內容以不同的最後寫入時間重寫時，會使用不同的鍵。若鍵為新建、已淘汰或已清除，且沒有可沿用的有效期限，就從這次偵測起封鎖 75 秒。成功讀取或寫入有效狀態會清空快取。雙程序測試覆蓋未被本程序讀到的修復。同步還原系統匣、切換結果及分支掃描發現的其餘繁中字串。

R-25 第十二次獨立審查（`5f2fc47`）判定 FIX，確認繁中文字串已復原。第十三輪（2026-12-03，`39d8eea`）記錄 I1 為已接受限制。維護者接受以下限制：若另一程序在修復後還原原本的損毀位元組並偽造原最後寫入時間，尚未讀到修復結果的程序可能命中已到期的快取期限而提前放行。能如此改寫狀態檔的程序也能用其他方式改變派送狀態。I2 改為遞迴檢查 `scripts/source` 下所有非測試 Go 檔案的字串常值，涵蓋 `account_switch_windows.go`。

R-25 合併後審查（2026-12-03，`4ea01dc`）判定 FIX。修復（`82ade27`）重建兩支 EXE 並同步來源雜湊，將切換器恢復與補強移至雙語 Unreleased，並為缺少程序建立時間的舊共用後端提供一次性重啟指引。既有程序身分檢查保留。維護者在場驗收仍待完成。

R-25 最終審查（`1d90fc9`）判定 FIX。審查確認 K2、K4 已修，並以隔離測試確認舊後端紀錄會回報 `shared_backend_restart_required`，且未進入確認或送出帳號 RPC。K3 修復（2026-12-04，`71a2732`）同步更新雙語文件與系統匣、內嵌面板、MCP 共用的提示，改由系統匣「開啟設定」關閉共用後端，確認關閉後再啟用，最後安全啟動 Codex。

R-25 殘餘邊界。公開 RPC 缺少原子式「閒置才切換」，外部用戶端可在活動檢查與送出之間開工。實驗 RPC、原生確認和瀏覽器 SSO 仍待維護者在場驗收。見 [帳號切換安全邊界](docs/ACCOUNT_SWITCH_SECURITY.md)。

- Codex Desktop `26.1117` 以後沒有官方 IPC 恢復通道（2026-11-22 查實），唯一的恢復路徑是共用後端。2026-11-23 維護者電腦已改用共用後端模式並實測接續成立（見 `docs/DECISIONS.md`「2026-11-23」）；但只要 Desktop 不是由安全啟動器（`scripts\launch-codex.ps1`）開的，就會回到官方 stdio、`recovery_mode=none`，只能監看。Desktop 自己開的任務接續、goal-limit 停止仍沒有在真實 host 驗到，見 `ROADMAP.md`。
- Actions 已啟用 push 觸發：2026-10-30 唯讀查詢確認 `855973b2f350377ea598cceea9369fc8bc565b14` 的 [CI run 40745326049](https://github.com/SanHsien/codex-auto-retry/actions/runs/40745326049) 為 `event=push`、`conclusion=success`（建立於 2026-10-28 18:27:41 UTC，即臺北時間 2026-10-29）。舊的 fork workflow 停用敘述已過期；不需再以手動觸發作為固定補救。`go test -race` 的 gcc 需求不變，此次本機維護驗收不涵蓋競態測試。
- 發佈檔未做程式碼簽章；單檔安裝程式是自解壓執行檔，SmartScreen 與防毒軟體可能示警。
- 繁體化後每次同步上游都要重跑轉換工具並人工對照 PowerShell 測試裡的字元碼常數。
- `scripts/status-smoke-test.ps1` 依賴本機實際安裝狀態，在沒安裝的電腦上失敗，改動前後相同。

## 啟動 fail-open smoke 複驗（2026-10-30）

- 基準：detached HEAD `855973b2f350377ea598cceea9369fc8bc565b14`；Windows 11 專業版 `10.0.26300`（build 26300）、PowerShell 7.6.9、Windows PowerShell 5.1.26100.9711；使用 repo 內附執行檔，不涉及安裝版更新。
- 隔離：子行程使用唯一暫存資料目錄、空 session roots、關閉預設 home 掃描；修正後另指定隔離 `CODEX_HOME`。`TEMP`／`TMP` 指向 repo 的 `dist/task-evidence/temp`；正式 User endpoint 僅讀取、比對，不寫入。
- 根因：舊測試只占用連接埠，沒有失效的共享後端 ownership 紀錄；當官方 IPC 可用時，controller preparation 可直接成功，所以連接埠衝突不保證觸發 fail-open。這是 smoke 前提過時，並非已證實的產品 fail-open 缺陷。
- 最小修正：建立已確認不在執行的 PID 之隔離 owned state，讓 startup gate 在 controller preparation 前執行 fail-open；同時核對設定與 heartbeat 都已停用共享模式。原因改查持久的 `shared-availability.json`，避免第一個 tick 更新 `controller_state` 後誤判；不修改產品 Go 程式或二進位檔。
- 先紅後綠使用同一入口（完整外層指令如下）；初次原版退出碼 1：`A failed shared backend was left enabled during startup.`；補診斷後仍為 1：`controller_state=ready; last_error=`。修正後退出碼 0：`Status=passed`、`StartupHeartbeat=True`、`SharedModeDisabled=True`、`FailOpenReasonPublished=True`、`FailOpenReason=codex_background_channel_unavailable`、`ProductionEndpointUntouched=True`。原始輸出分別保存在本機 `dist/task-evidence/startup-fail-open.log`、`startup-red.log`、`startup-green.log`（忽略的本機證據，不納入版本控制）。

```powershell
$env:TEMP = Join-Path (Get-Location) 'dist/task-evidence/temp'
$env:TMP = $env:TEMP
powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File scripts/startup-fail-open-smoke-test.ps1
```

這次複驗補上個別啟動情境的本機證據；CI 仍未直接執行這支 smoke，不能拿整體 CI 成功取代這項驗收。

## 接受、不改契約

- 上游既有 Go 核心二進位檔與命名管道 IPC 通訊架構（`\\.\pipe\codex-ipc`）完整保留。
- 上游既有 PowerShell 部署與管理腳本（`release/windows/` 與 `scripts/`）完整保留。

## 尚未宣稱範圍

- 非 Windows 作業系統（macOS / Linux）不在本 fork 支援與驗收範圍內。
- 永久失效之登入憑證不在自動續跑範圍內，需由使用者於 Codex Desktop 重新登入。
## 2026-11-27：安全啟動冷開準備時限

安全啟動冷開後端時，準備時限只有 6 秒，短於後端自身最長 12 秒的就緒等待。`de6cc20`（2026-11-27）將 worker 時限調為 18 秒、啟動器請求有效期調為 20 秒，仍保留請求到期及官方連線備援。回歸測試在修正前失敗，修正後通過。真機紀錄只有 `backend_prepare_failed`，仍須安裝新版後驗收桌面接續。

### 2026-12-05 協定冒煙修正

- `12f9bc0` 允許指定本機 Codex CLI 給兩支隔離測試。空回應測試會等待 app-server 實際退出，再清除其獨立目錄。首次嘗試在清理時遇 Windows EPERM。修正後兩支測試皆以結束碼 0 完成。證據涵蓋空回應後保留原對話內容的接續，以及達上限後封鎖 active goal。正式 Desktop 原生切換與自然失敗接續仍待實機驗收。

### 2026-12-08 真機測試後續

- A（2026-12-10，`9d40a30`）帳號切換曾被 19 筆舊的傳輸停止紀錄阻擋。切換持鎖時沿用守護程式的恢復資格，保留未來仍可能恢復的紀錄對切換的阻擋，並略過已過期紀錄。回歸測試覆蓋兩種舊停止原因。
- B（2026-12-10，`9d40a30`）系統匣改在首次看到有效的 `codex_restart_required` 狀態時提示使用安全啟動入口，每次狀態持續期間提示一次，並遵守通知設定。啟動健康檢查維持既有降級流程。真機日誌的 `codex_background_channel_unavailable` 同時涵蓋舊程序不存在、所有權無法驗證與端點無回應，現有證據無法判定是哪一步失敗。
- B（2026-12-11，`4f5b60f`）假 runtime 重現 `prepared` 後第一次路由尚未通過驗證，舊啟動器送出第二筆恢復。worker 每次受理恢復都先清理再準備後端，且該次掃描的心跳在 `prepared` 之後才發布。現在收到 `prepared` 就在原 44 秒預算內重驗，且送出 Desktop 前仍完整檢查。`desktop-launch.json` 保留每次請求前後的路由原因、檢查細項和 worker 回覆。2026-12-11 真機兩次 `prepared` 後仍走官方路由，最後一次已知原因為 `shared_not_verified`。當時缺少該檢查的細項，待維護者以新版驗證首次失敗的條件及後端 PID。
- B 根因（2026-12-11，`fe2e275`）真機加記檢查細項後，每次失敗都是 `executable_hash_unavailable`：從 PowerShell 7 以 `Start-Process` 啟動的 Windows PowerShell 5.1 繼承 PowerShell 7 的 `PSModulePath`，`Get-FileHash` 所在模組載不進來（`CommandNotFoundException`）。啟動器現在於 5.1 移除 PowerShell 7 的模組目錄，執行檔雜湊改用 .NET 計算；迴歸測試以帶 PowerShell 7 模組路徑的 5.1 子程序重現，修補前失敗、修補後通過。
- B 啟動健康檢查（2026-12-12，`30cc092`）Windows 測試以假開機時間重現舊紀錄的 PID 消失、PID 重用、舊執行檔移除和雜湊變更。確認程序紀錄早於本次開機且無持久路由時，沿用原本的埠、啟動及所有權檢查，由新後端原子替換舊紀錄。日誌新增 `detail`，`status.json` 保留 `startup_failure_category` 和 `startup_failure_detail`。原始真機事件的細項仍待新版重開機確認。

## 2026-12-12：桌面捷徑執行舊版安全啟動器

- 2026-12-11 發現從原始碼升級後，桌面捷徑指向新版執行環境，卻因缺少本機啟動器而使用 v1.2.0 外掛中的指令碼。修正於 `0452dea`（2026-12-12）。安裝和部署會複製啟動器與相依指令碼，啟動管理員優先使用執行環境的副本，僅在版本相符時使用外掛備援，並在狀態與視窗標示版本不符。
- 2026-12-12 封裝迴歸測試（`8bb9ce3`）：以含 `..\` 的暫存路徑重現相同錯誤。執行環境的探針已成功執行，舊測試卻因子程序回報正規化路徑而誤判。兩份探針改寫入各自的來源標記，並核對安裝到執行環境的指令碼雜湊。

## 2026-12-12：v1.4.3 部署與安全啟動

- **背景服務安裝失敗（`31493ad`，2026-12-12）**。從 PowerShell 7 直接呼叫 Windows PowerShell 5.1 與經部署程序 runner 呼叫時，探針收到相同的安裝開關與工作目錄。在測試 host 中，兩者的標準輸入、輸出和錯誤皆已重新導向。只有 runner 把 7 的模組路徑傳給 5.1，令 `Get-FileHash` 找不到。只從安裝子程序環境移除 `PSModulePath` 後，使用相同 180 秒上限的探針成功。背景服務安裝失敗現在會附上兩個輸出流各自有長度上限的末尾內容。
- **升級回復遇到接合點（`31493ad`，2026-12-12）**。只允許指定使用者設定檔的 `.agents` 是本機磁碟接合點。操作外掛清單前解析實體位置，並檢查實體路徑的各層與最終檔案；新交易記錄此目的地。外掛與交易樹內仍拒絕重新解析點。回復先驗證路徑和快照，之後才停止 watchdog；停機後若回復失敗，嘗試重新啟動原先運行的 watchdog，並保留 journal。隔離測試使用真實 NTFS 接合點，以及模擬註冊失敗來驗證回復和服務處置。
- **安全啟動紀錄未更新（`31493ad`，2026-12-12）**。唯讀取樣看到 15:30 開啟的 ChatGPT 行程 PID 49708 實際連到共用後端 PID 20036 的本機 49621 埠，當時的啟動記錄仍只留下 13:56。既有程序事件與日誌無法還原 15:30 的寫入例外。隔離測試以檔案分享鎖重現原子替換失敗且舊 JSON 保留；修正後會在 `desktop-launch.log` 記下當次路由、結果、指令碼位置及例外。紀錄失敗時已送出的桌面啟動可以繼續。

## 2026-12-25：同一對話分成多個紀錄檔時重複讀取

- **P1，已修**：`migrateFileCursor` 只比對對話 ID，把同一對話的另一個分段檔當成「搬到封存目錄的同一個檔」，兩檔每輪互搶讀取位置。實機（v1.4.4）量到讀取 114.9 MB/s、2,091 次/秒，啟動 11.7 天累計 62 TB；一個 357 MB 的封存檔每輪從中段重讀，舊失敗事件被重播並排入重試。改為檔名相同才移交位置，回歸測試 `TestScanSessionsKeepsOneCursorPerRolloutSegment` 先紅後綠。
- **P2，已修**：`daemon.log` 只在啟動時輪替，實機長到 219 MB。改為執行中也輪替，測試 `TestLoggerRotatesWhileRunning`。
