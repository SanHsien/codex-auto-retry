# 路線圖

> 本 repo 後續工作的單一真相源。做完一項，就在同一個 commit 刪掉那一列；新工作只加在這裡。
> 現況段的 GitHub 數字是 2026-11-08 依 `main` `c19b1e6` 查的快照，已安裝版本與 `scripts/build-info.json` 是 2026-11-23 實查；開工前先重查。

## 現況
這是 Windows Codex Desktop 自動接續守護工具的維護 fork（[AGENTS.md:7](AGENTS.md)）。2026-11-08 `gh` 查詢：`c19b1e6` 的 CI、CodeQL 為 success，code scanning 開啟告警 0 筆，最近 release 為 v1.2.0；issues 停用，未查到 issue。2026-11-14 以 `scripts/install.ps1` 安裝 `966329c` 重建的 `scripts/bin`（面板技術細節保留展開），已安裝的 `%LOCALAPPDATA%\CodexAutoRetry\codex-auto-retry.exe` 與 `codex-auto-retry-mcp.exe` 的 SHA-256 都是 `D3FD195FA22C92ED153D73FDA64B28A9635F6CAE732801CCE7E97A94AB60DE2A`，等於當時的 `scripts/build-info.json`。2026-11-21 修好 R-20、R-21 後重建，2026-11-22 完全關閉 Codex Desktop 後以 `scripts/install.ps1` 裝上：兩個已安裝 exe 的 SHA-256 都是 `1E849611EF072EE00F3854A73B9BBD6DD90703342CEB99D064966F9A337E95EA`，等於 `scripts/build-info.json`，`status.json` 的 `build_source_hash` 等於 build-info 的 `source_hash`（`82C69F56…58F3`）。同日用 `scripts/launch-codex.ps1` 重開 Codex Desktop（`OpenAI.Codex_26.1117.4957.0`）後，`recovery_mode` 仍是 `none`。同日查實原因：Desktop `26.1117` 起不再提供官方 IPC 路由，app-server 也改由 NodeService host 啟動；傳輸判斷已修（R-22），同日又改成原生查詢、一次約 30 毫秒（R-23）。2026-11-23 維護者決定改用共用後端：關閉 Desktop 後以 `scripts\install.ps1 -EnableSharedAppServer` 裝上（兩個 exe `BEF7DEB6…31B7`，`build_source_hash` `0545E9F4…C2DF`，皆等於 build-info），再用 `scripts\launch-codex.ps1` 開 Desktop：`recovery_mode=shared_websocket`、`controller_state=ready`，一筆 503 失敗的 CLI 任務被接著跑完，見 `docs/DECISIONS.md`「2026-11-23」。額度等待與面板修正仍在 Unreleased；深掃報告（2026-10-27）指出當時已安裝版尚未更新、真實 MCP host 未驗，已於 2026-11-08 核對，見上（[CHANGELOG.md:11](CHANGELOG.md)）。

## 近期：可以直接動手

| 項目 | 為什麼 | 驗收方式 | 建議執行者 | 證據 |
| --- | --- | --- | --- | --- |
| 在真實主機驗收 R-25 帳號切換 | 隔離測試涵蓋 SSO 期間的派送鎖、終局結果、重啟後的持久期限、損毀狀態的 75 秒回復、損毀期限以 SHA-256、最後寫入時間與大小為鍵、相同內容以不同最後寫入時間重寫會改用不同的鍵、命中已到期的鍵即放行、有效狀態讀寫後清空八筆 FIFO、不可讀時持續暫停派送直到可讀，以及識別碼邊界、helper 成功保留交接程序與失敗時清理 Job，以及面板時鐘超前。維護者接受以下限制：若另一程序在修復後還原原本的損毀位元組並偽造原最後寫入時間，尚未讀到修復結果的程序可能命中已到期的快取期限而提前放行。能如此改寫狀態檔的程序也能用其他方式改變派送狀態。原生互動、瀏覽器與實驗 RPC 相容性仍待驗收 | 獨立審查沿用五項必修、GoalStop、確認逾時、預設不切換及確認後連線埠變更的測試，並核對 CHANGELOG 與雙語 README。維護時段驗收系統匣冷載入、原生取消與確認、面板重新整理、執行中 Codex 工作拒絕、一次維護者核准的實際切換（若需 SSO，優先驗收預設瀏覽器未啟動時能開啟頁面、登入期間暫停派送，結束後恢復），以及重連後查詢結果 | 維護者在場 | [帳號切換安全邊界](docs/ACCOUNT_SWITCH_SECURITY.md) |
| 追蹤 R-24（`codex.exe` 雜湊快取）並量測正式服務的讀取量 | 修正已於 2026-12-01 安裝，R-26 已記錄共用模式關閉時的取樣，共用模式開啟的取樣納入 R-29 | 與 R-29 正式量測一併確認，`codex-auto-retry run` 至少 5 分鐘沒有反覆讀取整個 `codex.exe`；共用模式開啟與關閉時都要量，並比較 `port_conflict` 與 `memory_probe` 的次數 | 艦隊長／維護者 | REVIEW.md R-24 |
| 安裝 R-28，確認不再接續 `codex exec` 任務 | 安裝前，失敗的 ai-inbox 審查仍可能被自動接續並消耗額度 | 和維護者約時間，完全關閉 Codex 且沒有 Codex 工作時安裝，並保留共用模式（`-EnableSharedAppServer`）。`codex exec` 任務失敗時，日誌要出現 `reason=scripted_run`，而且沒有排入重試；桌面版對話仍可自動接續 | 艦隊長／維護者 | REVIEW.md R-28 |
| 續查 R-29 的閒置寫入與自動接續 | 第八次審查確認探測、選埠與延後判斷沿用 `origin/main`。啟動須建立 Job、指派並恢復暫停的程序，記錄核心建立時間。`origin/main` 直接啟動並記錄當下時間。持有已發布的 Job 時，根程序退出後仍可終止成員，`origin/main` 此時只移除紀錄。原生查詢可在 CIM 不可用時接受後端，也可能因程序讀取或同步權限不足拒絕 CIM 可驗證的後端。隔離測試覆蓋掃描前、中、後根程序與曾驗證後代的退出判定。矩陣用保留的控制代碼識別後代，以獨立事件和程序控制代碼同步合成程序退出，並在掃描與預定退出後才開始計算程序退出等待期限，另有事件與慢速掃描回歸測試。快照測試覆蓋距上次完整讀取達 60 秒後的首次快照會重讀。Claude 於 2026-12-03 記錄已安裝至本機，Codex 開啟時閒置讀取由 2.95 MB/s 降至 117 KB/s，60 秒無 PowerShell 子程序，寫入來源仍未釐清 | 維護者授權且沒有 Codex 工作時安裝。共用模式開啟後使用安全啟動器，閒置 5 分鐘確認沒有定期 PowerShell，並比較同一資料量下守護程式的平均讀取量 | 維護者 | REVIEW.md R-29 |
| 在真實 Codex Desktop／MCP host 驗證實際接續與 goal-limit 停止 | 其餘面板與 MCP 操作已在 2026-11-14、11-21、11-22 三次真實 host 驗收完成，細節見 `docs/DECISIONS.md`。還沒驗兩件事。第一，Desktop 自己開的任務的實際接續：2026-11-23 共用後端模式下已驗到 CLI 任務被接續（`retry action accepted … action=conversation_continue`），桌面版自己的對話還沒有。第二，goal-limit 停止不可誤放棄：需要進行中的目標，加上供應商回空回應。另外 11-22 的「等待中任務可見」與「立即重試」是直接呼叫已安裝的 MCP 程式驗的，沒有在面板上用滑鼠點 | host 有可用的恢復通道之後（`26.1117` 以上是 `controller_state=ready`，舊版是 `official_ipc_ready`）：在桌面版開一筆可拋棄任務並取得真實失敗，紀錄出現派送成功（舊版是 `official_ipc_turn_started`），任務接著跑；goal-limit 停止的項目在面板沒有「放棄」按鈕（`can_dismiss=false`）；面板上對等待中的任務按一次「立即重試」，紀錄出現 `retry expedited` | Claude 主 session（agent-desktop 在 host 內操作；實體點擊前 `focus-window` 須成功，維護者在用電腦時不做；重開 Desktop 前先確認沒有進行中的對話） | [docs/DECISIONS.md](docs/DECISIONS.md)「2026-11-22」「2026-11-21」；[CHANGELOG.md:14](CHANGELOG.md)；commit `16a28f0` |

## 中期：等條件成立再做
| 項目 | 觸發條件 | 驗收方式 | 建議執行者 | 證據 |
| --- | --- | --- | --- | --- |
| 驗收安全啟動路由，定位重開機時的健康檢查降級 | 維護者安裝修正版。若再遇重開機降級，取得當次 daemon 診斷 | 確認啟動管理員列出的安全啟動指令碼位於執行環境。完全關閉 Desktop 後用「安全開啟 Codex」捷徑啟動一次，確認 `desktop-launch.json` 為 `shared`／`verified`、守護程式為 `shared_websocket`／`ready`，且已驗證的後端 PID 沿用。有回退時查看 `recovery_attempts` 和最終 `route_detail`。重開機時的 `codex_background_channel_unavailable` 另行確認是舊程序退出、所有權檢查失敗或端點未就緒 | 維護者 | [2026-12-08 真機測試後續](REVIEW.md#2026-12-08-真機測試後續) |
| 真機驗收重開機後的共用後端恢復 | 維護者安裝修正版，保留已啟用共用後端的紀錄後重新啟動 Windows | 登入後、開啟 Desktop 前，確認共用模式仍啟用、舊紀錄已由通過驗證的新後端 PID 替換；再透過安全啟動入口確認 `shared`／`verified` 且沿用該 PID。若降級，擷取 daemon 的 `category`／`detail` 與 `status.json` 的啟動失敗欄位 | 維護者 | [2026-12-08 真機測試後續](REVIEW.md#2026-12-08-真機測試後續) |
| 真機驗收 v1.4.3 部署問題的修正版 | 維護者安排維護時段，完全關閉 Desktop | 從 PowerShell 7 部署新套件，保留現有設定檔接合點並啟用共用後端及桌面捷徑。確認 watchdog 運行，從捷徑啟動一次，確認 `desktop-launch.json` 更新。若寫入失敗，查看 `desktop-launch.log` | 維護者 | [2026-12-12 部署與安全啟動](REVIEW.md#2026-12-12v143-部署與安全啟動) |
| 處理 R-26 複審列出的三個少見情況 | 出現 `shared_app_server_migration_deferred` 但桌面版沒開、安全啟動器誤報 `desktop_already_running`，或清理一直被恢復要求中斷 | 先重現，再個別修正：`Ensure` 要重啟已確認無回應的後端時，舊連線會擋住重啟；讀不到路徑的 `Codex.exe` 會被視為桌面版；恢復要求檔案無法改名時，清理可能一直被取消，也不會等 60 秒。每項都有先失敗、後通過的測試，且不可放寬使用中後端的保護 | 艦隊長 | REVIEW.md R-26 |
| `launch-codex.ps1` 的 worker 新鮮度門檻仍是固定 15 秒 | 啟用共用後端（`shared_app_server_enabled=true`）且掃描比輪詢慢的機器上，`launch-codex.ps1` 回報 `worker_not_fresh` 或略過共用後端恢復請求 | 先在隔離資料目錄重現（`status.json` 心跳 20～60 秒舊、`scan_interval_ms` 35000、worker 活著）；判斷門檻要不要跟著實測間隔放寬——安全啟動器的準備請求有效 20 秒，worker 最多用 18 秒，放寬門檻前要一起看請求期限；`launch-codex-smoke-test.ps1` 與 Windows gate 通過 | Codex | [scripts/launch-codex.ps1:95](scripts/launch-codex.ps1)、[scripts/launch-codex.ps1:158](scripts/launch-codex.ps1)；R-20 只修了面板、MCP 與啟動管理員 |
| 發布包含接續與面板修正的新版本 | 安裝、真實 host 與必要 smoke 驗收通過，維護者授權發布 | 同步所有版本欄位；`scripts/build-release.ps1` 產出來源雜湊一致的套件，驗證安裝及回復；release、tag、檔案皆指向已驗 SHA | Codex | [docs/DECISIONS.md:80](docs/DECISIONS.md)、[docs/DECISIONS.md:84](docs/DECISIONS.md)、[README.md:149](README.md) |
| 擴充額度時間格式 | 真實錯誤出現目前不支援的時間格式 | 去識別化錯誤先成為失敗案例，驗證日期、時區與重置後排程，Go 測試及 Windows gate 通過 | Codex | 深掃報告（2026-10-27）「24 小時制」；[scripts/source/quota_wait.go:35-36](scripts/source/quota_wait.go)（`usageLimitResetPattern` 只收 `h:mm am/pm`）；[docs/DECISIONS.md:3](docs/DECISIONS.md) |
| 重評子代理轉父任務續跑 | 假 Codex 能驗證父 thread 的 StartTurn 語意，或維護者明確接受真機風險 | 證明不對忙碌父任務重複送回合，保留原 ownership 與停止條件，測試涵蓋 owner 缺失與回復 | Claude Opus | [docs/DECISIONS.md:19](docs/DECISIONS.md)；深掃報告（2026-10-27）「刻意不做／延後」 |

## 刻意不做
| 不做什麼 | 理由 | 什麼情況下重新考慮 |
| --- | --- | --- |
| 自動重啟舊停止任務或略過關閉／需重啟的 Codex 狀態 | 使用者決定與重複回合邊界見 [docs/DECISIONS.md:19](docs/DECISIONS.md) | 維護者手動重試，或另立有可驗證語意的需求 |
| 保存供應商原始錯誤全文 | 現行面板只顯示去識別原因代碼；保存原文涉及隱私取捨 | 維護者確認保存範圍、遮罩與保留期限 |
| 為無共同祖先 merge 或重寫歷史 | 既定同步方式見 [AGENTS.md:48](AGENTS.md) | 維護者另立歷史遷移需求 |

## 維護方式
每週依 [tools/upstream_baseline.json](tools/upstream_baseline.json) 查上游差量，逐筆判斷後 cherry-pick 或最小重做；理由記 [docs/DECISIONS.md](docs/DECISIONS.md)。依賴升級須重建面板與 Go 二進位檔，檢查 build-info 與來源一致；產品變更跑 Windows gate 與產品 smoke，發布前補真實安裝及 host 驗收。
