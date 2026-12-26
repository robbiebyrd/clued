---
id: 0309-06s
title: The project of a folder does not depend on GIT_DIR
purpose: With GIT_DIR in the environment, plans and stories of one repository go to another one's project.
type: bugs
status: complete
priority: "3"
created: "2026-12-24T01:55:45.796Z"
updated: "2026-12-26T06:03:18.810Z"
started: "2026-12-26T05:20:54.943Z"
completed: "2026-12-26T06:03:18.487Z"
tags:
  - plans
  - stories
  - remote
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 167: https://github.com/robbiebyrd/clued/pull/167
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The project of a folder does not depend on GIT_DIR

## Problem Statement

In remote mode `clientcfg.ResolveProject` names the project after the git origin of a folder, through `gitinfo.Origin`. That function follows `GIT_DIR`, as git does. Git sets `GIT_DIR` for its hooks, and some tools export it. Seen in a test with two repositories: with `GIT_DIR` naming the second, the first folder resolves to the second's project. A command run there reads and writes the plans and stories of the wrong project. `gitinfo.Remotes` already ignores these variables.

## Steps

### 1: Test first

Two repositories with their own origins, `GIT_DIR` naming the second: the first folder keeps its own project.

### 2: Ask about the folder

Read the origin with the environment that `gitinfo.Remotes` uses (`folderEnv`). Check the other callers of `gitinfo.Origin`, among them the session's `git_origin` and the memory's project key, and change those that mean a folder. Say in the function's comment what holds.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./clientcfg ./session/gitinfo`: with `GIT_DIR` naming another repository a folder keeps its own project
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T05:20:56.294Z - 2026-12-26: started, on a branch of its own.

### 2026-12-26T05:56:11.565Z - 2026-12-26: finished and reviewed; the lookup of the pull request and the setup check are corrected too. The pull request follows.

### 2026-12-26T06:03:18.810Z - 2026-12-26: merged (PR 167). In the whole race suite with MongoDB 120 packages passed and one test of the restore work failed now and then; the test is corrected in the same pull request and its package passed again.
