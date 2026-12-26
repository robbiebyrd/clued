---
id: 0315-72o
title: The code search evaluation and the VSCode extension look at the folder that they were given
purpose: With GIT_DIR in the environment both ask git about another repository.
type: bugs
status: complete
priority: "4"
created: "2026-12-26T10:00:16.107Z"
updated: "2026-12-26T16:05:14.080Z"
started: "2026-12-26T10:00:18.530Z"
completed: "2026-12-26T16:05:13.677Z"
tags:
  - git
  - vscode
  - eval
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 184: https://github.com/robbiebyrd/clued/pull/184
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# The code search evaluation and the VSCode extension look at the folder that they were given

## Problem Statement

PROTOCOL.md says that GIT_DIR, GIT_WORK_TREE, GIT_COMMON_DIR, GIT_INDEX_FILE and GIT_CONFIG are ignored wherever a client asks git about a folder. `mind-palace/eval/codesearch/harness.go` and `vscode-extension/src/cli/run.ts` pass them on.

**Impact:** In a VSCode that was started with such a variable the session list shows another repository. The evaluation, a tool for maintainers, can check out a commit in the wrong repository.

## Steps

### 1: Tests first

Two repositories and GIT_DIR of the second in the environment, for the harness and for the extension.

### 2: Go

`git()` of the harness takes `gitinfo.FolderEnv()`, and so do its check command and the session that it starts.

### 3: Extension

`childEnv` drops the five names too. Its README says so.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./eval/codesearch`: with GIT_DIR of another repository set, the checkout has the right files and the other repository is unchanged
- [x] VERIFY: `cd vscode-extension && npm test`: with GIT_DIR of another repository set, the origin and the folder are those of the open folder
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T10:00:19.350Z - 2026-12-26: checked against the current code before it was written down, and started on a branch of its own.

### 2026-12-26T16:05:14.080Z - 2026-12-26: merged (PR 184). The whole race suite with MongoDB passed (122 packages), and the tests of the extension in CI.
