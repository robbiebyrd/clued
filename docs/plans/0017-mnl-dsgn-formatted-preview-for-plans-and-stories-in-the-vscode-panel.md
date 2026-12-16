---
id: 0017-mnl
title: Formatted preview for plans and stories in the VSCode panel
type: dsgn
status: complete
priority: "3"
effort: M
created: "2026-12-16T15:09:16.125Z"
updated: "2026-12-16T15:44:39.169Z"
completed: "2026-12-16T15:44:39.169Z"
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
  plans:
    - ["0015-x6g", "depends"]
---

# Formatted preview for plans and stories in the VSCode panel

## Summary

**Goal:** Clicking a plan or story in the panel opens a formatted preview of it, with its front matter shown as a readable header, and a button that opens the Markdown file as text.

**Problem:** A click opens the raw Markdown. The front matter is YAML, and VSCode's own preview shows it as a raw key/value table with internal values (priority 3, in_progress) and YAML dumps for links and progress.

**Approach:** An extension-owned webview page that renders the header and the body itself, so it can be customised later.

---

# Part 1 — Design

## Current State

The panel (design 0015-x6g, vscode-extension/) opens a row's file with vscode.open. VSCode's built-in Markdown preview (markdown.preview.frontMatter, default table) renders front matter as raw keys and values, with objects as YAML in a code box, and has a built-in Open Source button. `mind-palace plan|story get <id> --compact` returns {path, frontMatter, content}.

## Decisions

- **An extension-owned webview page (option B), not VSCode's built-in preview with a front-matter plugin (option A).** — The user chose it: they want to customise the preview later, which a page of our own allows without depending on the built-in preview's internals.
- **A click on a row opens the preview; the old open-the-file action becomes Open as Text: an inline icon on every row, a button at the top of the page, and an editor-title button shown while a preview is focused.** — The user asked for a preview first and a button to the text version. The row icon gives the text file without opening the preview first.
- **One preview tab is reused: a click on another document replaces its content and title (`<id> · <title>`). The tab opens beside nothing, in the active editor group.** — Clicking down the tree should not leave a tab per document, the same as VSCode's Explorer preview tabs. My call; a pinned or second preview can come later.
- **The header shows, in this order and leaving out empty values: status (coloured, configured label), priority label with its long label (P3 Medium), effort, type label; for stories the plans they are included in and for plans their stories, by id and title, each a link to its preview; tags; due date and milestone; planned start and end; assignee; created and updated as dates; specs, repository files and web links as links. progress is not shown.** — Agreed with the user from a sketch; they will adjust it later. The body already shows the steps, so progress is noise.
- **Data comes from `mind-palace <kind> get <id> --compact` through the existing DataSource (a new get method), with labels from the configuration and titles from the lists the panel already holds.** — Same source as the panel (design 0015-x6g), so the preview shows what the service holds, in remote mode too.
- **The body is rendered with markdown-it with raw HTML disabled and linkify on; code blocks use the editor font without syntax highlighting.** — markdown-it is what VSCode's preview uses, so the result looks familiar and plugins can be added later. Raw HTML off keeps document text from running in the page. Highlighting is left for a later customisation.
- **The page uses VSCode's theme CSS variables, a strict Content-Security-Policy (no remote content, one nonce'd script) and posts link clicks to the extension, which decides: a plan or story file or id opens its preview; another repository path opens that file in the editor; http(s) opens externally; anything else is ignored.** — The page follows the theme, cannot load or run anything unexpected, and every link goes through one checked path.
- **The preview re-renders when its document's file changes or the panel refreshes, keeping its scroll position.** — Stories change while Claude works; a stale preview is worse than none.

### Rejected alternatives

- **VSCode's built-in Markdown preview with a markdown-it plugin replacing its front-matter rendering** — Less code and the native look, but the user wants room to customise the page, and the swap depends on the built-in preview's internal token name.
- **A new preview tab per document** — Clicking through the tree would pile up tabs.

## Design

### Header model

A pure function from a document's front matter, the kind's configuration and a lookup of titles and paths by id to a list of header rows (label, value parts, links). No VSCode or HTML; unit tested.

### Page renderer

A pure function from the header rows and the body Markdown to the page HTML: escaped values, markdown-it body with raw HTML off, the Open as Text button, CSP with a nonce. Unit tested for escaping and for raw HTML being shown as text.

### Link resolver

A pure function from a clicked href and the current document's path to an action: preview(kind, id), openFile(path inside the workspace), external(http/https url) or ignore. Paths that leave the workspace are ignored. Unit tested.

### Preview panel

Owns the single WebviewPanel (viewType clued.preview): show(doc) loads with DataSource.get, renders, sets the title, handles messages (link clicks, Open as Text), re-renders on file changes. Covered by the stub-based extension test.

### Commands and menus

clued.open now opens the preview; new clued.openText (row inline icon and editor/title when activeWebviewPanelId == clued.preview) opens the file as text.

### Error Handling

A failed get shows the error inside the page with a Retry button and leaves the Open as Text button working when the file path is known. A link to an id the panel does not know is ignored.

### Edge Cases

An archived document previews from archive/. A document deleted while its preview is open shows a 'no longer exists' message. Front matter values that are not strings (numbers, odd YAML) are shown as text. Very long bodies render without limits.

## Considerations

- **Security:** Raw HTML in documents is not rendered; CSP default-src 'none' with the page's own nonce'd script and style; localResourceRoots limited to the extension's media folder; every link goes through the resolver, which refuses paths outside the workspace and schemes other than http and https.
- **Performance:** One get call per preview and per change; no polling.

## Testing

vitest for the header model (every field, empty values left out, labels, links), the page renderer (escaping, raw HTML shown as text, CSP present) and the link resolver (each action and refusal). The stub-based extension test opens a preview from a row, follows a plan link, and runs Open as Text. A manual check in a real window for the look.

## Scope

**In scope:**

- Preview on click for plans and stories
- Formatted header as agreed
- Open as Text in the page, the editor title and on rows
- Links between documents, to repository files and to the web
- Re-render on change

**Out of scope:**

- Syntax highlighting, Mermaid, images — Later customisations
- Editing from the preview — Not asked for; Advance Status stays in the tree
- A setting to go back to opening the file on click — Not asked for; the row icon opens the text directly
