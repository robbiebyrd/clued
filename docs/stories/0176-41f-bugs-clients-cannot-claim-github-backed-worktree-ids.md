---
id: 0176-41f
title: Clients cannot claim GitHub-backed worktree ids through the code API
purpose: Only the GitHub sync can create or write a `gh_<repository id>` worktree, so no client can squat or poison one.
type: bugs
status: complete
priority: "2"
created: "2026-12-17T21:47:47.865Z"
updated: "2026-12-17T22:44:01.403Z"
started: "2026-12-17T22:41:22.441Z"
completed: "2026-12-17T22:44:01.403Z"
tags:
  - security
  - code
  - github
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - d5a3e1c6-c003-4f41-88d1-16a26f25255c
---

# Clients cannot claim GitHub-backed worktree ids through the code API

## Problem Statement

`code.ValidWorktreeID` (mind-palace/code/validate.go:54-60) accepts both a client checkout id (hex) and `gh_<GitHub repository id>`, and the code API (`server/codeapi`) lets a client choose the worktree id it writes. A client can therefore create or write `gh_<id>` worktrees, which ghsync (`ghsync.WorktreeID`) owns for GitHub-backed code that is shared across the project. A client could squat a repository's id before the GitHub App installs, or write files into it.

**Issue:** code/validate.go:60; server/codeapi worktree, manifest, blob, commit and change routes.

**Impact:** Shared GitHub-backed code (and the code graph and events built on it) can be forged by any token allowed the project.

## Steps

### 1: Refuse gh_ ids from clients

The code API refuses every write that names a `gh_` worktree id (403 `forbidden`, the codeapi envelope), while ghsync (which writes through the store, not codeapi — verify) keeps writing them. Reads stay as they are. Decide where the rule lives so entrypoints only translate (e.g. a `code` helper that marks GitHub-backed ids, used by codeapi).

### 2: Docs

PROTOCOL.md (codeapi routes) and docs/github-app.md state that `gh_` worktrees are written only by the GitHub sync.

## Acceptance Criteria

- [x] Every codeapi write route refuses a `gh_` worktree id with 403 `forbidden`, and a client's hex worktree id still works
- [x] The GitHub sync still creates and updates `gh_<id>` worktrees (ghsync tests pass)
- [x] VERIFY: cd mind-palace && go test -race ./...

## Work Log

### 2026-12-17T22:41:45.919Z - Fixed on fix/0176, merged into feat/open-event-protocol (490150b). codeapi refuses gh_ worktree ids on every write route (403 forbidden, rule in code.CheckClientWorktreeID); remotecode refuses locally. The review found more and the same branch fixed it: SHA256ForGitOID only trusts GitHub-backed trees (gh_ id and source github) so a client tree cannot vouch for content ghsync writes; codeevents shares a GitHub-backed worktree's events whoever owns it; ghsync wipes and re-imports a squatted gh_ worktree instead of adopting it. Mongo suites run against mongo:7.
