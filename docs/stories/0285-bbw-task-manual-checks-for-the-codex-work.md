---
id: 0285-bbw
title: Manual checks for the Codex work
purpose: Every check of plan 0033's work that needs a person, a real machine or Clued Cloud, in one place, run once at the end.
type: task
status: pending
priority: "3"
created: "2026-12-23T06:27:54.757Z"
updated: "2026-12-26T15:44:29.683Z"
tags:
  - codex
  - manual
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  stories:
    - ["0222-7wb", "depends"]
    - ["0228-wu4", "depends"]
    - ["0229-nqn", "depends"]
    - ["0266-xho", "depends"]
    - ["0283-hqm", "depends"]
    - ["0282-j9o", "depends"]
  plans:
    - ["0033-tlp", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Manual checks for the Codex work

## Problem Statement

Robbie asked (2026-12-23) to leave the manual checks of the Codex work to the very end, in a single story. The manual acceptance criteria of 0222-7wb, 0228-wu4, 0229-nqn, 0266-xho and 0283-hqm moved here; each names the story it came from. The automated work of those stories is merged or in review.

**Impact:** Without these runs nobody has seen the Codex work on a real machine and on Clued Cloud: the relabelled sessions, remote-mode capture, the uninstall and a plugin update.

## Steps

### 1: Clued Cloud

Where the store is: `mind-palace session migrate session-agents --dry-run`, then without `--dry-run`; then `session migrate agent-events --requeue-skipped` once Codex events are on the cloud. clued-cloud must first implement `session.Store.AgentEventSessions` (added in #104).

### 2: A live Codex session in remote mode

With the Codex hooks installed and the plugin config in remote mode, one Codex turn, then one Claude Code session in the same repository.

### 3: Plugin update without Claude Code

On a machine (or user) with Codex only: install the plugin, update it to a newer version, start a Codex session, run `hook check --agent codex`. Needs 0228-wu4 merged.

### 4: Uninstall

Last, on a machine with clued's status line, a settings.json hook mirror and the Codex hooks: run `/clued-uninstall`.

## Acceptance Criteria

- [ ] [MANUAL] (0222-7wb) The Codex sessions already stored without an agent (on Clued Cloud: 01a29fbc…, 01a29fbe…, 01a29fbf…) are relabelled codex from their agent_event rows (`session migrate session-agents`), or this story records why not
- [ ] [MANUAL] (0266-xho) A Codex turn with the hooks installed in remote mode: `scripts/clued session find --agent codex --hotness hot` lists the session and `hook.log` gains no line
- [ ] [MANUAL] (0266-xho) With one Codex and one Claude Code session on the cloud, file_history lists both, search_commands finds a command from each and peers names the other
- [ ] [MANUAL] (0266-xho) Once the first Codex events are on Clued Cloud, the agent_event requeue of the Claude-Code-only enrichers (`session migrate agent-events --requeue-skipped`, run where the store is) was run once, so the events they skipped are enriched
- [ ] [MANUAL] (0228-wu4) After a Codex plugin update on a machine without Claude Code, `hook check --agent codex` reports every entry `ok`
- [ ] [MANUAL] (0229-nqn) After `/clued-uninstall` on a machine with Codex hooks, `~/.codex/hooks.json` holds only the user's entries and Codex's `/hooks` lists no clued entry
- [ ] [MANUAL] (0283-hqm) After `/clued-uninstall` on a machine with clued's status line and a settings mirror, settings.json holds neither and the user's own entries are unchanged
- [ ] [MANUAL] (0282-j9o) Running `/clued-setup` in a repository with an `AGENTS.md` asks before adding the pointer and adds it between the markers only on yes
- [ ] [MANUAL] (0282-j9o) Running `/clued-uninstall` removes the marked block and nothing else from that file
- [x] [MANUAL] A Codex session restored from masked text: `codex resume` opens it, or says clearly why not
- [ ] [MANUAL] After the Clued Cloud deployment of 0299-fop, one real Codex session shows on its page and is complete in the account export
- [ ] [MANUAL] Every machine that shares a MongoDB is upgraded before `codexCapture` is turned on (upgrade order: plan 0033-tlp, section 8.2)
- [ ] [MANUAL] (clued PR 140) On clued.cloud, two accounts keep their own sessions: with an access token of each of two accounts, `~/clued-backup/check-fix.sh` (on the machine that runs Clued Cloud) ends with `RESULT: OK, the fix works.`; both tokens are revoked afterwards
- [ ] [MANUAL] (0233-2so) One session in the Codex extension of an editor, with `codexCapture` on: `docs/codex.md` says whether it is recorded
- [ ] [MANUAL] (0180-sxn) On macOS, a `claude -p` started with only the settings `otlp-settings --on` wrote reaches the daemon over HTTPS with the CA in the login keychain, and fails the handshake without it

## Work Log

### 2026-12-23T18:34:13.135Z - Added on request: the two-account check of PR 140 on clued.cloud. The script asks for the tokens, stores neither, and deletes its one test session.

### 2026-12-26T06:17:24.170Z - 2026-12-26: the masked session is checked: scripts/verify-codex.sh (0233-2so) restores one and continues it with the real Codex. New here: the check of the Codex extension of an editor.

### 2026-12-26T15:44:29.683Z - 2026-12-26: the macOS check of 0180-sxn moved here.
