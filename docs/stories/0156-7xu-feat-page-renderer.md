---
id: 0156-7xu
title: Page renderer
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-16T15:17:12.963Z"
updated: "2026-12-16T15:28:05.319Z"
started: "2026-12-16T15:27:47.486Z"
completed: "2026-12-16T15:28:05.319Z"
tags:
  - vscode
  - extension
  - preview
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 2
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/src/preview/page.ts
      - vscode-extension/media/preview.css
      - vscode-extension/media/preview.js
      - vscode-extension/package.json
      - vscode-extension/.vscodeignore
      - vscode-extension/test/page.test.ts
  plans:
    - ["0018-kzy", "included", ["1.2"]]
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
  "7":
    status: pending
---

# Page renderer

## Problem Statement

The preview needs a page: header and Markdown body as HTML that follows the theme and cannot run document content.

This is section 1.2 of plan 0018-kzy, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Add markdown-it

dependencies `markdown-it` ^14.2.0, devDependencies `@types/markdown-it`; esbuild bundles it, so `vsce package --no-dependencies` stays. `cd vscode-extension && npm install markdown-it@^14.2.0 && npm install -D @types/markdown-it`

### 2: Write the failing tests

`raw HTML in the body is shown as text` ('<script>alert(1)</script>' appears escaped, no <script> but the page's own); `the first H1 is dropped when it is the title`; `linkify turns bare URLs into links`; `header values and titles are escaped` (a title with <b> and "); `header links use clued:doc/ and clued:file/ hrefs and urls as they are`; `the CSP allows only the webview source and the nonce` (meta content starts "default-src 'none'" and contains `script-src 'nonce-<nonce>'`, `style-src <cspSource>`); `the page has an Open as Text button`; `renderMessage shows Retry only when asked`.

### 3: Run them and see them fail

`cd vscode-extension && npx vitest run test/page.test.ts`

### 4: Implement page.ts

markdown-it `{ html: false, linkify: true }`. The header: an h1 with the title and the id, the purpose as a lead line, a status badge, chips, then a two-column definition list of rows.

### 5: Write media/preview.css and media/preview.js

CSS only from VSCode theme variables (--vscode-foreground, --vscode-textLink-foreground, --vscode-editor-font-family, --vscode-badge-background…), status badge coloured by a data-color attribute mapped to `--vscode-charts-*`. The script: acquireVsCodeApi(); every click on a[href] is prevented and posted as {type:'link'}; buttons with data-action post their action; scroll position is saved with setState on scroll and restored on load.

### 6: Run them and see them pass

`cd vscode-extension && npm run typecheck && npm test && npm run build`

### 7: Commit

`git commit -s -m "vscode-extension: preview page renderer"`

## Acceptance Criteria

- [x] Raw HTML in a document is shown as text
- [x] The CSP allows only the webview's own styles and the page's nonce'd script
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test && npm run build`

## Files

- `vscode-extension/src/preview/page.ts` - new
- `vscode-extension/media/preview.css` - new
- `vscode-extension/media/preview.js` - new
- `vscode-extension/package.json` - changed
- `vscode-extension/.vscodeignore` - changed
- `vscode-extension/test/page.test.ts` - tests

## Work Log

### 2026-12-16T15:28:03.866Z - Built in ef2e00f: src/preview/page.ts, media/preview.css and preview.js, markdown-it 15.1.0 (its own types; the plan named 14.2.0). typecheck clean, vitest 111/111, build ok.
