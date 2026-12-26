---
id: 0310-b8q
title: An import goes on after a session it cannot take
purpose: One bad session in a zip export stops the import of all sessions after it.
type: impr
status: complete
priority: "4"
created: "2026-12-24T01:55:48.867Z"
updated: "2026-12-26T05:56:33.633Z"
started: "2026-12-26T05:20:56.659Z"
completed: "2026-12-26T05:56:11.146Z"
tags:
  - import
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 166: https://github.com/robbiebyrd/clued/pull/166
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# An import goes on after a session it cannot take

## Problem Statement

`session import` reads a zip session by session in the order of their names and returns at the first error (`export.Import` in `session/export/export.go`). The sessions before it are stored, those after it are not tried. Someone who restores a backup must take the zip apart to get the rest.

## Steps

### 1: Test first

A zip with a good, a bad and a good session: both good ones are stored, and the result names the bad one with its cause.

### 2: Go on

Collect the error of each session. The command prints them and ends with an exit code that is not 0. A store that cannot be reached still ends the import at once.

### 3: PROTOCOL.md

The result's new field and the exit code.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/export ./cli`: the good sessions of a zip with a bad one are stored, the bad one is named with its cause, and the exit code is not 0
- [x] VERIFY: The same tests: an import whose store cannot be reached ends at the first session
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Work Log

### 2026-12-26T05:20:58.118Z - 2026-12-26: started, on a branch of its own.

### 2026-12-26T05:56:09.084Z - 2026-12-26: merged (PR 166). The whole race suite passed with MongoDB (121 packages), and the checks of the pull request.
