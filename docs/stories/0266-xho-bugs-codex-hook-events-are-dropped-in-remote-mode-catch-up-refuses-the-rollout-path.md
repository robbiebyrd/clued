---
id: 0266-xho
title: Codex sessions are stored as Claude Code sessions
purpose: Store a Codex session's hook events even before its transcript can be read.
type: bugs
status: in_progress
priority: "2"
effort: S
created: "2026-12-22T21:58:21.375Z"
updated: "2026-12-23T06:21:03.329Z"
started: "2026-12-23T05:09:08.341Z"
tags:
  - codex
  - hooks
  - capture
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    pull-request: https://github.com/robbiebyrd/clued/pull/104
  plans:
    - ["0033-tlp", "included"]
progress:
  "1":
    status: in_progress
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Codex sessions are stored as Claude Code sessions

## Problem Statement

With the Codex hooks installed and clued in remote mode, `session find --agent codex` lists nothing after a Codex turn, and `hook.log` gains one line per event: `catch-up: transcript path is outside the projects directory: "…/.codex/sessions/…/rollout-….jsonl"`.

**Issue (re-diagnosed 2026-12-23):** the events are not dropped. `captureRemote` (`mind-palace/cli/hook_relay.go`) stores the event through `svc.Handle` before `catchup.Run`, and the catch-up refusal only adds a `hook.log` line. The empty result comes from `ingest.upsertSession` (`mind-palace/session/ingest/ingest.go:232`), which sets neither `Agent` nor `ProjectPath` on the session, so `AgentName()` reports every hook-captured Codex session as `claude-code`. Seen on Clued Cloud: the Codex sessions `01a29fbc…`, `01a29fbe…` and `01a29fbf…` are listed with agent `claude-code`, while their `agent_event` rows say `codex`. The local daemon path goes through the same `ingest` code.

**Impact:** every agent filter (`find_sessions agent=codex`, peers' labels, the side-by-side readers check) treats Codex sessions as Claude Code, and `hook.log` fills with one expected refusal per Codex event. The rollout itself (tailing, catch-up deltas, transcript readers) stays with 0236-td7; this bug does not wait on it.

## Steps

### 1: Record the agent and project path

`ingest.upsertSession` sets `Agent` from the event's agent (left empty for Claude Code, so its documents do not change) and, for Codex, `ProjectPath` from the cwd in Claude Code's encoding. Check the remote store: a server without the `agent` field must not drop it silently (`remotesession` capabilities). Relabel the Codex sessions already stored without an agent from their `agent_event` rows, or record why not (0222-7wb).

### 2: Silence the expected catch-up refusal

In the remote capture path, a transcript outside the projects directory for a non-Claude-Code agent is a skip, not a problem: no `hook.log` line. The Claude Code path is unchanged.

### 3: Tests and the cloud checks

A relay test posts the recorded Codex `PostToolUse` fixture with its rollout `transcript_path`: the session is stored with agent `codex`, `hook.log` stays empty, `session find --agent codex` lists it and `--agent claude-code` does not. Then the manual checks below on Clued Cloud.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./cli/ ./session/catchup/ ./session/ingest/`
- [ ] [MANUAL] A Codex turn with the hooks installed in remote mode: `scripts/clued session find --agent codex --hotness hot` lists the session and `hook.log` gains no line
- [ ] [MANUAL] With one Codex and one Claude Code session on the cloud, file_history lists both, search_commands finds a command from each and peers names the other (moved from 0262-r8p).
- [ ] [MANUAL] Once the first Codex events are on Clued Cloud, the agent_event requeue of the Claude-Code-only enrichers (session migrate agent-events --requeue-skipped, run where the store is) was run once, so the events they skipped are enriched (moved from 0262-r8p).

## Work Log

### 2026-12-23T03:15:21.876Z - Took over two manual checks from 0262-r8p (2026-12-23): the Codex and Claude Code side-by-side readers check and the one-time --requeue-skipped run; both need Codex events on the cloud, which this bug prevents.

### 2026-12-23T03:25:34.132Z - Re-diagnosed (2026-12-23, accepted by Robbie): the events are stored (svc.Handle runs before catchup.Run in captureRemote); the session is stored without an agent, so it lists as claude-code. Confirmed on Clued Cloud. No longer depends on 0236-td7; carries 0222-7wb's missing criterion.

### 2026-12-23T05:09:10.840Z - Started on branch feat/codex-continue (implementer subagent), with 0222-7wb's two open criteria.

### 2026-12-23T06:04:07.907Z - Rebuilt on main after the documentation restructure (2026-12-23): branch feat/codex-mcp-repo carries the reviewed code commits of feat/codex-continue, docs moved into the new layout; tests pass (race, MongoDB suites, plugin).

### 2026-12-23T06:04:52.110Z - PR #104 opened (2026-12-23): https://github.com/robbiebyrd/clued/pull/104

### 2026-12-23T06:19:02.091Z - PR #104 merged (2026-12-23).

### 2026-12-23T06:21:03.329Z - VERIFY criterion checked (2026-12-23): go test -race ./cli/ ./session/catchup/ ./session/ingest/ passes on main after #104.
