# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
This log tracks maintenance changes in this fork only; upstream releases are documented in [`docs/releases/`](docs/releases/).

English | [繁體中文](CHANGELOG.md)

## [Unreleased]

### Changed
- **`codex exec` tasks are no longer continued automatically**: the `codex exec` process exits when its turn fails, so nothing receives the result of an automatic retry. It only used quota and could duplicate the caller's own retry. A task is now skipped when `source` in the `session_meta` record on the first line of its session file is `exec`. If a continued turn disappears, it is not queued again either. On startup, the watchdog clears saved `exec` retries that could still be sent automatically, including manual restarts that have not been sent yet. Conversations started in Desktop or the interactive CLI are unaffected, and a task is still retried if its source cannot be read. A conversation created by `codex exec` still counts as `exec` if you later continue it in Desktop or the CLI. Find Interrupted can usually list skipped tasks from the last 24 hours so you can restart them, except those with an active goal, a very large session file, or a continued turn that disappeared before recording a result. If sending a manual restart fails, it may be sent again, but if the continued turn fails, it is not retried automatically.

### Fixed
- **Reduced idle reads and child-process overhead**: Tray and management snapshots reuse task data only when `state.json` file identity can be confirmed and the file is unchanged. Shared backend ownership checks use native Windows queries, eliminating periodic PowerShell launches on that path. The process must be running, its creation time must be within 15 seconds of the recorded start, and its image path must match the recorded path after cleaning and ignoring case. Only the launcher’s argument order and exact endpoint are accepted: `-c features.code_mode_host=true app-server --analytics-default-enabled`, the optional `-c mcp_servers.codex_app={…}`, then `--listen <endpoint>`. Missing values, extra flags, and `--listen=<endpoint>` are rejected. Path aliases such as 8.3 short names, `\\?\` prefixes, and junctions are rejected when they cause the image and recorded paths to differ. Backends launched via those aliases are then treated as unowned. The MCP override must conform to the launcher generator’s rules. Cleanup terminates the root and descendants through the Job Object held for backends this tool starts. Restarting the watchdog loses the Job Object handle, so backends started before the restart fall back to bounded snapshot rescans. Only verified processes are terminated on this path. A descendant born after the final snapshot can survive. If the root has already exited and no job is available to verify descendants, cleanup removes the stale record so a replacement backend can start. An unreadable record, a verified process that cannot be stopped, or a record that cannot be deleted is reported as incomplete cleanup. Startup records that cannot be verified as a live backend owned by this tool never block startup or cause a process to be terminated. When changing ports is allowed, a replacement can start on a free port while the old port remains occupied. Startup gives a verified backend up to 12 seconds to become ready and attempts replacement only after Desktop closes. The replacement must complete WebSocket initialization and own the listening port before startup publishes its record and attempts to stop the original. If the replacement executable is missing, cannot start, or does not become ready, the original process and record are preserved. With shared mode disabled, incomplete cleanup retries after 60 and 120 seconds, then every 10 minutes until it succeeds. The status `last_error` includes the cleanup reason alongside any scan error.

### Security
- Updated the panel's transitive dependency `cross-spawn` from 7.0.6 to 7.1.2 to fix a Windows command injection vulnerability ([GHSA-ghv9-86vm-4v8m](https://github.com/advisories/GHSA-ghv9-86vm-4v8m), critical). The panel does not use this package, and it is not in the bundle, so released versions are not affected.

## [1.3.0] - 2026-12-01

### Added
- **Panel: see each task's state at a glance**: tasks waiting for quota show when it is expected back, stopped tasks explain the reason and next step in one plain sentence and expand to "Technical details" (task ID, failure class, reason code, failed/stopped/quota-reset times); stopped tasks get a Dismiss (bin) button and an MCP tool `dismiss_retry` that only removes the queue entry and never touches the Codex task; the panel no longer scrolls horizontally at phone width.

### Fixed
- **State file was rewritten while idle**: every scan rewrote all of `state.json` and flushed it to disk, even when there were no new events. The maintainer's file is about 3 MB, so this averaged about 1.5 MB per second. It is now left alone when nothing has changed. It is still saved immediately when its contents change, when the last save failed, or when its size or modification time differs from the last save.
- **Shared backend cleanup kept failing**: with shared mode off and Codex closed, cleanup had only 2 seconds for two ownership checks. It often timed out, then tried again and started PowerShell on every scan. Cleanup now has up to 20 seconds and waits 60 seconds after a failure. This wait does not apply when cleanup is postponed because Codex is still open. It also stops early when the installer or the safe launcher needs to run. In addition, cleanup now recognizes a Desktop app whose main program is `Codex.exe`. It leaves the backend running while Desktop is open, while another program is connected, or when connections cannot be read, and it checks again just before closing it.
- **Watchdog repeatedly read all of `codex.exe`**: the periodic check that confirms whether it started the shared backend hashed the whole executable (about 400 MB) every time. With the shared backend off and Codex still open, this happened twice per scan; with it on, about twice every 10 seconds. On the maintainer's machine this read more than 140 MB per second. The watchdog now reuses the previous hash while the file is unchanged, and hashes it again if the file ID, size, modification time or change time differs. The `StopOwned` cleanup path still rereads the whole file before it terminates a process. Scan intervals are unchanged.
- **Desktop backend not recognised on Codex Desktop `26.1117` and later**: newer Desktop builds start `codex.exe app-server` from a NodeService utility process. The transport probe only accepted direct children of the main process, so it reported `unknown`. It now also accepts that utility when its parent is a verified Desktop main process running the same executable. Note: from `26.1117` on, Desktop no longer provides the `codex-ipc` route, so without the shared backend the watchdog can still only monitor and list failures. This fix does not change that. With the shared backend enabled and Desktop started by the safe launcher, a 2026-11-23 test on `26.1117.4957.0` showed that this utility process is the one connected to the shared port, and a failed task was resumed automatically.
- **Transport check often timed out**: the check that tells which transport Codex Desktop uses was a PowerShell script (`Get-CimInstance Win32_Process` plus `Get-NetTCPConnection`). On the maintainer's machine it took 5-15 seconds against a 20-second limit and reported `controller_timeout` when the machine was busy. It now reads the process tree and the TCP table through the Windows API directly and takes about 30 milliseconds on the same machine. The identity rules (main process, then a NodeService host running the same executable, then `codex.exe app-server`) are unchanged.
- **Healthy watchdog shown as "not running"**: the heartbeat timeout was a fixed `max(4×poll, 15 s)`. On machines where a scan takes longer than the poll interval, the panel, MCP status and startup manager reported a live watchdog as stopped and hid waiting and running tasks. The worker now writes its measured heartbeat interval `scan_interval_ms` to `status.json`, and the timeout is 4 real heartbeat periods (at least 15 s).
- **`last_scan_at` going backwards**: `time.Ticker` delivers the scheduled tick time, which is stale after a scan overran the poll interval, so the heartbeat moved backwards. Scans now use the current time.
- **Tasks that waited over an hour for quota vanished from the panel when they stopped**: the "failure too old to show" check now counts a quota wait from the reset time instead of the failure time.
- **Panel technical details**: preserve each task's expanded or collapsed state across automatic refreshes using its full thread ID, and clear the state when the task leaves the queue.
- **Startup fail-open smoke test**: seed an isolated stopped shared-backend record instead of relying only on an occupied port, which official IPC can bypass; check the durable failure reason and record local red/green evidence and enabled Actions status.
- **Quota exhaustion no longer ends retrying for good**: when the error says "try again at ...", the retry is scheduled after that reset and the automatic recovery window starts at the reset. For `rate_limit` failures, a temporarily unreachable controller (including a missing owner for a subagent thread) now backs off and retries instead of stopping after 3 failures. `usage limit` messages and plan/billing quota errors are classified as `rate_limit`.
- **Root cause of `controller_unavailable`**: the PowerShell desktop-transport check was killed after 8 seconds on a busy machine, while the lifecycle probe that contains it only had 5. The check now allows 20 seconds, the probe 45, and a timeout is reported as `controller_timeout`.

### Security
- Temporarily removed the unreleased Codex account and workspace switcher (`79bb539`). It let a model switch directly through MCP and did not verify the backend it connected to. It will return after it has been hardened and reviewed.
- The panel bundle no longer contains Zod's dynamic `Function` (CodeQL `js/bad-code-sanitization`); the build fails if the output contains `new Function(`.

## [1.2.0] - 2026-10-17

### Added
- **Graphical Installer & Control Center (`release/windows/installer-gui.ps1`)**: Double-clicking `Codex-Auto-Retry-<version>-windows-x64.exe` now opens a modern WinForms window instead of the `1~6` console menu, offering one-click install/update, optional Desktop shortcut and shared-backend checkboxes, live log output, and direct buttons for the Startup Manager, Retry Settings, config/log folder, `daemon.log`, Safe Disable, Uninstall (keep settings or remove all data), and package extraction. Added `-cli` (classic text menu) and `-create-desktop-shortcut` CLI flags.
- **Windows Start Menu & "Installed Apps" Integration (`scripts/shell-integration.ps1`)**: Installing now copies self-contained management scripts and icons into `%LOCALAPPDATA%\CodexAutoRetry`, creates a "Codex Auto Retry" Start Menu shortcut group (Startup Manager, Settings, Open Config & Log Folder, Safe Disable, Uninstall) plus an optional Desktop shortcut, and registers a per-user `HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\CodexAutoRetry` entry, cleaning them all up on uninstall.
- **Config & Log Path Visibility**: The Settings window (`scripts/source/ui/settings.ps1`), Startup Manager (`scripts/startup-manager.ps1`), Installer GUI, and System Tray right-click menu (`scripts/source/tray_windows.go`) now display the data directory (`%LOCALAPPDATA%\CodexAutoRetry`), `config.json`, and `logs\daemon.log` paths directly, with one-click buttons/menu items to open the folder, view `daemon.log`, and open the Startup Manager.
- **Custom App Icon & 5-State ARGB System Tray Icons (`tools/generate_icons.py`, `scripts/source/tray_icons_windows.go`)**: Embedded a multi-resolution (16/24/32/48/256 px) `.ico` via PE COFF `.syso` resources into all Windows `.exe` binaries and WinForms windows, and replaced generic system tray icons with anti-aliased 32-bit ARGB icons reflecting each daemon state (`running` emerald, `active` blue, `waiting` amber, `paused` slate, `stopped` coral red).

## [1.1.1] - 2026-10-08

### Fixed
- Running the installer exe or a `.cmd` from a PowerShell 7 terminal failed at "Verifying release files" because `Get-FileHash` was not found. The inherited PowerShell 7 module path (`PSModulePath`) made Windows PowerShell 5.1 load incompatible modules; the variable is now cleared before launch. Double-clicking from File Explorer was not affected.

## [1.1.0] - 2026-10-05

### Added
- The settings window queue shows Codex task titles (read from Codex's `session_index.jsonl`; only the title is read, never conversation content, and it is neither stored nor logged; hover for the full ID). Titles stay in the local settings window and are not added to the panel data returned to Codex.
- Refresh and Find Interrupted buttons; the panel gains a Find interrupted button and the MCP tool `rescan_interrupted_tasks`. The rescan lists tasks from the last 24 hours whose last turn ended with a retryable failure and was never continued, as Interrupted; they wait for Restart and are never sent automatically.

### Changed
- Cancelling a pending retry no longer removes it: it stays in the queue as Cancelled for 24 hours and can be restarted, and it clears when the task is continued manually in Codex.

### Fixed
- Control commands accepted an empty task ID.

## [1.0.0] - 2026-10-04

This fork now has its own semantic version line starting at 1.0.0; product logic matches upstream `sybxxx/codex-auto-retry` 0.7.12. All earlier `0.7.12-fork.N` builds are folded into this release, and only 1.0.0 remains on the release page.

### Added
- Full Traditional Chinese / English support:
  - The settings window, startup manager, embedded panel, and tray share one language preference (`ui-language.json`, Traditional Chinese by default), switchable from the panel header and the startup manager; new MCP tool `set_ui_language`.
  - Tray tooltips and notifications, panel notices, queue labels, and the retry-limit warning follow the language.
  - The installer, the executable's menu, `.cmd` launchers, console progress, and error messages (about 160) always show Chinese and English side by side; so do the memory alert and the close-Codex prompt.
  - MCP tool titles and descriptions are bilingual; the installation guide text file gains a full English section.
- `assets/panel_en.png`: English panel screenshot.
- Contract tests: console and error messages must be bilingual, scripts with Chinese text must carry a BOM, and panel static text must have English.

### Changed
- Version: plugin, watchdog, and panel are `1.0.0`; release files are `Codex-Auto-Retry-1.0.0-windows-x64.*`.
- Panel wait-strategy buttons read 翻倍／等差／固定 (Double / Linear / Fixed) so both languages fit on one line.
- `tools/convert_zh_hant.py` only converts lines that really contain Simplified characters, so valid Traditional words (登錄, 通過, 項目) are no longer rewritten.

## [0.7.12-fork.5] - 2026-10-03

### Changed
- The executable is renamed to `Codex-Auto-Retry-<version>-windows-x64.exe` (no `-setup`).
- The startup manager now has a Traditional Chinese UI (status labels, buttons, confirmation dialogs) with an English toggle; the language choice is shared with the settings window.
- The safe-launch failure and missing-launcher dialogs are now in Traditional Chinese.
- `assets/startup_manager.png` is retaken with the Traditional Chinese UI.
- Double-clicking it now shows a Traditional Chinese menu: install/update, startup manager, safe-disable, uninstall, uninstall and remove data (requires typing Y), and extract, together with the packaged and installed versions. Existing flags still work; the new `-install` flag installs without the menu.

## [0.7.12-fork.4] - 2026-10-03

### Added
- The single-file installer gains `-startup-manager`, so the startup manager (status, sign-in startup, service start/stop, uninstall) is reachable without the ZIP.
- `tools/capture_screenshots.ps1` retakes the `assets/` screenshots from temporary sample data.

### Changed
- `assets/settings_zh.png`, `settings_en.png`, and `panel.png` now show the current Traditional Chinese UI.

## [0.7.12-fork.3] - 2026-10-03

### Fixed
- On a fresh install, any configured Codex marketplace with a missing or invalid source (for example a deleted folder) made `codex plugin list --json` fail, so the installer stopped with `configuration_error`. It now falls back to listing only this plugin's own marketplace; the uninstaller does the same. The error message now points to `codex plugin list` for the cause.

## [0.7.12-fork.2] - 2026-10-03

### Added
- Single-file installer `Codex-Auto-Retry-<version>-windows-x64-setup.exe` (`scripts/installer/`): double-click to install; also supports `-uninstall`, `-remove-data`, `-safe-disable`, and `-extract`.
- `tools/convert_zh_hant.py` converts upstream Simplified Chinese product strings to Traditional Chinese (Taiwan) and can be re-run after an upstream sync.

### Changed
- Tray, settings window, embedded panel, MCP tool descriptions, and installer prompts are now Traditional Chinese; the default fallback retry prompt changes from "继续" to "繼續" (existing configs are untouched).
- `release/windows/` launchers are renamed to `安裝.cmd`, `解除安裝.cmd`, `啟動管理員.cmd`, `安全啟動Codex.vbs`, and `README-安裝說明.txt`.

### Fixed
- `scripts/build-release.ps1` still listed the renamed `README_zh.md` in the payload, so no release archive could be built; it now ships `README.md` and `README.en.md`, guarded by a contract test.
- Rebuild both `scripts/bin/` executables and `scripts/build-info.json` after removing `*_nonwindows.go`, so the source hash matches again.
- Running `安装.cmd` from the source-tree `release\windows\` template now reports the missing `release-manifest.json` and how to install correctly; the READMEs document installing from source.
- Drop deleted non-Windows files from `docs/project-map.md`; remove `.DS_Store` from `.gitignore` and ignore `scripts/source/*.exe`.

## [0.7.12-fork.1] - 2026-10-02

### Added
- Initialize SanHsien's Windows-first maintenance fork.
- Establish Traditional Chinese entry [`README.md`](README.md), and provide English mirror [`README.en.md`](README.en.md).
- Remove non-Windows Go stubs (`*_nonwindows.go`) and files, focusing on Windows 11 native runtime.
- Remove Simplified Chinese README file.
- Create AI maintenance guide as single source of truth [`AGENTS.md`](AGENTS.md).
- Create fork documentation [`FORK.md`](FORK.md) and attribution notice [`NOTICE.md`](NOTICE.md).
- Add `.cursor/rules/no-upstream-pr.mdc` guard rule to prevent accidental pull requests to upstream.
- Create Windows native development gate script `tools/dev_check.ps1`.
- Add upstream tracker `tools/check_upstream_updates.py` with baseline ledger `tools/upstream_baseline.json` pinned at `867da68`.
- Add dependency freshness checker `tools/check_dependency_freshness.py` and relative link validator `tools/check_links.py`.
- Add documentation: [`docs/UPSTREAM.md`](docs/UPSTREAM.md), [`docs/DECISIONS.md`](docs/DECISIONS.md), and [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md).
- Add full repository risk review snapshot [`REVIEW.md`](REVIEW.md).
