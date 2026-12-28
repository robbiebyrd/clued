# Clued: Plans and Stories for VSCode

A sidebar for the plans and stories that
[mind-palace](../docs/plans-and-stories.md) keeps in a repository, so you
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
| Show/Hide | Opens one list of the statuses and the types. Check the ones to hide: a document whose status or type is checked leaves the section until you uncheck it. Archived is checked to begin with. When it is not, archived documents appear only in a last group named **Archived**, never mixed into the others. |
| Refresh | Reads everything again. |

Each section remembers its own choices per workspace.

**Advance Status** is the arrow button on each row. It asks mind-palace
which statuses the workflow allows next for that document, shows them in a
dropdown, and applies the one you pick. The service can still refuse a move,
for example completing a story with an open acceptance criterion. Its
message is shown, and nothing changes.

**Archive All** is the button on the **Complete** group's row when a section
is grouped by status. It asks once, with the number of documents, then moves
every plan or story the group lists to `archived`, four at a time; with a
session chosen that is only the session's documents. You can cancel it while
it runs, and what is already archived stays archived. A document the service
refuses stays where it is and is named in the closing message with the
service's reason; the others are still archived. In the default workflow an
archived document moves on to pending or ready, not back to complete.

Apart from these two buttons and the preview's checkboxes, the extension
writes nothing.

## Sessions

The **Sessions** section lists the sessions clued captured for this
repository (Claude Code's and Codex's): every worktree's, and Claude Code
cloud sessions with the same git origin; a repository without an `origin`
remote is matched by its top folder's path instead. The newest 100 are
listed, and a session with no events and no title is left out. **All
sessions** comes first, then the sessions with the most recent first. Each row shows the session's title (or the start of its
id), its live state and when it was last seen (`working · now`,
`waiting · 8m`, `ended · 2d`), how many of the listed plans and stories
name it, and the folder it ran in when that is not this one. Hover a row for
the id, start time, model, folder and pull request.

Click a session to narrow Plans and Stories to the documents that name it
(the **Archived** group too, when it is shown); the session's title
then shows beside each section's name. **All sessions** shows everything again. The choice is kept
per workspace, and goes back to All sessions when the session is no longer
listed. The list refreshes with the rest of the panel, with its own Refresh
button, and every minute while the section is open.

A document records the sessions that wrote it in its `sessions` front
matter field, which mind-palace fills from the release that added it on:
writes made earlier, and status moves made from VSCode, are not credited to
any session, so an older session shows empty sections. In a repository that
is public, or whose visibility mind-palace cannot learn, it leaves the field
out by default, so a session there shows no plans or stories, or only those
that already name it; `sessionIds` in the repository's
`mind-palace.config.yaml` changes that
([Session ids in documents](../docs/plans-and-stories.md#session-ids-in-documents)).
If the sessions cannot be listed (no session store configured, the server is
down) the message shows in this section only, and Plans and Stories stay
unfiltered.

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
in the workspace folder, so the repository's `mind-palace.config.yaml` (or
`.json`) applies; the other reads are the preview's first look at a
document's own file and `git remote get-url origin` and
`git rev-parse --path-format=absolute --git-common-dir`, which say whose
sessions to list and get ten seconds each. The workspace folder is the first
one that holds `mind-palace.config.yaml`, `mind-palace.config.json`,
`docs/plans` or `docs/stories`; in a multi-root workspace its name shows
beside each section's name. The CLI and git run without
`CLAUDE_CODE_SESSION_ID` in their environment, so nothing VSCode writes is
credited to a session, and without `GIT_DIR`, `GIT_WORK_TREE`,
`GIT_COMMON_DIR`, `GIT_INDEX_FILE` and `GIT_CONFIG`, so the repository is
always the one the folder is in. The binary is
the first of these that exists:

1. The `clued.binaryPath` setting. It must be the absolute path of an
   existing file, and it can only be set in user (machine) settings, never
   by a workspace.
2. The workspace's own `scripts/clued` shim, in trusted workspaces only, and
   never on Windows (it is a bash script).
3. `mind-palace` on `PATH`.
4. `$CLAUDE_PLUGIN_DATA/bin/mind-palace`, else
   `~/.claude/plugins/data/clued/bin/mind-palace`, where the clued plugin
   keeps it.

On Windows the binary is `mind-palace.exe`. When none is found the sections
say so and ask for `clued.binaryPath`.

The Plans and Stories sections refresh by themselves when a `.md` file under
the plans or stories directory, or `mind-palace.config.yaml` or `.json`, is
created, changed or deleted. The directories are the ones `mind-palace
config` reports, inside the workspace folder or not.

While one of the two sections is visible they also read the documents again
every minute, and once when a section comes into view. So a change that no
file tells of shows within a minute (in
[remote mode](../README.md#remote-mode), one that another person makes on
the server of a shared project), and a load that failed is tried again. This
read shows no progress bar and redraws nothing when nothing changed.

The first run of the shim may download the release, so a load can take a
while. The timeout is two minutes.

## Settings

| Setting | Default | What it does |
|---|---|---|
| `clued.binaryPath` | empty | Absolute path of the `mind-palace` binary (machine scope) |
| `clued.showArchived` | `false` | Whether a section whose Show/Hide menu has not been used yet shows archived documents |

## Untrusted workspaces

In an untrusted workspace the sections still load, but the extension never
runs the workspace's `scripts/clued`, Advance Status and Archive All are
hidden and refused, the preview's checkboxes cannot be clicked, and the sessions are
looked up by the folder's path, not its git origin (git would read the
repository's own config).

## Install

Install **Clued: Plans and Stories** (`robbiebyrd.clued-vscode`) from the
Visual Studio Marketplace, or run
`code --install-extension robbiebyrd.clued-vscode`. It needs VSCode 1.90 or
later. Each release's `.vsix`
is also attached to its GitHub release, `clued-vscode-v<version>`, for
**Install from VSIX…**.

## Build and install from source

You need Node 22 or later (`@vscode/vsce` needs 22 and semantic-release
22.14; `mise.toml` at the repository root pins 22, and `package.json`'s
`engines.node` lets the build and tests run on 20).

```bash
cd vscode-extension
npm ci
npm run typecheck && npm test
npm run package
code --install-extension clued-vscode-*.vsix
```

`npm run build` bundles `src/` into `dist/extension.js` with esbuild. To try
a change without installing, open `vscode-extension/` in VSCode and start it
(F5) with an `extensionHost` launch configuration; the folder ships none, so
add one to `.vscode/launch.json` first.

## Releases

Every push to main that touches `vscode-extension/` or the workflow itself
runs `.github/workflows/vscode-extension.yml`: the `check` job type-checks,
tests and packages the extension (it also runs on pull requests), and the
`release` job runs semantic-release (`release.config.mjs`). A manual run
(`workflow_dispatch`) repeats the checks and, on main, releases whatever is
pending. semantic-release
reads the commits that touched this directory since the last
`clued-vscode-v*` tag (`semantic-release-monorepo` filters out the rest)
and picks the next version from their
[Conventional Commits](https://www.conventionalcommits.org/) prefix:

| Commit | Release |
|---|---|
| `feat(vscode)!: …`, or a `BREAKING CHANGE:` footer | major |
| `feat(vscode): …` | minor |
| `fix(vscode): …`, or any other message | patch |

A squash-merged pull request lands under its title, so the title is the
commit message to get right. Commits that do not touch `vscode-extension/` never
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
| `src/view/` | Per-section state, the debounced refresh, file paths, what to watch (`watch.ts`) and the tree providers (`provider.ts` for plans and stories, `sessions.ts` for sessions) |
| `src/preview/` | The preview: the header model and link rules (`header.ts`, `links.ts`), the checkbox scan (`checkboxes.ts`), the front matter strip (`source.ts`), the page HTML (`page.ts`) and the webview panel (`panel.ts`) |
| `media/preview.css`, `media/preview.js` | The page's stylesheet, from theme variables only, and its one script, which posts clicks to the extension |
| `src/commands/advanceStatus.ts` | The Advance Status flow |
| `src/extension.ts` | Activation, commands, file watchers and the two timers (sessions, documents) |
| `release.config.mjs`, `release/vsce.mjs` | The semantic-release configuration and its local plugin that packages, publishes and creates the GitHub release (see Releases) |
| `test/` | vitest suites; `extension.test.ts` activates the extension against `vscode-stub.ts` and a fake binary |
