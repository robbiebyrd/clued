---
id: 0327-dcy
title: Try out the reviewer CLIs without a terminal
purpose: The adapters are written against what the CLIs do, not what their pages say.
type: task
status: complete
priority: "3"
effort: M
created: "2026-12-27T20:20:20.818Z"
updated: "2026-12-28T14:50:28.260Z"
started: "2026-12-27T20:31:53.638Z"
completed: "2026-12-27T20:56:48.096Z"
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
      - mind-palace/planreview/testdata/README.md
  plans:
    - ["0069-8a8", "included", ["1.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Try out the reviewer CLIs without a terminal

## Problem Statement

The flags of Codex, Claude Code, Gemini CLI and Antigravity are known only from documentation, and one has an open report of hanging.

**Impact:** An adapter would fail, hang, run the user's hooks or be captured as a session.

## Steps

### 1: Run each CLI

On a signed-in machine, with a real plan: a good answer, no login, an unknown model.

### 2: Answer the open questions

Codex's hooks, MCP servers and rollout file; Claude Code's login and restricted mode; Claude started from inside Codex; Antigravity without a terminal.

### 3: Record

Versions, commands and redacted outputs in `planreview/testdata/`; correct plan 0043-r7l where it is wrong.

## Acceptance Criteria

- [x] [MANUAL] `testdata/README.md` has version, command, output and exit code for each CLI, or says that it could not be tried
- [x] [MANUAL] Each open question of plan section 1.1 has an answer there
- [x] The fixtures hold no account, path or key

## Files

- `mind-palace/planreview/testdata/README.md`

## Work Log

### 2026-12-27T20:52:45.910Z - Codex 0.179.0 and Claude Code 2.1.358 both review a 20 KB plan without a terminal and nothing was captured. A 2020-12 $schema keyword is refused by claude --json-schema; codex --sandbox read-only can read files outside the repository; claude started inside Codex needs network access in its sandbox.

### 2026-12-27T20:54:03.717Z - README and 19 redacted fixtures are written in the worktree, uncommitted. The design's masking promise does not hold for the CLI reviewers: both can read the unmasked plan file in the repository.

### 2026-12-27T20:56:46.810Z - Reviewed by the lead and committed on the local branch task/0327-reviewer-cli-tryout (not pushed). Codex 0.179.0 and Claude Code 2.1.358 were tried; Antigravity and Gemini CLI are not installed on this machine, so their questions stay open in testdata/README.md and hold up 0335 and the gemini-cli half of 0334. The lead's own search of the fixtures for the user, paths, host, e-mail addresses, ids and tokens found nothing. Main finding for the design: a CLI reviewer runs in the repository and can read the unmasked plan file, so masking protects only the prompt and the API reviewers.

### 2026-12-28T14:50:28.260Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.
