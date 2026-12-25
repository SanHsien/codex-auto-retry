# Codex Auto Retry

[![CI](https://github.com/SanHsien/codex-auto-retry/actions/workflows/ci.yml/badge.svg)](https://github.com/SanHsien/codex-auto-retry/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/SanHsien/codex-auto-retry?label=release)](https://github.com/SanHsien/codex-auto-retry/releases/latest)
[![Upstream release](https://img.shields.io/github/v/release/sybxxx/codex-auto-retry?label=upstream%20release)](https://github.com/sybxxx/codex-auto-retry/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)
[![Platform: Windows](https://img.shields.io/badge/platform-Windows%2010%20%7C%2011-blue.svg)](#)

English | [繁體中文](README.md)

> [!WARNING]
> **This project is unmaintained as of 2026-12-26 and the repository is archived (read-only).** It gets no more fixes, dependency updates or changes for new Codex versions. New installations are not recommended.
>
> - **Why**: the maintainer no longer uses it. On the maintainer's machine, from 2026-10-04 to 2026-12-25, only 11 of about 1,350 resume attempts were confirmed as recovered; most failed because the original task could not be reached. The upstream repository, `sybxxx/codex-auto-retry`, is archived too.
> - **What to do instead**: Codex reconnects by itself after a short network drop. When a task has stopped, type "continue". For long work, use the built-in `/goal`.
> - **If you still use it**: update to at least [v1.4.5](https://github.com/SanHsien/codex-auto-retry/releases/tag/v1.4.5). Older versions can keep rereading session files and use about one full CPU core.
> - **To uninstall**: run `Codex-Auto-Retry-1.4.5-windows-x64.exe -uninstall`, or `解除安裝.cmd` from the zip package. Settings and logs stay in `%LOCALAPPDATA%\CodexAutoRetry`; delete them if you do not need them. If the desktop shortcut "安全開啟 Codex" from an older version is still there, delete it by hand.

> This repository is a Windows-first maintenance fork of [`sybxxx/codex-auto-retry`](https://github.com/sybxxx/codex-auto-retry) under the MIT License.
> Maintenance differences are recorded in [`FORK.md`](FORK.md) and [`docs/DECISIONS.md`](docs/DECISIONS.md). Upstream audit ledger is in [`docs/UPSTREAM.md`](docs/UPSTREAM.md).

Codex Auto Retry is an open-source reliability and automatic recovery tool for Codex on Windows. It monitors Codex task lifecycle events and safely resumes the exact interrupted task after recoverable provider, network, rate-limit, timeout, or empty-response failures while preserving working context, permissions, and runtime settings.

It runs as a local Windows watchdog service and does not require a per-task prompt. The watchdog provides a graphical Installer & Control Center, a notification-area tray controller (with 5-state dynamic icons), and an embedded Codex management panel (via MCP), while recovery remains independent of any interface being open. The latest Windows x64 release is available from the [GitHub Releases](https://github.com/SanHsien/codex-auto-retry/releases/latest) page.

For contribution boundaries and vulnerability disclosure, see [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

---

## Table of Contents

- [Why Codex Auto Retry?](#why-codex-auto-retry)
- [Quick Start](#quick-start)
- [Recovery Behavior](#recovery-behavior)
  - [Exact-Task & Silent Continuation](#exact-task--silent-continuation)
  - [Goal Mode & Pause Protection](#goal-mode--pause-protection)
  - [Subagent Deterministic Recovery](#subagent-deterministic-recovery)
  - [Dual Safety Limits & Backoff Strategies](#dual-safety-limits--backoff-strategies)
  - [Retryable & Non-Retryable Fault Boundaries](#retryable--non-retryable-fault-boundaries)
- [User Interfaces](#user-interfaces)
  - [Installer & Control Center GUI](#installer--control-center-gui)
  - [Windows Tray Controller](#windows-tray-controller)
  - [Embedded Management Panel (MCP)](#embedded-management-panel-mcp)
- [Safety and Privacy](#safety-and-privacy)
- [Installation and Maintenance](#installation-and-maintenance)
  - [Installed Paths, Config & Log Locations](#installed-paths-config--log-locations)
- [Fail-Open Shared Backend Safety](#fail-open-shared-backend-safety)
- [Limitations](#limitations)
- [Maintainer](#maintainer)

---

## Why Codex Auto Retry?

Long-running Codex work can be interrupted after tools have already executed or after a provider has accepted a request. Codex Auto Retry is designed to continue that same task without creating a replacement conversation, replaying completed side effects, changing the task on screen, or leaving a dead global endpoint.

| Dimension | Without Codex Auto Retry | With Codex Auto Retry |
| :--- | :--- | :--- |
| **Transient Failures** | Task aborts; requires manual restart or prompt resubmission | **Automatically detected & resumed with bounded backoff** |
| **Conversation Context** | Often requires starting a new thread; lost history & context | **Exact-task resumption; preserves full history & parameters** |
| **Tool Side Effects** | Re-sending prompts risks replaying completed file/DB changes | **Continues in-place; completed tools are never re-executed** |
| **User Disruption** | Error popups steal focus and interrupt ongoing thought | **Silent background recovery; zero stolen focus or screen changes** |
| **Runaway Protection** | Manual retries can enter infinite loops or drain API quota | **Dual safety limits (outage & consecutive) + circuit breakers** |

### Key Capabilities

- **Exact-task recovery**: Resumes the original Codex thread and keeps its working directory, model/provider, permissions, and reasoning settings.
- **Bounded operation**: Separates recovery and no-progress limits, applies a time circuit breaker, and stops with an explicit reason when a local channel is unavailable.
- **Current Desktop compatibility**: Supports current rollout filenames and the official Windows IPC owner route (`\\.\pipe\codex-ipc`), with the plugin-owned WebSocket as an optional verified path.
- **Fail-open safety**: Shared backend mode is opt-in; normal Codex startup uses its official backend when the optional recovery path is unavailable.
- **Privacy-conscious state**: Retry decisions retain lifecycle metadata only; conversation text, tool contents, credentials, and response bodies are not stored for recovery.

---

## Quick Start

1. **Download**: Get this fork's Traditional Chinese build from [Releases](https://github.com/SanHsien/codex-auto-retry/releases/latest): either the single executable `Codex-Auto-Retry-<version>-windows-x64.exe` or the ZIP.
2. **Extract** (ZIP only): Extract it to a standard local folder (do not run directly from inside the archive preview).
3. **Install**: Fully close Codex, then double-click the executable and choose Install from its menu, or run `安裝.cmd` inside the extracted ZIP. The installer verifies the package and starts the watchdog service.
4. **Verify**: Open Codex and create a new task. The watchdog will automatically detect active tasks. You can also say `開啟 Codex Auto Retry 管理面板` to open the embedded control panel.
5. See [Windows installation notes](release/windows/README-安裝說明.txt) for route verification, shared backend details, and safe-launch behavior.

---

## Recovery Behavior

### Exact-Task & Silent Continuation

- **In-Process Resumption**: Rejoins the exact failed task through the Codex App process that is already running. Codex Desktop and the watchdog are two clients of one local shared app-server, so recovery does not open a task link, focus Codex, change the task currently on screen, or create a hidden `codex exec resume` task.
- **Thread Settings Integrity**: The official IPC recovery request preserves the current collaboration-mode model and reasoning settings (required by modern Codex Desktop). It restores the failed task with its latest working directory, workspace roots, model, provider, service tier, reasoning settings, personality, approval routing, and effective permission profile instead of applying generic App defaults.
- **Clean Dialogue**: In a normal conversation, it starts an empty-input continuation in that same task. The original request and completed tool results stay in context, while no new user-message bubble is added and the composer draft is untouched.
- **Fallback Compatibility**: Uses the configured fallback retry text (default: `繼續`) only as a narrow compatibility fallback when Codex explicitly rejects empty-input turns. It never rolls back and resends the failed turn, preventing duplicate tool execution.
- **Rollout Schema Support**: Supports current Codex rollout names in both `thread-id.jsonl` and `thread-id_turn-id.jsonl` forms. The persistent thread ID is kept as the queue key; older turn-keyed state is migrated and duplicate entries for the same task are merged on startup.
- **Concurrency**: Keeps separate retry state for every task and can dispatch up to four due tasks independently by default. If a failed task is already running, its retry remains queued and will re-check later instead of canceling.

### Goal Mode & Pause Protection

- **Native Goal State**: In goal mode, uses Codex's native goal state and activates only a blocked goal that can be attributed to the same provider failure. Codex then creates the continuation turn itself.
- **Turn Adoption**: If an active goal creates another turn immediately after an empty reply, that turn is adopted into the same bounded recovery chain instead of being mistaken for new manual work.
- **Authoritative Pauses**: Treats a user or AI pause (including a goal waiting for user review) as authoritative. A pause during the failed turn, countdown, or controller startup cancels recovery; only an explicit later `active` goal update clears the goal hold.
- **Pre-existing Pause Isolation**: If the pause predates a later user-started conversation turn, a provider failure in that later turn may be silently continued while the goal remains paused and unchanged.
- **Fail-Closed Goals**: Never converts completed, usage-limited, budget-limited, or unknown goal states into a normal-conversation `continue` turn.

### Subagent Deterministic Recovery

- **Exact Existing Child Continuation**: For an empty reply from an internal subagent, appends one deterministic recovery event to its parent and silently continues the exact existing child thread.
- **Parent State Restoration**: An unloaded parent is first restored with its own persisted task settings before event injection.
- **Sole Wake-Up Owner**: The watchdog remains the sole wake-up owner for that event. The event explicitly forbids creating a replacement child; live child state, persisted notification acknowledgement, and turn correlation prevent duplicate continuation or duplicate Agent creation. Other child failures remain owned by the parent workflow.

### Dual Safety Limits & Backoff Strategies

To prevent runaway retry loops and excessive resource consumption, two independent safety limits are enforced:

1. **`本次故障恢復` (`Recoveries This Outage`)**: Bounds all automatic recovery attempts during a single persistent outage (default: 15, configurable from 1 to 1000).
2. **`連續無進展` (`Consecutive No Progress`)**: Bounds consecutive retries that produce neither a visible assistant reply nor a completed tool result (default: 5, configurable from 1 to 100).

- **Reset Rules**: A successful completion or a new user turn clears both counters; visible progress clears only the consecutive no-progress count.
- **Exhaustion Handling**: When an active goal reaches either limit through repeated empty replies, the watchdog retains the exhausted entry, marks that goal as `blocked`, and notifies: `目標連續空回覆達到上限，目標恢復已停止` (*Goal consecutive empty-reply limit reached, goal recovery stopped*).
- **Backoff Strategies**: Supports fixed, linear, or doubling (exponential) delays capped at a configurable maximum. Linear waits add a configurable number of seconds each time. Increasing waits follow the consecutive no-progress count, so visible progress resets the delay sequence.
- **Turn Correlation**: Correlates the new `task_started` turn ID with its matching `task_complete`. An unrelated successful turn cannot falsely mark a retry as recovered.

**Authentication ceiling:** Both settings panels expose `auth_max_attempts` (default 6, range 1-1000). Limited authentication errors use the smaller of this ceiling and each global limit. Temporary `auth_unavailable` failures use the global limits. If an error changes category or a limit is lowered, historical counts remain intact: `19/6` means 19 attempts preceded the newly applicable six-attempt ceiling. Already-truncated old records are not reconstructed.

### Retryable & Non-Retryable Fault Boundaries

- **Retryable Faults**:
  - Network failures, connection resets, and request timeouts;
  - HTTP 5xx server errors;
  - Rate limits and temporary capacity exhaustion;
  - Structured CC Switch `cc_switch_upstream_error` wrappers (when `upstream_status` is 400 and cause is `Upstream request failed`);
  - Interrupted streams;
  - "Empty responses" (HTTP 200 returned but no final model output generated);
  - Temporarily unavailable authentication services (within the configured global limits).
- **Non-Retryable Faults (Fail-Closed)**:
  - User cancellation or abort;
  - Client-side invalid requests and ordinary HTTP 400/404 errors;
  - Missing model declarations;
  - Context length / token limit exceeded errors;
  - Policy, permission, and approval rejections.
- **Process Exit Safeguard**: If Codex App exits, the watchdog stops the affected retry immediately without consuming another provider attempt, preventing countdowns against a closed application.

---

## User Interfaces

### Installer & Control Center GUI

Double-clicking the single executable `Codex-Auto-Retry-<version>-windows-x64.exe` (or launching **Installer & Control Center** from the Start Menu or Desktop shortcut) opens a dark-themed WinForms window:

- **Status & Path Overview**: Displays the currently installed version, live background watchdog status (PID), plugin directory, config path (`config.json`), and daemon log path (`logs\daemon.log`).
- **One-Click Install / Repair**: Includes a **Create Desktop Shortcut** checkbox, verifies SHA-256 checksums, deploys the background watchdog, registers the Codex plugin, creates Start Menu shortcuts, and registers a per-user Windows "Installed Apps" entry.
- **Maintenance Toolbox**: Provides direct buttons for **Open Settings**, **Startup Manager**, **Open Config & Log Folder**, **View Daemon Log (`daemon.log`)**, **Extract Archive**, **Safe Disable Shared Backend**, and **Uninstall**.

### Windows Tray Controller

The watchdog runs as a single lightweight background process with a 32×32 ARGB anti-aliased notification-area icon in Windows:

| Tray State | Icon Style | Meaning |
| :--- | :--- | :--- |
| **`running` (Ready)** | Emerald shield + white cycle arrows | Background watchdog is healthy and monitoring; no retries currently queued |
| **`active` (Retrying)** | Bright cyan-blue shield + white cycle arrows | Actively dispatching a continuation turn to Codex |
| **`waiting` (Pending / Attention)** | Amber shield + white cycle arrows | A retry countdown is in progress, or Codex restart is required |
| **`paused` (Paused)** | Orange shield + dual pause bars | Automatic retry dispatch is paused by the user |
| **`stopped` (Stopped)** | Slate-red shield + X glyph | Background watchdog is stopped |

- **Explorer Restart Recovery**: If Windows Explorer restarts, the watchdog automatically re-registers the tray icon and restores current state.
- **Double-Click**: Opens the graphical settings window.
- **Right-Click Context Menu**: Shows live status and `Folder: <dataDir>`, allowing quick pausing/resuming of dispatch, opening settings, opening the startup manager, **opening the config & log folder (`%LOCALAPPDATA%\CodexAutoRetry`)**, **viewing `daemon.log`**, or exiting the watchdog.

The settings window allows configuring:
- Recovery limits (`Recoveries This Outage` and `Consecutive No Progress`);
- Delay curves (fixed, linear increment, or doubling backoff, with custom initial and max caps);
- Fallback retry text (up to 500 characters);
- Watchdog notification preferences;
- One-click Traditional Chinese/English toggle, shared with the startup manager and the panel;
- Direct buttons to open the config & log folder (`%LOCALAPPDATA%\CodexAutoRetry`) and view `daemon.log`;
- A queue that shows Codex task titles, with Refresh and Find Interrupted buttons; a cancelled retry stays as Cancelled for 24 hours and can be restarted.

<p align="center">
  <img src="assets/settings_en.png" alt="Codex Auto Retry Settings Window (English)" width="520" />
</p>

### Embedded Management Panel (MCP)

Users can open the management panel directly inside Codex by asking:
> `開啟 Codex Auto Retry 管理面板` *(Open Codex Auto Retry Management Panel)*

<p align="center">
  <img src="assets/panel_en.png" alt="Codex Embedded Management Panel (MCP), English view" width="620" />
</p>

Built with vanilla TypeScript and embedded into the Go MCP binary via Go `embed`, the panel requires no Node.js runtime and performs zero external network requests. It displays:
- Watchdog health, monitored session directories, and timestamp of last scan;
- Active and pending retry queues with real-time countdown timers;
- Immediate retry (`Retry Now`) and cancellation controls;
- Exhausted task list with a one-click attempt budget reset button;
- Global pause/resume toggle;
- One-click Traditional Chinese/English toggle in the header.

### Account and workspace switching

If the upgrade keeps an older shared backend running, restart that backend once before switching accounts. Close Codex Desktop completely, choose "Open settings" from the system tray menu, turn shared backend mode off, wait for it to stop, then turn it back on. Reopen Codex with the safe launcher.

Enable shared backend mode and select a target from the tray or embedded panel. Both require OK on the interactive Windows desktop. Cancel is the default, and the request expires after 30 seconds. The tray loads in the background. The panel shows account and workspace ordinals.

Retries stopped because Codex needs to be reopened or the shared backend is off block switching while they can still resume automatically. The switch check skips expired stops, which are retained in retry state.

Retries and the command queue pause while the switch holds the lock. After the holder exits, a pending record (`unknown`) blocks dispatch until the 75-second deadline recorded before sending. If an older record has no deadline, dispatch uses the attempt time plus 75 seconds. Dispatch can resume if there is no status file or a final outcome has been saved. If the switch status file is readable but damaged, dispatch honors any valid deadline it can recover. Without a valid deadline, dispatch is blocked for 75 seconds from first detection of that damaged write. The process attempts to write a valid `unknown` status so a restart honors the same deadline. If the write fails, it logs a fixed message and status shows the corruption reason. Successfully writing or reading a valid status, including a repaired `unknown` status, clears the entire damage deadline cache for that file. Between valid statuses, an eight-entry FIFO retains damage deadlines, including expired ones, keyed by SHA-256, file last-write time, and size. A cached key with all three fields matching retains its original deadline and allows dispatch once it expires. Identical bytes with a different last-write time use a different key. A new, evicted, or cleared key without a valid saved deadline starts a new 75-second block from detection. The maintainer accepts this limit: if another process restores the original damaged bytes after a repair and forges the original last-write time, a process that has yet to read the repair may reuse the expired cached deadline and release dispatch early. A process capable of rewriting the status file this way can already change dispatch state in other ways. If write-back fails and the daemon restarts, the in-memory deadlines are lost and still-damaged content without a valid deadline starts a new 75-second block. If the file cannot be read, for example due to a sharing violation, access denial, or an I/O error, dispatch stays blocked and status shows the reason. Each dispatch check retries the read. Unreadable status has no 75-second deadline and uses no empty hash. Once the file can be read, dispatch follows the normal rules, including any valid deadline or the readable-damage rule. The final five seconds allow cancellation of a known sign-in on the verified original backend. The login ID stays in memory. If it is unavailable, check or cancel the sign-in in Codex.

The browser helper waits at most five seconds within the switch deadline. After a successful handoff, any process the helper started in the Windows job can continue running, including a browser or launcher. The handoff can at most open the sign-in page for the login just approved. A non-zero helper exit, handoff failure, timeout, or cancellation closes the job and terminates its processes. The caller can return promptly. The background wait thread owns the process handles and releases them when its bounded wait ends. If job creation or configuration fails before the helper's `Start`, Go releases the already-open stdin read end. Parent exit during handoff also triggers job cleanup. Requests handed to an existing browser or system broker may still take effect. The panel re-queries at the recorded deadline and shows an unconfirmed historical result if the response is still `unknown`. Recovery records contain only the available file size, modification time, and SHA-256. Public reasons use fixed codes. Recovery archives written by earlier builds may still contain raw content.

Before sending, the switcher rechecks the approved backend process and target, active Codex work, retry state, and queued commands. It sends the request once. The panel and tray can show the latest recorded result. Check in Codex if the result is unknown or browser sign-in still needs confirmation.

Other Codex clients can start new work after the last check. Switching can close loaded conversations. See the [roadmap](ROADMAP.md) for live host acceptance and [Account switch security boundaries](docs/ACCOUNT_SWITCH_SECURITY.md) for the protocol and remaining races.

### Interface Language (Traditional Chinese / English)

The settings window, startup manager, embedded panel, installer GUI, and tray share one language preference (`%LOCALAPPDATA%\CodexAutoRetry\ui-language.json`, Traditional Chinese by default); switching it in one place applies to the others the next time they render. The installer, console progress, and error messages always show Chinese and English side by side, so they are readable before any preference exists.

---

## Safety and Privacy

- **Zero Content Logging**: The scanner processes only lifecycle records and boolean progress flags. Conversation messages, user prompts, assistant outputs, tool inputs/outputs, credentials, and response bodies are **never decoded, logged, or stored**.
- **Settings Reader Allowlist**: Immediately before recovery, a strict allowlist decodes only essential context (`working_directory`, `workspace_roots`, `model`, `provider`, `service_tier`, `reasoning_effort`, `personality`, `approval_policy`, and `permission_mode`). All other fields are discarded.
- **Atomic Persistence**: Runtime state is written atomically. Windows file sharing violations (from virus scanners or indexers) are retried gracefully without crashing.
- **Resource Caps**: The state file enforces hard limits of 20,000 processed events, 2,000 file cursors, and 500 inactive task records, with a maximum file size cap of 8 MB. Operational logs rotate at 5 MB (keeping up to 3 backups). Individual automatic recovery chains feature a 30-minute hard circuit breaker.

---

## Installation and Maintenance

### End-User Installation

1. Download the single executable (`...-windows-x64.exe`) or download and extract the self-contained Windows x64 release ZIP.
2. Fully close Codex App, then double-click the executable (which opens a graphical Installer & Control Center window offering install/update with optional Desktop shortcut, startup manager, settings, config/log folder access, safe-disable, uninstall, and extract) or `安裝.cmd`. Both run the same `deploy.ps1`; the executable unpacks the ZIP into a temporary folder first. The build is not code-signed, so Windows SmartScreen may warn about an unknown publisher; compare the SHA-256 on the release page.
3. The installer verifies file hashes via SHA-256, registers current-user startup, deploys the local watchdog under `%LOCALAPPDATA%\CodexAutoRetry`, creates Start Menu shortcuts under `Codex Auto Retry`, registers a per-user entry in Windows "Installed Apps", and registers the Codex plugin.
4. Neither administrator rights nor Go/Node.js dependencies are required.

> `release\windows\` in the source tree is only the installer template; it has no `release-manifest.json` or `payload\`, so running it directly fails with `release-manifest.json is missing`. To install from source, run `pwsh -NoProfile -File scripts\build-release.ps1` (requires Go and Node.js), which writes the ZIP and the single-file installer to `%USERPROFILE%\releases\codex-auto-retry\`.

The one-click installer shows a Traditional Chinese Retry/Cancel prompt while Codex is running. Save your work, exit Codex including its tray entry, then select **Retry**. Cancellation or a five-minute timeout leaves the installed plugin/runtime unchanged. The installer never force-closes Codex; direct `deploy.ps1` calls retain immediate rejection unless `-WaitForCodexExit` is supplied.

Plugin-list support is checked before replacement; final verification requires the exact installed version. CLI warnings do not turn successful commands into failures. If verification fails, rollback restores plugin and runtime files together and leaves retries stopped. Incomplete rollback retains its backup and journal. Error diagnostics expose only exit codes and safe categories, not credentials or raw output.

### Installed Paths, Config & Log Locations

All runtime configuration, state, and log files are stored under `%LOCALAPPDATA%\CodexAutoRetry` (`C:\Users\<Username>\AppData\Local\CodexAutoRetry`) and can be opened directly from the **System Tray right-click menu**, **Settings window**, **Startup Manager**, or **Start Menu**:

| Component | Default Path / Location | Purpose |
| :--- | :--- | :--- |
| **Data & Runtime Directory** | `%LOCALAPPDATA%\CodexAutoRetry` | Main directory for watchdog binaries, config, state, and logs |
| **Config File** | `%LOCALAPPDATA%\CodexAutoRetry\config.json` | Poll interval, initial/max delay, backoff strategy, and retry limits |
| **Daemon Log** | `%LOCALAPPDATA%\CodexAutoRetry\logs\daemon.log` | Watchdog lifecycle, scheduled retries, cancellations, and errors (rotates at 5 MB) |
| **Live Heartbeat** | `%LOCALAPPDATA%\CodexAutoRetry\status.json` | Active version, PID, last scan timestamp, and IPC transport state |
| **Task Queue State** | `%LOCALAPPDATA%\CodexAutoRetry\state.json` | Per-task retry counters, countdown deadlines, and rollout cursors |
| **UI Language Preference** | `%LOCALAPPDATA%\CodexAutoRetry\ui-language.json` | Stores `zh-TW` (Traditional Chinese) or `en` (English) preference |
| **Codex Plugin Directory** | `%USERPROFILE%\plugins\codex-auto-retry` | Personal Codex plugin files and `.mcp.json` launcher configuration |
| **Start Menu Shortcuts** | `%APPDATA%\Microsoft\Windows\Start Menu\Programs\Codex Auto Retry` | Shortcuts for Settings, Startup Manager, Open Config & Log Folder, and Control Center |
| **Desktop Shortcut (Optional)** | `Desktop\Codex Auto Retry.lnk` | Created when **Create Desktop Shortcut** or `-create-desktop-shortcut` is enabled |
| **Sign-In Startup** | `HKCU:\Software\Microsoft\Windows\CurrentVersion\Run` (`CodexAutoRetry`) | Launches the watchdog in `supervise` mode at user sign-in |
| **Windows Installed Apps** | `HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\CodexAutoRetry` | Per-user entry in Windows **Settings > Apps > Installed apps** |

With the single executable, flags skip the GUI window for terminals and scripts: `-install` (add `-create-desktop-shortcut` for a Desktop shortcut), `-startup-manager`, `-safe-disable`, `-uninstall` (add `-remove-data` for a full cleanup), `-extract <folder>`, and `-cli` (classic text menu).

- `啟動管理員.cmd`: Launches a windowed startup manager (without leaving a command console) showing exact startup commands, supervisor status, heartbeat, config/log paths, and Windows `StartupApproved` status.
- `安全停用.cmd`: One-click emergency script that immediately disables shared mode, clears plugin-owned registry values, and restores Codex to official direct execution.
- `解除安裝.cmd`: Cleanly uninstalls the watchdog, shortcuts, and plugin while preserving user settings and logs by default. Run `.\uninstall-release.ps1 -RemoveData` to perform a full cleanup.

<p align="center">
  <img src="assets/startup_manager.png" alt="Codex Auto Retry Startup Manager" width="560" />
</p>

---

## Fail-Open Shared Backend Safety

The watchdog is built with a **Fail-Open** guarantee:

- **Opt-In Shared Mode**: A fresh install defaults `shared_app_server_enabled` to `false` and does not set global system environment variables.
- **Modern Official IPC**: On supported Windows Desktop versions, verified official `\\.\pipe\codex-ipc` recovery works independently of the shared-backend switch. It does not start a shared server or change global routing. Use the automatic-retry pause control, not the shared-mode switch, to pause retries.
- **Transport Recovery**: Eligible recent pre-dispatch stops can rejoin the same chain after a verified route returns, preserving counters and the thirty-minute deadline. New user turns, cancellation, active work, expired chains and ambiguous dispatches prevent automatic reopening.
- **Legacy Fallback Route**: For older Codex Desktop versions requiring a local loopback server, the launcher verifies ownership, checks loopback health, and dynamically assigns a free port near `49621` if conflicts occur.
- **Safe Recovery**: If the watchdog crashes or encounters an invalid state, it fails open, allowing Codex to start normally with its official backend without hanging.

---

## Limitations

- **Authentication**: Permanently revoked or expired logins cannot be bypassed; user re-authentication is required.
- **Runtime Requirement**: Codex App must be open for retries to dispatch.
- **OS Support**: Tray controller and IPC routes require Windows 10 or Windows 11 (x64).
- **Completion Notifications**: The `ChatGPT finished a turn` notification is emitted by Codex App before an empty-response failure can be classified. To suppress it, use Codex's native **Settings > General > Notifications > Turn completion notifications > Never** setting.

---

## Maintainer

- Original Author: [`sybxxx`](https://github.com/sybxxx) (TQY Local Tools), under the [MIT License](LICENSE).
- Fork Maintainer: [`SanHsien`](https://github.com/SanHsien); see [`FORK.md`](FORK.md) for maintenance details.

## Multi-agent pipeline

This repo is part of the [agent-relay](https://github.com/SanHsien/agent-relay) multi-agent dispatch and verification pipeline (role: in-place resume after rate-limit disconnects). Integration with agent-relay is planned (Phase 2). The protocol spec and the index of all related repos live in agent-relay.
