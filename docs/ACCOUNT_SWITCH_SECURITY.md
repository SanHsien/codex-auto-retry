# 帳號切換安全邊界 / Account switch security boundaries

2026-11-30；R-25，尚未安裝 / not installed。

```text
MCP / panel -> process TryLock -> file lock -> retry state -> owned list
                                                  -> exact pair -> Windows Yes/No/Cancel
tray click -> process TryLock -> file lock -> retry state -> owned list -> exact pair
             -> retry + config recheck -> fresh hash + process + listener ownership
             -> switch RPC -> proven active target / local browser / unconfirmed
```

## 協定與來源 / Protocol and sources

- [MCP Apps 2026-01-26 specification](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx)：`_meta.ui.visibility=["app"]` 隱藏模型工具，但保留同 server app 呼叫；不使用被規格否決的平面 `ui/visibility`。
- [OpenAI Apps SDK reference](https://developers.openai.com/apps-sdk/reference/)：`openai/visibility="private"` 是相容欄位，`openai/widgetAccessible=true` 保留 app 使用。Visibility 不是授權邊界，server 仍強制原生確認。
- [Go MCP SDK v1.6.1 protocol.go](https://github.com/modelcontextprotocol/go-sdk/blob/v1.6.1/mcp/protocol.go)：本 repo `go.mod` 版本；`DestructiveHint`、`OpenWorldHint` 是 `*bool`，`IdempotentHint` 是 bool（省略時 false）。切換分別設為 true、true、false。
- 唯一允許的 auth host：**`auth.openai.com`**。[官方 Codex login server DEFAULT_ISSUER](https://github.com/openai/codex/blob/main/codex-rs/login/src/server.rs) 明列 `https://auth.openai.com`；repo 原有 `TestSwitchAccountSessionRPCBrowserLoginRequired` 也使用此主機。只接受 `https://auth.openai.com` 或明確 `:443`；拒絕 userinfo、非預設埠、尾點、子網域、IP、IDN 與仿冒主機。其他 SSO／政府登入主機未取得證據，一律拒絕，請改由 Codex 登入。
- [官方 app-server README：Workspace switching (experimental)](https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md#workspace-switching-experimental) 已記載 `accountSession/list`、`accountSession/switch`、`refreshWorkspaceMetadata`、`allowBrowserLogin`，以及 SSO 的 `loginId`、`authUrl`。因此它們是**有文件的實驗介面**，不是穩定契約；未查詢本機執行中的 Codex 版本或協定。上游明載切換會關閉載入中的 threads，失敗會嘗試回復。

Sources checked 2026-11-30. These links describe metadata and protocol, not evidence of compatibility with the owner's installed server.

## 邊界與限制 / Boundaries and limitations

- `ValidateOwned` 會呼叫 `adoptSharedServerState` 改寫版本，並 probe；切換改用 `validateAccountOwnership`，只讀 state、home、endpoint、執行檔雜湊、程序身分與監聽 socket PID，不會 Ensure、採用、遷移或變更環境。清單沿用 R-24 快取；切換連線前重新讀取雜湊。
- Windows 確認使用同步 `MessageBoxTimeoutW`，Yes/No/Cancel、預設 No；原生 timeout 銷毀視窗，不做無界 fallback 或背景視窗。取消中的呼叫可能等到視窗關閉或最多 30 秒才返回，但取消後即使按 Yes 也不送 switch RPC。無互動桌面或 API 失敗一律拒絕。
- 目標標籤來自目前清單，每個欄位最多 120 Unicode 字元，移除控制、格式（含雙向控制）及行／段分隔字元。面板透過 `textContent` 顯示文字，MCP 身分以遮罩及編號顯示；登入 URL／ID 不回傳也不記錄。
- 程序內使用單一 TryLock；tray 與 MCP 以同一資料目錄的排他檔案鎖互斥，第二個請求立即拒絕，不排隊。鎖涵蓋確認、RPC 與開啟瀏覽器，所有返回路徑都釋放。
- 直接讀取完整 `state.json`，不依心跳新鮮度隱藏工作；pending、awaiting（含 starting/running）與 goal-stop 皆阻擋。不存在、損壞、null 或不支援版本一律拒絕。確認後重查，未改重試排程器。
- **剩餘競態**：state 最後檢查後，daemon 仍可能新增／派送重試；daemon 不持有切換鎖。ownership 檢查與 WebSocket 連線之間也有作業系統狀態變更窗口。這不是跨程序原子身分交易；不能宣稱競態完全消除。
- 瀏覽器登入是待完成狀態，單次 switch 不宣稱成功；使用者須在 Codex 確認。鎖不會跨越整段外部登入流程。
- 本輪只跑工作樹隔離測試與建置：沒有安裝、重啟、查詢正式服務、正式 app-server、Desktop，亦未讀取真實憑證／session。兩支既有 live Go probes 改為 skip；它們不算 live 驗收通過。測試登錄存取改為記憶體替身，預設 home、資料目錄與快取置於工作樹內。

The retry scheduler and external browser login are not transactional with switching. Live installation and Desktop/MCP host acceptance remain separate from these isolated checks.
