---
id: 0268-44o
title: Docs tests, docs workflow and the coverage matrix
purpose: A dead link, an oversized AGENTS.md or a tool missing from the agent guide fails a test that CI runs on Markdown-only changes.
type: chor
status: pending
priority: "2"
effort: M
created: "2026-12-23T03:31:35.623Z"
updated: "2026-12-23T03:31:35.623Z"
tags:
  - docs
  - agents
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  plans:
    - ["0040-q5c", "included", ["1.1", "1.2", "1.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# Docs tests, docs workflow and the coverage matrix

## Problem Statement

Nothing checks the repository's Markdown: a moved page leaves dead links, and the main workflow ignores Markdown by design (story 0235-03j), so even a test would not run on a docs-only pull request. The restructuring in plan 0040-q5c moves a dozen pages and needs both the check and a list of what must be documented where (the coverage matrix) before anything moves.

**Impact:** Without the test, the move in phases 2 and 3 cannot be proven whole; without the matrix, completeness is a feeling.

## Steps

### 1: docs_test.go: the link checker

Plan 0040-q5c section 1.1: `TestDocsLinksResolve` and `TestHeadingSlugs` in `mind-palace/plugin/docs_test.go`, with the helpers `markdownFiles`, `headingSlugs`, `markdownLinks`, `sessionToolNames`; fix any dead link the test reports on the current tree.

### 2: .github/workflows/docs.yml

Plan section 1.2: one job that runs `go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'` on pull requests and pushes to main touching `**.md`, `.claude/**` or `docs/**`.

### 3: The coverage matrix

Plan section 1.3: every PROTOCOL.md heading, CLI command, MCP tool, skill, hook event and config key with its human page and agent page or a GAP note, appended to this story's work log.

## Acceptance Criteria

- [ ] VERIFY: cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'
- [ ] VERIFY: test -f .github/workflows/docs.yml && grep -q "TestDocs" .github/workflows/docs.yml
- [ ] [MANUAL] The work log holds the coverage matrix, one line per row, every GAP line naming a page

## Work Log
