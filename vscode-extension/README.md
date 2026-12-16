# Clued: Plans and Stories for VSCode

A sidebar for the plans and stories that
[mind-palace](../README.md#plans-and-stories) keeps in a repository, so you
can see each document's status without opening its file.

The **Clued** activity-bar container holds two sections, **Plans** and
**Stories**. Each row shows the title with a coloured status icon, and the
id, priority and effort beside it. Hover a row for every other field, and
click it to open a formatted preview of the document.

## What each section does

The buttons at the top of each section:

| Button | What it does |
|---|---|
| Group By | Groups by type, status, priority, effort or nothing. Stories can also be grouped by plan: a story `included` in several plans appears under each of them, and stories with none go under **Unplanned**. |
| Sort By | Sorts the rows inside each group by type, status, priority, effort, created, updated, tags, milestone, due date or order. Status, type, priority and effort follow the order in the repository's mind-palace configuration, not the alphabet. Empty values always sort last. |
| Reverse Sort | Switches between ascending and descending. |
| Show/Hide Archived | Archived documents are hidden by default. When shown, they appear only in a last group named **Archived**, never mixed into the others. |
| Refresh | Reads everything again. |

Each section remembers its own choices per workspace.

**Advance Status** is the arrow button on each row. It asks mind-palace
which statuses the workflow allows next for that document, shows them in a
dropdown, and applies the one you pick. The service can still refuse a move,
for example completing a story with an open acceptance criterion. Its
message is shown, and nothing changes. The extension writes nothing else.

## The preview

A click on a row opens the document in a preview tab at once. The header
comes from what the section already listed and the body from the file on
disk; the extension then asks mind-palace for the stored version and swaps
it in only if it differs (in remote mode the server can be ahead of this
checkout). A document without a local file shows its header and a loading
line until mind-palace answers. The tab is reused, and a second click swaps
the next document into the page without reloading it, so the focus
stays in the tree, so the arrow keys and Enter walk through documents like
Explorer previews. The top of the
page is a header built from the front matter, not the raw YAML:

- the id, the title and the purpose line;
- the status as a coloured badge, then the priority (`P3 Medium`), the
  effort and the type;
- one line each, when set: Plans, Stories, Tags, Due, Milestone, Planned,
  Assignee, Created, Updated, Started, Completed, Specs, Files and Web.
  Progress is not shown.

Below it the Markdown body is rendered in the editor's theme. Its first
heading is left out when it repeats the title. Images load when they are
files in the workspace (relative to the document, or from the workspace
folder when the path starts with `/`), `https` URLs or `data:image` URIs;
any other image shows its alt text.

Links decide what they open. A linked plan or story, in the header or as a
relative link to its file in the body, opens in the same preview, as long
as the panel has loaded it. Other files in the workspace open in an editor,
and `http` and `https` links in the browser. Anything else does nothing:
other schemes, ids the panel does not know, and any path outside the
workspace folder, including one that leaves it through a symlink. A file
that cannot be opened is reported.

**Open as Text** opens the Markdown file in a normal editor. It is a button
at the top of the page, in the preview tab's title bar, and on each row.

The preview renders again when the sections reload, for example after a
status change or an edit to the file; it never holds up the sections'
own reload. A document that cannot be loaded shows the error, a Retry
button and, when its file is known, Open as Text. A document that was
deleted says it no longer exists.

Raw HTML in a document is shown as text, and the page runs no script but
its own. Table column alignment is kept. Code blocks are not highlighted
yet.

## How it gets its data

Every read and every status change runs the `mind-palace` CLI (`plan list`,
`story list`, `config`, `get`, `transitions`, `set-status`) in the workspace
folder, so the repository's `mind-palace.config.yaml` applies; the only
other read is the preview's first look at a document's own file. The binary is
the first of these that exists:

1. The `clued.binaryPath` setting. It must be an absolute path, and it can
   only be set in user (machine) settings, never by a workspace.
2. The workspace's own `scripts/clued` shim, in trusted workspaces only.
3. `mind-palace` on `PATH`.
4. `$CLAUDE_PLUGIN_DATA/bin/mind-palace`, else
   `~/.claude/plugins/data/clued/bin/mind-palace`, where the clued plugin
   keeps it.

The sections refresh by themselves when a file under the plans or stories
directory, or the mind-palace config, changes. In
[remote mode](../README.md#remote-mode) changes other people make on the
server show up after you press Refresh.

The first run of the shim may download the release, so a load can take a
while. The timeout is two minutes.

## Settings

| Setting | Default | What it does |
|---|---|---|
| `clued.binaryPath` | empty | Absolute path of the `mind-palace` binary (machine scope) |
| `clued.showArchived` | `false` | Whether a section that has not been toggled yet shows archived documents |

## Untrusted workspaces

In an untrusted workspace the sections still load, but the extension never
runs the workspace's `scripts/clued`, and Advance Status is hidden and
refused.

## Build and install

You need Node 20 or later.

```bash
cd vscode-extension
npm ci
npm run typecheck && npm test
npm run package
code --install-extension clued-vscode-*.vsix
```

`npm run build` bundles `src/` into `dist/extension.js` with esbuild. To try
a change without installing, open `vscode-extension/` in VSCode and start
**Run Extension** (F5) with an `extensionHost` launch configuration.

## Layout

| Path | What it is |
|---|---|
| `src/model/` | Parsing the CLI's JSON, sorting, grouping and the text of each row; no VSCode imports |
| `src/cli/` | Finding the binary, running it without a shell, and the `DataSource` over its commands |
| `src/view/` | Per-section state, the debounced refresh, file paths and the tree provider |
| `src/preview/` | The preview: the header model and link rules (`header.ts`, `links.ts`), the page HTML (`page.ts`) and the webview panel (`panel.ts`) |
| `media/preview.css`, `media/preview.js` | The page's stylesheet, from theme variables only, and its one script, which posts clicks to the extension |
| `src/commands/advanceStatus.ts` | The Advance Status flow |
| `src/extension.ts` | Activation, commands and file watchers |
| `test/` | vitest suites; `extension.test.ts` activates the extension against `vscode-stub.ts` and a fake binary |
