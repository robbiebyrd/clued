---
id: 0336-cip
title: Guides for plan review
purpose: People know what is sent where before they send it.
type: chor
status: complete
priority: "3"
effort: S
created: "2026-12-27T20:20:45.625Z"
updated: "2026-12-28T14:50:32.484Z"
started: "2026-12-27T21:22:41.571Z"
completed: "2026-12-28T14:26:49.867Z"
tags:
  - plans
  - review
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - docs/agents/using-clued.md
      - docs/agents/working-on-clued.md
      - docs/plans-and-stories.md
      - mind-palace/README.md
  stories:
    - ["0331-5jm", "depends"]
    - ["0332-5yf", "depends"]
    - ["0333-1k8", "depends"]
  plans:
    - ["0069-8a8", "included", ["6.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Guides for plan review

## Problem Statement

The commands and their effects on privacy are only in PROTOCOL.md.

**Impact:** Users send a design without knowing who receives it.

## Steps

### 1: For people

Reviewers, what each receives, keys, cost.

### 2: For agents

The command and its rules.

### 3: For contributors

The package map and how to add a reviewer.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./plugin`
- [x] The guide says for each reviewer which company receives the text and whether it can read the repository

## Files

- `docs/agents/using-clued.md`
- `docs/agents/working-on-clued.md`
- `docs/plans-and-stories.md`
- `mind-palace/README.md`

## Work Log

### 2026-12-27T21:22:42.680Z - Started while 0333 (the review step of the skill) is still being written: the guides describe the commands and the reviewers, which are built; what they say about the skill follows the design and is checked against 0333 when it lands.

### 2026-12-27T21:28:39.057Z - The guides for plan review are written in the worktree docs/0336-plan-review-guides, uncommitted: who receives what, masking, keys, cost and results for people, the rules for agents, the package map and a checklist for adding a reviewer. go test ./plugin passes and each reviewer's row was compared with the code. Open: the text about the skill follows the design and has to be checked against 0333, and no real review was run.

### 2026-12-27T21:56:14.397Z - Reviewed and committed (92184b14, on feat/0069-plan-review as 1e041baf). Checked against the skill's review step as built (0333) and against the hardened reviewers; later commits on the branch changed the guide with the code: Codex reads no file outside the repository, a send stops when private tags do not pair up, an answer is masked also against the private spans. PROTOCOL.md no longer lists gemini-cli and antigravity as built.

### 2026-12-28T14:50:32.484Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.
