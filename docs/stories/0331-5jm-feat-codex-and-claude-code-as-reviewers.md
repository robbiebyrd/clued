---
id: 0331-5jm
title: Codex and Claude Code as reviewers
purpose: A signed-in CLI reviews a design without an API key, whichever agent the user started in.
type: feat
status: complete
priority: "3"
effort: L
created: "2026-12-27T20:20:30.506Z"
updated: "2026-12-28T14:50:30.547Z"
started: "2026-12-27T20:56:52.836Z"
completed: "2026-12-27T21:22:14.463Z"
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
      - mind-palace/planreview/claude.go
      - mind-palace/planreview/codex.go
      - mind-palace/planreview/process.go
      - mind-palace/planreview/process_test.go
      - mind-palace/planreview/process_unix.go
      - mind-palace/planreview/process_windows.go
  stories:
    - ["0327-dcy", "depends"]
    - ["0328-4wx", "depends"]
  plans:
    - ["0069-8a8", "included", ["3.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Codex and Claude Code as reviewers

## Problem Statement

The two CLIs most users have are not reviewers yet.

**Impact:** A review would need an API key.

## Steps

### 1: Tests first

A fake executable that answers from the recorded outputs.

### 2: Process

Environment, stdin, output cap, and a timeout that ends the whole process group.

### 3: Adapters

`codex` and `claude`, with the command lines that the try-out confirmed.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview`
- [x] VERIFY: `cd mind-palace && GOOS=windows go vet ./...`
- [x] No child process is left after a timeout
- [x] The child sees no key of another provider and no clued token

## Files

- `mind-palace/planreview/claude.go`
- `mind-palace/planreview/codex.go`
- `mind-palace/planreview/process.go`
- `mind-palace/planreview/process_test.go`
- `mind-palace/planreview/process_unix.go`
- `mind-palace/planreview/process_windows.go`

## Work Log

### 2026-12-27T21:09:57.449Z - Plan 3.1: process.go, codex.go and claude.go are written with their fake-CLI tests. Tried --skip-git-repo-check: Codex then runs outside a repository and still ignores the folder's own .codex/config.toml, so the adapter passes it; with --json a rejected key is reported in turn.failed, whose text quotes a part of the key, so that text is never shown.

### 2026-12-27T21:22:11.239Z - Reviewed by the lead and committed; on the local branch feat/0069-plan-review as c49e0dfa (not pushed), with a second commit, 5c4f2d0e, after the commit's security review: the CLI's environment also loses variables that look like a secret by value or by more names (AUTH, DSN, COOKIE, the parts PASS, PWD, PAT); Codex gets CODEX_API_KEY only without a login and never OPENAI_API_KEY; the commands Codex runs get only the core variables (shell_environment_policy.inherit=core, tried with codex sandbox, no model call); what a reviewer answers is masked with the rules that masked the plan; codex and claude carry a notice of what they can read. go test -race ./planreview and GOOS=windows go vet ./... pass; plan reviewers says both CLIs are ready on this machine. Open: reads by Codex are not confined (its sandbox can not); a grandchild in its own process group outlives a timeout on Unix; the Windows code was only compiled; a login only through CLAUDE_CODE_OAUTH_TOKEN, ANTHROPIC_AUTH_TOKEN or CODEX_ACCESS_TOKEN is seen as no login.

### 2026-12-27T21:56:58.736Z - After the story closed, the real review (0337-cr8) and the commit security reviews led to more hardening on feat/0069-plan-review (65493ff6, 95927b1b, c7470b37): Codex runs under a permission profile without --sandbox, which reads every file; before each review the adapter tries the profile with codex sandbox and does not start Codex when a file beside a temporary folder can be read; only Codex's own package is made readable (as Codex installs itself, and from npm, both tried on Linux); the notices of codex and claude name files that git ignores. macOS and Windows were not tried.

### 2026-12-28T14:50:30.547Z - The work is on pull request 202 (branch feat/0069-plan-review, stacked on pull request 201, a draft until the decisions of 2026-12-28 are built). Format, vet for Linux and Windows, build and the race suite with the MongoDB suites passed on it with main merged in (e6db7d3a) before the push.
