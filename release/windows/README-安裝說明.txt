Codex Auto Retry 1.4.5 - Windows x64 安裝說明 / Installation Guide
==================================================================

（English version follows the Chinese section.）

適用環境
--------
- Windows 10 / 11 64 位元系統
- 電腦上已安裝並至少啟動過一次 Codex App
- 只寫入目前使用者的資料夾，不需要系統管理員權限
- 不需要預先安裝 Go、Node.js 或其他開發執行環境

使用單一執行檔（Codex-Auto-Retry-<版本>-windows-x64.exe）時
------------------------------
- 不需要解壓縮。雙擊後會開啟圖形化「安裝與控制中心」視窗：可一鍵安裝或更新（並可勾選「建立桌面捷徑」）、開啟啟動管理員、開啟參數設定、開啟設定與日誌資料夾、檢視執行日誌、緊急停用、解除安裝，或解壓縮安裝包。
- 安裝後會自動在 Windows「開始功能表 > Codex Auto Retry」建立捷徑，並登錄至「已安裝的應用程式」，日後不必再找原本下載的 .exe 也能隨時管理或解除安裝。
- 也可以直接帶參數執行，不顯示視窗：-install（可加 -create-desktop-shortcut）、-startup-manager、-safe-disable、-uninstall（加 -remove-data 連資料一併清除）、-extract <資料夾>、-cli（改用傳統文字選單）。

安裝步驟
--------
1. 先把整個 ZIP 壓縮檔解壓縮到一個普通資料夾中（切勿直接在壓縮檔預覽視窗裡雙擊執行）。
2. 先完整結束 Codex App，再雙擊「安裝.cmd」。安裝器會自動驗證包完整性並啟動後端守護服務。
   如果 Codex 仍在執行，會彈出中文提醒；儲存工作並結束後按一下「重試」即可繼續。取消或等待超過五分鐘會安全結束，不會強制關閉 Codex。
3. 等待黑色主控台視窗顯示「安裝完成。 / Installation succeeded.」後按任意鍵關閉。
4. 安裝完成後，Windows 右下角通知區域會出現獨立的 Codex Auto Retry 系統匣圖示。
5. 檢查連線狀態與恢復通道：
   - 雙擊系統匣圖示開啟「設定」視窗檢視目前狀態：
     * 【推薦 / 新版 Codex】：若狀態顯示「Codex 已接入官方恢復通道」，說明您的 Codex 支援原生 IPC 通道。無需進行任何額外設定，直接正常開啟 Codex 即可享受自動靜默恢復！
     * 【相容 / 舊版 Codex】：若狀態顯示「Codex 未接入共用後端」，如需開啟靜默恢復，請在系統匣設定中勾選「啟用共用後端」並通過健康檢查；之後完整結束 Codex，透過解壓縮目錄下的「安全啟動Codex.vbs」（或啟動管理員中的「安全啟動 Codex」）啟動 Codex 即可。
6. 驗證是否安裝成功：
   開啟 Codex App 新建一個任務，傳送提示詞：「開啟 Codex Auto Retry 管理面板」。若能正常彈出內嵌管理面板並顯示心跳健康，即代表就緒！

版本特性說明（1.4.5）
--------------------
1.4.5 修正：
- 一個對話的紀錄分成多個檔案時，不再每次掃描都重讀，CPU 與磁碟讀取恢復正常。
- 執行期間日誌也會輪替，不再無限長大。

1.4.4 修正：
- 從 PowerShell 7 執行安裝時，背景服務安裝不再因模組路徑而失敗；失敗時會顯示子程序的錯誤輸出。
- 安裝失敗後的自動還原接受使用者資料夾的 .agents 接合點，還原失敗也會把背景服務重新啟動。
- 安全啟動寫不了啟動紀錄時，會把原因記到 desktop-launch.log。

1.4.3 修正：
- 修正打包後的啟動管理員測試誤判，1.4.2 的修正（安全啟動捷徑不再用舊版啟動器、重開機後自動恢復共用後端）在此版正式發布。

1.4.2 修正：
- 「安全開啟 Codex」捷徑不再執行外掛資料夾裡的舊版啟動器：安裝時把啟動器放進執行環境，外掛與執行環境版本不符時拒絕使用備援並提示重新安裝。
- Windows 重開機後，若共用後端只剩上次開機留下的紀錄，守護程式會在原埠啟動並驗證新的後端，不必再手動用安全入口重開；失敗時記錄具體原因。

1.4.1 修正：
- 「安全開啟 Codex」從 PowerShell 7 環境啟動時，不再因模組路徑而無法驗證共用後端、退回官方模式（自動接續因此失效）。
- 守護程式回報共用後端已準備後，啟動器在原時限內重新驗證，不再重複要求恢復而重啟後端；desktop-launch.json 記錄每次檢查細項。

1.4.0 新增與修正：
- 切換帳號／工作區一律跳出 Windows 原生確認視窗（預設焦點在「取消」），送出前重新核對目標帳號，避免切到錯的工作區。
- 修正確認後必定失敗（「切換代號無效」）；修正已過期的舊停止紀錄永久擋住切換。
- Desktop 不是從安全入口開啟、自動接續無法進行時，系統匣會提示一次「完全關閉 Desktop，再用安全入口重開」。
- 不再自動接續 `codex exec` 任務（失敗後程式已結束，接續只會浪費額度）。
- 降低背景服務閒置時的讀取與子程序開銷。

1.3.0 新增與修正：
- 面板會顯示額度預計恢復的時間，並用一句話說明任務停止的原因與下一步；停止的任務可以按「放棄」移出佇列。
- 修正背景服務反覆讀取整個 codex.exe（約 400 MB），以及閒置時反覆重寫狀態檔。
- 修正共用後端清理容易逾時並反覆重試；Codex 開著或有其他程式連線時，會保留後端，等全部關閉後再清理。
- 支援新版 Codex Desktop（26.1117 以上）的後端判斷；額度用完時，會等到重置後再重試。

1.2.0 新增：
- 單一執行檔雙擊改為開啟圖形化「安裝與控制中心」視窗（installer-gui.ps1），支援勾選建立桌面捷徑、直接開啟設定與日誌資料夾、檢視 daemon.log 與即時檢視安裝輸出。
- 安裝時自動建立 Windows「開始功能表 > Codex Auto Retry」捷徑資料夾與目前使用者的「已安裝的應用程式」登錄項目（HKCU Uninstall），解除安裝時自動清理。
- 設定視窗、啟動管理員、安裝控制中心與系統匣右鍵選單均直接顯示設定檔與日誌路徑（%LOCALAPPDATA%\CodexAutoRetry），並提供「開啟設定資料夾」與「檢視執行日誌」按鈕。
- 全新設計專屬應用程式圖示（嵌入所有 .exe 與視窗）與五種狀態（監控中、復原中、倒數等待、已暫停、已停止）的高辨識度彩色系統匣圖示。

1.1.0 新增：
- 設定視窗的任務佇列改為顯示 Codex 任務標題（滑鼠停在上面可看完整 ID），並新增「重新整理」與「重新偵測中斷任務」按鈕。
- 取消等待中的重試後，任務改為「已取消」保留在佇列 24 小時，選取後按「重新開始」即可接回。
- 「重新偵測中斷任務」會找出最近 24 小時最後一輪因可重試錯誤中斷、之後沒有再繼續的任務，列為「偵測到中斷」，不會自動送出。

1.0.0 是本 fork 自己的版本線（產品邏輯對應上游 sybxxx/codex-auto-retry 0.7.12）：
- 整套繁體中文／英文雙語：設定視窗、啟動管理員、內嵌面板與系統匣可切換語言，安裝與錯誤訊息中英並列。
- 單一執行檔 Codex-Auto-Retry-<版本>-windows-x64.exe：雙擊直接管理，不必解壓縮。
- 修復：Codex 設定裡有失效的外掛清單時，全新安裝不再中止。
上游 0.7.12 的修復全部保留（官方 IPC 恢復、登入異常恢復上限、PowerShell 5.1 安裝誤判、關閉提醒與重試按鈕等）。

啟動管理與緊急停用
------------------
- 雙擊「啟動管理員.cmd」：
  開啟獨立的圖形管理視窗（無多餘黑框），可檢視真實的開機啟動命令、supervise 監督行程、心跳、共用後端與端點狀態；支援一鍵啟閉開機自啟、啟動/停止守護服務、開啟參數設定、開啟設定資料夾與檢視執行日誌。
- 「安全啟動Codex.vbs」：
  僅在後端身份和健康檢查通過後，將本地端點安全傳遞給目前啟動的 Codex；如果後端異常或關閉，會自動回退到官方直連模式，絕不修改 Windows 全域永久環境變數。
- 雙擊「安全停用.cmd」：
  一鍵緊急回退指令碼。如果 Codex 啟動異常，雙擊此指令碼會立即停用共用後端、清理外掛自身的啟動項與本地端點，讓 Codex 徹底回到純淨官方環境。
  （注：本指令碼僅清理 Codex Auto Retry 自身的登錄檔與行程，絕不會刪除任何聊天記錄或 API 金鑰）。

系統匣設定指南
------------
雙擊右下角系統匣圖示即可開啟設定視窗：
- 任務佇列監控：即時檢視目前處於等待重試或活躍狀態的任務，以及最近一次倒數計時。
- 設定與日誌快速入口：狀態列上方直接顯示資料目錄（%LOCALAPPDATA%\CodexAutoRetry），並可一鍵「開啟設定資料夾」或「檢視執行日誌」。
- 雙重安全防線（防無窮迴圈與防配額耗盡）：
  * 「本次故障恢復」上限（預設 15 次，最高可調至 1000 次）：限制同一段故障期間的最大重試總次數。
  * 「連續無進展」上限（預設 5 次，最高可調至 100 次）：若重試未產出任何可見助手回覆或工具呼叫，達到上限即主動停止並標記該任務，防止無限空耗 Token。
- 等待退避策略：
  支援「固定間隔」、「等差線性遞增」以及「翻倍指數遞增」，可自訂首次等待、步長與最大等待封頂時間。產生可見回覆後，連續計數自動清零並重置等待時間。
- 介面語言：設定視窗、啟動管理員與管理面板都能一鍵切換繁體中文與英文，三者共用同一個語言設定。
- 提醒說明：系統匣中的通知開關僅控制外掛達到重試上限時的系統通知。Codex 自帶的「ChatGPT finished a turn」彈窗屬於主程式行為，如需關閉可在 Codex「設定 > 一般 > 通知 > 輪次完成通知」中選「從不」。

Codex 內嵌管理面板
------------------
在 Codex 任意任務中輸入「開啟 Codex Auto Retry 管理面板」，即可直接叫出基於 MCP 建置的原生內嵌面板：
- 可檢視目前任務佇列、倒數計時、一鍵立即重試（Retry Now）或取消重試。
- 支援全域暫停自動重試。
- 可修改後備重試文字（預設「繼續」）。在普通對話中，外掛優先執行「原地靜默續接（無新增使用者泡泡、不重發舊訊息以防重複工具副作用）」；只有當本地 Codex 不支援靜默續接時，才會傳送該後備文字。
- 目標模式（Goal Mode）原生恢復：支援 Codex 目標模式自動恢復，且嚴格遵循使用者/AI 的主動暫停狀態，暫停期間絕不擅自恢復。

解除安裝與徹底清理
--------------
1. 標準解除安裝：
   雙擊「解除安裝.cmd」、從開始功能表／Windows「已安裝的應用程式」選擇解除安裝，或在安裝控制中心點選「解除安裝（保留設定）」，即可自動停止背景服務、移除開機啟動項、開始功能表／桌面捷徑與 Codex 外掛註冊。預設會保留您的重試設定、歷史狀態和執行日誌，以便日後重新安裝繼續生效。
2. 徹底刪除資料：
   在安裝控制中心點選「完整清除（含資料）」，或在解壓縮目錄下開啟 PowerShell 執行：
   powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\uninstall-release.ps1 -RemoveData

關鍵檔案與目錄說明
------------------
- 外掛原始碼目錄：%USERPROFILE%\plugins\codex-auto-retry
- 守護行程與執行狀態：%LOCALAPPDATA%\CodexAutoRetry
- 設定檔路徑：%LOCALAPPDATA%\CodexAutoRetry\config.json
- 執行日誌路徑：%LOCALAPPDATA%\CodexAutoRetry\logs\daemon.log
- 開始功能表捷徑：%APPDATA%\Microsoft\Windows\Start Menu\Programs\Codex Auto Retry
- Codex 外掛註冊快取：%USERPROFILE%\.codex\plugins\cache
- 開機自啟登錄檔項：HKCU\Software\Microsoft\Windows\CurrentVersion\Run\CodexAutoRetry

安全與隱私說明
--------------
- 安裝程式會先對照 SHA256SUMS.txt 驗證安裝包中所有二進位與指令碼的雜湊值。
- 本工具為完全本地執行的開源工具，僅解析任務生命週期狀態碼，絕不讀取、儲存或上傳任何使用者訊息、程式碼內容、工具參數或 API 金鑰。
- 目前尚未購買昂貴的商業程式碼簽章憑證，因此安裝時 Windows SmartScreen 可能提示「未知發行者」，請認準官方 GitHub Releases 發佈的 SHA-256 雜湊值。

常見問題排查
------------
- 安裝器提示找不到 Codex：請先正常啟動一次官方 Codex App 並進入主介面，關閉後再執行「安裝.cmd」。
- 安裝後在 Codex 中看不到外掛：必須在 Codex 中「新建一個任務/會話」才能載入新外掛；已經在進行的舊會話不會自動重新讀取外掛清單。
- 提示「請重新啟動一次 Codex」：完整結束 Codex 軟體後重新開啟即可。
- 永久失效的帳號登入：若帳號被封禁或登入已徹底過期，仍需在 Codex 中重新掃碼/登入，外掛無法繞過帳號身份驗證。


==================================================================
English
==================================================================

Requirements
------------
- Windows 10 / 11, 64-bit
- Codex App installed and started at least once
- Writes only to the current user's folders; no administrator rights needed
- No Go, Node.js, or other developer runtime needed

Single executable (Codex-Auto-Retry-<version>-windows-x64.exe)
--------------------------------------------------------------
- No extraction needed. Double-click it to open the graphical Installer & Control Center window: install or update (with an optional Desktop shortcut), open the startup manager, open retry settings, open the config & log folder, view daemon.log, safe-disable, uninstall, or extract the package.
- Installing creates Start Menu shortcuts under "Codex Auto Retry" and registers a per-user entry in Windows "Installed Apps", so you can manage or uninstall anytime without keeping the downloaded .exe.
- Flags skip the window: -install (add -create-desktop-shortcut for a Desktop shortcut), -startup-manager, -safe-disable, -uninstall (add -remove-data to delete all data), -extract <folder>, -cli (use the classic text menu).

Install (ZIP)
-------------
1. Extract the whole ZIP into a normal folder (do not run files from the archive preview).
2. Fully exit Codex App, then double-click 安裝.cmd. The installer verifies the package and starts the background service.
   If Codex is still running, a bilingual reminder appears; save your work, exit Codex, and choose Retry. Cancel, or waiting more than five minutes, ends safely and never force-closes Codex.
3. When the console shows "Installation succeeded.", press any key to close it.
4. A Codex Auto Retry icon appears in the notification area.
5. Check the recovery channel: double-click the tray icon to open Settings.
   * Newer Codex: "Codex is on the official recovery channel" means native IPC works; nothing else to set up.
   * Older Codex: "Codex is not on the shared backend" means silent recovery needs the shared backend. Enable it in Settings (it runs a health check), fully exit Codex, then start Codex with 安全啟動Codex.vbs or the startup manager's "Launch Codex safely".
6. In a new Codex task, send "Open Codex Auto Retry management panel". The embedded panel with a healthy heartbeat means you are ready.

Startup manager and emergency tools
-----------------------------------
- 啟動管理員.cmd: a window showing the startup command, supervisor, heartbeat, shared backend, endpoint state, and config/log paths; turn sign-in startup on or off, start or stop the service, open settings, or open the config/log folder.
- 安全啟動Codex.vbs: passes the local endpoint to Codex only after the backend passes its identity and health checks; otherwise Codex falls back to the official direct mode. Global environment variables are never changed.
- 安全停用.cmd: emergency rollback. Disables the shared backend and removes the plugin's own startup entries and endpoint so Codex returns to the official setup. It never deletes chats or API keys.

Settings window
---------------
- Live task queue with countdowns.
- Direct buttons to open the config & log folder (%LOCALAPPDATA%\CodexAutoRetry) and view daemon.log.
- The queue shows Codex task titles (hover for the full ID), with Refresh and Find Interrupted buttons. A cancelled retry stays in the queue as Cancelled for 24 hours and can be restarted; Find Interrupted lists tasks from the last 24 hours whose last turn failed with a retryable error and was never continued. Nothing found this way is retried automatically.
- Two safety limits: per-outage recovery limit (default 15, up to 1000) and no-progress limit (default 5, up to 100).
- Fixed, linear, or exponential waits with configurable first wait, step, and maximum.
- Language toggle shared with the startup manager and the panel.
- The notification switch only covers the plugin's retry-limit alerts. Codex's own "ChatGPT finished a turn" pop-up is set in Codex under Settings > General > Notifications.

Embedded management panel
-------------------------
Send "Open Codex Auto Retry management panel" in any Codex task to view the queue and countdowns, retry or cancel, pause globally, edit the fallback retry prompt (default "繼續"), and switch the language. Normal conversations use silent in-place continuation; the fallback text is sent only when Codex cannot continue silently. Goal mode recovers natively and respects pauses.

Uninstall
---------
1. Double-click 解除安裝.cmd, uninstall from Start Menu / Windows "Installed Apps", or click Uninstall in the Installer & Control Center. Settings, state, and logs are kept by default.
2. To delete everything, click "Remove All (+Data)" in the Installer & Control Center, or open PowerShell in the extracted folder and run:
   powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\uninstall-release.ps1 -RemoveData

Files and folders
-----------------
- Plugin: %USERPROFILE%\plugins\codex-auto-retry
- Service and state: %LOCALAPPDATA%\CodexAutoRetry
- Config file: %LOCALAPPDATA%\CodexAutoRetry\config.json
- Log: %LOCALAPPDATA%\CodexAutoRetry\logs\daemon.log
- Start Menu shortcuts: %APPDATA%\Microsoft\Windows\Start Menu\Programs\Codex Auto Retry
- Codex plugin cache: %USERPROFILE%\.codex\plugins\cache
- Startup entry: HKCU\Software\Microsoft\Windows\CurrentVersion\Run\CodexAutoRetry

Security and privacy
--------------------
- The installer checks every file against SHA256SUMS.txt first.
- Runs locally only; reads task lifecycle markers, never messages, code, tool arguments, or API keys.
- Not code-signed, so SmartScreen may say "Unknown publisher"; compare the SHA-256 on the GitHub release page.

Troubleshooting
---------------
- "Codex CLI was not found": start Codex App once, close it, then install again.
- Plugin missing in Codex: open a new task; running sessions do not reload the plugin list.
- "Restart Codex once": fully exit Codex and open it again.
- A permanently expired sign-in still needs a fresh login in Codex; the plugin cannot bypass authentication.
