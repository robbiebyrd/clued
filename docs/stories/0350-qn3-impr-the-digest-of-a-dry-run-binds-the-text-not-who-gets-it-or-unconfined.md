---
id: 0350-qn3
title: The digest of a dry run binds the text, not who gets it or --unconfined
purpose: A send goes only to the reviewers, and with the access, that the user confirmed.
type: impr
status: pending
priority: "3"
effort: M
created: "2026-12-28T15:59:00.679Z"
updated: "2026-12-28T15:59:00.679Z"
tags:
  - review
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/planreview/planreview.go
      - mind-palace/cli/plan_review.go
      - skills/clued-brainstorm/SKILL.md
      - PROTOCOL.md
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
---

# The digest of a dry run binds the text, not who gets it or --unconfined

## Problem Statement

`plan review --expect <digest>` refuses a text that is not the one of the dry run. The digest is of the masked prompt alone. It changes with `--repository`, because the prompt says whether the repository can be read, but not with the list of reviewers or with `--unconfined`. `--expect` is optional. All three reviewers of the real review of design 0043-r7l on 2026-12-28 (codex, claude, antigravity) named this.

**Impact:** With the digest of a dry run a send can name another reviewer, so the text goes to a company that the user did not confirm, or add `--unconfined`. The binding then rests on the agent following the skill's text.

## Steps

### 1: Decide

With the user: what the digest binds (the reviewers and their models, `--unconfined`), whether the dry run then needs `--reviewer`, and whether a send without `--expect` is refused, asked about on a terminal, or allowed as today.

### 2: Tests first

A send with the digest of a dry run for other reviewers, or with `--unconfined` added, is a Conflict and starts nobody.

### 3: Build

The digest in `planreview`, the dry run's output, the command's checks.

### 4: Skill, guides and protocol

The skill passes the same reviewers to the dry run; PROTOCOL.md and the guide say what the digest binds. Design 0043-r7l says the same.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./planreview ./cli ./plugin`
- [ ] VERIFY: A test shows that a send with the digest of a dry run for other reviewers, or with `--unconfined` added, is refused and contacts nobody

## Files

- `mind-palace/planreview/planreview.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`

## Work Log
