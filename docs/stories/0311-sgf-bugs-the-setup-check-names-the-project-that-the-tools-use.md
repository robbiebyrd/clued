---
id: 0311-sgf
title: The setup check names the project that the tools use
purpose: The warning about a token that does not cover the project can name another project than the one clued uses.
type: bugs
status: complete
priority: "4"
created: "2026-12-26T05:49:21.762Z"
updated: "2026-12-26T06:59:02.091Z"
started: "2026-12-26T06:17:00.707Z"
completed: "2026-12-26T06:59:01.827Z"
tags:
  - hooks
  - remote
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 176: https://github.com/robbiebyrd/clued/pull/176
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# The setup check names the project that the tools use

## Problem Statement

`project_slug` in `hooks/check-setup` makes the slug in bash from the address of `origin`. The tools take it from `clientcfg.ResolveProject`, which also reads `remote.project` in `mind-palace.config.yaml` and falls back to the name of the folder. In a repository that sets `remote.project`, the check can warn about a project that is not used, or stay silent about the one that is. The bash copy of the rules, and its copy of the list of git variables in `gitinfo.FolderEnv`, can also drift from the Go code. Found with 0309-06s.

## Steps

### 1: Test first

In `mind-palace/plugin`: a repository with `remote.project` set, a token that covers only the project of its origin, and one that covers only the set one. The warning must follow `ResolveProject`.

### 2: Ask the binary

The check gets the slug from `mind-palace`, which it has located by then, and `project_slug` goes. The hook must stay as quick as it is, and an older binary that does not know the question must give no wrong warning.

### 3: PROTOCOL.md

The entrypoint that the check uses, in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./plugin`: with `remote.project` set, the check warns exactly when the token does not cover that project
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T06:17:02.213Z - 2026-12-26: started, on a branch of its own.

### 2026-12-26T06:53:21.807Z - 2026-12-26: built on its branch and reviewed; two small findings are corrected. The whole test suite runs before the pull request.

### 2026-12-26T06:59:02.091Z - 2026-12-26: merged (PR 176). The whole race suite with MongoDB passed (122 packages). In a folder without a git address the check now also warns when the token is limited to other projects, because the tools use the folder's name there.
