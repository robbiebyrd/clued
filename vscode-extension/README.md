# Clued: Plans and Stories for VSCode

A sidebar for the plans and stories that
[mind-palace](../README.md#plans-and-stories) keeps in a repository, so you
can see each document's status without opening its file.

The **Clued** activity-bar container holds three sections, **Plans**,
**Stories** and **Sessions**. Each row shows the title with a coloured status icon, and the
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

## Sessions

The **Sessions** section lists the Claude Code sessions clued captured for
this repository: every worktree's, and Claude Code cloud sessions with the
same git origin. **All sessions** comes first, then the sessions with the
most recent first. Each row shows the session's title (or the start of its
id), its live state and when it was last seen (`working · now`,
`waiting · 8m`, `ended · 2d`), how many of the listed plans and stories it
changed, and the folder it ran in when that is not this one. Hover a row for
the id, start time, model, folder and pull request.

Click a session to narrow Plans and Stories to the documents it created or
changed, Archived included; the session's title then shows beside each
section's name. **All sessions** shows everything again. The choice is kept
per workspace, and goes back to All sessions when the session is no longer
listed. The list refreshes with the rest of the panel, with its own Refresh
button, and every minute while the section is open.

A document records the sessions that wrote it in its `sessions` front
matter field, which mind-palace fills from the release that added it on:
writes made earlier, and status moves made from VSCode, are not credited to
any session, so an older session shows empty sections. If the sessions
cannot be listed (no session store configured, the server is down) the
message shows in this section only, and Plans and Stories stay unfiltered.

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

Task items (`- [ ]`, `- [x]`, `- [~]`) show as checkboxes: a plan's steps
as much as a story's acceptance criteria. A click ticks or unticks the box
and saves it with `mind-palace <kind> set-checkbox`, then the page and the
sections reload. The boxes can be clicked only once the stored version is
on screen, never while the page still shows the file on disk, and never
in an untrusted workspace; `[~]` (not applicable) shows half-ticked and is
never clickable. The click sends the item's number, its text and how many
checkboxes the page shows: if the item at that number now reads
differently, or the document gained or lost checkboxes since the page was
shown (an agent added, removed or reworded items), nothing is written, and
the page reloads and says so. The same happens when the item is gone.
Clicks are saved one at a time. A save that fails puts the box back and
shows the error; a mind-palace release from before `set-checkbox` is named
as such.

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
`story list`, `config`, `get`, `transitions`, `set-status`, `set-checkbox`,
`session find`)
in the workspace folder, so the repository's `mind-palace.config.yaml`
applies; the other reads are the preview's first look at a document's own
file and `git remote get-url origin` and `git rev-parse --git-common-dir`,
which say whose sessions to list. The CLI runs without
`CLAUDE_CODE_SESSION_ID` in its environment, so nothing VSCode writes is
credited to a session. The binary is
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
runs the workspace's `scripts/clued`, Advance Status is hidden and
refused, and the preview's checkboxes cannot be clicked.

## Install

Install **Clued: Plans and Stories** (`robbiebyrd.clued-vscode`) from the
Visual Studio Marketplace, or run
`code --install-extension robbiebyrd.clued-vscode`. Each release's `.vsix`
is also attached to its GitHub release, `clued-vscode-v<version>`, for
**Install from VSIX…**.

## Build and install from source

You need Node 22 or later (the release tooling needs it; `mise.toml` at the
repository root pins it).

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

## Releases

Every push to main that touches `vscode-extension/` runs
`.github/workflows/vscode-extension.yml`: the `check` job type-checks,
tests and packages the extension (it also runs on pull requests), and the
`release` job runs semantic-release (`release.config.mjs`). semantic-release
reads the commits that touched this directory since the last
`clued-vscode-v*` tag (`semantic-release-monorepo` filters out the rest)
and picks the next version from their
[Conventional Commits](https://www.conventionalcommits.org/) prefix:

| Commit | Release |
|---|---|
| `feat(vscode)!: …`, or a `BREAKING CHANGE:` footer | major |
| `feat(vscode): …` | minor |
| `fix(vscode): …`, or any other message | patch |

A pull request is squash-merged under its title, so the title is the commit
message to get right. Commits that do not touch `vscode-extension/` never
release it.

The release then, in order (`release/vsce.mjs`):

1. writes the version into `package.json` and `package-lock.json`, packages
   `clued-vscode-<version>.vsix` and publishes it to the Marketplace with
   `vsce publish --oidc` (trusted publishing: GitHub's OIDC token is
   exchanged for a short-lived Marketplace session, so no key is stored;
   `--skip-duplicate` makes a re-run harmless);
2. adds the release notes to `CHANGELOG.md`, commits `package.json`,
   `package-lock.json` and `CHANGELOG.md` to main as
   `chore(release): clued-vscode <version> [skip ci]` and tags it
   `clued-vscode-v<version>`;
3. creates the GitHub release for that tag with the `.vsix` attached, never
   marked Latest (the plugin's `v*` releases keep that).

Publishing comes before the commit, so a run that fails after it is
completed by the next one. The plugin's own release
(`.github/workflows/mind-palace.yml`) ignores these commits.

## Layout

| Path | What it is |
|---|---|
| `src/model/` | Parsing the CLI's JSON, sorting, grouping, the text of each row and of each session (`sessions.ts`); no VSCode imports |
| `src/cli/` | Finding the binary, running it without a shell, and the `DataSource` over its commands |
| `src/view/` | Per-section state, the debounced refresh, file paths and the tree providers (`provider.ts` for plans and stories, `sessions.ts` for sessions) |
| `src/preview/` | The preview: the header model and link rules (`header.ts`, `links.ts`), the page HTML (`page.ts`) and the webview panel (`panel.ts`) |
| `media/preview.css`, `media/preview.js` | The page's stylesheet, from theme variables only, and its one script, which posts clicks to the extension |
| `src/commands/advanceStatus.ts` | The Advance Status flow |
| `src/extension.ts` | Activation, commands and file watchers |
| `release.config.mjs`, `release/vsce.mjs` | The semantic-release configuration and its local plugin that packages, publishes and creates the GitHub release (see Releases) |
| `test/` | vitest suites; `extension.test.ts` activates the extension against `vscode-stub.ts` and a fake binary |
