---
id: 0157-6ql
title: Preview panel, Open as Text and wiring
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-16T15:17:16.559Z"
updated: "2026-12-16T15:33:44.607Z"
started: "2026-12-16T15:27:48.003Z"
completed: "2026-12-16T15:33:44.607Z"
tags:
  - vscode
  - extension
  - preview
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 3
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/src/preview/panel.ts
      - vscode-extension/src/cli/dataSource.ts
      - vscode-extension/src/extension.ts
      - vscode-extension/package.json
      - vscode-extension/test/vscode-stub.ts
      - vscode-extension/test/dataSource.test.ts
      - vscode-extension/test/extension.test.ts
  plans:
    - ["0018-kzy", "included", ["2.1"]]
    - ["0017-mnl", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
  "6":
    status: pending
---

# Preview panel, Open as Text and wiring

## Problem Statement

Clicking a row still opens the raw file; the preview panel, Open as Text and the wiring are missing.

This is section 2.1 of plan 0018-kzy, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

dataSource: `get passes [kind, 'get', id, '--compact']`. extension (the stub gains createWebviewPanel, env.openExternal, Uri.joinPath and asWebviewUri, and the fake binary answers `story get` and `plan get` from the fixtures): `a row click opens one preview titled '<id> · <title>' whose html holds the header and body`; `a second click reuses the same panel`; `a doc link message opens that document in the same panel`; `an https link message calls openExternal`; `openText from the page and from a row opens the file with vscode.open`; `a failed get shows the message with Retry, and Retry loads again`; `a panel refresh re-renders the open preview after the lists reload`.

### 2: Run them and see them fail

`cd vscode-extension && npx vitest run test/dataSource.test.ts test/extension.test.ts`

### 3: Implement get and PreviewPanel

`createWebviewPanel('clued.preview', title, ViewColumn.Active, { enableScripts: true, localResourceRoots: [media], retainContextWhenHidden: false })`; created once and revealed after; disposed panel is recreated on the next show. Lookup titles from the providers' loaded docs; `docAt` maps an absolute path under either kind's dir to a loaded doc by `resolveFile`. Messages: link goes through `resolveLink`; preview calls `show`, openFile `vscode.open`, external `env.openExternal`. A fresh nonce per render.

### 4: Wire the commands and menus

extension.ts: `clued.open` calls `preview.show`; `clued.openText` opens `resolveFile(...)` for a row node or the preview's current file; the Controller calls `preview.refresh()` after every successful load. package.json: command `clued.openText` titled `Open as Text`, icon `$(go-to-file)`, in `view/item/context` inline (when `(view == clued.plans || view == clued.stories) && viewItem == doc`) and in `editor/title` group `navigation` (when `activeWebviewPanelId == 'clued.preview'`); hidden from the palette.

### 5: Run the checks and build

`cd vscode-extension && npm run typecheck && npm test && npm run build`

### 6: Commit

`git commit -s -m "vscode-extension: open plans and stories in a formatted preview"`

## Acceptance Criteria

- [x] A row click opens one reused preview tab with the header and body
- [x] Open as Text works from the page, the title bar and each row
- [x] Links preview documents, open files and open web pages
- [x] The preview re-renders after the panel reloads, and a failed load offers Retry
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test && npm run build`

## Files

- `vscode-extension/src/preview/panel.ts` - new
- `vscode-extension/src/cli/dataSource.ts` - changed
- `vscode-extension/src/extension.ts` - changed
- `vscode-extension/package.json` - changed
- `vscode-extension/test/vscode-stub.ts` - changed
- `vscode-extension/test/dataSource.test.ts` - tests
- `vscode-extension/test/extension.test.ts` - tests

## Work Log

### 2026-12-16T15:33:42.591Z - Built in ce9cc25, review fixes in ffd8625: PreviewPanel (one reused webview, seq-guarded renders, one nonce per panel, no reload when the HTML is unchanged), DataSource.get, clued.openText on rows, page and editor/title. vitest 125/125. The title-bar button is a menu contribution, checked only in a real window (story 0154-opo).
