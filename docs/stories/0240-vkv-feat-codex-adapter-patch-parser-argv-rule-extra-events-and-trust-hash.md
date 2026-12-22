---
id: 0240-vkv
title: 'Codex adapter: patch parser, argv rule, extra events and trust hash'
purpose: Decode and encode Codex hooks, including which files an apply_patch touches and what it changes.
type: feat
status: complete
priority: "2"
effort: L
created: "2026-12-22T16:27:29.734Z"
updated: "2026-12-22T17:03:01.425Z"
started: "2026-12-22T17:00:39.523Z"
completed: "2026-12-22T17:03:01.424Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-3
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 5
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0239-cio", "depends"]
    - ["0219-dul", "included"]
  plans:
    - ["0037-krm", "included", ["2.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Codex adapter: patch parser, argv rule, extra events and trust hash

## Problem Statement

Codex sends shell commands as an argv array and file changes as an `apply_patch` text. agenthooks' Codex map knows 11 of Codex's 14 events and its trust hash only those. This replaces the payload translator that story 0219-dul planned.

The full task, with interfaces, test names and exact values, is section 2.3 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Failing tests

Conformance over upstream's 5 Codex payloads plus assumed `Interrupt`, `PreModelRequest`, `PostModelRequest` fixtures (marked `"_fixture": "assumed"`); `TestParsePatch`, `TestCommandString`, `TestDefinitionHashUpstreamVectors`, `TestEventLabelCoversAllNativeEvents`.

### 2: `ParsePatch`

Add, update (each hunk's context kept apart from its change), delete, move, several files per patch; paths returned as written.

### 3: `CommandString`

`[sh|bash|zsh, -c|-lc, script]` is the script; anything else is shell-quoted and joined.

### 4: Codec, capabilities, `DefinitionHash`, `EventLabel`

Ask is lowered to deny; the no-opinion reply is empty stdout; 14 events have labels.

### 5: Goldens and licence files

`LICENSE.agenthooks` and `UPSTREAM.md` (listing the unverified fixtures).

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./agenthook/codex/`
- [x] VERIFY: `cd mind-palace && go test ./plugin/ -run Copied`
- [x] [MANUAL] The three assumed fixtures are replaced by recorded ones from story 0208-8fw, or `UPSTREAM.md` still lists them as unverified

## Work Log

### 2026-12-22T17:00:43.914Z - Implemented (fb348c5, 70296ce, faf591b); review approved after one fix round (header trimming, partial ops on parse error, all heredocs, argv rule, Files contract). Started with --force although 0239-cio is not complete (its only open item is the unverified context cap). Assumed fixtures remain listed as unverified in UPSTREAM.md. Follow-up for 0242-yyy: Tool.FilesIncomplete.
