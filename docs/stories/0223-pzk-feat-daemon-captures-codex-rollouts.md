---
id: 0223-pzk
title: Daemon captures Codex rollouts
purpose: The local daemon stores each Codex rollout where it belongs, keeps transcripts even if hooks are skipped, and reports skipped hooks.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:51.636Z"
updated: "2026-12-24T01:15:21.286Z"
started: "2026-12-23T22:24:42.750Z"
completed: "2026-12-24T01:15:21.286Z"
tags:
  - codex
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
  specs:
    - docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md
    - docs/plans/0032-z7t-impl-implement-clued-for-codex-and-other-agents.md
  web:
    PR 152: https://github.com/robbiebyrd/clued/pull/152
  stories:
    - ["0220-52i", "depends"]
    - ["0298-imh", "depends"]
    - ["0301-y5e", "depends"]
  plans:
    - ["0033-tlp", "included", ["5.3"]]
    - ["0041-he5", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Daemon captures Codex rollouts

## Problem Statement

The daemon tails only under `~/.claude/projects`. A Codex subagent's hooks and file carry the root's session id, so storing by that id would put the child's lines over the parent's. One thread can have several files. And a Codex hook skipped after a change would lose the session silently.

## Steps

### 1: Failing tests

Cases (a) to (j) of section 5.3 of plan 0033-tlp.

### 2: Place and store

Shared code that places a rollout by its first line, as "Which Codex file goes where" in design 0041-he5 says: thread or subagent, several files of one thread with `rollout_files`, a rewritten file. The daemon tracks Codex by file. Lines are stored as written with `agent`, `cwd` and `original`. A `token_count` line also gives a limits sample through `codex.LimitsInput`, picked by the shared code: the newest of what was just read, and none that is older than `limits.Heartbeat`. `transcriptCwd` in `warm.go` reads the Codex root and the rollout's `cwd`, and falls back to the session's folder.

### 3: Watch

`watchCodexRoot` finds rollouts that no hook named; skipped hooks are reported on `/health` and in `session status`, and so is a rewritten file.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/daemon ./session/agents/codex`: a daemon started between two hooks of the recorded subagent keeps both files apart; two files of one thread are both stored; a changed first line stops capture and is reported; a file whose first line is no `session_meta` stores nothing
- [x] VERIFY: `cd mind-palace && go test -race ./session/daemon`: an excluded folder stores nothing, also without a hook event; with `codexCapture` off nothing under the Codex root is opened
- [x] VERIFY: `cd mind-palace && go test ./session/transcriptgolden/ && git diff --exit-code $(git merge-base origin/main HEAD) -- session/transcriptgolden/testdata && test -z "$(git status --porcelain -- session/transcriptgolden/testdata)"`: Claude Code output is unchanged
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:55.866Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.

### 2026-12-23T14:30:56.212Z - Rewritten in part (2026-12-23) as approved design 0041-he5 says: no transform of lines; each file is placed by its first line; the warm folder learns Codex; rate limits are sampled here (from 0218-7ja). The skipped-hook watch stays. Blocked: it waits only on 0220-52i (every reader proven on Codex data) and 0298-imh (the original text, which cannot be added to a line later).

### 2026-12-23T22:12:49.317Z - 2026-12-23: 0220-52i is merged (PR 147); waits only on 0298-imh, whose last two parts are built and in review.

### 2026-12-23T22:24:41.113Z - Unblocked and started 2026-12-23: 0220-52i (PR 147) and 0298-imh (PR 150) are merged.

### 2026-12-24T01:15:20.317Z - Merged 2026-12-24 (PR 152). The full suite passed with MongoDB; the findings of four reviews are corrected. Not yet run with a live Codex: that is in 0285-bbw.
