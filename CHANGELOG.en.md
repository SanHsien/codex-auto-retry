# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
This log tracks maintenance changes in this fork only; upstream releases are documented in [`docs/releases/`](docs/releases/).

English | [繁體中文](CHANGELOG.md)

## [Unreleased]

### Changed

- Unmaintained and archived as of 2026-12-26. See the README for the reason and alternatives.

## [1.4.5] - 2026-12-25

### Fixed

- A thread whose history spans several rollout files no longer makes the service reread those files on every scan. The files took each other's read position, which on one machine meant about 115 MB/s of reads, more than one CPU core, and old failures being replayed.
- `daemon.log` now rotates while the service runs. It used to rotate only at startup and could grow without limit.

## [1.4.4] - 2026-12-12

## [1.4.3] - 2026-12-12

### Fixed
- The release archive's Startup Manager smoke test verifies which launcher ran, avoiding false failures when equivalent Windows paths are spelled differently.

## [1.4.2] - 2026-12-12

### Fixed
- **Safe Codex launch**: Source installs and release deployments install the launcher and its helper scripts in the runtime directory. Startup Manager uses plugin-directory fallback scripts only when the versions can be verified and match, and reports mismatches in its status output and window.
- After a Windows reboot, the watchdog tries to start and verify a replacement shared backend when it confirms the recorded process is from a previous boot. Startup failures retain their existing category and include a detailed reason in the log and `status.json`.

## [1.4.1] - 2026-12-11

### Fixed
- **Safe Codex launch**: Once the daemon reports that the shared backend is prepared, the launcher retries verification within the existing 44-second budget. This avoids a second recovery request that could restart the backend after a transient verification failure. Windows PowerShell 5.1 started from PowerShell 7 no longer fails to verify the shared backend executable because it inherited the PowerShell 7 module path; this made every safe launch fall back to the official backend. `desktop-launch.json` retains the route checks and daemon reply for each attempt. The launcher uses the official backend if verification still fails.

## [1.4.0] - 2026-12-11

### Added
- **Codex account and workspace switching**: choose an account/workspace from the tray or embedded panel with shared backend mode enabled. The panel uses masked identities and numbered labels; the native confirmation identifies the full target.
- Restored the hardened account and workspace switcher on this branch. Maintainer-present live testing is pending.

### Changed
- **`codex exec` tasks are no longer continued automatically**: the `codex exec` process exits when its turn fails, so nothing receives the result of an automatic retry. It only used quota and could duplicate the caller's own retry. A task is now skipped when `source` in the `session_meta` record on the first line of its session file is `exec`. If a continued turn disappears, it is not queued again either. On startup, the watchdog clears saved `exec` retries that could still be sent automatically, including manual restarts that have not been sent yet. Conversations started in Desktop or the interactive CLI are unaffected, and a task is still retried if its source cannot be read. A conversation created by `codex exec` still counts as `exec` if you later continue it in Desktop or the CLI. Find Interrupted can usually list skipped tasks from the last 24 hours so you can restart them, except those with an active goal, a very large session file, or a continued turn that disappeared before recording a result. If sending a manual restart fails, it may be sent again, but if the continued turn fails, it is not retried automatically.

### Fixed
- **Dispatch during account switching (R-25)**. Retries and the command queue pause while the switch holds the lock. After the process holding the lock exits, a pending record (`unknown`) blocks dispatch until the 75-second deadline recorded before sending. If an older record has no deadline, dispatch uses the attempt time plus 75 seconds. Dispatch can resume if there is no status file or a final outcome has been saved. If the switch status file is readable but damaged, dispatch honors any valid deadline it can recover. Without a valid deadline, dispatch is blocked for 75 seconds from first detection of that damaged write. The process attempts to write a valid `unknown` status so a restart honors the same deadline. If the write fails, it logs a fixed message and status shows the corruption reason. Successfully writing or reading a valid status, including a repaired `unknown` status, clears the entire damage deadline cache for that file. Between valid statuses, an eight-entry FIFO retains damage deadlines, including expired ones, keyed by SHA-256, file last-write time, and size. A cached key with all three fields matching retains its original deadline and allows dispatch once it expires. Identical bytes with a different last-write time use a different key. A new, evicted, or cleared key without a valid saved deadline starts a new 75-second block from detection. The maintainer accepts this limit: if another process restores the original damaged bytes after a repair and forges the original last-write time, a process that has yet to read the repair may reuse the expired cached deadline and release dispatch early. A process capable of rewriting the status file this way can already change dispatch state in other ways. If write-back fails and the daemon restarts, the in-memory deadlines are lost and still-damaged content without a valid deadline starts a new 75-second block. If the file cannot be read, for example due to a sharing violation, access denial, or an I/O error, dispatch stays blocked and status shows the reason. Each dispatch check retries the read. Unreadable status has no 75-second deadline and uses no empty hash. Once the file can be read, dispatch follows the normal rules, including any valid deadline or the readable-damage rule. The switcher attempts to cancel a known backend sign-in within the deadline. Switch handles are single-use and expire in two minutes. The public RPC lacks an atomic idle-only switch, so another client can start work between the last activity check and the switch request. The maintainer-present live test is still pending.
- **Account switch status and browser handoff (R-25)**. The browser helper waits at most five seconds within the switch deadline. After a successful handoff, any process the helper started in the Windows job can continue running, including a browser or launcher. The handoff can at most open the sign-in page for the login just approved. A non-zero helper exit, handoff failure, timeout, or cancellation closes the job and terminates its processes. The caller can return promptly. The background wait thread owns the process handles and releases them when its bounded wait ends. If job creation or configuration fails before the helper's `Start`, Go releases the already-open stdin read end. Parent exit during handoff also triggers job cleanup. Requests handed to an existing browser or system broker may still take effect. The panel re-queries at the recorded deadline and shows an unconfirmed historical result if the response is still `unknown`. Recovery records contain only the available file size, modification time, and SHA-256. Public reasons use fixed codes. Recovery archives written by earlier builds may still contain raw content.
- **Account switching (R-25)**: The tray and panel use native Windows confirmation. Before sending, the switcher checks the approved backend process, target, active Codex work, and retry state. The retry scheduler, sender, and command queue coordinate with the switcher. MCP receives ordinal labels and opaque target handles. The latest submitted outcome can be queried again.
- **Reduced idle reads and subprocess overhead**: Tray and management snapshots reuse task data while the identity of `state.json` stays unchanged. The first snapshot at least 60 seconds after the last full read rereads the file, catching memory-mapped rewrites that preserve its identity. The 60-second limit applies to cache reuse by snapshot queries. A view that stops sampling can display stale data for longer. Shared backend probes, port selection, and deferral decisions follow `origin/main`. Native ownership checks can accept a backend when PowerShell/CIM is unavailable and can reject a backend that CIM could verify if process query or synchronization access is denied. Launch now requires creating a Job, assigning and resuming the suspended process, and recording its kernel creation time. `origin/main` launches directly and records the current time. While a published Job is retained, later cleanup can terminate its members after the root exits. `origin/main` only attempts to delete the record once the root has exited. Adopted backend cleanup uses verified handles and bounded process snapshots. `StopOwned` succeeds when the verified root handle and every descendant handle verified during that cleanup signal exit, including when there are no descendants. After successful cleanup, it attempts to delete `shared-server.json` and ignores deletion errors, as `origin/main` does. The record may remain. If any verified process is still alive at the deadline, cleanup fails and keeps the record. Descendants created after the last snapshot may survive. If the root has exited and no Job is retained on a later call, both versions may remove the record and leave orphan processes. If the file system rejects `FileIdInfo` but supports the older query, every verification rereads the entire executable to compute its hash. Under the same conditions, `origin/main` can reuse the cached hash.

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
