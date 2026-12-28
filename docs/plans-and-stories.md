# Plans and stories

`mind-palace` manages two document kinds in the repository you run it in:

- **Plans** (`docs/plans`): design and implementation plans with numbered
  phases and sections, per-section progress, links to specs, stories and
  other plans, and a status workflow.
- **Stories** (`docs/stories`): bugs, features, improvements, chores and
  tasks with numbered steps, acceptance criteria that gate completion, an
  append-only work log, and links to the plan sections they implement.

Every operation is available as `mind-palace plan …` / `mind-palace story …`,
over HTTP, WebSockets and MCP (`plan_*` and `story_*` tools, served by the
plugin's `mind-palace` MCP server), and can mirror documents into SQLite,
PostgreSQL, MySQL, ClickHouse, MongoDB, Firestore, a WebDAV folder
(Nextcloud, ownCloud, a NAS) or a clued server (the `clued-server` store
remote mode adds) next to the files.
Configuration lives in `mind-palace.config.yaml` in the repository (the
example file in `mind-palace/` documents every key).

```bash
mind-palace plan template get              # the layout a plan body must follow
mind-palace plan create --input plan.json  # JSON matching `mind-palace plan schema`
mind-palace story create --input story.json
mind-palace story set-status 0002-a3f in_progress
mind-palace story check 0002-a3f 1         # tick acceptance criterion 1
mind-palace serve                          # HTTP + WebSocket + MCP on 127.0.0.1:8087
```

`mind-palace review` lists the plans whose linked stories are all complete
and the stories whose steps and acceptance criteria are all done while their
own status is still open; the `status-review` hook
([plugin.md](plugin.md#hooks-served-by-the-binary)) runs it for you.

Every entrypoint exposes the same operations with the same parameters for
both kinds. `mind-palace ops` lists every operation of every kind with its
parameter JSON Schema (`mind-palace plan ops` and `mind-palace story ops`
list one kind's); `mind-palace call <operation> --kind plan|story --params
'{…}'` invokes any of them by name, the parameters read from inline JSON, a
file or `-` for stdin (`--kind` defaults to `plan`).

The full reference (front matter, workflow, every operation, storage plugins,
templates, error codes) is in [`mind-palace/README.md`](../mind-palace/README.md).

## Plans and stories are written by mind-palace

With the plugin installed, any planning tool (Claude Code's own plan mode,
the superpowers `writing-plans` skill, or Claude deciding to "just write the
file") has to go through mind-palace's templates and CRUD interface. The
`write-guard` hook runs before every `Write`, `Edit`, `MultiEdit`,
`NotebookEdit` and `Bash` call, works out which directories hold the plans
and stories of the hook's `cwd` (from `mind-palace.config.yaml`, else
`docs/plans` and `docs/stories`; `docs/superpowers/plans/` is blocked
wherever it appears, and so is a new file under `docs/superpowers/specs/`)
and answers with a `permissionDecision` of `deny` whose
reason names the MCP tool and the CLI command to use instead:

| Call | Decision |
|---|---|
| `Write` or `Edit` of a file that does not exist yet in a plans or stories directory | Denied: fetch the layout with `plan_getTemplate` / `plan_getSchema` and create it with `plan_create` (`story_*` for stories) |
| `Write` (or `NotebookEdit`) over an existing document | Denied: `plan_update` replaces the content; front matter goes through the setters |
| `Edit` whose `old_string` touches the front matter | Denied: `plan_setStatus` (with `plan_getTransitions` for the allowed moves), `plan_setTitle`, `plan_setPriority`, `plan_setType`, the link and progress tools |
| `Edit` of the H1, or of a story's `## Acceptance Criteria` or `## Work Log` | Denied: `plan_setTitle`; `story_setCriterion` / `story_addCriterion` / `story_removeCriterion`; `story_appendWorkLog` |
| `Edit` elsewhere in the body | Allowed, with context reminding the assistant that `plan_update` keeps progress keys consistent; on a shared project, that the edit reaches the server at the next `mind-palace` command on that document and that `plan_update` sends it now |
| Anything under `templates/` | Denied: `plan_createTemplate` / `plan_updateTemplate` |
| `Write`, `Edit` or a `Bash` redirect creating a file under `docs/superpowers/specs/`, wherever it appears | Denied: a design is a plan of type `dsgn` (`drft` while incomplete), created with `plan_create`; its implementation plan links it as `["<id>", "parent"]` in `links.plans`. The designs already there stay editable |
| An existing file in those directories that is not a document (a README) | Not the guard's business |
| `Bash` that redirects into, or runs `rm`, `mv`, `cp`, `tee`, `touch`, `sed -i`, `perl -i`, `git rm`, … against, one of those directories without invoking `mind-palace` | Denied: `plan_update`, `plan_setStatus`, `plan_delete` and friends |
| `Bash` running `git commit` with `closes`, `fixes`, `resolves` or `completes` and the id of a story that is not complete | Denied: finish its steps and criteria, then `story_setStatus complete`, or drop the closing keyword |
| `EnterPlanMode`, `ExitPlanMode` | Allowed, with context: fetch `plan_getTemplate` first and save the finished plan with `plan_create`, then break it into stories |

On a project a Clued Cloud workspace shares, the server holds the primary
copy of each plan and story and the files are copies. A body edit made to a
file is not lost: before any `mind-palace` command (CLI or MCP) reads or
writes that document (`get`, `validate`, a setter, `set-progress`, a story
link to a plan section, …) it compares the file with what mind-palace last
wrote there (a hash kept per document under
`~/.claude/plugins/data/clued/local-edits/`) and, when the file changed but
still carries the `updated` mind-palace wrote, sends it to the server as
`plan_update` would, only while the server's copy is still the one the edit
was made on. When another member changed the server's copy since, the
command stops with a `Conflict` naming the file, writes nothing, and says
how to go on: `mind-palace plan update <id> --content <file>` keeps the
edit over the other change, restoring the file keeps the other change. A
file whose `updated` differs (an older copy from a git checkout) is not an
edit and is replaced by the next write, as before. The guard learns that a
project is shared from the marker the last `mind-palace` command left
there, never from the server, and says so in its answer to a body edit.

Read-only tools are never touched, and the guard prints nothing for calls it
does not concern. `skills/plan-storage` tells Claude the same workflow from
the other side: fetch a template with `plan_getTemplate`, save with
`plan_create` or `plan_update`, save a design (a brainstorm's output) as a
`dsgn` plan that the `impl` plan links as its parent, and read plans back
with `plan_get`. An `impl` plan must link its design on creation: a parent
link to a `dsgn` plan, or a file in `links.specs` (`plan_addSpec`) for a
design kept as a file. The `mind-palace` MCP server starts in the project
directory, so plans go to that project's `docs/plans`; `check-setup` warns at
session start when the binary is missing.

This repository uses it on itself: the plans that drove each piece of work
are under `docs/plans`, the story tracker under `docs/stories`, its designs
are `dsgn` plans there too, and the design documents written before designs
were plans are `dsgn` plans tagged `historical`.

## From an idea to a design

`/clued:clued-brainstorm <idea>` interviews you and saves the result as a
design, a plan of type `dsgn`. In an agent without slash commands, ask for the
skill by name. It writes no code.

- **It reads first**: the branch with its active plans and stories, plans and
  stories with a similar title, memory and past sessions, the session's linked
  tickets and documents, and the code the idea touches. Its first message says
  what it found and where, and asks whether that is right. It offers to
  continue a draft that overlaps, to split an idea that is several projects,
  and to write a story instead when the change is small.
- **Then it asks**, one question at a time, from a checklist taken from the
  design schema: the problem, the goal, limits, the approach, the parts,
  failures, testing and what is left out. Where the choices can be listed you
  get two to four, the recommended one first. It stops when no required topic
  is open and no assumption is left that would change a decision.
- **It saves as it goes.** Once goal and problem are agreed the plan exists as
  a draft (type `drft`), and each settled decision is written to it.
- **Say "enough" to stop early.** What is left becomes a stated assumption or
  an open question in the plan. If a required part is missing, the plan stays
  a draft.
- **Continue a draft** with `/clued:clued-brainstorm <id>`. Settled decisions
  are not asked again.

At the end it shows you the design for corrections, sets the type to `dsgn`,
and offers to write the implementation plan that links the design as its
parent. It does not start implementing.

## Session ids in documents

When an agent writes a plan or a story, mind-palace can record which
session it was, in the document's `sessions` front matter field. The VSCode
panel uses it to show what a session wrote. The file is then committed, and
the id is of use only to the person whose sessions clued captured, so by
default it stays out of the documents of a repository that is not known to
be private. The key `sessionIds` in the repository's
`mind-palace.config.yaml` decides, for everybody who works in the
repository:

```yaml
sessionIds: auto    # auto (the default), always or never
```

- `auto` records the id when the files are in no git repository, in a
  repository without a remote, or in one whose remotes are all known to be
  private. One remote that is public, or whose visibility mind-palace cannot
  learn, leaves the id out; so a private fork with the public repository as
  `upstream` records none.
- `always` records it. Use it for a private repository on a host that
  mind-palace cannot ask, such as GitLab or GitHub Enterprise Server.
- `never` records none.

Ids already in a document stay as they are, whatever the setting is.

For `auto`, mind-palace asks GitHub with the `gh` CLI, so `gh` has to be
installed and logged in (`gh auth status`). It asks on the first write and
then remembers the answer on this machine: a day for a private repository, a
week for a public one, and 15 minutes when there was no answer. That first
write takes as long as `gh` does, 2 seconds at most; without an answer it
goes through without the id. When a repository changes between private and
public, delete the folder `~/.claude/plugins/data/clued/repo-visibility/` to
have it asked again at once.

The setting also decides for the copy on a clued server, private or not.
There is always a file next to that copy, and both hold the same document.
The sessions the server captured are not affected: they are stored in full,
only the link from the document to them is missing.

A clued from before this key refuses a config file that has it. Before you
commit `sessionIds`, update clued for everybody, and also the clued server
if its GitHub App syncs the repository: an older server stops syncing the
repository's plans and stories until it is updated.

## VSCode side panel

`vscode-extension/` is a VSCode extension that shows a repository's plans
and stories in a sidebar, with a Plans section and a Stories section. Each
one groups by type, status, priority or effort (stories also by plan), sorts
by type, status, priority, effort, created, updated, tags, milestone, due
date or order, hides the statuses and types checked in its Show/Hide menu (Archived
to begin with; shown, archived documents are a group of their own), moves a
document to one of its workflow's next statuses, and archives every
document of its Complete group at once. A click on a row opens a formatted preview with the front matter
as a header, and Open as Text opens the Markdown file. A Sessions section
lists the repository's Claude Code sessions, and choosing one narrows both
sections to the documents that name it in their `sessions` field
([Session ids in documents](#session-ids-in-documents)). It
reads and writes through the `mind-palace` CLI. Install it from the
Visual Studio Marketplace (`robbiebyrd.clued-vscode`); see
[vscode-extension/README.md](../vscode-extension/README.md) to build it, and
for how each push to main releases it.
