---
id: 0397-8la
title: Clued Cloud's notes and the settings line in the prime report
purpose: Agents read a workspace's and a project's notes as facts, and see which settings the cloud changed.
type: feat
status: pending
priority: "3"
effort: M
created: "2027-01-01T04:50:56.561Z"
updated: "2027-01-01T04:50:56.561Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 11
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/collect/ctxdata/ctxdata.go
      - mind-palace/collect/prime/prime.go
      - mind-palace/collect/prime/prime_test.go
      - mind-palace/collect/ctxtmpl/builtin/prime/107-cloud-notes.tmpl
      - mind-palace/collect/ctxtmpl/builtin/prime/020-clued.tmpl
      - mind-palace/collect/ctxtmpl/builtin/prime/main.tmpl
      - mind-palace/cli/context.go
      - mind-palace/cli/hook_prime_golden_test.go
      - mind-palace/session/sessionmcp/sessionmcp.go
      - docs/context-templates.md
  stories:
    - ["0393-cfu", "depends"]
    - ["0395-ndj", "depends"]
  plans:
    - ["0072-bp4", "included", ["4.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
---

# Clued Cloud's notes and the settings line in the prime report

## Problem Statement

The prime report has no place for text entered in Clued Cloud and does not say which settings came from there. Context templates have no source for either.

**Impact:** Notes entered in the app would reach nobody.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 4.3, Step 1, the report as golden text.

### 2: Implement

`ctxdata.Cloud`, `prime.Collector.Cloud`, the section file `107-cloud-notes.tmpl` and the line in `020-clued.tmpl`, added the way the `Links` source was.

### 3: The guide

`docs/context-templates.md` gets the `.Cloud` source and the new section.

## Acceptance Criteria

- [ ] VERIFY: `cd mind-palace && go test -race ./cli/ ./collect/... ./session/sessionmcp/`
- [ ] The section `CLOUD NOTES` stands before `MEMORY`, names who may have written it, and is removed by `cloudContext: false`
- [ ] A note with a forged heading stays inside its section
- [ ] The `CLUED` section names the settings the cloud changed, and says when the server was not reached
- [ ] `docs/context-templates.md` describes the `.Cloud` source

## Files

- `mind-palace/collect/ctxdata/ctxdata.go`
- `mind-palace/collect/prime/prime.go`
- `mind-palace/collect/prime/prime_test.go`
- `mind-palace/collect/ctxtmpl/builtin/prime/107-cloud-notes.tmpl`
- `mind-palace/collect/ctxtmpl/builtin/prime/020-clued.tmpl`
- `mind-palace/collect/ctxtmpl/builtin/prime/main.tmpl`
- `mind-palace/cli/context.go`
- `mind-palace/cli/hook_prime_golden_test.go`
- `mind-palace/session/sessionmcp/sessionmcp.go`
- `docs/context-templates.md`

## Work Log
