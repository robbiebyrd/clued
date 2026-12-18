# Context templates

A context template is a Go [`text/template`](https://pkg.go.dev/text/template)
file that turns what clued knows about a project (git, the pull request,
plans, stories, memory, ...) into a short block of text for a prompt. A hook,
a skill or Claude itself names the template:

```bash
scripts/clued context render git-brief
```

The same is available to Claude as the `render_context` MCP tool.

Every render checks the sources the template uses. A source that cannot be
read has no data in the render, never an old value.

## Commands

| Command | What it does |
|---|---|
| `context render <template>` | Prints the filled template |
| `context templates` | Lists the template files: name, layer, description, or why a file is ignored |
| `context refresh` | Collects every source again, cached values ignored, and caches what can be cached |
| `context data` | Prints every source as one JSON object, to see what a template can read |

All take `--root dir` (default: the working directory) and `--config file`
(default: the clued config). `--root` is read as the project directory as it
is; clued does not go looking for the top of the repository.

`render` takes:

| Flag | Meaning |
|---|---|
| `--var key=value` | A value the template reads as `.Vars.key`; repeatable |
| `--session id` | Sets `.Vars.session` (default: `$CLAUDE_SESSION_ID`) |
| `--max-chars n` | Longest text to print (default: the template's `maxChars`, at most 8000 for a repository template, else 8000) |
| `--budget d` | Time allowed to collect, such as `5s` (default: the template's `budget`, else `2s`) |
| `--strict` | Exit 1 when a used source is unavailable or the template fails; the text is printed either way |

Without `--strict`, `render` exits 0. A template that is missing or broken
prints `[FALLBACK: template <name>: <reason>]`.

## Where templates live

A template is `<name>.tmpl`. The name must match `^[a-z0-9][a-z0-9_-]*$`.
Three layers are searched, and the first that has the name wins:

| Layer | Directory |
|---|---|
| `user` | `<config dir>/context-templates/` (`~/.claude/plugins/data/clued/context-templates/` by default) |
| `built-in` | Inside the binary: `prime`, `git-brief`, `work` |
| `repository` | `<project>/.clued/context-templates/` |

A repository can add a template but never replace one: a repository file with
a built-in or user name is ignored, and `context templates` says so. Cloning a
repository therefore cannot change which template `prime` or one of your own
names uses. The repository's files (README.md, CLAUDE.md, AGENTS.md, its
plans and stories) still appear verbatim in what those templates print. Only
your own directory can override a built-in.

A user file that cannot be loaded (bad front matter, not a regular file,
over 256 KiB) does not fall through to the next layer: `render` reports the
error. `context templates` shows the file as ignored, and also shows the
lower layer's file of that name as if it were in effect. Fix or remove the
broken file.

## Front matter

A file may start with a YAML block between two `---` lines. All keys are
optional, and keys clued does not know are ignored.

```tmpl
---
description: Branch and ticket for a commit message
maxChars: 600
budget: 3s
vars:
  ticket: none
sources: [git]
handlesUnavailable: false
---
branch: {{.Git.Branch}}
ticket: {{.Vars.ticket}}
```

| Key | Meaning |
|---|---|
| `description` | Shown by `context templates` and `list_context_templates` |
| `maxChars` | Longest output, counted in bytes. `--max-chars` or `max_tokens` overrides it |
| `budget` | Time to collect the sources, a Go duration. A repository template gets at most `10s`. `hook prime` ignores it: its own `--budget` (default `3s`) applies |
| `vars` | Variables and their defaults; the caller's values replace them |
| `sources` | Source names (the field names below, any case). See "Which sources are collected" |
| `handlesUnavailable` | `true` drops the unavailable footer: the template reports failures itself |

## Which sources are collected

clued reads the body for the root fields it uses (`.Git`, `$.Plans`, ...) and
collects only those. A body that hands the whole root to something (`.` or
`$` at the top level) uses every source.

`sources` adds to what the body reads. It also decides which sources the
footer can name. So if a body passes the whole root around and lists only
`[git]`, a failure of another source leaves its fields empty with no footer.

## Data

The root (`.`) has one field per source, and `.Vars`. Field names are case
sensitive.

Every source carries:

| Field | Meaning |
|---|---|
| `.State` | `fresh`, `unavailable` or `disabled` |
| `.Error` | When unavailable: `timeout`, `unauthorized`, `forbidden`, or the first line of the error |
| `.Sentinel` | When not fresh: the text the prime report prints in its place |
| `.CollectedAt` | When the value was collected; for a cached value, when that was |

The three states:

- `fresh`: collected. "There is none" (no open pull request, no stories) is
  fresh too.
- `unavailable`: collecting failed or ran out of time this render. All data
  fields are empty.
- `disabled`: the source cannot work here or was switched off: not a git
  repository, `gh` missing or logged out, a detached HEAD or no GitHub remote (for `.PR`), no
  plans directory, or no session store. All data fields are empty.

Empty is not the same as "no". `.Worktree.Clean` is `false` and
`.PR.Number` is `0` when the source is not fresh, so test `.State` before
you say anything about them:

```tmpl
{{if eq .Worktree.State "fresh"}}{{if .Worktree.Clean}}clean{{else}}{{len .Worktree.Changed}} changed{{end}}{{end}}
```

| Source | Fields |
|---|---|
| `.Env` | `Cwd`, `ProjectPath` (the `~/.claude/projects` name), `AccountID`, `Host`, `HasAccount`, `HasHost` |
| `.Clued` | `ConfigPath`, `Mode` (`server`, `daemon`, `none`), `Health` (`healthy`, `unreachable` for a server, `not running` for the daemon), `ServerURL`, `DaemonPort`, `DisabledEnrichers`, `EnabledEnrichers`, `Account` and `Token` (server mode, when the server answered: the account writes are stamped with and the token's name, never the secret) |
| `.Files` | `Items` (one per key document, present or not), `PlanFiles`, `StoryFiles` (file counts) |
| `.Git` | `Branch` (empty on a detached HEAD), `DefaultBranch`, `Origin`, `BaseRef` (the base `BaseLog` and `DiffStat` read: `origin/<default>` when that remote-tracking branch exists, else the local `<default>`, else empty), `BaseLog` (last 15 commits of the base), `HeadLog` (last 10 of HEAD), `DiffStat` (committed changes against the base) |
| `.Changes` | What the branch holds against the base `.Git` uses: `BaseRef` (short, as in `.Git`), `MergeBase` (short SHA) and `MergeBaseTime` (its commit time), `Commits` (the branch's own commits, newest first, at most 50; `MoreCommits` when there are others), `Files` (the files changed since the merge base, at most 100; `MoreFiles` when there are others), `Added` and `Removed` (lines over every changed file, not only the listed ones), `Stories` and `Plans` (the stories and plans among the changed files, with their status now; `deleted` when the store no longer has one, and no status when plans and stories cannot be read). Disabled, printing `[FALLBACK: BRANCH]`, outside a repository, on a detached HEAD, or with no base |
| `.Touches` | `Items`: the captured sessions that edited the files `.Changes` lists, most recent first, at most 10. A changed path (both paths of a rename) matches a captured file that is that path or ends in `/` and that path, in every session of the repository's git origin, so sessions in other worktrees and clones count; only edits after the merge base's commit time count, and only the first 100 changed paths are matched. A session's recorded branch is not used: it is only the branch the session started on. Disabled, printing `store disabled`, with no session store; fresh and empty outside a repository, on a detached HEAD, with no base, no changed files or no `origin` remote |
| `.Worktree` | `Clean`, `Changed` (paths `git status` reports) |
| `.PR` | The open pull request of the branch: `Number` (0: none open), `Title`, `URL`, `PRState`, `Draft`; with none open, the latest merged or closed one: `ClosedNumber` (0: none), `ClosedTitle`, `ClosedState` (`MERGED` or `CLOSED`). A pull request from a fork counts only when the fork belongs to the `origin` remote's owner; titles are one line of at most 120 characters |
| `.Stories` | `Items` (stories that are `pending`, `ready` or `in_progress`) |
| `.Plans` | `Items` (`in_progress` first, then `ready`), `TopID`, `TopContent` (the whole first plan) |
| `.Session` | The most recent captured session of the directory, which need not be the caller's: `Found`, `SessionID`, `Model`, `LiveState`, `Hotness`, `StartedAt`, `LastSeen`, `TopCommands` |
| `.Memory` | `Items` (the memory bundle, within `memory.budgetTokens`) |
| `.Build` | `Text` (build tool and toolchain versions: the repository root's project, then each project one directory down (dot directories, symlinks, `node_modules`, `vendor` and `testdata` skipped; at most 8 projects in all), each labelled with its directory, and `=== mise (mise.toml) ===` when the root pins tools with mise; the version commands always run in the root) |

List entries:

| Entry | Fields |
|---|---|
| `.Files.Items` | `Name`, `Exists`, `Head`, `Lines`, `More` (lines left out of `Head`) |
| `.Git.BaseLog`, `.Git.HeadLog`, `.Changes.Commits` | `SHA` (short), `Subject`, `Author`, `Time` |
| `.Changes.Files` | `Path`, `OldPath` (the old path of a rename, else empty), `Added`, `Removed`, `Binary` (a binary file counts no lines) |
| `.Stories.Items`, `.Plans.Items`, `.Changes.Stories`, `.Changes.Plans` | `ID`, `Type`, `Status`, `Title` |
| `.Touches.Items` | `SessionID`, `FirstTouch` and `LastTouch` (its first and last edit of those files), `Files` (the changed paths it edited, repository-relative, at most 10), `LinesAdded`, `LinesRemoved` (its edits of those files) |
| `.Memory.Items` | `ID`, `Kind`, `Day`, `Time`, `Branch`, `Text`, `Legacy`, `CreatedAt` |

The key documents and the lines of each kept in `Head`: `README.md` 80,
`SPEC.md` 120, `CHANGELOG.md` 30, `AGENTS.md` 60, `CLAUDE.md` 60.

`.Vars` holds the front matter's `vars` with the caller's values over them.
A name nobody set prints nothing. `session` is set by `--session` or
`CLAUDE_SESSION_ID`; `hook prime` passes no variables, so a template it
renders sees only its own defaults.

A field name clued does not know at the root (a template written for a newer
release) counts as an unavailable source, named in the footer as
`(unknown source)`.

## The footer

When a used source is `unavailable`, the output ends with:

```
[context unavailable: memory (timeout), pr (timeout)]
```

The footer is kept when the output is cut to size. `--limit n` is different:
it keeps the first `n` lines, so it can drop the footer (`--strict` still
exits 1). `disabled` sources are not listed. `handlesUnavailable: true` removes the footer.

## Freshness

Some values are cached per project in
`<config dir>/context/<hash of the directory>.json`, mode 0600 in a 0700
directory. It is never sent anywhere. It holds document heads, commit
subjects, captured commands and memory notes, so treat it like them. Deleting
the `context` directory makes the next render collect everything. Forgetting
or editing memory, or forgetting sessions, on this machine (`session memory
forget`, `session memory edit`, `session forget`, `forget_memory`,
`forget_session`, a replaced pinned note) removes the cached memory,
session and touches of every project at once; a memory run replacing its own records
only marks the memory stale. The plugin's uninstall removes the directory.

| Source | A cached value is used while |
|---|---|
| `.Env`, `.Worktree`, `.PR`, `.Stories`, `.Plans`, `.Changes` | Never cached: asked on every render |
| `.Git` | HEAD, the refs it reads and the git config are unchanged |
| `.Files` | The key documents and the `docs/plans` and `docs/stories` directories keep their size and modification time |
| `.Clued` | The config file is unchanged, at most 30 seconds |
| `.Build` | The build marker files of the root and of each directory one level down, and the root's `mise.toml`, are unchanged, at most 10 minutes |
| `.Session` | No session or memory deleted on this machine, at most 10 seconds |
| `.Touches` | No session or memory deleted on this machine, HEAD and the refs unchanged, at most 30 seconds |
| `.Memory` | No memory write on this machine, at most 5 minutes |

Within a maximum age a change can go unseen:

- **Memory** written from another machine, or by the server, can be up to
  5 minutes old. So can a write that reported an error after it had already
  been stored.
- **Touches**: an edit captured since the last collection, in this or
  another worktree, can be up to 30 seconds old.
- **Toolchain** versions can change with no marker file changing.
- A file rewritten with the same size within one timestamp tick of the file
  system is not noticed.

`context refresh` collects every source again, whatever the cache holds, and
caches the new values: run it when a value looks wrong.

Use `{{age .Memory.CollectedAt}}` to show how old a value is.

The cache is also warmed ahead of renders, for `.Clued`, `.Files`, `.Git`,
`.Memory` and `.Build`: by the capture daemon in local mode and by `hook
relay` in remote mode. Warming only saves time. A render checks freshness
itself. [PROTOCOL.md](../PROTOCOL.md) section 4.8 says when warming runs and
what it trusts.

## Functions

All functions only format. None reads a file, runs a command or uses the
network. Besides the functions of `text/template` (`len`, `index`, `eq`,
`and`, `printf`, ...):

| Function | Result |
|---|---|
| `section "NAME"` | Starts a section, printed as `=== NAME ===` |
| `head n s` | The first `n` lines of `s` |
| `lineCount s` | The number of lines of `s` |
| `trunc n s` | The first `n` characters of `s` |
| `indent s` | `s` with each non-empty line indented two spaces |
| `join list sep` | The strings of `list` with `sep` between them |
| `default d v` | `v`, or `d` when `v` is empty or zero |
| `age t` | The time since `t`: `<1m`, `5m`, `3h`, `2d`; empty for no time |
| `rfc3339 t` | `t` in UTC, RFC 3339; empty for no time |
| `inc i`, `sub a b` | `i+1`, `a-b` |
| `heading n` | A Markdown heading marker: `n+2` `#` characters, at least three |
| `sessionBody .Session` | The prime report's SESSION text |
| `memoryBody .Memory.Items` | The prime report's MEMORY text |
| `box state`, `proofBox state` | `[x]` for `done` or `proven`, `[~]` for `not_applicable`, else `[ ]` |
| `criterionPrefix kind` | `VERIFY: ` for `verify`, `[MANUAL] ` for `manual`, else nothing |
| `dimensionTitle s` | `s` with its hyphens turned to spaces and each word capitalised |

`printf` refuses a width or precision taken from an argument (`*`), explicit
argument indexes (`[n]`), and a width or precision above 1000. Stock Go
templates allow the first two; clued does not, in any layer.

## Size

Output longer than the cap is cut:

- With sections, the longest section is halved at a line break until the
  whole fits, and ends in `… (trimmed)`. Every section keeps its heading.
- Without sections, the text is cut at a line break and ends in
  `… (trimmed)`.

A template can collect for up to its budget and then render for up to its
budget again, so allow twice the budget in all.

## Repository templates are untrusted

A repository template is whatever the checkout holds. It runs only when a
caller names it: `hook prime` never reads the repository layer. It is held to
these rules:

- No `define`, `block` or `template`.
- No assignment (`=`). Declaring with `:=` is allowed.
- `range` only over a list or map of the data, nested at most 3 deep.
- No calling a method of a value with arguments, such as
  `.Session.StartedAt.Format "15:04"` or `.CreatedAt.After $t`.
- It sees at most 200 entries of each list and at most 200 variables (the
  first in name order). **Nothing marks that a list was cut**, so `len` can
  answer 200 for a longer list.
- Its `budget` is at most `10s`.
- Its file must be a regular file and may not link outside the templates
  directory. The directory itself is followed where it links.

Repository and user templates alike may print at most 1 MiB, and their
functions may build at most 16 MiB of strings in one render. Built-in
templates have neither limit; the size cap still applies.

Through `render_context`, a repository template also runs in a separate
process that is killed when it takes too long, at most four at a time, and
its output is cut to 8000 characters whatever it asks for. On the command
line its `maxChars` is held to at most 8000 too; only your own `--max-chars`
goes past it.

What the rules do not do: a repository template can print any text, including
text that looks like instructions, a section header or a footer, and it can
print any data the render collected, memory notes and captured commands
among them, into the prompt of whoever renders it. Read a repository's
templates as you would its scripts, and treat rendered output as data.

## The built-in templates

`prime` is the report that primes a session: the sections ENV, CLUED, FILES,
BRANCH, LOG, DIFF-STAT, STORIES, PLANS, SESSION, MEMORY and BUILD. `context
prime`, `/clued-prime`, `prime_context` and the `ContextCollected` event
always use the built-in one.

The SessionStart hook renders the template named by the `primeTemplate`
config key (`CLUED_PRIME_TEMPLATE`), default `prime`, from your own directory
or the built-ins. If that template is missing, broken, times out or prints
nothing, the hook prints the built-in report and a line saying why.

`git-brief` and `work` are two starting points. Copy one into your own
directory to change it.

`git-brief`, the branch, working tree, pull request and recent commits:

```tmpl
---
description: Branch, working tree, pull request and recent commits
maxChars: 1500
sources: [git, worktree, pr]
---
branch: {{if .Git.Branch}}{{.Git.Branch}}{{else if eq .Git.State "fresh"}}(detached HEAD){{else}}unknown{{end}}
{{if eq .Worktree.State "fresh"}}{{if .Worktree.Clean}}working tree: clean
{{else}}changed files:
{{range $i, $f := .Worktree.Changed}}{{if lt $i 20}}  {{$f}}
{{end}}{{end}}{{if gt (len .Worktree.Changed) 20}}  … (more files changed)
{{end}}{{end}}{{end}}{{if eq .PR.State "fresh"}}pr: {{if .PR.Number}}#{{.PR.Number}} {{.PR.Title}}{{else}}none{{if .PR.ClosedNumber}} (#{{.PR.ClosedNumber}} {{if eq .PR.ClosedState "MERGED"}}merged{{else}}closed{{end}}: {{.PR.ClosedTitle}}){{end}}{{end}}
{{else if eq .PR.State "unavailable"}}pr: unavailable
{{end}}{{if .Git.HeadLog}}recent commits:
{{range $i, $c := .Git.HeadLog}}{{if lt $i 5}}  {{$c.SHA}} {{$c.Subject}}
{{end}}{{end}}{{end}}
```

`work`, the branch, active stories and plans, and the newest handoff or
pinned note:

```tmpl
---
description: Branch, active stories and plans, and the newest handoff or pinned note
maxChars: 2500
sources: [git, stories, plans, memory]
---
branch: {{if .Git.Branch}}{{.Git.Branch}}{{else if eq .Git.State "fresh"}}(detached HEAD){{else}}unknown{{end}}
{{if .Stories.Items}}stories:
{{range .Stories.Items}}  {{.ID}} {{.Title}}{{if .Status}} [{{.Status}}]{{end}}
{{end}}{{end}}{{if .Plans.Items}}plans:
{{range .Plans.Items}}  {{.ID}} {{.Title}}{{if .Status}} [{{.Status}}]{{end}}
{{end}}{{end}}{{$best := ""}}{{$found := false}}{{range .Memory.Items}}{{if or (eq .Kind "memory-handoff") (eq .Kind "memory-pinned")}}{{if or (not $found) (.CreatedAt.After $best.CreatedAt)}}{{$best = .}}{{$found = true}}{{end}}{{end}}{{end}}{{if $found}}note:
{{indent (trunc 800 $best.Text)}}
{{else if eq .Memory.State "fresh"}}note: none
{{end}}
```

`work` assigns with `=` and calls `.CreatedAt.After`, so it cannot be copied
into a repository's directory as it is. It works in your own.

## An example for a repository

Sections, a variable and a state check, within the repository rules:

```tmpl
---
description: What a reviewer needs before reading the diff
maxChars: 2000
vars:
  focus: correctness
---
{{section "REVIEW"}}
focus: {{.Vars.focus}}
branch: {{default "unknown" .Git.Branch}}
{{- if eq .PR.State "fresh"}}{{if .PR.Number}}
pr: #{{.PR.Number}} {{.PR.Title}}{{if .PR.Draft}} (draft){{end}}{{end}}{{end}}
{{section "CHANGES"}}
{{default "no committed changes" .Git.DiffStat}}
{{section "STORIES"}}
{{range .Stories.Items}}- {{.ID}} {{.Title}} [{{.Status}}]
{{else}}none
{{end}}
```

```bash
scripts/clued context render review --var focus=security
```
