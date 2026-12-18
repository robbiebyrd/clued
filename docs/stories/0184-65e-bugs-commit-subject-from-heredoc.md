---
id: 0184-65e
title: A commit's message from a -F - here-document
purpose: Session notes must list commit subjects, not the commands that made them.
type: bugs
status: complete
priority: "3"
effort: XS
created: "2026-12-18T15:05:51.582Z"
updated: "2026-12-18T15:41:03.772Z"
started: "2026-12-18T15:06:46.216Z"
completed: "2026-12-18T15:41:03.772Z"
tags:
  - memory
  - enrichers
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  specs:
    - docs/plans/0024-g0c-dsgn-context-report-accuracy.md
  plans:
    - ["0025-tb2", "included", ["4"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# A commit's message from a -F - here-document

## Problem Statement

`commitMessage` reads `-m`/`--message` only; `git commit -s -F - <<'EOF' … EOF`, the way agents commit here, is captured as `git commit -q -F - <<'EOF'`, which is what MEMORY then shows under Commits.

**Issue:** mind-palace/session/enrichers/activity_kind.go:272

## Steps

### 1: Failing table test

`TestCommitMessageFromAFileHereDocument`: `-F -`, `-s -F -`, `--file -`, `--file=-`, `<<EOF`, `<<"EOF"`, `<<-EOF`; `-F msg.txt` unchanged (plan 0025-tb2, 4.1).

### 2: Implement

Match a `-F -`/`--file -`/`--file=-` flag and a here-document after it; return the body's first line.

### 3: Verify and commit

`go test -race ./session/enrichers/`, gofmt, vet; signed-off commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/enrichers/`
- [x] A `git commit -s -F - <<'EOF'` command is captured with its subject line.

## Files

- `mind-palace/session/enrichers/activity_kind.go`

## Work Log

### 2026-12-18T15:11:46.400Z - Implemented by a parallel agent in worktree ctx/0184-commit-heredoc (35e58f2), cherry-picked as d2b9241. The here-document check runs before the -m scan (git rejects -m with -F). A redirect like 2>&1 before the operator counts as a stage separator and falls back to the command text (rare, harmless). go test -race ./session/enrichers/ ok.
