---
id: 0182-ati
title: Server mode shows the token's name and account
purpose: In server mode the prime report must name the account writes are stamped with and the token in use.
type: bugs
status: complete
priority: "3"
effort: S
created: "2026-12-18T15:05:50.139Z"
updated: "2026-12-18T15:41:03.321Z"
started: "2026-12-18T15:06:45.611Z"
completed: "2026-12-18T15:41:03.320Z"
tags:
  - context
  - prime
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  specs:
    - docs/plans/0024-g0c-dsgn-context-report-accuracy.md
  plans:
    - ["0025-tb2", "included", ["2"]]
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

# Server mode shows the token's name and account

## Problem Statement

ENV `account_id` comes from the macOS Claude app config and is `unknown` on every Linux machine; in server mode the whoami principal (account `55fc17fbc7767a38`, token `dev`) is fetched by `ServerHealthy` and discarded.

**Issue:** mind-palace/collect/ctxsource/health.go:55, mind-palace/session/account.go:21

## Steps

### 1: Failing tests

`TestCluedSourceKeepsThePrincipal` with an `httptest` whoami server (healthy and 401), and render tests for ENV and CLUED in server, unreachable and daemon modes (plan 0025-tb2, 2.1).

### 2: Implement

`ServerPrincipal(ctx, c) (Principal, bool)` caching the principal; `ServerHealthy` wraps it; `ctxdata.Clued.Account`, `Token`; templates 010 and 020. `session.AccountIDFor` unchanged.

### 3: Verify and commit

`go test -race ./collect/... ./session/sessionmcp/ ./cli/`, gofmt, vet; signed-off commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./collect/ctxsource/ ./collect/prime/ ./session/sessionmcp/ ./cli/`
- [x] Server mode renders `account_id: <token account>` and `server: healthy (<url>) token <name>, account <id>`; an unreachable server shows neither and ENV keeps the local id.

## Files

- `mind-palace/collect/ctxsource/health.go`
- `mind-palace/collect/ctxsource/sources.go`
- `mind-palace/collect/ctxdata/ctxdata.go`
- `mind-palace/collect/ctxtmpl/builtin/prime/010-env.tmpl`
- `mind-palace/collect/ctxtmpl/builtin/prime/020-clued.tmpl`

## Work Log

### 2026-12-18T15:15:26.736Z - Implemented by a parallel agent in worktree ctx/0182-account (5213bc3), cherry-picked as ea90c7f. ServerPrincipal caches the whoami principal; CLUED shows token and account, ENV shows the server account in server mode. legacy_test.go reference updated; docs/context-templates.md .Clued row updated. go test -race ./collect/... ./session/sessionmcp/ ./cli/ ok.
