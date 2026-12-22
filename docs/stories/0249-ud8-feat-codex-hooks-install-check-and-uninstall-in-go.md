---
id: 0249-ud8
title: 'Codex hooks: install, check and uninstall in Go'
purpose: Register clued's hooks in Codex's hooks.json safely, keeping the user's own entries.
type: feat
status: complete
priority: "2"
effort: L
created: "2026-12-22T16:27:41.921Z"
updated: "2026-12-22T18:55:05.080Z"
started: "2026-12-22T18:55:02.085Z"
completed: "2026-12-22T18:55:05.080Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-8
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 13
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0248-uks", "depends"]
    - ["0227-zy3", "included"]
  plans:
    - ["0037-krm", "included", ["5.4"]]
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

# Codex hooks: install, check and uninstall in Go

## Problem Statement

Story 0227-zy3 planned a bash merge of a hand-written Codex hook file. The registrations now come from the same registry as Claude Code's, one matcher-less entry per event with a fixed 10 s timeout so Codex's trust survives releases. Gate: 0033 step 1.2 (what Codex's trust hash covers).

The full task, with interfaces, test names and exact values, is section 5.4 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

The eight installer tests of plan 0037-krm section 5.4 Step 1, including a launcher path with a space and a quote, and `TestCodexEntryTimeoutCoversDeadlines`.

### 2: `CodexInstall`, `CodexCheck`, `CodexUninstall`, `WriteFileSafely`

Ownership record (JSON, 0600); clued's group after the user's entries; foreign and modified entries reported, never replaced; mode kept, symlink written through, original untouched on failure.

### 3: CLI and scripts

`mind-palace hook install|check|uninstall --agent codex`; `register-hooks --codex`; `hooks/uninstall`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./agenthook/register/ ./cli/ ./plugin/`
- [x] [MANUAL] 0033 step 1.2 has confirmed what Codex's trust hash covers, or this story is marked blocked before the pull request merges

## Work Log

### 2026-12-22T18:55:04.405Z - Implemented in 4451130 and fix round e7966de; reviewed clean. Criterion 2: trust-hash coverage confirmed by recorded Codex 0.179.0 findings (event, matcher on 9 events, command, timeout, async, additionalContextLimit).
