---
id: 0250-xbu
title: Codex trust table in config.toml, and the hook check reported
purpose: Let clued's Codex hooks run without a manual /hooks review, and tell the user when they will not.
type: feat
status: in_progress
priority: "2"
effort: M
created: "2026-12-22T16:27:42.452Z"
updated: "2026-12-22T19:17:02.013Z"
started: "2026-12-22T18:55:14.727Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-9
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 14
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0249-ud8", "depends"]
    - ["0227-zy3", "included"]
  plans:
    - ["0037-krm", "included", ["5.5"]]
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

# Codex trust table in config.toml, and the hook check reported

## Problem Statement

Codex skips a hook until the user reviews it. Robbie decided the installer writes Codex's trust table for clued's own entries only. `config.toml` is the user's file: every other byte must stay as it was, and a duplicate table would make it invalid and break Codex.

The full task, with interfaces, test names and exact values, is section 5.5 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

The seven trust tests of plan 0037-krm section 5.5 Step 1 (byte-identical rest incl. CRLF, replace in place, unparsable left untouched, missing file created 0600, position change, uninstall, hash vectors).

### 2: `setTrust` and `removeTrust`

Text-level edits of `[hooks.state."<key>"]` tables; the result is parse-checked with `github.com/BurntSushi/toml`; `go-licenses check` passes.

### 3: Report the state

`CodexCheck` reads the table back; `check-setup` and the prime report's `CLUED` section show non-ok states with the next step; `/clued-setup` says the hooks are registered as trusted.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./agenthook/register/ ./collect/... ./plugin/`
- [x] VERIFY: `cd mind-palace && go run github.com/google/go-licenses@latest check ./...`
- [ ] [MANUAL] With a real Codex install, `hook install --agent codex` then a Codex session runs clued's hooks without a `/hooks` review (joins story 0233-2so's check)

## Work Log

### 2026-12-22T19:17:02.013Z - Implemented 836dcdf, fix round 672251f, reviewed clean. Criteria 1-2 verified (tests, go-licenses v2 with CI flags). Criterion 3 (real Codex run without a /hooks review) needs a live Codex session: open, tracked with 0233-2so.
