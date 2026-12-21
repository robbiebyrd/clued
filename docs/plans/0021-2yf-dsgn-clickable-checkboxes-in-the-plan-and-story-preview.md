---
id: 0021-2yf
title: Clickable checkboxes in the plan and story preview
type: dsgn
status: complete
priority: "3"
effort: M
created: "2026-12-17T14:59:32.405Z"
updated: "2026-12-18T17:45:25.116Z"
completed: "2026-12-18T17:45:25.116Z"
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
  repo:
    remote: https://github.com/robbiebyrd/clued.git
  plans:
    - ["0017-mnl", "depends"]
---

# Clickable checkboxes in the plan and story preview

## Summary

**Goal:** In the VSCode preview, every task-list checkbox of a plan or story (acceptance criteria, plan steps, question lists, any `- [ ]` item) can be ticked and unticked, and the change is saved to the document through mind-palace.

**Problem:** The preview renders `[ ]` and `[x]` as plain text, and mind-palace can only change one checkbox at a time for story acceptance criteria (`story check`); every other checkbox changes only by replacing the whole content, which can undo an edit Claude made a moment earlier.

**Approach:** A new mind-palace operation sets the nth checkbox of a document's body, refusing when that item's text no longer matches what the page showed; the preview renders task items as checkboxes and calls it on click.

---

# Part 1 — Design

## Current State

- `markdown/sections.go` recognises checklist items with `^(\s*[-*+]\s+)\[([ xX~])\](\s+)(.*)$` and maps `[ ]`, `[x]`/`[X]`, `[~]` to the states `open`, `done`, `not_applicable`. Only items under `## Acceptance Criteria` are addressable (`SetCriterion`, by position, stories only).
- Every service write goes through `Service.save` (validation, store fan-out, remote mode, the `sessions` stamp); operations are declared once in `ops/` and appear as CLI commands, HTTP/WebSocket operations and MCP tools.
- The extension's preview (`src/preview/page.ts`) renders the body with markdown-it (`html: false`), which has no task-list support; the page talks to the extension with `postMessage` (`link`, `openText`, `retry`). The panel paints the local file first and swaps in the `get` result.

## Approaches

1. **A mind-palace operation for any checkbox (chosen).** Addresses the nth checkbox, guarded by its text; works for every checkbox in both kinds without clobbering concurrent edits. Costs a Go change and a release before the panel can use it.
2. Acceptance criteria only, through the existing `story check`: works today, but plan checkboxes stay read-only.
3. Rewrite the whole content from the extension with `update`: no Go change, but a click can overwrite an edit made between the page's read and the write.

The user chose 1.

## Design

### mind-palace: `setCheckbox`

- **Markdown (`markdown/`):** `Checkboxes(content) []Checkbox` lists every checklist item of the body in document order, with `Index` (1-based), `Line`, `State` and `Text` (the text after the marker, trimmed). Items inside fenced code blocks (``` or ~~~) are skipped. `SetCheckbox(content, index, state, expectText) (string, error)` rewrites only the marker character of that line, keeping indentation, bullet, spacing and text byte for byte.
- **Guard:** when `expectText` is non-empty and differs from the item's text, the write is refused with a `Conflict` error ("checkbox 3 is now "…"; reload and try again"). An index past the end is `NotFound`-like (`UnknownCheckbox`, 404). States: `open`, `done`, `not_applicable` (same names and synonyms as criteria).
- **Service:** `Service.SetCheckbox(ctx, id, index, state, expectText)` for both kinds, saved through `save` (so validation, remote mode and session stamping apply). A checkbox under a story's `## Acceptance Criteria` is just a criterion: the result is the same as `story check` on that criterion's position.
- **Entrypoints:** one `ops` registration `setCheckbox` (group `content`) gives `plan|story set-checkbox <id> <index> [state] [--text <expected>]` (state defaults to `done`), the HTTP/WebSocket operation and the MCP tools `plan_setCheckbox` / `story_setCheckbox`. PROTOCOL.md documents it.

### Extension: checkboxes in the preview

- **Rendering:** a markdown-it core rule finds list items whose first inline text starts with `[ ] `, `[x] `, `[X] ` or `[~] ` and replaces the marker with `<input type="checkbox" data-checkbox="N" data-text="…">`. N is the item's index among the body's checkboxes, computed from the token's source line (`token.map`) against the same line scan the Go side uses (fences skipped), so both count the same items. `[~]` renders as a disabled, indeterminate box (not applicable is changed from the CLI only).
- **Clicking:** the page toggles the box, disables it and posts `{ type: 'checkbox', index, checked, text }`. The panel runs `<kind> set-checkbox <id> <index> done|open --text <text>` through the DataSource. On success the panel and the trees reload as after a status move; on failure the box goes back, is re-enabled, and the service's message is shown (a `Conflict` reads "This checkbox changed since the page was shown; the page has been reloaded" and the page reloads).
- **When not allowed:** in an untrusted workspace, or when the page shows the local file before the `get` result has arrived, checkboxes are disabled. A binary without `set-checkbox` (older release) reports its error once per click; the box reverts.
- **No session credit:** the CLI runs without `CLAUDE_CODE_SESSION_ID` (already the case).

## Edge Cases

- A checkbox in a fenced code block: neither rendered as a box nor counted.
- Nested and `*`/`+` bullets: counted like `-`; ordered-list items (`1. [ ]`) are not checkboxes on either side.
- Two clicks in a row on different boxes: each is its own write with its own guard; a click on a box with a write in flight is ignored.
- Claude edits the document between render and click: the text guard refuses, the page reloads.

## Testing

- Go: `Checkboxes` and `SetCheckbox` (fences, nesting, bullets, `[~]`, byte-for-byte preservation, guard mismatch, bad index); `Service.SetCheckbox` on a plan and on a story criterion (same result as `SetCriterion`); CLI and MCP through `ops`.
- Extension (vitest): rendering (index and text per box, fenced boxes left as text, `[~]` disabled, raw HTML still escaped), the page script posting `checkbox`, the panel calling `set-checkbox` with `--text`, success reload, failure revert, untrusted and pre-`get` disabled.
- By hand: tick and untick a criterion and a plan step in a real window after the release.

## Scope

In: the operation (markdown, service, ops, CLI, MCP, PROTOCOL.md) and the preview's checkboxes.
Out: editing checkbox text, adding or removing items, setting `not_applicable` from the preview, checkboxes in ordered lists.
