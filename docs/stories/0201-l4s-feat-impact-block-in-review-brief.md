---
id: 0201-l4s
title: impact block in review-brief
purpose: Put the callers a branch did not touch into the review brief, where a reviewer reads first.
type: feat
status: complete
priority: "4"
created: "2026-12-19T01:15:37.625Z"
updated: "2026-12-19T02:43:54.752Z"
started: "2026-12-19T02:31:14.474Z"
completed: "2026-12-19T02:43:54.752Z"
tags:
  - context
  - impact
  - review-brief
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
    - ["0197-yc9", "depends"]
  plans:
    - ["0029-8t0", "included", ["7.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# impact block in review-brief

## Problem Statement

`review-brief` lists what a branch holds, but not what else the change can break. Once the `impact` source exists, the brief can show the changed symbols with callers outside the branch's files. It must stay silent where there is no graph, so it keeps working in local mode.

## Steps

### 1: Failing goldens

Write goldens for three cases. Fresh `impact`: an `impact:` block after `checks:`, at most 8 symbols with up to 3 callers each and `+N more`. Disabled: nothing, and not in the footer. Unavailable: named in the footer.

### 2: Template

Add `impact` to the sources and the block. Set maxChars from a real render of this branch, at most 8000, and update the loader test.

### 3: Docs and run

Update the review-brief section of `docs/context-templates.md`, then run `go test -race ./collect/...`.

## Acceptance Criteria

- [x] VERIFY: With `impact` fresh, `review-brief` shows the `impact:` block within its limits
- [x] VERIFY: With `impact` disabled (local mode), `review-brief` is unchanged and its footer does not name `impact`
- [x] [MANUAL] A real render on this repository against Clued Cloud fits the new maxChars
- [x] VERIFY: `go test -race ./...` passes

## Files

- `mind-palace/collect/ctxtmpl/builtin/review-brief.tmpl` - impact block
- `mind-palace/collect/ctxtmpl/render_test.go` - goldens
- `mind-palace/collect/ctxtmpl/load_test.go` - maxChars
- `docs/context-templates.md` - review-brief section

## Work Log

### 2026-12-19T02:43:46.084Z - Done in 50ec0be, merged at 39eb0e6 without conflicts. review-brief gets an impact block after checks: up to 8 symbols with callers outside the changed files, up to 3 callers each, then +N more. It prints nothing when impact is disabled, and the footer names it when it is unavailable. maxChars went from 6000 to 8000: a real render of this branch is 4302 bytes without the block, and a full 8-symbol block is about 3.4k. To fit, the block drops the (in changed files: N) note, which impact.tmpl keeps. Budget stays at 8s. README and docs/context-templates.md are updated. A real render against Clued Cloud is 4303 bytes with impact disabled (the route is not released).
