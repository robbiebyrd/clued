---
id: 0138-7jj
title: The prime report as a built-in template
purpose: One collector and one renderer serve every context output.
type: impr
status: complete
priority: "3"
effort: XL
created: "2026-12-15T19:16:34.937Z"
updated: "2026-12-15T21:48:20.127Z"
started: "2026-12-15T21:16:33.645Z"
completed: "2026-12-15T21:48:20.127Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 9
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/ctxtmpl/builtin/prime.tmpl
      - mind-palace/collect/prime/testdata/full.golden
      - mind-palace/collect/prime/prime.go
      - mind-palace/collect/prime/prime_test.go
      - mind-palace/collect/prime/render_test.go
  stories:
    - ["0135-uu5", "depends"]
    - ["0137-yq1", "depends"]
  plans:
    - ["0014-tqk", "included", ["4.1"]]
    - ["0013-r1f", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
  "6":
    status: complete
---

# The prime report as a built-in template

## Problem Statement

`prime.Collector` collects and formats in one step. It becomes the entry point over the engine and templates, without changing what sessions see.

This is section 4.1 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Record today's output first

Before changing `prime.go`, add `TestFullReportGolden` over the fixture of `TestCollectSectionsInOrder` with every section filled, and write its output to `testdata/full.golden`. Commit it alone, so the diff of the next commits proves nothing moved.

`go test ./collect/prime/ -run TestFullReportGolden`

### 2: Write the failing tests

`TestSlowGhKeepsTheBranch`: gh times out; BRANCH is `main (clean)` and `pr: unavailable`. `TestNoPRSaysNone`. `TestRenderNamedTemplate`: `Collector.Render(ctx, "git-brief", …)` runs no session, memory or document lookup. `TestUnusableTemplateFallsBack`: an unknown name gives `[FALLBACK: template nope: not found]` and an error.

### 3: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/prime/`

### 4: Move the sections

`prime.tmpl` declares `handlesUnavailable: true` and one `{{section}}` per section in today's order; a source that is not fresh prints its `Sentinel`. `CollectResult` keeps its signature, builds the registry and engine, and always renders the built-in `prime`, whatever the user layer holds, so `ContextCollected` stays comparable. Delete the old section functions. `SessionBody`, `MemoryBody`, `HostLine`, `DaemonHealthy` and `ServerHealthy` stay exported; `sessionBody` and `memoryBody` become template functions so their text has one source.

### 5: Run the existing tests

Report text in existing assertions may not change, except the `pr:` line on failure. Fixtures may gain answers for the new git and gh commands.

`go test -race ./collect/... ./cli/ ./session/sessionmcp/`

### 6: Commit

`git commit -s -m "prime: the report is a built-in context template"`

## Acceptance Criteria

- [x] The report equals the golden file recorded before the change
- [x] When gh fails BRANCH keeps the branch and says `pr: unavailable`; with no open PR it says `pr: none`
- [x] `ContextCollected` always holds the built-in report
- [x] Rendering `git-brief` makes no session, memory or document lookup
- [x] VERIFY: `cd mind-palace && go test -race ./collect/... ./cli/ ./session/sessionmcp/`

## Files

- `mind-palace/collect/ctxtmpl/builtin/prime.tmpl` - new
- `mind-palace/collect/prime/testdata/full.golden` - new
- `mind-palace/collect/prime/prime.go` - changed
- `mind-palace/collect/prime/prime_test.go` - changed
- `mind-palace/collect/prime/render_test.go` - tests

## Work Log
