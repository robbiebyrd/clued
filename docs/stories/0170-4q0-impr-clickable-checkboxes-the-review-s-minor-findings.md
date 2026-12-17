---
id: 0170-4q0
title: 'Clickable checkboxes: the review''s minor findings'
purpose: Close the gaps the final review of plan 0022-z40 left as minor
type: impr
status: complete
priority: "3"
effort: M
created: "2026-12-17T15:40:33.927Z"
updated: "2026-12-17T15:52:51.473Z"
started: "2026-12-17T15:52:44.012Z"
completed: "2026-12-17T15:52:51.473Z"
tags:
  - vscode
  - extension
  - preview
  - mind-palace
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  plans:
    - ["0022-z40", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
---

# Clickable checkboxes: the review's minor findings

## Problem Statement

The final review of the clickable checkboxes left eight minor findings.

**Issue:** The text guard passes a repeated text that moved onto the index and is skipped for an empty text; a failed reload after a save leaves the box disabled; UnknownCheckbox does not reload; [~] is not indeterminate; PROTOCOL.md and --help are incomplete; the Go and TS scan tests are copies; a save rewrites a CRLF file as LF.

**Impact:** A stale click can still land on the wrong item, the page can be left stuck, and docs and line endings mislead.

## Steps

### 1: mind-palace

A guard with the expected text (an empty text included) and the expected checkbox count; --count on the CLI; exit codes 15 and 16 in --help; PROTOCOL.md; the file store keeps CRLF; a shared scan fixture.

### 2: Extension

Send --count; a saved click re-enables its box; UnknownCheckbox reloads; [~] is indeterminate; the TS scan test reads the shared fixture.

## Acceptance Criteria

- [x] A click on a page whose document gained or lost checkboxes is refused and the page reloads
- [x] An empty item text is still guarded
- [x] A saved click re-enables its box even when the reload fails; UnknownCheckbox reloads the page; [~] shows indeterminate
- [x] A write to a CRLF document keeps its CRLF line endings
- [x] The Go and TS scans run the same fixture file
- [x] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...
- [x] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run build && npm run package

## Files

- `mind-palace/markdown/checkboxes.go` - Guard
- `mind-palace/service/checkboxes.go` - Guard
- `mind-palace/store/filestore/filestore.go` - keep CRLF
- `vscode-extension/src/preview/panel.ts` - count, saved, reload
- `vscode-extension/media/preview.js` - saved, indeterminate

## Work Log

### 2026-12-17T15:52:49.675Z - Fixed on feat/vscode-extension in f2fe87c and 075cd88: count and empty-text guards, CRLF kept by the file store, checkboxSaved, UnknownCheckbox reload, [~] indeterminate, one scan fixture, docs; answers go only to the page that asked
