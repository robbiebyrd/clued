---
id: 0022-z40
title: Implement clickable checkboxes in the plan and story preview
type: impl
status: complete
priority: "3"
effort: M
created: "2026-12-17T15:03:30.114Z"
updated: "2026-12-18T17:45:32.003Z"
completed: "2026-12-18T17:45:32.003Z"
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
  specs:
    - ./docs/plans/0021-2yf-dsgn-clickable-checkboxes-in-the-plan-and-story-preview.md
  stories:
    - ["0166-udk", "included"]
    - ["0167-p7c", "included"]
    - ["0168-lw3", "included"]
    - ["0169-iki", "included"]
  plans:
    - ["0021-2yf", "parent"]
progress:
  "1":
    status: complete
  "1.1":
    status: complete
    stories:
      - 0166-udk
  "1.2":
    status: complete
    stories:
      - 0167-p7c
  "2":
    status: in_progress
  "2.1":
    status: complete
    stories:
      - 0168-lw3
  "2.2":
    status: complete
    stories:
      - 0169-iki
---

# Implement clickable checkboxes in the plan and story preview

## Summary

**Goal:** Build design 0021-2yf: checkboxes in the preview can be ticked and unticked, and the click is saved through a guarded mind-palace setCheckbox operation.

**Problem:** The preview shows checkboxes as text, and only story criteria can be set one at a time.

**Approach:** A markdown-level scan and guarded rewrite behind Service.SetCheckbox and one ops registration, then a markdown-it rule that renders task items as inputs and a panel handler that calls set-checkbox.

---

# Part 2 — Implementation

**Architecture:** Go: `markdown/checkboxes.go` scans and rewrites; `service/checkboxes.go` resolves, guards and saves; `ops` exposes it to the CLI, HTTP and MCP. Extension: `src/preview/checkboxes.ts` mirrors the scan, `page.ts` renders inputs, `media/preview.js` posts clicks, `panel.ts` saves them through the DataSource.

**Tech Stack:** Go 1.26; TypeScript, markdown-it 15, VSCode webview API, vitest.

## Constraints

- Only the marker character of the addressed line changes; every other byte of the document stays as it was.
- The extension and mind-palace count checkboxes the same way: bullet items matching `^(\s*[-*+]\s+)\[([ xX~])\](\s+)(.*)$`, fenced code skipped, 1-based in document order.
- Every click carries the item's text; mind-palace refuses a write whose text no longer matches (Conflict).
- markdown-it keeps `html: false`; the checkbox input is written by a renderer rule with escaped attributes.
- Writes from VSCode carry no session (the CLI runs without CLAUDE_CODE_SESSION_ID).
- Signed-off commits (`git commit -s`) with the Co-Authored-By trailer; each section's validation command is its check.
- Review focus 1, a checkbox whose text Claude changed after the page rendered: refused, page reloaded (1.1, 2.2 tests).
- Review focus 2, checkboxes inside fenced code or ordered lists: neither rendered nor counted, so indexes agree (1.1, 2.1 tests).
- Review focus 3, a document with CRLF line endings: only the marker changes (1.1 test).
- Review focus 4, a click before the get result or in an untrusted workspace: nothing is written (2.2 tests).
- Review focus 5, an older mind-palace without set-checkbox: the error is shown and the box goes back (2.2 refused-click test).

## Phase 1: mind-palace sets one checkbox

### 1.1: Checkbox scan, guarded rewrite and the service operation

**Files:**
- Create: `mind-palace/markdown/checkboxes.go`
- Create: `mind-palace/markdown/checkboxes_test.go`
- Create: `mind-palace/service/checkboxes.go`
- Create: `mind-palace/service/checkboxes_test.go`
- Modify: `mind-palace/service/errors.go`
- Modify: `mind-palace/cli/cli.go`

**Depends on:** none

**Interfaces:**
- Consumes: `markdown.Lines` (fence state), `checkItemRe`, `stateOf`/`markOf`, `normalizeCriterionState`, `Service.save`
- Produces: `markdown.Checkbox struct { Index int `json:"index"`; Line int `json:"line"`; State string `json:"state"`; Text string `json:"text"` }` (Index 1-based in document order, Line 0-based, Text = what follows the marker, trimmed); `markdown.Checkboxes(content string) []Checkbox` (fenced lines skipped); `markdown.ErrUnknownCheckbox`, `markdown.ErrCheckboxChanged`; `markdown.SetCheckbox(content string, index int, state, expect string) (string, error)` rewrites only the marker character. `service.KindUnknownCheckbox = "UnknownCheckbox"` (HTTP 400, exit 16). `(*Service).SetCheckbox(ctx, identifier string, index int, state, expect string) (*model.Document, error)`: ErrUnknownCheckbox gives UnknownCheckbox, ErrCheckboxChanged gives Conflict, a bad state BadRequest.

- [ ] **Step 1: Write the failing tests** — markdown/checkboxes_test.go: `TestCheckboxesInOrder` (content with a plan step `- [ ] **Step 1: A**`, a nested `  * [x] B`, a `+ [~] C`, a fenced ```` ``` ```` block holding `- [ ] fenced`, an ordered `1. [ ] D` and a criterion: indexes 1..4 for A, B, C and the criterion; fenced and ordered items absent; states open, done, not_applicable); `TestSetCheckboxChangesOnlyTheMarker` (every other byte of the content is identical, CRLF line endings kept); `TestSetCheckboxGuard` (expect 'Step 1' when the text is '**Step 1: A**' gives ErrCheckboxChanged; expect '' skips the guard; exact text passes); `TestSetCheckboxUnknownIndex` (0 and len+1 give ErrUnknownCheckbox). service/checkboxes_test.go: `TestSetCheckboxOnAPlan` (create-impl.json, tick a step: stored content changed, `updated` moved); `TestSetCheckboxOnACriterionMatchesSetCriterion` (two stories from one input: SetCheckbox on the criterion's index and SetCriterion on its position give the same content); `TestSetCheckboxErrors` (Conflict, UnknownCheckbox, BadRequest for state 'maybe'); `TestSetCheckboxStampsSession` (WithSession: sessions gains the id).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./markdown/ ./service/ -run Checkbox`
- [ ] **Step 3: Implement** — Scan with `Lines` and `checkItemRe`; keep the split on \n so CRLF lines keep their \r (the regex's `.*` keeps it out of Text via TrimSpace). Add the kind to `Kinds`, `HTTPStatus` (400) and cli's exit-code map (16).
- [ ] **Step 4: Run the module's checks** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [ ] **Step 5: Commit** — `git commit -s -m "mind-palace: set one checkbox of a plan or story, guarded by its text"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

### 1.2: setCheckbox over the CLI, HTTP and MCP

**Files:**
- Modify: `mind-palace/ops/documents.go`
- Modify: `mind-palace/ops/ops.go`
- Modify: `mind-palace/cli/cli.go`
- Modify: `PROTOCOL.md`
- Modify: `mind-palace/README.md`
- Test: `mind-palace/cli/checkboxes_test.go`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `(*Service).SetCheckbox` from 1.1
- Produces: `ops.CheckboxParams { Document string; Index int; State string; Text string }` (json `document`, `index`, `state`, `text`); op `setCheckbox` (group `content`, both kinds, core tier). CLI `plan|story set-checkbox <id> <index> [state] [--text <expected>]`, state default `done`. MCP tools `plan_setCheckbox`, `story_setCheckbox`.

- [ ] **Step 1: Write the failing tests** — cli/checkboxes_test.go: `TestCLISetCheckbox` (create a plan from create-impl.json, `plan set-checkbox <id> 1 --text=<its text>` ticks it in the file; `set-checkbox <id> 1 open` unticks; a wrong `--text` exits 9 with kind Conflict; index 99 exits 16 with UnknownCheckbox); `TestMCPSetCheckbox` (stdio `mcp`: `story_setCheckbox` on a created story's first criterion ticks it).
- [ ] **Step 2: Run them and see them fail** — `cd mind-palace && go test ./cli/ -run SetCheckbox`
- [ ] **Step 3: Implement and document** — Register next to the content operations; the CLI command lives with the kind commands. PROTOCOL.md: the operation, its parameters, the guard, the UnknownCheckbox row (400, 16) and the CLI line. mind-palace/README.md: one line where criteria are described.
- [ ] **Step 4: Run the module's checks** — `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`
- [ ] **Step 5: Commit** — `git commit -s -m "mind-palace: set-checkbox in the CLI, HTTP and MCP"`

**Validation:** `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...`

## Phase 2: Clickable checkboxes in the preview

### 2.1: Rendering checkboxes and the page script

**Files:**
- Create: `vscode-extension/src/preview/checkboxes.ts`
- Create: `vscode-extension/test/checkboxes.test.ts`
- Modify: `vscode-extension/src/preview/page.ts`
- Modify: `vscode-extension/media/preview.js`
- Modify: `vscode-extension/media/preview.css`
- Test: `vscode-extension/test/page.test.ts`
- Test: `vscode-extension/test/previewScript.test.ts`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `renderBody`, `RenderOptions`, `pageBody` from plan 0018-kzy
- Produces: `checkboxes.ts`: `interface CheckboxLine { index: number; line: number; state: 'open' | 'done' | 'not_applicable'; text: string }`; `scanCheckboxes(markdown: string): CheckboxLine[]` (the Go rules: same item pattern, fences skipped, 1-based index). `RenderOptions.checkboxes?: boolean` (true: enabled; false or missing: disabled). Rendered box: `<input type="checkbox" class="task" data-checkbox="N" data-text="…"[ checked][ disabled]>`; `[~]` always disabled with class `na`. Page to extension: `{ type: 'checkbox', index: number, checked: boolean, text: string }`; extension to page: `{ type: 'checkboxFailed', index: number, checked: boolean }`.

- [ ] **Step 1: Write the failing tests** — checkboxes.test.ts: `scanCheckboxes matches the Go scan` (the same content as TestCheckboxesInOrder: indexes, lines, states, texts). page: `task items render as checkboxes with their index and text` (`- [ ] **Step 1: A**` gives an input with data-checkbox="1" and data-text="**Step 1: A**" followed by bold 'Step 1: A'; `[x]` checked); `checkboxes are disabled unless enabled`; `[~] is disabled and marked na`; `a fenced [ ] and an ordered 1. [ ] stay text`; `text with quotes and <tags> is escaped in data-text`; `a dropped title H1 does not shift the indexes`. previewScript: `a checkbox change posts checkbox and disables the box`; `checkboxFailed puts the box back and enables it`.
- [ ] **Step 2: Run them and see them fail** — `cd vscode-extension && npx vitest run test/checkboxes.test.ts test/page.test.ts test/previewScript.test.ts`
- [ ] **Step 3: Implement** — A markdown-it core rule after `inline`: for each `list_item_open` whose `map[0]` is a scanned line, the first `inline` token inside it loses its `[ ] ` prefix from the first text child, and a `checkbox` token is inserted before it; a renderer rule `checkbox` writes the input. preview.js: a `change` listener on `input.task` posts and disables; the message handler handles `checkboxFailed`. preview.css: the box sits in the list item's bullet position (list-style none on `li.task-item`).
- [ ] **Step 4: Run them and see them pass** — `cd vscode-extension && npm run typecheck && npm test && npm run build`
- [ ] **Step 5: Commit** — `git commit -s -m "vscode-extension: render task items as checkboxes"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test && npm run build`

### 2.2: Saving a click

**Files:**
- Modify: `vscode-extension/src/cli/dataSource.ts`
- Modify: `vscode-extension/src/preview/panel.ts`
- Modify: `vscode-extension/README.md`
- Modify: `vscode-extension/test/advanceStatus.test.ts`
- Test: `vscode-extension/test/dataSource.test.ts`
- Test: `vscode-extension/test/extension.test.ts`

**Depends on:** 1.2, 2.1

**Interfaces:**
- Consumes: the messages and `RenderOptions.checkboxes` from 2.1; `set-checkbox` from 1.2
- Produces: `DataSource.setCheckbox(kind: Kind, id: string, index: number, state: 'done' | 'open', text: string): Promise<void>` runs `[kind, 'set-checkbox', id, String(index), state, '--text=' + text, '--compact']`. The panel renders with `checkboxes: true` only for a page built from the `get` result in a trusted workspace.

- [ ] **Step 1: Write the failing tests** — dataSource: `setCheckbox passes the index, state and --text=`. extension (the fake binary answers `story set-checkbox`: ok for index 1, a Conflict envelope for 2, exit 1 for 3; `story get` content gains checkboxes): `a click saves the checkbox and reloads the page and the trees`; `a refused click puts the box back and shows the message`; `a conflict reloads the page`; `checkboxes are disabled in an untrusted workspace`; `the first paint from the file has disabled checkboxes, the get result enables them`; `a click while the page is not enabled writes nothing and puts the box back`.
- [ ] **Step 2: Run them and see them fail** — `cd vscode-extension && npx vitest run test/dataSource.test.ts test/extension.test.ts`
- [ ] **Step 3: Implement** — Panel: track whether the shown body came from `get` (per render); on `checkbox` call setCheckbox, then `c.refresher.request()` and a preview reload; on failure post `checkboxFailed` and show the error (Conflict: 'This checkbox changed since the page was shown; the page has been reloaded.' and reload). README: checkboxes in the preview section; `set-checkbox` among the CLI calls.
- [ ] **Step 4: Run the checks, build and package** — `cd vscode-extension && npm run typecheck && npm test && npm run build && npm run package`
- [ ] **Step 5: Commit** — `git commit -s -m "vscode-extension: a click on a checkbox saves it"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test && npm run build && npm run package`

## Acceptance Criteria

- [ ] A click on a checkbox in the preview of a plan or story saves it, and the page and trees show the change
- [ ] A checkbox changed since the page was shown is not overwritten
- [ ] VERIFY: cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go build ./... && go test -race ./...
- [ ] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run build

## Self-Review

| Requirement | Delivered by |
|---|---|
| setCheckbox: scan, guard, marker-only rewrite, both kinds | 1.1 |
| CLI, HTTP, MCP and PROTOCOL.md | 1.2 |
| Checkboxes rendered with matching indexes, [~] disabled | 2.1 |
| Click saves, reloads, reverts on failure, conflict reloads; disabled before get and when untrusted | 2.2 |

**Placeholder scan:** None left.
**Residual risk:** Clicks only work in the panel once mind-palace is released; the look is checked by hand.
