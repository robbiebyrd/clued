---
id: 0208-8fw
title: Pin Codex CLI and record fixtures
purpose: Real, redacted Codex rollouts and hook payloads that every Codex test and mapping is built from.
type: task
status: complete
priority: "3"
created: "2026-12-21T14:50:31.573Z"
updated: "2026-12-22T17:32:22.519Z"
started: "2026-12-22T16:26:08.064Z"
completed: "2026-12-22T17:02:37.778Z"
tags:
  - codex
  - spike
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
  plans:
    - ["0033-tlp", "included", ["1.1"]]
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

# Pin Codex CLI and record fixtures

## Problem Statement

The Codex rollout format, subagent transcripts and hook payloads are undocumented beyond the hook fields. The translator, daemon, restore and guards cannot be written or tested without real recorded data from a pinned Codex CLI.

## Steps

### 1: Install a pinned Codex CLI

Record the exact version in `mind-palace/session/agents/codex/testdata/README.md`.

### 2: Record scripted sessions

With `codex exec` in a scratch repository: plain prompt, shell calls, an `apply_patch` touching two files, a subagent, a compaction, a resume, a fork. Tee every hook payload to a file with a logging hook in `~/.codex/hooks.json`.

### 3: Redact and commit

Home paths to `/home/user`, usernames, hostnames, tokens, encrypted reasoning shortened. Plan 0032-z7t section 1.1.

## Acceptance Criteria

- [x] [MANUAL] `testdata/rollouts/` and `testdata/hooks/` hold one recording per scenario of section 1.1 step 2, from the pinned version named in the README
- [x] [MANUAL] No secret, other user's path or real hostname in the committed fixtures (grep for `$HOME`, `$USER`, `hostname`)

## Work Log

### 2026-12-22T16:59:10.922Z - Recorded with codex-cli 0.179.0 (gpt-6-luna, low effort): scenario a-plain (exec prompt/reply) and b-shell (three shell calls); hook payloads for all 14 events registered via a logging hook in ~/.codex/hooks.json.

### 2026-12-22T16:59:11.301Z - Recorded c-apply-patch (one apply_patch: update, add, delete, move) and d-subagent (exec --subagents; spawn_agent + wait_agent; child gets its own rollout, SubagentStart/SubagentStop payloads with agent_transcript_path).

### 2026-12-22T16:59:12.500Z - Recorded e-compact (TUI /compact via tmux: PreCompact/PostCompact, then SessionStart source=compact), f-resume (exec resume appends to the same rollout), g-fork (exec fork: new file with history_base pointing at the parent), h-interrupt (TUI Ctrl-C: Interrupt payload, turn_aborted).

### 2026-12-22T16:59:12.964Z - Fixtures redacted with testdata/redact.sh (home, user, host, account ids, encrypted blobs; fork end_byte_offset recomputed) under mind-palace/session/agents/codex/testdata; grep checks for home/user/host/e-mail/eyJ/sk- are clean.

### 2026-12-22T17:02:35.252Z - Review (controller): commit 637fcd4 on feat/codex-fixtures holds 9 scenarios (a-plain, b-shell, c-apply-patch, d-subagent, e-compact, f-resume, g-fork, h-interrupt, i-env-mcp) from codex-cli 0.179.0, all 14 hook events including Interrupt, PreModelRequest and PostModelRequest. Greps for the home path, user name, host name, e-mail shapes, JWTs, sk- keys, Mongo URLs and account ids find nothing but the redaction script's own patterns. Not covered: automatic compaction; resume and fork were recorded with exec, not the TUI.

### 2026-12-22T17:32:22.519Z - Delivered in pull request https://github.com/robbiebyrd/clued/pull/94.
