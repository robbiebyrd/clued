---
id: 0217-mo2
title: Codex rollout translator
purpose: Codex rollout records become the transcript lines clued's readers understand, with the original kept.
type: feat
status: blocked
priority: "3"
created: "2026-12-21T14:50:42.925Z"
updated: "2026-12-22T17:51:54.768Z"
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
  plans:
    - ["0033-tlp", "included", ["4.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Codex rollout translator

## Problem Statement

clued's 17 transcript readers understand only Claude Code's line shape. Approach A translates each Codex record at capture and keeps the untouched record under `codex`.

## Steps

### 1: Golden tests

`TestTranslateGoldens`, `TestEveryLineKeepsTheOriginal`, `TestMalformedLine`.

### 2: Mapping table

From the 1.2 findings, written into `session/agents/codex/doc.go`; `TranslatorVersion = 1`.

### 3: Review goldens by hand

Before committing them.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test ./session/agents/codex`
- [ ] [MANUAL] The goldens were read and the mapping table in `doc.go` matches them
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-22T17:51:54.368Z - Blocked (2026-12-22): waits on story 0236-td7, the agent-neutral transcript model, which decides how Codex rollouts are stored instead of translating them into Claude Code's shape (design 0036-how). The recorded rollouts are on main under mind-palace/session/agents/codex/testdata/rollouts/.
