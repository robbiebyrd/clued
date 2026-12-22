---
id: 0246-yi6
title: hook run with the listener registry; old hook subcommands removed
purpose: Serve every clued hook through one entrypoint, `mind-palace hook run --agent <agent>`, for Claude Code and Codex.
type: feat
status: complete
priority: "2"
effort: XL
created: "2026-12-22T16:27:36.817Z"
updated: "2026-12-22T18:27:26.227Z"
started: "2026-12-22T17:28:35.529Z"
completed: "2026-12-22T18:27:26.227Z"
tags:
  - hooks
  - agenthook
  - codex
  - p1-wave-6
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 10
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0237-kdn", "depends"]
    - ["0241-ro0", "depends"]
    - ["0242-yyy", "depends"]
    - ["0243-nl0", "depends"]
    - ["0245-pyq", "depends"]
    - ["0230-5y5", "included"]
    - ["0231-9nr", "included"]
    - ["0222-7wb", "included"]
  plans:
    - ["0037-krm", "included", ["5.1"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
---

# hook run with the listener registry; old hook subcommands removed

## Problem Statement

The guards, prime, status review and the relay are six subcommands that each speak Claude Code. This story moves them behind the dispatcher as listeners and deletes the subcommands (breaking changes are allowed; no aliases). It gives Codex its guards, prime (story 0230-5y5) and capture.

The full task, with interfaces, test names and exact values, is section 5.1 of plan 0037-krm; design 0036-how gives the reasons.

## Steps

### 1: Record the baseline

`plugin/hook_bench_test.go` (`CLUED_BENCH_HOOKS=1`); build the old binary from `main`; record medians for `PreToolUse` and `SessionStart` in the plan.

### 2: Move the existing tests to `hook run`

Same stdin, same stdout (or the merged equivalent on SessionStart); add `TestHookRunCodex`.

### 3: Listeners and `hook run`

`hookRegistry()` with the seven listeners and the priorities, timeouts and `SkipNoCapture` values of the plan's table; delete the six cobra commands, `noCaptureSkips` and `skipInEngineRuns`; `relay.log` becomes `hook.log`.

### 4: Measure

Record both medians. More than 10 ms slower on an event: add `Parallel` for listeners that return no context; if `PreToolUse` is still slower, stop and bring the numbers to Robbie.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./cli/ ./hookguard/ ./agenthook/...`
- [x] [MANUAL] `mind-palace hook --help` lists `run` and `status` and none of `write-guard`, `peer-guard`, `stop-guard`, `status-review`, `prime`, `relay`
- [x] [MANUAL] Benchmark medians (old and new, both events) are recorded in plan 0037-krm; no synchronous event is more than 10 ms slower, or Robbie accepted the numbers

## Work Log

### 2026-12-22T18:03:35.819Z - Implemented (29cd90a). Review: contract and table match; Important: flag errors exit 2 (Claude Code treats as blocking) and old settings mirrors would hit it after upgrade; stale SKILL.md paragraph; separator not charged to budget. Fix round 1 dispatched. Carried to 5.2: Codex in remote mode never starts the memory run. Parked: stderr vs hook.log lines, abandoned status-review goroutine shares a.palace/a.cfg. SessionStart +20ms accepted.

### 2026-12-22T18:11:29.608Z - Review approved after fix round 1 (7bc4eee): unknown flags/old subcommands exit 0 silently, separators charged to the budget, recover in hook run. Benchmark medians recorded in plan 0037-krm section 5.1. Criterion 3 stays open: SessionStart is +18 to +27 ms (+2%) slower — controller ruled accept, but the criterion asks for Robbie's acceptance of numbers >10 ms.

### 2026-12-22T18:27:25.062Z - Robbie accepted the SessionStart numbers (+18 to +27 ms, about 2%) on 2026-12-22.
