# 變更紀錄

本專案所有顯著變更均記錄於此檔。

格式基於 [Keep a Changelog](https://keepachangelog.com/zh-TW/1.1.0/)，
並遵循 [語意化版本](https://semver.org/lang/zh-TW/)。
本紀錄僅追蹤本 fork 的維護歷史；上游發佈紀錄請參閱 [`docs/releases/`](docs/releases/)。

[English](CHANGELOG.en.md) | 繁體中文

## [Unreleased]

### Changed
- **不再自動接續 `codex exec` 任務**：`codex exec` 失敗後程式就會結束，自動接續的結果沒有程式接收，只會消耗額度，也可能和呼叫端自己的重試重複。現在只看對話檔第一行 `session_meta` 的 `source`，是 `exec` 就不排入重試；接續的回合中途消失時，也不會再排一次。服務啟動時，會清掉先前存下、之後還會自動送出的 `exec` 重試，包括還沒送出的手動重新開始。在桌面版或互動式 CLI 建立的對話不受影響，讀不到來源時也照舊重試；由 `codex exec` 建立、之後改在桌面版或 CLI 繼續的對話，仍視為 `exec`。最近 24 小時內的任務，通常可以用「重新偵測中斷任務」找出來，再手動重新開始（目標進行中、紀錄檔太大，或接續的回合沒留下結果就消失的除外）。手動送出時如果連線失敗，可能會再送一次；但接續的回合失敗後，不會再自動重試。

### Fixed
- **降低守護程式的閒置讀取與子程序開銷**：系統匣與管理狀態只有在能確認 `state.json` 的檔案身分及內容未變時，才重用任務資料。共用後端改用 Windows 原生查詢確認身分，無須定期啟動 PowerShell。程序必須仍在執行，建立時間須在記錄的啟動時間前後 15 秒內，映像路徑須與記錄在清理後忽略大小寫相符。命令列只接受啟動器的參數順序與完整端點：`-c features.code_mode_host=true app-server --analytics-default-enabled`、選用的 `-c mcp_servers.codex_app={…}`，最後接 `--listen <端點>`。缺值、多餘旗標及 `--listen=<端點>` 都會拒絕。8.3 短檔名、`\\?\` 前綴及 junction 等別名若使映像路徑與記錄不符，後端會視為非本工具所有。MCP 覆寫值須符合實際產生器的規則。本工具啟動且仍持有 Job Object 控制代碼的後端，以該 Job Object 終止根程序及後代。守護程式重啟會失去 Job Object 控制代碼，重啟前啟動的後端改用採用路徑的有界快照重掃。該路徑只終止能驗證身分的程序，最後一次快照後才出生的後代可能存活。若清理開始時根程序已退出且無 Job 可供驗證後代，會移除舊紀錄，讓新後端可啟動。無法讀取紀錄、停止已驗證的程序或刪除紀錄時會回報清理未完成。啟動時，無法驗證為自家存活後端的紀錄不會阻擋啟動或觸發終止程序。允許換埠時，即使舊埠仍被占用，新後端也可使用空閒埠。已驗證的後端最多等候 12 秒就緒，桌面版關閉後才嘗試替換。替代後端必須完成 WebSocket 初始化並確認監聽埠屬於該程序，才可發布新紀錄並嘗試停止原程序。替代程式缺少、無法執行或未就緒時，保留原程序及紀錄。停用共用模式後，未完成的清理先等待 60、120 秒，第三次失敗後每 10 分鐘再試，直到清理成功。狀態的 `last_error` 同時顯示清理原因與掃描錯誤。

### Security
- 面板的間接相依套件 `cross-spawn` 從 7.0.6 升到 7.1.2，修補 Windows 命令注入漏洞（[GHSA-ghv9-86vm-4v8m](https://github.com/advisories/GHSA-ghv9-86vm-4v8m)，critical）。面板沒有使用這個套件，打包結果也不含它，因此已發布的版本不受影響。

## [1.3.0] - 2026-12-01

### Added
- **面板：每個任務一眼看懂狀態**：等待額度的任務顯示「預計幾點恢復」，停止的任務用一句白話說明原因與下一步，並可展開「技術細節」（任務 ID、故障類別、原因代碼、故障／停止／額度恢復時間）；停止的任務新增「放棄」（垃圾桶）按鈕與 MCP 工具 `dismiss_retry`，只把佇列項目移除，不動 Codex 任務；面板在手機寬度不會橫向捲動。

### Fixed
- **閒置時仍反覆寫入狀態檔**：即使沒有新事件，每輪掃描仍會重寫整個 `state.json`，並強制存到磁碟。維護者的檔案約 3 MB，平均每秒寫入約 1.5 MB。現在內容沒有變動就不重寫；有變動、上次寫入失敗，或檔案大小、修改時間與上次寫入後不同時，仍會立即寫入。
- **共用後端清理反覆失敗**：共用模式關閉且 Codex 已關閉時，清理流程只有 2 秒，卻要做兩次身分檢查，容易逾時，而且每次掃描都會重試並啟動 PowerShell。現在清理最多可用 20 秒；失敗後等 60 秒再試。Codex 仍開著而延後清理時，不受這個等待時間影響。安裝或安全啟動器有要求時，清理會先停下來。另外，清理現在也認得主程式名稱為 `Codex.exe` 的桌面版；桌面版開著、其他程式仍連著後端，或無法讀取連線狀態時，都不會關閉後端。關閉前會再檢查一次。
- **守護程式反覆讀取整個 `codex.exe`**：定期確認共用後端是不是自己啟動的時，每次都會重算約 400 MB 的 `codex.exe` 雜湊。共用後端關閉且 Codex 還開著時，每輪掃描算兩次；開啟時，約每 10 秒算兩次。維護者電腦上每秒讀取 140 MB 以上。現在檔案沒有變動就沿用上次的雜湊；檔案 ID、大小、修改時間或變更時間任一項不同，就重新計算。`StopOwned` 清理流程終止程序前，仍會重新讀取整個檔案確認。掃描間隔不變。
- **Codex Desktop `26.1117` 以後認不出桌面版的後端**：新版 Desktop 改由 NodeService 子行程啟動 `codex.exe app-server`，傳輸判斷只認主行程的直接子行程，所以回報 `unknown`。現在也接受這個子行程，條件是它的父行程是已驗證的 Desktop 主行程、執行檔相同。注意：`26.1117` 起 Desktop 不再提供 `codex-ipc` 路由，沒有開共用後端時仍然只能監看與列出故障，這次修正不會改變這一點。開共用後端並用安全啟動器開 Desktop 時，2026-11-23 在 `26.1117.4957.0` 實測：連到共用埠的正是這個子行程，失敗的任務會被自動接續。
- **傳輸判斷常常逾時**：判斷 Codex Desktop 用哪種傳輸的檢查原本是一段 PowerShell（`Get-CimInstance Win32_Process` 加 `Get-NetTCPConnection`），在維護者電腦上一次要 5～15 秒，上限 20 秒，機器忙時就回報 `controller_timeout`。改成直接用 Windows API 讀行程樹與 TCP 連線表，同一台機器上一次約 30 毫秒；判斷規則（主行程 → 同執行檔的 NodeService host → `codex.exe app-server`）不變。
- **守護程式正常卻顯示「未執行」**：心跳逾時原本固定為 `max(4×輪詢, 15 秒)`，掃描比輪詢慢的機器上，面板、MCP 與啟動管理員把活著的守護程式判成未執行，並藏起等待中與執行中的任務。worker 現在在 `status.json` 寫出實測的心跳間隔 `scan_interval_ms`，逾時改為 4 個實際心跳週期（至少 15 秒）。
- **`last_scan_at` 倒退**：`time.Ticker` 送出的是排定時間，前一輪掃描超時後那個值已經過時，心跳因此往回跳。掃描改用當下時間。
- **等額度超過 1 小時才停止的任務會從面板消失**：「故障太舊就不顯示」的判斷，對等待額度的任務改從額度重置時間起算，不再從故障時間起算。
- **面板技術細節**：面板定時重新整理後，依完整任務 ID 保留各筆展開或收合狀態，任務移除後清除對應狀態。
- **啟動 fail-open 冒煙測試**：改以隔離的已停止共享後端紀錄觸發啟動故障，避免官方 IPC 可用時只占用連接埠而誤判；故障原因改查持久紀錄，並補上本機先紅後綠證據與 Actions 啟用狀態。
- **額度用完後不再永久放棄重試**：錯誤文字含「try again at …」時，重試排在重置時間之後，自動恢復視窗也從重置時間起算；控制端暫時連不上（含子代理 thread 的擁有者不在）時，`rate_limit` 類別改為退避重試而不是連續 3 次就停止。`usage limit` 與帶 plan/billing 字樣的額度訊息歸為 `rate_limit`。
- **`controller_unavailable` 根因**：桌面傳輸檢查的 PowerShell 在機器忙碌時超過 8 秒被中止，而生命週期探測的預算只有 5 秒。檢查逾時放寬為 20 秒、探測預算為 45 秒，逾時改回報 `controller_timeout`。

### Security
- 暫時移除尚未發布的 Codex 帳號與工作區切換（`79bb539`）。原版本讓模型可以透過 MCP 直接切換，也沒有確認連線的後端身分。加強防護並通過審查後再重新加入。
- 面板打包移除 Zod 的動態 `Function`（CodeQL `js/bad-code-sanitization`），並在建置時檢查產出不含 `new Function(`。

## [1.2.0] - 2026-10-17

### Added
- **圖形化安裝與控制中心（`release/windows/installer-gui.ps1`）**：直接雙擊 `Codex-Auto-Retry-<版本>-windows-x64.exe` 時改為開啟現代化 WinForms 視窗（取代原本的 `1~6` 黑色命令列選單），支援一鍵安裝／更新、可勾選「建立桌面捷徑」與「啟用外掛共用後端」、即時顯示安裝輸出、開啟啟動管理員、開啟參數設定、開啟設定與日誌資料夾、檢視 `daemon.log`、緊急安全停用、解除安裝（保留設定或完整清除）與解壓縮安裝包。新增 `-cli`（改用傳統文字選單）與 `-create-desktop-shortcut` 命令列參數。
- **Windows 開始功能表與「已安裝的應用程式」整合（`scripts/shell-integration.ps1`）**：安裝時自動將獨立管理腳本與圖示部署至 `%LOCALAPPDATA%\CodexAutoRetry`，建立「開始功能表 > Codex Auto Retry」捷徑群組（啟動管理員、參數設定、開啟設定與日誌資料夾、安全停用、解除安裝）與選用的桌面捷徑，並登錄至目前使用者的 `HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\CodexAutoRetry`，解除安裝時自動完整清理。
- **設定檔與日誌路徑透明化**：在設定視窗（`scripts/source/ui/settings.ps1`）、啟動管理員（`scripts/startup-manager.ps1`）、安裝控制中心與系統匣右鍵選單（`scripts/source/tray_windows.go`）直接顯示資料目錄（`%LOCALAPPDATA%\CodexAutoRetry`）、設定檔（`config.json`）與執行日誌（`logs\daemon.log`），並新增「開啟設定資料夾」、「檢視執行日誌」與「開啟啟動管理員」快速按鈕／選單項目。
- **全新應用程式圖示與五態彩色系統匣圖示（`tools/generate_icons.py`、`scripts/source/tray_icons_windows.go`）**：以純標準庫產生多解析度（16/24/32/48/256 px）`.ico` 與 PE COFF `.syso` 資源，內嵌至所有 Windows `.exe` 執行檔與視窗標題列；系統匣改用 32-bit ARGB 抗鋸齒動態圖示，依 `running`（青綠）、`active`（亮藍）、`waiting`（琥珀橘）、`paused`（灰藍）、`stopped`（珊瑚紅）五種狀態即時變換。

## [1.1.1] - 2026-10-08

### Fixed
- 從 PowerShell 7 終端機執行安裝執行檔或 `.cmd` 時，安裝在「驗證發佈檔」失敗，顯示找不到 `Get-FileHash`。原因是繼承了 PowerShell 7 的模組路徑（`PSModulePath`），讓 Windows PowerShell 5.1 載入不相容的模組；現在啟動前會清掉這個變數。從檔案總管雙擊不受影響。

## [1.1.0] - 2026-10-05

### Added
- 設定視窗的任務佇列顯示 Codex 任務標題（讀 Codex 的 `session_index.jsonl`，只取標題，不讀對話內容、不儲存也不寫進日誌；滑鼠停留顯示完整 ID）。標題只在本機設定視窗顯示，不放進回傳給 Codex 的面板資料。
- 「重新整理」與「重新偵測中斷任務」按鈕；面板也有「重新偵測」，新增 MCP 工具 `rescan_interrupted_tasks`。重新偵測會找出最近 24 小時最後一輪因可重試錯誤中斷、之後沒有再繼續的任務，列為「偵測到中斷」，等使用者按重新開始，不會自動送出。

### Changed
- 取消等待中的重試不再直接移除，改為「已取消」保留在佇列 24 小時，可按重新開始接回；在 Codex 手動繼續該任務後自動清除。

### Fixed
- 控制指令原本接受空白的任務 ID。

## [1.0.0] - 2026-10-04

本 fork 改用自己的語意化版本線，從 1.0.0 起算；產品邏輯對應上游 `sybxxx/codex-auto-retry` 0.7.12。先前的 `0.7.12-fork.N` 已全部收進這一版，release 頁只保留 1.0.0。

### Added
- 整套繁體中文／英文雙語：
  - 設定視窗、啟動管理員、內嵌管理面板與系統匣共用一個語言設定（`ui-language.json`，預設繁中），面板右上角與啟動管理員都能切換；新增 MCP 工具 `set_ui_language`。
  - 系統匣提示與通知、面板回覆訊息、佇列名稱、重試上限警告依語言顯示。
  - 安裝程式、執行檔選單、`.cmd` 入口、命令列進度與錯誤訊息（約 160 條）一律中英並列；記憶體警示與關閉 Codex 提示也改為中英並列。
  - MCP 工具標題與說明改為中英並列；安裝說明文字檔加上完整英文版。
- `assets/panel_en.png`：英文版面板截圖。
- 契約測試：命令列與錯誤訊息必須中英並列、含中文的腳本必須有 BOM、面板靜態文字必須有英文。

### Changed
- 版本號：外掛、背景服務、面板改為 `1.0.0`，發佈檔名為 `Codex-Auto-Retry-1.0.0-windows-x64.*`。
- 面板等待策略按鈕改為「翻倍／等差／固定」（英文 Double／Linear／Fixed），兩種語言都能放成一行。
- `tools/convert_zh_hant.py` 只轉換真的含簡體字的行，避免把已是繁體的字（登錄、通過、項目）誤改。

## [0.7.12-fork.5] - 2026-10-03

### Changed
- 執行檔改名為 `Codex-Auto-Retry-<版本>-windows-x64.exe`（拿掉 `-setup`）。
- 啟動管理員改為繁體中文介面（狀態欄位、按鈕、確認對話框），右上角可切換英文，語言偏好與設定視窗共用。
- 安全啟動失敗與找不到安全啟動程式的提示視窗改為繁體中文。
- `assets/startup_manager.png` 重拍為繁體中文介面。
- 直接雙擊執行檔改為顯示繁體中文選單：安裝或更新、開啟啟動管理員、緊急停用、解除安裝、解除安裝並刪除資料（需輸入 Y 確認）、取出整包檔案，並顯示這個安裝檔與電腦上已安裝的版本。原有參數保留，另新增 `-install` 可略過選單直接安裝。

## [0.7.12-fork.4] - 2026-10-03

### Added
- 單檔安裝程式新增 `-startup-manager`，用安裝檔就能開啟啟動管理員（狀態、開機啟動、啟停服務、解除安裝）。
- `tools/capture_screenshots.ps1`：用暫存假資料重拍 `assets/` 截圖。

### Changed
- `assets/settings_zh.png`、`settings_en.png`、`panel.png` 重拍為繁體中文與目前版本的介面。

## [0.7.12-fork.3] - 2026-10-03

### Fixed
- 全新安裝時，只要 Codex 設定裡有任何一個來源已失效的外掛市集（例如資料夾已刪除），`codex plugin list --json` 就會失敗，安裝程式因此以 `configuration_error` 中止。現在改為退回只列出本外掛所屬的市集；解除安裝腳本同樣處理。錯誤訊息補上用 `codex plugin list` 查原因的提示。

## [0.7.12-fork.2] - 2026-10-03

### Added
- 單檔安裝程式 `Codex-Auto-Retry-<版本>-windows-x64-setup.exe`（`scripts/installer/`）：雙擊即安裝，另支援 `-uninstall`、`-remove-data`、`-safe-disable`、`-extract`。
- `tools/convert_zh_hant.py`：把上游簡體產品字串轉成臺灣繁體，同步上游後可重跑。

### Changed
- 系統匣、設定視窗、內嵌面板、MCP 工具說明與安裝提示改為繁體中文；預設後備重試文字由「继续」改為「繼續」（既有設定不受影響）。
- `release/windows/` 入口改名為 `安裝.cmd`、`解除安裝.cmd`、`啟動管理員.cmd`、`安全啟動Codex.vbs`、`README-安裝說明.txt`。

### Fixed
- `scripts/build-release.ps1` 打包清單仍指向已改名的 `README_zh.md`，導致無法產生發佈檔；改為 `README.md` 與 `README.en.md`，並加入契約測試。
- 移除 `*_nonwindows.go` 後重建 `scripts/bin/` 兩個執行檔與 `scripts/build-info.json`，來源雜湊重新對齊。
- 在原始碼的 `release\windows\` 直接執行 `安装.cmd` 時，`deploy.ps1` 改為明確說明缺少 `release-manifest.json` 以及正確安裝方式；README 補上從原始碼安裝的步驟。
- `docs/project-map.md` 移除已刪除的非 Windows 檔案說明；`.gitignore` 移除 `.DS_Store` 並忽略 `scripts/source/*.exe`。

## [0.7.12-fork.1] - 2026-10-02

### Added
- 初始化 SanHsien 專用之 Windows-first 維護型 fork。
- 建立繁體中文入口主檔 [`README.md`](README.md)，英文鏡像設為 [`README.en.md`](README.en.md)。
- 移除非 Windows 平台之 Go stub 程式碼（`*_nonwindows.go`）與相關檔案，專注純 Windows 11 原生架構。
- 移除簡體中文 README 檔案。
- 建立 AI 維護指引單一真相源 [`AGENTS.md`](AGENTS.md)。
- 建立 Fork 關係說明 [`FORK.md`](FORK.md) 與授權宣告 [`NOTICE.md`](NOTICE.md)。
- 加入 `.cursor/rules/no-upstream-pr.mdc` 機器層防護，防止誤向上游開 PR。
- 建立 Windows 原生本機開發與維護門禁腳本 `tools/dev_check.ps1`。
- 建立上游水位檢查工具 `tools/check_upstream_updates.py` 與基準點 `tools/upstream_baseline.json`（鎖定 baseline `867da68`）。
- 建立依賴新鮮度追蹤器 `tools/check_dependency_freshness.py` 與相對連結檢查器 `tools/check_links.py`。
- 建立文件與決策紀錄：[`docs/UPSTREAM.md`](docs/UPSTREAM.md)、[`docs/DECISIONS.md`](docs/DECISIONS.md) 與 [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md)。
- 建立全庫風險快照 [`REVIEW.md`](REVIEW.md)。
