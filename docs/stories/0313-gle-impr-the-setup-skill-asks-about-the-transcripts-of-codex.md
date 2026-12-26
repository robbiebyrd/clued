---
id: 0313-gle
title: The setup skill asks about the transcripts of Codex
purpose: A user who lets /clued-setup register the Codex hooks gets no transcripts, and nothing says so.
type: impr
status: complete
priority: "3"
created: "2026-12-26T10:00:02.842Z"
updated: "2026-12-26T16:03:14.487Z"
started: "2026-12-26T10:00:06.085Z"
completed: "2026-12-26T16:03:14.177Z"
tags:
  - codex
  - setup
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 182: https://github.com/robbiebyrd/clued/pull/182
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# The setup skill asks about the transcripts of Codex

## Problem Statement

`skills/clued-setup/SKILL.md` offers `register-hooks --codex` for "capturing" Codex sessions, but never names `codexCapture`, which is off by default. With the hooks alone only hook events are stored. The paragraph also stands in the part for a clued server, so a user with a local MongoDB may not come to it. Plan 0030-nrn says that setup sets the key; `docs/codex.md` explains it in step 4.

**Impact:** Prompts, replies, results, usage and cost of Codex sessions are missing, although the user asked for the capture.

## Steps

### 1: Test first

In `mind-palace/plugin/skills_test.go`: the skill has a section of its own for Codex, for every mode, that asks before it sets the key.

### 2: The section

Only when Codex is installed. It says what is stored and where, that it is off by default, and that every machine that shares the store, and the server, must be updated first. On yes: set `codexCapture`, keep the other keys and mode 0600, restart the local daemon, register the hooks, offer `session backfill --codex`. On no: write nothing. The default stays off.

### 3: Summary and guide

The last step of the skill names Codex, and `docs/codex.md` says which of its steps the setup covers.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./plugin -run TestSkills`: the Codex section belongs to no single mode, asks before it sets `codexCapture`, keeps mode 0600, restarts the local daemon and offers the import
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T10:00:08.629Z - 2026-12-26: checked against the current code before it was written down, and started on a branch of its own.

### 2026-12-26T16:03:14.487Z - 2026-12-26: merged (PR 182). A review found that the hooks alone store prompts, replies and tool output too, and that a second setup dropped codexCapture; the question says so now, and the setting stays.
