---
id: 0189-smx
title: 'changes source: the branch''s commits and files against its base'
purpose: Give templates the branch's own commits, per-file line counts and touched stories and plans, which review-brief prints.
type: feat
status: pending
priority: "3"
effort: M
created: "2026-12-18T23:03:01.151Z"
updated: "2026-12-18T23:03:01.151Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
    files:
      - mind-palace/collect/gitprobe/gitprobe.go
      - mind-palace/collect/ctxdata/ctxdata.go
      - mind-palace/collect/ctxsource/changes.go
      - mind-palace/collect/ctxsource/source.go
      - mind-palace/collect/ctxsource/sources.go
      - mind-palace/collect/sources/docsource/docsource.go
      - docs/context-templates.md
  specs:
    - docs/plans/0026-mah-dsgn-verify-and-review-brief-context-reports.md
  plans:
    - ["0027-cmw", "included", ["3"]]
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

# changes source: the branch's commits and files against its base

## Problem Statement

The `git` source has the last 10 commits of HEAD (base commits included) and a `--stat` text against the base; nothing lists only the branch's commits, gives per-file line counts, or names the stories and plans the branch changed.

This story adds the `changes` source (plan 0027-cmw section 3.1, design 0026-mah: changes source).

**Impact:** review-brief cannot say what the branch holds, and the touches source has no list of paths to match.

## Steps

### 1: gitprobe tests in a temporary repository

`TestMergeBase`, `TestCommitsBetween` (cap and more flag), `TestNumStat` (rename, binary, a path with a space, NUL-separated), `TestAllowedMergeBase` (`merge-base` allowed, `--fork-point` refused).

### 2: Implement the probe functions

`MergeBase`, `CommitsBetween`, `NumStat` with refs after `--end-of-options`; `merge-base` in `Allowed`.

### 3: changes source and DocLookup

`ctxdata.Changes`, `ctxdata.FileChange`; `changesSource` (`Rule{Always: true}`, BRANCH fallback sentinel) with `branchBase` shared with the touches source; caps 50 commits and 100 files with exact totals; `DocLookup.Summaries` in docsource, deleted documents as `deleted`. `TestChangesSource` for detached HEAD, no base, HEAD equal to base, documents and caps.

### 4: Document and commit

`.Changes` rows and freshness in `docs/context-templates.md`; gofmt, vet, tests; commit signed off.

## Acceptance Criteria

- [ ] VERIFY: cd mind-palace && go test -race ./collect/gitprobe/ ./collect/ctxsource/ ./collect/sources/docsource/
- [ ] Renamed files carry `OldPath`, binary files are `Binary` with zero counts, and paths with spaces survive.
- [ ] Detached HEAD or no base disables the source with the BRANCH fallback; HEAD equal to the base is fresh with no commits.
- [ ] `ctxcache.Schema` is still 2 and the `git` source is unchanged.
- [ ] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./...

## Work Log
