# 變更紀錄

本專案所有顯著變更均記錄於此檔。

格式基於 [Keep a Changelog](https://keepachangelog.com/zh-TW/1.1.0/)，
並遵循 [語意化版本](https://semver.org/lang/zh-TW/)。
本紀錄僅追蹤本 fork 的維護歷史；上游發佈紀錄請參閱 [`docs/releases/`](docs/releases/)。

[English](CHANGELOG.en.md) | 繁體中文

## [Unreleased]

### Added
- **Codex 帳號與工作區切換**：啟用共用後端後，可從系統匣或內嵌面板選擇帳號／工作區；面板以遮罩與編號顯示身分，原生確認視窗顯示完整目標。
- **面板：每個任務一眼看懂狀態**：等待額度的任務顯示「預計幾點恢復」，停止的任務用一句白話說明原因與下一步，並可展開「技術細節」（任務 ID、故障類別、原因代碼、故障／停止／額度恢復時間）；停止的任務新增「放棄」（垃圾桶）按鈕與 MCP 工具 `dismiss_retry`，只把佇列項目移除，不動 Codex 任務；面板在手機寬度不會橫向捲動。

### Fixed
- **帳號切換的派送封鎖（R-25）**。重試與指令佇列會在切換持鎖期間暫停。持鎖程序退出後，若狀態檔仍記錄切換未確認（`unknown`），派送會等到送出前記錄的 75 秒期限到期。舊紀錄缺少期限時，使用嘗試時間加 75 秒。若沒有狀態檔或已保存終局結果，便可恢復派送。切換狀態檔可讀但損毀時，沿用仍能解析出的有效期限。缺少有效期限時，從首次偵測該筆損毀寫入起封鎖派送 75 秒，並嘗試寫回有效的 `unknown` 狀態，讓重啟後沿用同一期限。寫回失敗時會記錄固定訊息，狀態會顯示損毀原因。每次成功寫入或讀到有效狀態（含修復寫回的 `unknown`），就清除該狀態檔的全部損毀期限快取。兩次有效狀態之間，程序以 SHA-256、檔案最後寫入時間與大小為鍵，用八筆 FIFO 保留損毀期限（含已到期的期限）。三項都相符且鍵仍在快取時，沿用原期限，期限已到則放行。相同內容以不同的最後寫入時間重寫時，會使用不同的鍵。若鍵為新建、已淘汰或已清除，且沒有可沿用的有效期限，就從這次偵測起封鎖 75 秒。維護者接受以下限制：若另一程序在修復後還原原本的損毀位元組並偽造原最後寫入時間，尚未讀到修復結果的程序可能命中已到期的快取期限而提前放行。能如此改寫狀態檔的程序也能用其他方式改變派送狀態。若寫回失敗且守護程式重啟，記憶體期限會遺失，重啟後仍損毀且無有效期限的內容會重新封鎖 75 秒。切換狀態檔讀取失敗（如共用違規、存取遭拒或 I/O 錯誤）時，會持續封鎖派送並在狀態顯示原因，每次派送檢查都重新讀取。讀取失敗期間不套用 75 秒期限，也不使用空雜湊。恢復可讀後依正常規則處理，包括沿用有效期限或套用可讀損毀內容的規則。到期前在同一期限內嘗試取消已知的後端登入。切換代號只能用一次，兩分鐘後失效。公開 RPC 缺少原子式「閒置才切換」，其他用戶端仍可在最後一次活動檢查與切換送出之間開始工作。維護者在場的真機驗收仍待完成。
- **帳號切換狀態與瀏覽器交接（R-25）**。瀏覽器 helper 最多等五秒，且受同一切換期限限制。交接成功後，helper 在 Windows Job 內啟動的程序都可繼續執行，包括瀏覽器或啟動器。這次交接最多只能開啟剛核准的登入頁。helper 非零退出、交接失敗、逾時或取消時，會關閉 Job 並終止其中的程序。呼叫端可直接返回，背景等待執行緒獨占程序控制代碼，並在有時限的等待結束時釋放。若 Job 在 helper 的 `Start` 前建立或設定失敗，已開啟的 stdin 讀端由 Go 回收。父程序在交接完成前退出也會觸發 Job 清理。已交給既有瀏覽器或系統代理的要求仍可能生效。面板在記錄的期限重查一次，若仍回傳 `unknown`，就顯示未確認的歷史結果。損毀狀態的隔離紀錄只保存可取得的檔案大小、修改時間與 SHA-256，對外原因僅使用固定代碼。舊版寫入的隔離檔仍可能含原始內容。
- **帳號切換（R-25）**：系統匣與面板都使用原生 Windows 確認。送出前核對原後端程序、目標、Codex 工作與重試狀態。切換期間協調本工具的重試和指令。MCP 只收到編號與切換代號，上次送出的結果可重新查詢。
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
