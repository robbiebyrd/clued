---
id: 0266-xho
title: 'Codex hook events are dropped in remote mode: catch-up refuses the rollout path'
purpose: Store a Codex session's hook events even before its transcript can be read.
type: bugs
status: pending
priority: "2"
effort: S
created: "2026-12-22T21:58:21.375Z"
updated: "2026-12-22T21:58:21.375Z"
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
  stories:
    - ["0236-td7", "depends"]
  plans:
    - ["0033-tlp", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Codex hook events are dropped in remote mode: catch-up refuses the rollout path

## Problem Statement

With the Codex hooks installed (`hook install --agent codex`, branch agent-hooks db456f1) and clued in remote mode, a Codex turn runs every hook, but no event reaches the server: `session find --agent codex` lists nothing.

**Issue:** `hook.log` records, once per event: `codex: background listener capture: error: PostToolUse session=01a29fbe-…: catch-up: transcript path is outside the projects directory: "/home/<you>/.codex/sessions/2026/12/22/rollout-….jsonl"`. The capture listener runs the relay's catch-up (`session/catchup`, `ErrOutsideProjects`, `catchup.go:48`) on the event's `transcript_path`; a Codex rollout lives under `~/.codex/sessions`, not under the projects directory, so the catch-up fails and the event is not stored either. The local daemon has the same rule for tailing (`daemon.go:491`, warns and does not tail) but stores the event.

**Impact:** Codex sessions leave no hook events in remote mode (Clued Cloud), so nothing of plan 1's Codex work is visible there until the transcript model (0236-td7, plan 0033) lands, and the `hook.log` fills with one line per event.

## Steps

### 1: Store the event before the catch-up

In the capture listener (remote mode), store the hook event through `session/ingest` first and treat a catch-up refusal of a transcript outside the projects directory as a skip, not a failure: no `hook.log` line, no retry. The Claude Code path is unchanged.

### 2: Test

A relay test posts the recorded Codex `PostToolUse` fixture with its rollout `transcript_path`: the event is stored (`agent_event.agent` = `codex`), `hook.log` stays empty, and `session find --agent codex` lists the session.

### 3: Transcript

Reading the rollout itself (tailing, catch-up deltas, the transcript readers) stays with 0236-td7 and plan 0033; this story only stops the hook events from being dropped.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./cli/ ./session/catchup/ ./session/ingest/`
- [ ] [MANUAL] A Codex turn with the hooks installed in remote mode: `scripts/clued session find --agent codex --hotness hot` lists the session and `hook.log` gains no line

## Work Log
