---
id: 0204-mk4
title: Budget without a status line
purpose: Give the budget report a context fill and a session cost in clients that run no status-line command, such as the VSCode extension, from the transcript and its captured usage.
type: feat
status: complete
priority: "3"
created: "2026-12-19T02:10:04.361Z"
updated: "2026-12-19T02:26:17.487Z"
started: "2026-12-19T02:10:22.400Z"
completed: "2026-12-19T02:26:17.487Z"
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
  stories:
    - ["0194-8rj", "depends"]
  plans:
    - ["0029-8t0", "included", ["2.2"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# Budget without a status line

## Problem Statement

The budget report reads the context fill, the model and the session's cost from `LimitsSampled` events. Only the status-line command produces those events. The VSCode extension runs no status-line command, so its sessions have no samples even with `statusLine: true`. Every session in this repository so far ran in the extension (`CLAUDE_CODE_ENTRYPOINT=claude-vscode`), so the report has no context line here.

clued always captures the transcript, and each assistant line carries `message.usage`, so the context in use can be derived from the newest main-thread request. The session's priced usage gives its cost.

**Impact:** Without a fallback, the budget report shows no context fill and no session cost in the editor, which is where most sessions run. The report cannot help decide when to split work or compact.

## Steps

### 1: Failing tests

Add these to `session/query/budget_report_test.go`, following plan 0029-8t0 section 2.2 step 1:
- With transcript usage and no sample: `ContextFrom` is `"transcript"`, `ContextTokens` is the sum, and the percentage uses the size from another session's sample for the same model.
- A `[1m]` model gives 1M.
- An unknown size gives tokens only.
- A sample older than the newest transcript line loses; a newer one wins.
- Sidechain lines and lines without usage are skipped.
- The session cost comes from usage, with `SessionCostFrom` `"usage"`.

### 2: Implement the fallback

In `query.Service.Budget`:
- Read the session's newest 50 transcript lines with `TranscriptLines` (Descending).
- Take the newest non-sidechain `assistant` line with `message.usage`, and sum `input_tokens`, `cache_read_input_tokens`, `cache_creation_input_tokens` and `output_tokens`.
- Find the window size from an account sample of the same model within the last 7 days, else a `[1m]` model (1,000,000), else none.
- Take the session cost from `UsageTotals` grouped by session.

This adds at most two store calls. Add `ContextFrom`, `ContextTokens` and `SessionCostFrom` to `BudgetReport` and `ctxdata.Budget`, and fill them in the sessionsource adapter.

### 3: Template and goldens

In `budget.tmpl`, print:
- `context   41% of 1M (from the transcript)` when the size is known;
- `context   412k tokens (from the transcript)` when it is not;
- `this session ~$3.20 (estimated)` for a usage cost.

Add goldens for each, and keep maxChars at 800. The no-samples limits line stays, worded for the rate limits only.

### 4: Run

`go test -race ./session/query/ ./collect/... ./cli/`, then the Mongo suites with `MIND_PALACE_TEST_MONGODB_URI`. Then render `context render budget` in this repository and check that it now has a context line.

## Acceptance Criteria

- [x] VERIFY: With no status-line sample, `Budget` derives the context from the newest main-thread assistant line's usage (`ContextFrom` `"transcript"`), skips sidechain lines and lines without usage, and a newer status-line sample still wins
- [x] VERIFY: The window size comes from a same-model account sample of the last 7 days, else from a `[1m]` model; with neither, the report prints tokens only, not a guessed percentage
- [x] VERIFY: Without a status-line cost, the session cost is the session's priced usage, marked estimated
- [x] VERIFY: `budget.tmpl` goldens cover the transcript case with and without a size, and the usage cost; the report fits 800 characters
- [x] VERIFY: `go test -race ./...` and the Mongo suites pass
- [x] [MANUAL] `context render budget` in a VSCode-extension session of this repository shows a context line

## Files

- `mind-palace/session/query/budget_report.go` - Transcript and usage fallbacks; ContextFrom, ContextTokens, SessionCostFrom
- `mind-palace/session/query/budget_report_test.go` - Fallback tests
- `mind-palace/collect/ctxdata/ctxdata.go` - Budget gains ContextFrom, ContextTokens, SessionCostFrom
- `mind-palace/collect/sources/sessionsource/sessionsource.go` - Copy the new fields
- `mind-palace/collect/ctxtmpl/builtin/budget.tmpl` - Transcript and estimated-cost wording
- `mind-palace/collect/ctxtmpl/render_test.go` - Goldens

## Work Log

### 2026-12-19T02:26:08.041Z - Done in 8879942, merged into feat/peers-budget-impact. New fields: ContextFrom, ContextTokens, SessionCostFrom. Deviations: the sample wins when it is newer than the newest usable main-thread request line (not just any line), so terminal sessions keep their sample; the model comes from the transcript line, or the session's own sample when it normalizes to the same id (keeps [1m]), with no extra GetSession; size rule 1 matches model ids exactly; with no known limits the line reads 'limits    5h and 7d unknown (no status-line sample in the last 6h)'. Real render for VSCode session 398e2f1b: 'context 22% of 1M (from the transcript)', 'this session ~$44.01 (estimated)'. Open: the session cost from usage under-counts when some models are unpriced, and nothing says so.
