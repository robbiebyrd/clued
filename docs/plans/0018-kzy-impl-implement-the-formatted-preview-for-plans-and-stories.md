---
id: 0018-kzy
title: Implement the formatted preview for plans and stories
type: impl
status: complete
priority: "3"
effort: M
created: "2026-12-16T15:16:56.364Z"
updated: "2026-12-16T15:44:34.602Z"
completed: "2026-12-16T15:44:34.602Z"
tags:
  - vscode
  - extension
  - preview
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
  specs:
    - ./docs/plans/0017-mnl-dsgn-formatted-preview-for-plans-and-stories-in-the-vscode-panel.md
  stories:
    - ["0155-ugu", "included"]
    - ["0156-7xu", "included"]
    - ["0157-6ql", "included"]
    - ["0158-qq3", "included"]
  plans:
    - ["0017-mnl", "parent"]
    - ["0016-1wn", "depends"]
progress:
  "1":
    status: pending
  "1.1":
    status: pending
    stories:
      - 0155-ugu
  "1.2":
    status: pending
    stories:
      - 0156-7xu
  "2":
    status: pending
  "2.1":
    status: pending
    stories:
      - 0157-6ql
  "2.2":
    status: pending
    stories:
      - 0158-qq3
---

# Implement the formatted preview for plans and stories

## Summary

**Goal:** Build design 0017-mnl: a click on a plan or story opens a formatted preview page with Open as Text.

**Problem:** A click opens the raw Markdown file.

**Approach:** Pure header, link and page code tested with vitest, then a webview panel and commands in the extension.

---

# Part 2 — Implementation

**Architecture:** `src/preview/header.ts` turns a `get` result into header rows; `links.ts` decides what a click does; `page.ts` renders the HTML with markdown-it; `panel.ts` owns the one webview panel and its messages. The panel reads through the existing DataSource and reuses the Controller's config and loaded lists.

**Tech Stack:** TypeScript, markdown-it 14, VSCode webview API (1.90), vitest with the existing vscode stub.

## Constraints

- All code in vscode-extension/; only README.md changes outside it. No Go change.
- Only src/extension.ts, src/view/provider.ts and src/preview/panel.ts import `vscode`.
- markdown-it with `html: false`; the page's CSP is `default-src 'none'` plus the webview source for styles and the nonce for the one script; nothing remote is loaded.
- Every link click goes through `resolveLink`; nothing outside the workspace root opens; only http and https go to the browser.
- The header leaves out empty values and never shows `progress`.
- Signed-off commits (`git commit -s`) with the Co-Authored-By trailer; each section's validation command is its check.
- Review focus 1, a document whose body has raw HTML or a script: shown as text (1.2 test).
- Review focus 2, a link such as ../../../etc/passwd or file:///: ignored (1.1 tests).
- Review focus 3, the open document changes while Claude works: the preview re-renders after the panel reloads (2.1 test).
- Review focus 4, the preview tab was closed: the next click opens a new one (2.1 implementation, covered by the reuse test's dispose case).
- Review focus 5, a get that fails or times out: the page says so with Retry, and Open as Text still works when the path is known (2.1 test).

## Phase 1: Preview model (no VSCode imports)

### 1.1: Header model and link resolver

**Files:**
- Create: `vscode-extension/src/preview/header.ts`
- Create: `vscode-extension/src/preview/links.ts`
- Modify: `vscode-extension/src/model/types.ts`
- Modify: `vscode-extension/src/model/parse.ts`
- Test: `vscode-extension/test/header.test.ts`
- Test: `vscode-extension/test/links.test.ts`
- Test: `vscode-extension/test/parse.test.ts`

**Depends on:** none

**Interfaces:**
- Consumes: `Kind`, `KindConfig`, `Vocab`, `statusIcon` (src/model/rows.ts) from plan 0016-1wn
- Produces: `Vocab` gains `long?: string` (priorities: the last configured label, e.g. 'Medium'). `header.ts`: `interface FullDoc { kind: Kind; path: string; frontMatter: Record<string, unknown>; content: string }`; `type Link = { type: 'doc'; kind: Kind; id: string } | { type: 'file'; path: string } | { type: 'url'; url: string }`; `type Part = { text: string; link?: Link }`; `interface HeaderRow { label: string; parts: Part[] }`; `interface Header { id: string; title: string; purpose: string; status: { name: string; label: string; icon: string; color: string }; chips: string[]; rows: HeaderRow[] }`; `interface Lookup { title(kind: Kind, id: string): string | undefined }`; `buildHeader(doc: FullDoc, cfg: KindConfig, lookup: Lookup): Header`; `formatDate(value: string): string`; `parseFullDoc(result: unknown, kind: Kind): FullDoc`. `links.ts`: `type Action = { type: 'preview'; kind: Kind; id: string } | { type: 'openFile'; path: string } | { type: 'external'; url: string } | { type: 'ignore' }`; `interface LinkContext { root: string; docFile: string; docAt(absPath: string): { kind: Kind; id: string } | undefined }`; `resolveLink(href: string, ctx: LinkContext): Action`; header links are written as `clued:doc/<kind>/<id>` and `clued:file/<repository-relative path>`.

- [ ] **Step 1: Write the failing tests** — parse: `parseConfig keeps the long priority label` (plan.priorities[3].long is 'Medium'). header (FullDoc from the story-list fixture's 0130-9ob plus a hand-made plan): `status uses the configured label and the status icon` ({name:'complete',label:'Complete',icon:'pass-filled',color:'charts.green'}); `chips are priority with its long label, effort, type label` (['P3 Medium','Effort S','Feature']); `a story's plans row links every linked plan by id and title, with the relation when not included` (parts text '0014-tqk · Implement…' link {type:'doc',kind:'plan',id:'0014-tqk'}; a depends link reads '0002-abc · T (depends)'; an unknown title shows the bare id); `a plan's stories row links its stories`; `rows appear in order and empty ones are left out` (labels for a full document exactly ['Plans','Stories','Tags','Due','Milestone','Planned','Assignee','Created','Updated','Started','Completed','Specs','Files','Web']; for the bare story ['Created','Updated']); `progress is never shown`; `dates format as '15 Dec 2026'` (formatDate('2026-12-15T19:16:20.012Z') and formatDate('2026-12-15') both give '15 Dec 2026'; a non-date is returned as it is); `specs and repository files link as files, web links as urls` (web {'pull-request': 'https://…'} gives part text 'pull-request'); `values that are not strings are shown as text` (priority 3 as a number gives 'P3 Medium'; an object tag is skipped). links: `clued:doc/story/0130-9ob previews`; `http and https open externally, other schemes and #anchors are ignored`; `a relative .md link to a known document previews it` (docAt returns it); `a relative link to another file opens it`, `clued:file/ paths resolve from the root`, `a leading / resolves from the root`; `query and fragment are dropped and %20 decoded`; `paths that leave the root are ignored`.
- [ ] **Step 2: Run them and see them fail** — `cd vscode-extension && npx vitest run test/header.test.ts test/links.test.ts test/parse.test.ts`
- [ ] **Step 3: Implement** — Status, chips and labels reuse the config and `statusIcon`. Months: Jan..Dec, UTC. Relation shown only when not `included`. Spec paths are repository-relative (a leading ./ is dropped). `resolveLink` uses `path.resolve` and `path.relative`; inside means the relative path does not start with '..' and is not absolute.
- [ ] **Step 4: Run them and see them pass** — `cd vscode-extension && npm run typecheck && npm test`
- [ ] **Step 5: Commit** — `git commit -s -m "vscode-extension: preview header model and link resolver"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test`

### 1.2: Page renderer

**Files:**
- Create: `vscode-extension/src/preview/page.ts`
- Create: `vscode-extension/media/preview.css`
- Create: `vscode-extension/media/preview.js`
- Modify: `vscode-extension/package.json`
- Modify: `vscode-extension/.vscodeignore`
- Test: `vscode-extension/test/page.test.ts`

**Depends on:** 1.1

**Interfaces:**
- Consumes: `Header`, `HeaderRow`, `Part`, `Link` from 1.1
- Produces: `interface PageAssets { cspSource: string; styleUri: string; scriptUri: string; nonce: string }`; `renderBody(markdown: string, title: string): string`; `renderPage(h: Header, markdown: string, a: PageAssets): string`; `renderMessage(title: string, message: string, a: PageAssets, retry: boolean): string`; `linkHref(l: Link): string`. Page to extension messages: `{ type: 'link', href: string }`, `{ type: 'openText' }`, `{ type: 'retry' }`.

- [ ] **Step 1: Add markdown-it** — dependencies `markdown-it` ^14.2.0, devDependencies `@types/markdown-it`; esbuild bundles it, so `vsce package --no-dependencies` stays. — `cd vscode-extension && npm install markdown-it@^14.2.0 && npm install -D @types/markdown-it`
- [ ] **Step 2: Write the failing tests** — `raw HTML in the body is shown as text` ('<script>alert(1)</script>' appears escaped, no <script> but the page's own); `the first H1 is dropped when it is the title`; `linkify turns bare URLs into links`; `header values and titles are escaped` (a title with <b> and "); `header links use clued:doc/ and clued:file/ hrefs and urls as they are`; `the CSP allows only the webview source and the nonce` (meta content starts "default-src 'none'" and contains `script-src 'nonce-<nonce>'`, `style-src <cspSource>`); `the page has an Open as Text button`; `renderMessage shows Retry only when asked`.
- [ ] **Step 3: Run them and see them fail** — `cd vscode-extension && npx vitest run test/page.test.ts`
- [ ] **Step 4: Implement page.ts** — markdown-it `{ html: false, linkify: true }`. The header: an h1 with the title and the id, the purpose as a lead line, a status badge, chips, then a two-column definition list of rows.
- [ ] **Step 5: Write media/preview.css and media/preview.js** — CSS only from VSCode theme variables (--vscode-foreground, --vscode-textLink-foreground, --vscode-editor-font-family, --vscode-badge-background…), status badge coloured by a data-color attribute mapped to `--vscode-charts-*`. The script: acquireVsCodeApi(); every click on a[href] is prevented and posted as {type:'link'}; buttons with data-action post their action; scroll position is saved with setState on scroll and restored on load.
- [ ] **Step 6: Run them and see them pass** — `cd vscode-extension && npm run typecheck && npm test && npm run build`
- [ ] **Step 7: Commit** — `git commit -s -m "vscode-extension: preview page renderer"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test && npm run build`

## Phase 2: The preview in the extension

### 2.1: Preview panel, Open as Text and wiring

**Files:**
- Create: `vscode-extension/src/preview/panel.ts`
- Modify: `vscode-extension/src/cli/dataSource.ts`
- Modify: `vscode-extension/src/extension.ts`
- Modify: `vscode-extension/package.json`
- Modify: `vscode-extension/test/vscode-stub.ts`
- Test: `vscode-extension/test/dataSource.test.ts`
- Test: `vscode-extension/test/extension.test.ts`

**Depends on:** 1.2

**Interfaces:**
- Consumes: `buildHeader`, `parseFullDoc`, `resolveLink`, `renderPage`, `renderMessage` from 1.1 and 1.2; `Controller`, `resolveFile`, `DataSource` from plan 0016-1wn
- Produces: `DataSource.get(kind: Kind, id: string): Promise<unknown>` (the `get` result) runs `[kind, 'get', id, '--compact']`. `class PreviewPanel implements vscode.Disposable { constructor(c: Controller, extensionUri: vscode.Uri); show(kind: Kind, id: string): Promise<void>; refresh(): Promise<void>; get current(): { kind: Kind; id: string; file: string | undefined } | undefined }` with viewType `clued.preview`. Commands: `clued.open` (row click) now previews; new `clued.openText` (argument: a doc Node, or none for the focused preview).

- [ ] **Step 1: Write the failing tests** — dataSource: `get passes [kind, 'get', id, '--compact']`. extension (the stub gains createWebviewPanel, env.openExternal, Uri.joinPath and asWebviewUri, and the fake binary answers `story get` and `plan get` from the fixtures): `a row click opens one preview titled '<id> · <title>' whose html holds the header and body`; `a second click reuses the same panel`; `a doc link message opens that document in the same panel`; `an https link message calls openExternal`; `openText from the page and from a row opens the file with vscode.open`; `a failed get shows the message with Retry, and Retry loads again`; `a panel refresh re-renders the open preview after the lists reload`.
- [ ] **Step 2: Run them and see them fail** — `cd vscode-extension && npx vitest run test/dataSource.test.ts test/extension.test.ts`
- [ ] **Step 3: Implement get and PreviewPanel** — `createWebviewPanel('clued.preview', title, ViewColumn.Active, { enableScripts: true, localResourceRoots: [media], retainContextWhenHidden: false })`; created once and revealed after; disposed panel is recreated on the next show. Lookup titles from the providers' loaded docs; `docAt` maps an absolute path under either kind's dir to a loaded doc by `resolveFile`. Messages: link goes through `resolveLink`; preview calls `show`, openFile `vscode.open`, external `env.openExternal`. A fresh nonce per render.
- [ ] **Step 4: Wire the commands and menus** — extension.ts: `clued.open` calls `preview.show`; `clued.openText` opens `resolveFile(...)` for a row node or the preview's current file; the Controller calls `preview.refresh()` after every successful load. package.json: command `clued.openText` titled `Open as Text`, icon `$(go-to-file)`, in `view/item/context` inline (when `(view == clued.plans || view == clued.stories) && viewItem == doc`) and in `editor/title` group `navigation` (when `activeWebviewPanelId == 'clued.preview'`); hidden from the palette.
- [ ] **Step 5: Run the checks and build** — `cd vscode-extension && npm run typecheck && npm test && npm run build`
- [ ] **Step 6: Commit** — `git commit -s -m "vscode-extension: open plans and stories in a formatted preview"`

**Validation:** `cd vscode-extension && npm run typecheck && npm test && npm run build`

### 2.2: Documentation and package

**Files:**
- Modify: `vscode-extension/README.md`
- Modify: `README.md`

**Depends on:** 2.1

**Interfaces:**
- Produces: A `.vsix` with the preview.

- [ ] **Step 1: Document the preview** — vscode-extension/README.md: a row click opens the preview (header fields, links, one reused tab, re-render on change), Open as Text on rows, in the page and in the title bar; raw HTML is not rendered; no highlighting yet. Root README section: one sentence on the preview.
- [ ] **Step 2: Package** — `cd vscode-extension && npm run package`
- [ ] **Step 3: Commit** — `git commit -s -m "vscode-extension: document the preview"`

**Validation:** `cd vscode-extension && npm run package`

## Acceptance Criteria

- [ ] A row click opens a preview with the agreed header and the rendered body, in one reused tab
- [ ] Open as Text works from the page, the editor title and each row
- [ ] Links between documents preview; repository files open; web links open in the browser; anything else is ignored
- [ ] The preview re-renders when its document changes
- [ ] VERIFY: cd vscode-extension && npm run typecheck && npm test && npm run build

## Self-Review

| Requirement | Delivered by |
|---|---|
| Preview on click, one reused tab | 2.1 |
| Formatted header as agreed | 1.1, 1.2 |
| Open as Text in page, title bar and rows | 1.2, 2.1 |
| Links and the resolver | 1.1, 2.1 |
| Re-render on change, errors with Retry | 2.1 |
| Safety: no raw HTML, CSP | 1.2 |

**Placeholder scan:** None left.
**Residual risk:** The look is only checked by hand in a real window.
