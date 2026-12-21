---
id: 0031-qi8
title: clued for Codex on native Windows
type: dsgn
status: pending
priority: "4"
created: "2026-12-21T14:45:07.670Z"
updated: "2026-12-21T14:45:07.670Z"
tags:
  - codex
  - windows
  - agents
  - capture
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  plans:
    - ["0030-nrn", "depends"]
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# clued for Codex on native Windows

## Summary

**Goal:** Codex CLI on native Windows (amd64, arm64) gets what plan 0030-nrn gives Codex on macOS and Linux: hooks, session capture, restore, prime, guards, setup and uninstall.

**Problem:** Codex is common on native Windows, but every piece of clued's Codex integration that runs on the user's machine outside the Go binary is bash (`hooks/event-relay`, `hooks/session-start`, `hooks/register-hooks`, `hooks/lib/settings.sh` with `jq`, the launcher `<data>/bin/clued-hook`, the shim `scripts/clued`), so 0030-nrn leaves Windows Codex users with MCP and skills only.

**Approach:** Proposed: move what the hooks do for Codex into `mind-palace` subcommands, register them with Codex's `command_windows` through a stable launcher executable, and keep the bash hooks as thin wrappers on macOS and Linux. To be brainstormed with Robbie before it is ready.

---

# Part 1 — Design

## Current State

- `scripts/build-binaries.sh` already builds `windows/amd64` and `windows/arm64`; the Go code has Windows variants for the daemon lock and owner checks (`session/daemon/lock_other.go`, `owner_other.go`).
- On Windows the daemon and the hooks use the TCP port, not a Unix socket (CLAUDE.md: "only Windows uses TCP"); `session/daemonsock` has no Windows transport beyond TCP.
- Codex hook entries accept `command_windows` / `commandWindows` next to `command` (learn.chatgpt.com/docs/hooks), so one `~/.codex/hooks.json` entry can carry both commands.
- The capture-side Go pieces (`session/ingest`, `session/catchup`, `hook relay`, the 0030-nrn translator) are platform-neutral; the platform-bound parts are: starting a detached daemon, the stable launcher, writing `hooks.json` without `jq`, path prefix checks on Windows paths (drive letters, case-insensitive, `\\?\` forms), and replacing an executable that is running.
- Codex under WSL is Linux and is covered by 0030-nrn.

## Decisions

- **Proposed: the Codex hook work moves into the binary (`mind-palace hook event --agent codex` for the relay in local and remote mode, `mind-palace hook session-start --agent codex`, `mind-palace codex register-hooks`), used on every platform for Codex; the bash scripts call them on macOS and Linux.** — One implementation instead of bash plus PowerShell; the binary already carries `hook relay`, the guards and prime.
- **Proposed: the stable launcher on Windows is an executable at a fixed path under `%USERPROFILE%\.claude\plugins\data\clued\bin\`, which reads `plugin-root-codex` and runs the pinned release's binary.** — Keeps the command Codex trusts identical across releases (0030-nrn's rule) without a script interpreter; a small launcher that rarely changes avoids replacing a running executable on every release.
- **Proposed: local capture on Windows posts over a named pipe restricted to the user (ACL), with TCP kept as the fallback.** — The Unix socket's reason (another local user binding the TCP port while the daemon is down) applies on Windows too; a pipe is the Windows equivalent. Needs a dependency (`golang.org/x/sys/windows` or `go-winio`); open question.

### Rejected alternatives

- **PowerShell copies of the bash hooks.** — Two script implementations to keep in step, execution-policy prompts, no `jq`.
- **Require Git Bash or WSL on Windows.** — Fragile for a hook Codex runs on every event; WSL users are already covered as Linux.

## Design

### Hooks in the binary

- `hook event`: the relay (WAL fallback, `CLUED_NO_CAPTURE`, `CLUED_MEMORY`, detached memory run at `SessionEnd` and `PreCompact`), local (pipe or TCP) and remote (`hook relay`).
- `hook session-start`: update `plugin-root-codex`, start the daemon detached (`DETACHED_PROCESS`, new process group), prime.
- `codex register-hooks` / `codex unregister-hooks`: write and remove clued's entries in `hooks.json` (`command` and `command_windows`), with the safe-write rules of `hooks/lib/settings.sh` reimplemented in Go.

### Launcher and upgrades

- A launcher executable at a fixed path, installed and updated by setup and by the `clued` MCP server, replaced by rename-and-swap because Windows locks running executables.
- Release binaries downloaded by the shim's logic, reimplemented in Go, to `%USERPROFILE%\.claude\plugins\data\clued\bin\releases\v<version>\`.

### Paths and capture

- `CODEX_HOME` defaulting to `%USERPROFILE%\.codex`; prefix checks on cleaned, case-folded, long-path-normalized paths.
- Rollout and restore paths with Windows separators; restore writes files Codex on Windows reads.

### Daemon transport

- Named pipe per user with an owner-only ACL for `/event` and `/publish`; TCP fallback as today. `session.Config.DaemonEndpoint` gains the pipe.

## Testing

- Go unit tests for the new hook subcommands, the `hooks.json` writer and Windows path checks run on every platform.
- A `windows-latest` CI job runs `go test ./...` (memory stores) on Windows.
- A manual check on a Windows machine with Codex CLI: capture, prime, guards, restore + `codex resume`, capture across an upgrade.

## Scope

**In scope:**

- Codex CLI on native Windows, amd64 and arm64: hooks, capture, restore, prime, guards, setup, uninstall
- Moving Codex's hook logic into `mind-palace` subcommands

**Out of scope:**

- Claude Code on native Windows — not asked for; the same subcommands could serve it later
- Codex cloud tasks — out of scope for 0030-nrn too
- Codex under WSL — Linux; covered by 0030-nrn

## Open Questions

- [ ] Is native Windows worth this before 0030-nrn has users? Brainstorm the why and the priority with Robbie. — Robbie
- [ ] Named pipe or TCP only on Windows, and which dependency for the pipe? — Robbie
- [ ] Does Codex on Windows run hooks through `cmd`, PowerShell or directly, and does its trust hash treat `command_windows` like `command`? — builder
- [ ] Where does Codex on Windows write rollouts, and does `codex resume` on Windows find a restored file? — builder
