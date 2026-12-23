---
id: 0264-a8r
title: Trim the cost of the prime report at SessionStart
purpose: Cut the roughly one second `hook run` spends building the prime report on every SessionStart.
type: impr
status: complete
priority: "3"
effort: M
created: "2026-12-22T18:27:42.600Z"
updated: "2026-12-23T09:59:35.245Z"
started: "2026-12-23T08:30:03.028Z"
completed: "2026-12-23T09:59:35.245Z"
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
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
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

- [x] [MANUAL] Per-section prime timings are recorded in the work log, cold and warm
- [x] VERIFY: `cd mind-palace && go test -race ./collect/... ./cli/`
- [x] [MANUAL] The prime report is byte-identical before and after on an unchanged repository (golden or snapshot test)
- [x] [MANUAL] SessionStart `hook run` median is at least 30% lower than the 1.10 s baseline, or the work log says why not

## Work Log

### 2026-12-23T09:49:44.398Z - Step 1, profile. The sources already ran at the same time, so a SessionStart cost its slowest source plus the serial parts around it: the status review ran before prime, the palace opened before any source started, and a MongoDB that is not running was waited for until the 1 s lookup deadline (the 1.10 s baseline). Per-section medians follow, in ms, before → after this story's changes, n=15, with a stand-in `gh` that takes 400 ms; the three values are cold / 30 minutes old / warm cache.

### 2026-12-23T09:49:45.673Z - Timings, local MongoDB, large repository (about 290 stories): total 551.6 → 504.2 / 560.7 → 504.0 / 552.3 → 497.8; ENV 26.0 → 26.2 / 25.9 → 20.5 / 23.8 → 14.8; CLUED 2.8 → 4.3 / 5.5 → 3.4 / 0.4 → 0.8; FILES 9.6 → 9.8 / 1.1 → 0.9 / 0.9 → 1.8; git 69.2 → 85.6 / 4.5 → 4.3 / 4.6 → 3.8; working tree 24.6 → 32.5 / 23.8 → 27.3 / 19.8 → 24.0; pull request (gh) 424.4 → 418.3 / 424.1 → 424.7 / 418.6 → 416.6; STORIES 29.0 → 48.3 / 28.3 → 43.0 / 25.9 → 35.5; PLANS 22.5 → 46.0 / 18.4 → 39.8 / 18.2 → 29.8; SESSION 51.4 → 67.9 / 50.5 → 64.8 / 0.4 → 0.6; MEMORY 51.5 → 68.6 / 51.0 → 66.3 / 0.4 → 0.5; BUILD 253.0 → 196.2 / 251.7 → 199.3 / 0.6 → 0.9.

### 2026-12-23T09:49:46.096Z - Timings, local MongoDB, small repository: total 512.9 → 474.7 / 525.5 → 477.1 / 518.5 → 467.4; ENV 12.1 → 8.3 / 11.9 → 8.1 / 10.7 → 6.6; CLUED 2.1 → 3.0 / 1.9 → 2.5 / 0.4 → 0.4; FILES 1.2 → 1.5 / 0.7 → 0.9 / 0.6 → 0.7; git 38.4 → 37.0 / 1.2 → 1.4 / 0.8 → 0.7; working tree 6.6 → 6.6 / 6.2 → 7.0 / 5.2 → 5.4; pull request (gh) 414.5 → 411.1 / 413.8 → 410.9 / 413.2 → 408.7; STORIES 0.4 → 4.7 / 0.4 → 4.3 / 0.5 → 2.5; PLANS 0.8 → 4.1 / 0.5 → 4.4 / 0.4 → 2.5; SESSION 34.6 → 32.1 / 30.5 → 28.0 / 0.4 → 0.4; MEMORY 34.9 → 31.9 / 30.5 → 29.6 / 0.5 → 0.4; BUILD 32.9 → 33.4 / 30.6 → 30.6 / 0.5 → 0.4.

### 2026-12-23T09:49:46.425Z - Timings, remote stand-in server (40 ms a request), large repository: total 772.9 → 487.5 / 780.6 → 497.4 / 765.2 → 477.2; ENV 27.6 → 10.5 / 26.2 → 10.4 / 18.1 → 7.8; CLUED 165.6 → 164.4 / 165.7 → 164.5 / 0.3 → 0.4; FILES 14.7 → 8.9 / 1.3 → 0.8 / 1.0 → 0.8; git 68.1 → 81.7 / 4.1 → 3.7 / 2.5 → 1.7; working tree 22.3 → 25.4 / 20.2 → 25.7 / 20.2 → 20.1; pull request (gh) 422.8 → 414.5 / 421.7 → 412.3 / 416.7 → 410.1; STORIES 29.9 → 43.1 / 28.8 → 39.7 / 25.8 → 32.5; PLANS 18.4 → 36.8 / 23.2 → 37.8 / 14.0 → 22.6; SESSION 298.5 → 299.3 / 300.2 → 301.2 / 0.4 → 0.5; MEMORY 220.1 → 219.6 / 219.9 → 219.0 / 0.4 → 0.4; BUILD 260.8 → 206.7 / 264.5 → 194.4 / 0.7 → 0.6.

### 2026-12-23T09:49:46.737Z - Timings, remote stand-in server, small repository: total 735.8 → 476.0 / 734.2 → 478.6 / 730.2 → 472.5; ENV 10.8 → 8.8 / 10.9 → 7.9 / 10.2 → 7.3; CLUED 165.0 → 165.3 / 164.0 → 164.1 / 0.5 → 0.5; FILES 1.2 → 1.0 / 0.9 → 0.8 / 0.7 → 0.9; git 35.2 → 34.3 / 0.9 → 1.4 / 1.3 → 0.9; working tree 6.4 → 7.2 / 6.4 → 6.2 / 4.7 → 6.1; pull request (gh) 413.3 → 411.2 / 413.4 → 410.3 / 411.8 → 410.1; STORIES 0.4 → 8.5 / 0.3 → 8.1 / 0.4 → 7.5; PLANS 0.5 → 8.1 / 0.4 → 8.0 / 0.5 → 7.7; SESSION 296.4 → 297.3 / 295.6 → 295.7 / 0.3 → 0.6; MEMORY 212.4 → 214.6 / 212.1 → 214.4 / 0.5 → 0.9; BUILD 31.7 → 29.6 / 29.1 → 29.7 / 0.4 → 0.5.

### 2026-12-23T09:49:47.925Z - Timings, MongoDB not running (large cold / large warm / small cold / small warm): total 1137.6 → 499.8 / 1126.3 → 490.8 / 1099.3 → 471.6 / 1095.9 → 474.2; SESSION 1001.6 → 6.0 / 1001.9 → 4.7 / 1001.3 → 3.9 / 1001.7 → 2.7; MEMORY 1001.6 → 12.4 / 1001.4 → 10.8 / 1001.2 → 5.4 / 1001.8 → 3.8.

### 2026-12-23T09:49:49.178Z - Step 2. The shim starts 2 helper processes instead of 6; prime collects its report beside the status review (a listener's `Prepare`); the palace opens beside the other sources and the schemas compile on first use; a MongoDB whose every host refuses is given up on at once; the BUILD version commands run side by side. Content and order are pinned by a golden test. The review found two faults, both fixed: the report lost content in remote mode with an environment key and a slow server, and a configuration with only custom types did not compile.

### 2026-12-23T09:49:50.312Z - Step 3. SessionStart benchmark (`CLUED_BENCH_HOOKS=1`, n=20, no MongoDB): median 1094 → 143 ms (1092 → 464 ms with a 400 ms `gh`); PreToolUse on an edit 43.3 → 42.2 ms; the shim alone 131.6 → 17.7 ms. The 30% goal is met on the benchmark, against a stand-in clued server (about 36%) and with MongoDB down (about 56%). It is not met with a healthy local MongoDB: 7 to 10% for `hook run`, 22 to 27% with the shim, because about 410 of the remaining 470 to 500 ms is `gh pr list`, and the protocol says the pull request is never cached.

### 2026-12-23T09:59:33.604Z - Merged to main in PR #121.
