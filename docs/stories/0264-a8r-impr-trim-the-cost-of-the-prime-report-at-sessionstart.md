---
id: 0264-a8r
title: Trim the cost of the prime report at SessionStart
purpose: Cut the roughly one second `hook run` spends building the prime report on every SessionStart.
type: impr
status: pending
priority: "3"
effort: M
created: "2026-12-22T18:27:42.600Z"
updated: "2026-12-22T18:27:42.600Z"
tags:
  - hooks
  - prime
  - performance
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  stories:
    - ["0246-yi6", "included"]
  plans:
    - ["0037-krm", "included", ["5.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# Trim the cost of the prime report at SessionStart

## Problem Statement

Plan 0037-krm's benchmark (section 5.1) measured SessionStart at about 1.10 s with `hook run`, and about 1.085 s before it, so nearly all of it is the prime report, not the hook machinery. Robbie accepted the 18 to 27 ms that running status-review and prime in one process adds, and asked for a story to trim prime itself. The SessionStart sync deadlines for Codex are bounded at 10 s and prime holds 4 s of the 7 s worst case, so a faster prime also widens that margin.

## Steps

### 1: Profile

Time each section of the prime report (`mind-palace context prime`) on this repository with a cold and a warm cache: ENV, CLUED, FILES, BRANCH, LOG, DIFF-STAT, STORIES, PLANS, SESSION, MEMORY, BUILD. Record the per-section medians in this story's work log. Suspects to confirm or clear: the open pull request lookup (`gh`), git status and diff against the base branch, the stories and plans listing, the server health check in remote mode.

### 2: Remove or cache the largest costs

Take the largest sections first: run independent collectors concurrently, serve a section from the per-project context cache (`<config dir>/context/`) when its fingerprint is unchanged, and give any network section a short deadline that falls back to the cached value. The report's content and order must not change.

### 3: Measure again

Re-run the SessionStart benchmark of plan 0037-krm section 5.1 (`CLUED_BENCH_HOOKS=1`) and record the medians next to the old ones.

## Acceptance Criteria

- [ ] [MANUAL] Per-section prime timings are recorded in the work log, cold and warm
- [ ] VERIFY: `cd mind-palace && go test -race ./collect/... ./cli/`
- [ ] [MANUAL] The prime report is byte-identical before and after on an unchanged repository (golden or snapshot test)
- [ ] [MANUAL] SessionStart `hook run` median is at least 30% lower than the 1.10 s baseline, or the work log says why not

## Work Log
