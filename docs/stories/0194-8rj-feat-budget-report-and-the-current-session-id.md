---
id: 0194-8rj
title: Budget report and the current session id
purpose: Show the context fill, the five-hour and seven-day limits and today's cost in one report, and give every source the current session id.
type: feat
status: pending
priority: "3"
created: "2026-12-19T01:07:35.460Z"
updated: "2026-12-19T01:07:35.460Z"
tags:
  - context
  - budget
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  specs:
    - docs/plans/0028-yf9-dsgn-peers-budget-and-impact-context-reports.md
  plans:
    - ["0029-8t0", "included", ["2.1"]]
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
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# Budget report and the current session id

## Problem Statement

The status line samples the context fill, the usage limits and the session's cost into `LimitsSampled` events, and the usage enricher records tokens. But no report shows them, so deciding whether to split work across agents means calling `get_limits` and `usage` by hand. The collector also does not know the current session, which `budget`, `peers` and `impact` all need.

**Impact:** Without `Deps.SessionID`, the peers and impact sources cannot be built either.

## Steps

### 1: Deps.SessionID

Add `Deps.SessionID func() string`, filled from `CLAUDE_SESSION_ID` and from `hook prime`'s input session id. Test that a hook-prime collector sees the input's id.

### 2: Budget query

Write the failing tests from plan 0029-8t0 section 2.1, step 2. Then implement `Service.Budget` with three store calls. For each limit window, take the newest account sample in the last 6 hours that has it.

### 3: budget source and template

Add `ctxdata.Budget`, the source (`Always`, disabled with a nil source), `rootTypes`, and `builtin/budget.tmpl` (maxChars 800). Write goldens for a full sample, a 7d-only sample and no samples, then wire it in `cli/context.go` and `sessionmcp`.

### 4: Run

`go test -race ./session/query/ ./collect/... ./cli/ ./session/sessionmcp/`.

## Acceptance Criteria

- [ ] VERIFY: `Deps.SessionID` returns `CLAUDE_SESSION_ID`, else the hook input's session id, and a test proves the hook-prime case
- [ ] VERIFY: `Budget` returns the session's context fill and model, the newest 5h and 7d windows from the account's samples of the last 6 hours (each window from the newest sample that has it), and today's estimated cost with unpriced models listed
- [ ] VERIFY: With no samples, `budget` renders today's cost and says the status line is off; it is not an error
- [ ] VERIFY: `budget.tmpl` goldens pass and the loader's built-in list includes `budget`
- [ ] VERIFY: `go test -race ./...` passes

## Files

- `mind-palace/session/query/budget.go` - new: Budget query
- `mind-palace/collect/ctxsource/budget.go` - new: budget source
- `mind-palace/collect/ctxtmpl/builtin/budget.tmpl` - new template
- `mind-palace/collect/ctxdata/ctxdata.go` - Budget
- `mind-palace/collect/ctxsource/source.go` - Deps.SessionID, Deps.Budget
- `mind-palace/collect/sources/sessionsource/sessionsource.go` - Budget adapter
- `mind-palace/cli/context.go` - wiring
- `mind-palace/session/sessionmcp/sessionmcp.go` - wiring

## Work Log
