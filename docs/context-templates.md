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
| `built-in` | Inside the binary: `prime`, `git-brief`, `review-brief`, `verify`, `work`, `peers`, `budget`, `impact` |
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
| `budget` | Time to collect the sources, a Go duration. A repository template gets at most `10s`. the `prime` hook (`hook run` on SessionStart) ignores it: its own 3 s budget applies |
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
  plans directory, no session store, for `.Cloud` a machine that is not
  linked to a server, or, for `.Impact`, local mode, a
  server without the code graph or no base branch. All data fields are
  empty.

Empty is not the same as "no". `.Worktree.Clean` is `false` and
`.PR.Number` is `0` when the source is not fresh, so test `.State` before
you say anything about them:

```tmpl
{{if eq .Worktree.State "fresh"}}{{if .Worktree.Clean}}clean{{else}}{{len .Worktree.Changed}} changed{{end}}{{end}}
```

| Source | Fields |
|---|---|
| `.Env` | `Cwd`, `ProjectPath` (the `~/.claude/projects` name), `AccountID`, `Host`, `HasAccount`, `HasHost` |
| `.Clued` | `ConfigPath`, `Mode` (`server`, `daemon`, `none`), `Health` (`healthy`, `unreachable` for a server, `not running` for the daemon), `ServerURL`, `DaemonPort`, `DisabledEnrichers`, `EnabledEnrichers`, `Account` and `Token` (server mode, when the server answered: the account writes are stamped with and the token's name, never the secret), `CodexHooks` and `CodexNext` (the state of clued's Codex hook entries: `ok`, or the first that is not, with what to do; empty when clued installed none) |
| `.Files` | `Items` (one per key document, present or not), `PlanFiles`, `StoryFiles` (file counts) |
| `.Git` | `Branch` (empty on a detached HEAD), `DefaultBranch`, `Origin`, `BaseRef` (the base `BaseLog` and `DiffStat` read: `origin/<default>` when that remote-tracking branch exists, else the local `<default>`, else empty), `BaseLog` (last 15 commits of the base), `HeadLog` (last 10 of HEAD), `DiffStat` (committed changes against the base) |
| `.Changes` | What the branch holds against the base `.Git` uses: `BaseRef` (short, as in `.Git`), `MergeBase` (short SHA) and `MergeBaseTime` (its commit time), `Commits` (the branch's own commits, newest first, at most 50; `MoreCommits` when there are others), `Files` (the files changed since the merge base, at most 100; `MoreFiles` when there are others), `Added` and `Removed` (lines over every changed file, not only the listed ones), `Stories` and `Plans` (the stories and plans among the changed files, with their status now; `deleted` when the store no longer has one, and no status when plans and stories cannot be read). Disabled, printing `[FALLBACK: BRANCH]`, outside a repository, on a detached HEAD, or with no base |
| `.Touches` | `Items`: the captured sessions that edited the files `.Changes` lists, most recent first, at most 10. A changed path (both paths of a rename) matches a captured file that is that path or ends in `/` and that path, in every session of the repository's git origin, so sessions in other worktrees and clones count; only edits after the merge base's commit time count, and only the first 100 changed paths are matched. A session's recorded branch is not used: it is only the branch the session started on. Disabled, printing `store disabled`, with no session store; fresh and empty outside a repository, on a detached HEAD, with no base, no changed files or no `origin` remote |
| `.Worktree` | `Clean`, `Changed` (paths `git status` reports) |
| `.PR` | The open pull request of the branch: `Number` (0: none open), `Title`, `URL`, `PRState`, `Draft`; with none open, the latest merged or closed one: `ClosedNumber` (0: none), `ClosedTitle`, `ClosedState` (`MERGED` or `CLOSED`). A pull request from a fork counts only when the fork belongs to the `origin` remote's owner; titles are one line of at most 120 characters |
| `.Stories` | `Items` (stories that are `pending`, `ready` or `in_progress`) |
| `.Plans` | `Items` (`in_progress` first, then `ready`), `TopID`, `TopContent` (the whole first plan) |
| `.Session` | The most recent captured session of the directory, which need not be the caller's: `Found`, `SessionID`, `Model`, `LiveState`, `Hotness`, `StartedAt`, `LastSeen`, `TopCommands`, `CommandsNote` (why `TopCommands` is empty: a server without agent events; else empty) |
| `.Memory` | `Items` (the memory bundle, within `memory.budgetTokens`) |
| `.Verify` | The build and test checks captured sessions ran here in the last `Days` (7) days: `Runs` (the newest run of each check, newest first, at most 10). Read from the sessions whose working directory is exactly the repository's top level or the render directory, and only the runs whose leading `cd` stays inside the top level. Disabled (`store disabled`) without a session store or with `--no-store`; unavailable when the store or git fails, never reported current because staleness could not be checked |
| `.Peers` | The other agents working in the repository now (see [`peers`](#peers)): `Items` (seen most recently first), `Within` (the window in minutes, 30), `SelfUnknown` (the current session was not found, so its own main thread may be among the items), `Note` (why `Items` is empty although peers may exist: `the server has no agent events`; else empty). Fresh and empty outside a repository or without an `origin` remote; disabled (`store disabled`) without a session store or with `--no-store` |
| `.Links` | The tickets, pull requests, documents and designs this work is linked to (see [Linked artifacts](session-capture.md#linked-artifacts)): `Items` (the user's own first, then the ones named last, at most 20), `Stories` and `Plans` (clued's own documents that the work made, changed or was asked about, in any status and the same order, at most 20 together; one the project does not hold is left out, and without the project's documents only the `ID` is known) and `Branch` (the branch whose sessions of the last 30 days they are from, in any clone; empty on the default branch or a detached HEAD, where they are the current session's and the newest other one's of the directory) |
| `.Cloud` | What Clued Cloud gives the repository (see [Settings that Clued Cloud gives a repository](session-capture.md#settings-that-clued-cloud-gives-a-repository)): `Notes` (the workspace's and the project's, at most one each; empty with `cloudContext: false`, and when the server has not confirmed them for 24 hours), `Author` (who may have written them, `written in clued cloud by members of workspace "Acme"`; empty without a note), `Changed` (the settings it changed here), `Line` (the same in one line, `cloud settings: peerGuard off (project)`; empty when it changed none), `Workspace` (empty in your own account), `FetchedAt` (when the server last gave or confirmed it; zero when nothing of it applies here), `Unreached` (the server gave no answer when it was asked last). `Capture` says what becomes of what the sessions here capture when it may not go out under these settings. In a hook: `waiting`, `under the strictest settings this machine has`, or `under the machine's own settings` when the server gave no answer about the repository and this machine has none from before. Outside one (`context prime`, `context render`, the MCP tools) the last when the last request brought no answer, the other two when that is so whatever the server does (it is `waiting` when `repositories-folders.json` cannot be read), else `depends on the server (…)` when a copy, the folder `repositories` or `repositories-allowed.json` cannot be read and an answer of the server can get a hook past that, or `depends on the next hook (…)` when git did not answer in time; the brackets say when the capture waits. It is empty when the settings hold, and where nothing is captured: in a folder that `excludePaths` cover, and with `CLUED_NO_CAPTURE=1`. `Reason` is why and what ends it, in the words of `hook.log`; it is empty for a folder that is gone. Fresh also when there is nothing of all that; disabled in local mode and on a machine that is not linked |
| `.Budget` | How much of its budgets the current session and the account used (see [`budget`](#budget)): `Model`; `HasContext`, `ContextTokens`, `ContextPct` and `ContextSize` (both 0 when the window's size is unknown), `ContextAt`, `ContextFrom` (`status-line`: the session's newest status-line sample; `transcript`: its newest main-thread request); `FiveHour` and `SevenDay` (nil when no status-line sample of the last 6 hours has that window), `LimitsAt` (the newer of their samples); `HasSessionCost`, `SessionCostUSD`, `SessionCostFrom` (`status-line`: Claude Code's own; `usage`: estimated from the session's priced usage); `TodayCostUSD` (estimated) and `TodayTokens`, over the account's captured messages of today on every machine, `TodayPriced`, `Unpriced` (the models of today without a price, left out of the cost). No sample and no transcript is fresh with `HasContext` false. Disabled (`store disabled`) without a session store or with `--no-store` |
| `.Impact` | The symbols the branch changed against its base and their callers outside the changed files, from the clued server's code graph (see [`impact`](#impact)): `Base` (short, `origin/main`), `View` (what the answer read: `session 398e2f1b on branch feat/x`, `branch feat/x`, `the default branch`), `Note` (a fallback the reader must know: the graph did not know the session), `Status` (`ready`, `indexing`, `empty`), `Files` (the changed files sent; 0: nothing changed), `MoreFiles` (the branch changed more than the 100 sent), `Items` (exported first, then by callers outside the change, most first), `Contained` (how many items have no caller outside), `Unindexed` (changed paths the graph has no file for), `Truncated` (the answer was cut). Disabled in local mode (`needs a clued server with the code graph`), on a server without `graph/impact` (`code graph not available`) and without a base (`no base branch to compare with`); unavailable with the graph's failure as its cause (`code graph unavailable (unreachable)`) |
| `.Build` | `Text` (build tool and toolchain versions: the repository root's project, then each project one directory down (dot directories, symlinks, `node_modules`, `vendor` and `testdata` skipped; at most 8 projects in all), each labelled with its directory, and `=== mise (mise.toml) ===` when the root has a mise config, followed by the tools its `[tools]` table pins (`go 1.26`, one per line, at most 20) or `no tools pinned`, read from the file without running mise; the version commands always run in the root) |

List entries:

| Entry | Fields |
|---|---|
| `.Files.Items` | `Name`, `Exists`, `Head`, `Lines`, `More` (lines left out of `Head`) |
| `.Git.BaseLog`, `.Git.HeadLog`, `.Changes.Commits` | `SHA` (short), `Subject`, `Author`, `Time` |
| `.Changes.Files` | `Path`, `OldPath` (the old path of a rename, else empty), `Added`, `Removed`, `Binary` (a binary file counts no lines) |
| `.Stories.Items`, `.Plans.Items`, `.Changes.Stories`, `.Changes.Plans`, `.Links.Stories`, `.Links.Plans` | `ID`, `Type`, `Status`, `Title` |
| `.Touches.Items` | `SessionID`, `FirstTouch` and `LastTouch` (its first and last edit of those files), `Files` (the changed paths it edited, repository-relative, at most 10), `LinesAdded`, `LinesRemoved` (its edits of those files) |
| `.Memory.Items` | `ID`, `Kind`, `Day`, `Time`, `Branch`, `Text`, `Legacy`, `CreatedAt` |
| `.Peers.Items` | `SessionID`, `AgentID` (empty for a session's main thread), `AgentType` (a subagent's), `Agent` (the agent that recorded the session, `claude-code` or `codex`), `LiveState` (its session's: `working`, `waiting`), `LastSeen` (the session's last activity for a main thread, the subagent's newest event for a subagent), `Cwd` and `Dir` (the session's working directory; `Dir` with the home directory as `~`), `ProjectPath`, `StartedOn` (the branch its session started on), `Host` (empty when it is this machine), `Files` (the paths it wrote or edited in the window, newest first, at most 10, relative to its project path when under it), `Edited` (how many paths in all), `Overlap` (the `Files` the current session's main thread also edited in the window, or that `git status` reports changed here) |
| `.Links.Items` | `Kind` (`ticket`, `pull_request`, `document`, `design`, `link`), `Provider` (`jira`, `github`, `confluence`, ...), `ID` (`ACME-123`, `owner/repo#7`; empty for a document), `URL` (empty for a ticket known by its key alone), `Title`, `Source` (`user`, `prompt`, `command`, `tool`, `session`, `branch`), `SessionID`, `SeenAt` |
| `.Cloud.Notes` | `From` (`workspace`, `project`), `Name` (the line it stands under: `Workspace "Acme"`, `Project github.com/acme/shop`), `Text` (each line begins with `  \| `, since other people wrote it: leave the mark there, so that no line can pose as a part of your template) |
| `.Cloud.Changed` | `Key`, `Value` and `Own` (the machine's own value; `on`, `off`, a number, or how many entries a list has), `From` (`workspace`, `project`, `policy`, or several), `Held` (it does not apply yet: the user is being told of it) |
| `.Budget.FiveHour`, `.Budget.SevenDay` | `UsedPct`, `ResetsAt` (zero when the sample did not say) |
| `.Impact.Items` | `Kind`, `Name`, `Location` (`path:start-end`), `Exported`, `Deleted` (a symbol the branch removed: `Location` is its place on the default branch, at its old path for a renamed file), `Callers` (outside the changed files, at most 5), `More` (the callers outside left out), `InChanged` (callers inside the changed files, not listed) |
| `.Impact.Items.Callers` | `Relation` (`callers`, `references`, `implementations`), `Name` (the caller's qualified name, else its name), `Location` (the line of the reference, `path:line`) |
| `.Verify.Runs` | `Command` (the check stages of the command line, without a leading `cd`, wrappers and environment assignments, at most 120 characters), `Cd` (the directory it ran in, relative to the top level; empty for the top level: the shell's directory when the call was made, which a `cd` in an earlier call moves, plus the command's leading `cd`; a run whose shell was outside the repository is left out), `Status` (`passed`, `failed`, `interrupted`, `masked`: its output was piped onward or it ends in `|| true`, so the exit status is not its own; `unknown`: no result was captured), `ExitCode` and `HasExitCode` (the exit code, when the result gave one), `At` (when it was called), `SessionID`, `Stale` (the code may have changed since: a captured edit after it, a file `git status` reports changed modified after it, a deleted one, or HEAD moved by anything but a commit, such as a checkout, pull, reset, rebase or merge; plan and story documents under `docs/plans` and `docs/stories` never count, since the mind-palace tools rewrite them with every status change), `StaleReason` (`HEAD moved (checkout)`, `HEAD moved (merge)`, `3 files edited since`, or both, separated by `; `), `EditsSince` (files changed since, counted by base name) and `EditedSince` (at most 5 of their base names, newest first). A stale run keeps its status: a stale failure is still a failure |

The key documents and the lines of each kept in `Head`: `README.md` 80,
`SPEC.md` 120, `CHANGELOG.md` 30, `AGENTS.md` 60, `CLAUDE.md` 60.

`.Vars` holds the front matter's `vars` with the caller's values over them.
A name nobody set prints nothing. `session` is set by `--session` or
`CLAUDE_SESSION_ID`; the `prime` hook passes no variables, so a template it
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
| `.Env`, `.Worktree`, `.PR`, `.Stories`, `.Plans`, `.Changes`, `.Verify`, `.Peers`, `.Links`, `.Cloud`, `.Budget` | Never cached: asked on every render |
| `.Git` | HEAD, the refs it reads and the git config are unchanged |
| `.Files` | The key documents and the `docs/plans` and `docs/stories` directories keep their size and modification time |
| `.Clued` | The config file is unchanged, at most 30 seconds |
| `.Build` | The build marker files of the root and of each directory one level down, and the root's `mise.toml`, are unchanged, at most 10 minutes |
| `.Session` | No session or memory deleted on this machine, at most 10 seconds |
| `.Touches` | No session or memory deleted on this machine, HEAD and the refs unchanged, at most 30 seconds |
| `.Memory` | No memory write on this machine, at most 5 minutes |
| `.Impact` | HEAD, the refs it reads and the git config are unchanged, with the same server, account and session, at most 60 seconds |

Within a maximum age a change can go unseen:

- **Memory** written from another machine, or by the server, can be up to
  5 minutes old. So can a write that reported an error after it had already
  been stored.
- **Touches**: an edit captured since the last collection, in this or
  another worktree, can be up to 30 seconds old.
- **Impact**: an uncommitted edit, or a change the code index took in, can
  be up to 60 seconds old: the git fingerprint does not see the working
  tree.
- **Toolchain** versions can change with no marker file changing.
- A file rewritten with the same size within one timestamp tick of the file
  system is not noticed.

`context refresh` collects every source again, whatever the cache holds, and
caches the new values: run it when a value looks wrong.

Use `{{age .Memory.CollectedAt}}` to show how old a value is.

The cache is also warmed ahead of renders, for `.Clued`, `.Files`, `.Git`,
`.Memory` and `.Build`: by the capture daemon in local mode and by `hook run
--background` in remote mode. Warming only saves time. A render checks freshness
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
| `linkLine link` | An entry of `.Links.Items` on one line: `ticket: ACME-123 Log in with a passkey https://...` |
| `docLine kind doc` | An entry of `.Links.Stories` or `.Links.Plans` on one line after its kind (`"story"`, `"plan"`): `story: 0002-a3f [feat/complete] Log in with a passkey` |
| `default d v` | `v`, or `d` when `v` is empty or zero |
| `age t` | The time since `t`: `<1m`, `5m`, `3h`, `2d`; empty for no time |
| `rfc3339 t` | `t` in UTC, RFC 3339; empty for no time |
| `clock t` | `t` as a time of day in the render's time zone, `15:04`, or `Jan 2 15:04` when it is not the render's day; empty for no time |
| `date t` | The day of `t` in the render's time zone, `Jan 2`; empty for no time |
| `human n` | An integer shortened: `950`, `1.5k`, `200k`, `1M`, `3B` |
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
caller names it: the `prime` hook never reads the repository layer. It is held to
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
BRANCH, LOG, DIFF-STAT, STORIES, PLANS, SESSION, LINKS, CLOUD NOTES (only when
Clued Cloud has notes for the repository), MEMORY and BUILD. `context
prime`, `/clued-prime`, `prime_context` and the `ContextCollected` event
always use the built-in one.

The SessionStart hook renders the template named by the `primeTemplate`
config key (`CLUED_PRIME_TEMPLATE`), default `prime`, from your own directory
or the built-ins. If that template is missing, broken, times out or prints
nothing, the hook prints the built-in report and a line saying why.

`git-brief`, `review-brief`, `verify`, `work`, `peers`, `budget` and
`impact` are starting points. Copy one into your own directory to change
it.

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

`work`, the branch, active stories and plans, what the work is linked to (the
first three stories, three plans, and five tickets and documents), and the
newest handoff or pinned note:

```tmpl
---
description: Branch, active stories and plans, linked stories, plans, tickets and documents, and the newest handoff or pinned note
maxChars: 2500
sources: [git, stories, plans, links, memory]
---
branch: {{if .Git.Branch}}{{.Git.Branch}}{{else if eq .Git.State "fresh"}}(detached HEAD){{else}}unknown{{end}}
{{if .Stories.Items}}stories:
{{range .Stories.Items}}  {{.ID}} {{.Title}}{{if .Status}} [{{.Status}}]{{end}}
{{end}}{{end}}{{if .Plans.Items}}plans:
{{range .Plans.Items}}  {{.ID}} {{.Title}}{{if .Status}} [{{.Status}}]{{end}}
{{end}}{{end}}{{if or .Links.Stories .Links.Plans .Links.Items}}links:
{{range $i, $d := .Links.Stories}}{{if lt $i 3}}  {{docLine "story" $d}}
{{end}}{{end}}{{range $i, $d := .Links.Plans}}{{if lt $i 3}}  {{docLine "plan" $d}}
{{end}}{{end}}{{range $i, $l := .Links.Items}}{{if lt $i 5}}  {{linkLine $l}}
{{end}}{{end}}{{end}}{{$best := ""}}{{$found := false}}{{range .Memory.Items}}{{if or (eq .Kind "memory-handoff") (eq .Kind "memory-pinned")}}{{if or (not $found) (.CreatedAt.After $best.CreatedAt)}}{{$best = .}}{{$found = true}}{{end}}{{end}}{{end}}{{if $found}}note:
{{indent (trunc 800 $best.Text)}}
{{else if eq .Memory.State "fresh"}}note: none
{{end}}
```

`work` assigns with `=` and calls `.CreatedAt.After`, so it cannot be copied
into a repository's directory as it is. It works in your own.

`verify`, each build or test command's last run here and whether the code
changed since. Render it when resuming work and before saying a change
works:

```tmpl
---
description: Each build or test command's last run here and whether code changed since
maxChars: 3000
budget: 8s
sources: [verify]
---
{{if eq .Verify.State "fresh"}}{{if .Verify.Runs}}checks (last {{.Verify.Days}} days, this directory):
{{range .Verify.Runs}}  {{printf "%-7s" .Status}} {{clock .At}}  {{.Command}}{{if .Cd}} (in {{.Cd}}){{end}}{{if and .HasExitCode (ne .ExitCode 0)}} (exit {{.ExitCode}}){{end}}{{if eq .Status "masked"}} — output piped, exit status not its own{{else if eq .Status "unknown"}} — no result captured{{end}}{{if .Stale}} — stale: {{.StaleReason}}{{if .EditedSince}} ({{range $i, $f := .EditedSince}}{{if lt $i 3}}{{if $i}}, {{end}}{{$f}}{{end}}{{end}}{{if gt .EditsSince 3}}, …{{end}}){{end}}{{end}}
{{end}}{{else}}checks: none in the last {{.Verify.Days}} days
{{end}}{{else if .Verify.Sentinel}}checks: {{.Verify.Sentinel}}
{{end -}}
```

It prints, for example:

```
checks (last 7 days, this directory):
  passed  14:02  go test -race ./... (in mind-palace) — stale: 3 files edited since (sources.go, verify.go, render.go)
  failed  13:55  go vet ./... (exit 1)
  masked  12:10  npm run typecheck — output piped, exit status not its own
  unknown Dec 17 12:01  go build ./... — no result captured
```

No runs print `checks: none in the last 7 days`; a disabled or unavailable
source prints its sentinel (`checks: store disabled`). Its budget is 8
seconds, as over a clued server the lookup is several HTTPS round trips.

What it cannot see:

- Runs inside subagents, and runs in other worktrees or other directories
  of the repository (a session is counted only when its working directory is
  the top level or the render directory, and a run only when its leading
  `cd` stays inside the top level).
- A check whose output is piped (`go test ./... | tail`) or that ends in
  `|| true` is `masked`: its exit status is not its own. Run it without the
  pipe to know.
- A command that also runs `git commit` is not seen as a check: its activity
  kind is `commit`.
- Each render reads the newest 300 commands and edits and 500 tool results
  of the last 7 days; with many tool calls an older run's result can be past
  them, and the run shows `unknown`.
- Changes are counted by base name, so two files of the same name count
  once, and a build that writes files git does not ignore makes its own run
  stale.
- The list of checks is built in: `go test|build|vet`, `gofmt -l`,
  `golangci-lint run`; npm, pnpm, yarn and bun `test` and `run` of a script
  whose name holds test, build, typecheck, lint or check; `vitest`, `jest`,
  `tsc` and `eslint`, bare or through `npx`, `pnpx` or `bunx`; `pytest`,
  `python -m pytest`, `tox`, `ruff check`, `mypy`; `cargo
  test|build|check|clippy`; `make` with no target or test, check, build,
  lint or all; `mvn test|verify|package`; `gradle` and `gradlew` test, build
  or check; `rspec` and `bundle exec rspec|rake`.

`review-brief`, the branch against its base: its commits, the files it
changed with their line counts, the stories and plans among them, the
captured sessions that edited those files, the checks, the changed symbols
with callers outside the branch's files (with a clued server's code graph),
the uncommitted files and the pull request. Render it before writing a pull
request description or reviewing a branch:

```tmpl
---
description: "The branch against its base: commits, files, stories and plans, the sessions that wrote it, its checks, the callers it did not touch and its pull request"
maxChars: 8000
budget: 8s
sources: [git, changes, touches, verify, impact, worktree, pr]
---
branch: {{if .Git.Branch}}{{.Git.Branch}}{{else if eq .Git.State "fresh"}}(detached HEAD){{else}}unknown{{end}}{{if eq .Changes.State "fresh"}} → {{.Changes.BaseRef}} (merge base {{.Changes.MergeBase}}{{with clock .Changes.MergeBaseTime}}, {{.}}{{end}}){{else if .Changes.Sentinel}} {{.Changes.Sentinel}}{{end}}
{{if eq .Changes.State "fresh"}}{{$c := .Changes}}{{if $c.Commits}}commits ({{len $c.Commits}}{{if $c.MoreCommits}}+{{end}}):
{{range $i, $m := $c.Commits}}{{if lt $i 20}}  {{$m.SHA}} {{$m.Subject}}
{{end}}{{end}}{{if gt (len $c.Commits) 20}}  …
{{end}}{{else}}commits: none against {{$c.BaseRef}}
{{end}}{{if $c.Files}}files ({{len $c.Files}}{{if $c.MoreFiles}}+{{end}}, +{{$c.Added}} −{{$c.Removed}}):
{{range $i, $f := $c.Files}}{{if lt $i 30}}  {{$f.Path}}{{if $f.OldPath}} ← {{$f.OldPath}}{{end}}  {{if $f.Binary}}binary{{else}}+{{$f.Added}} −{{$f.Removed}}{{end}}
{{end}}{{end}}{{if gt (len $c.Files) 30}}  …
{{end}}{{end}}{{if $c.Stories}}stories: {{range $i, $s := $c.Stories}}{{if $i}}, {{end}}{{$s.ID}} {{$s.Title}}{{if $s.Status}} [{{$s.Status}}]{{end}}{{end}}
{{end}}{{if $c.Plans}}plans: {{range $i, $p := $c.Plans}}{{if $i}}, {{end}}{{$p.ID}} {{$p.Title}}{{if $p.Status}} [{{$p.Status}}]{{end}}{{end}}
{{end}}{{end}}{{if eq .Touches.State "fresh"}}{{if .Touches.Items}}sessions that edited these files:
{{range .Touches.Items}}{{$a := clock .FirstTouch}}{{$b := clock .LastTouch}}{{$n := len .Files}}  {{trunc 8 .SessionID}}  {{$a}}{{if ne $a $b}}–{{if and (gt (len $a) 5) (eq (len $b) 5)}}today {{end}}{{$b}}{{end}}  {{$n}}{{if ge $n 10}}+{{end}} file{{if ne $n 1}}s{{end}}  +{{.LinesAdded}} −{{.LinesRemoved}}
{{end}}{{else if and (eq .Changes.State "fresh") .Changes.Files}}sessions that edited these files: none captured
{{end}}{{end}}{{if eq .Verify.State "fresh"}}{{if .Verify.Runs}}checks:
{{range .Verify.Runs}}  {{printf "%-7s" .Status}} {{clock .At}}  {{.Command}}{{if .Cd}} (in {{.Cd}}){{end}}{{if and .HasExitCode (ne .ExitCode 0)}} (exit {{.ExitCode}}){{end}}{{if eq .Status "masked"}} — output piped, exit status not its own{{else if eq .Status "unknown"}} — no result captured{{end}}{{if .Stale}} — stale: {{.StaleReason}}{{end}}
{{end}}{{else}}checks: none in the last {{.Verify.Days}} days
{{end}}{{end}}{{with .Impact}}{{if eq .State "fresh"}}{{if not .Files}}impact: no code or document changed
{{else}}{{$n := 0}}{{range .Items}}{{if or .Callers .More}}{{$n = inc $n}}{{end}}{{end}}impact: {{if not .Items}}no changed symbol the code graph knows{{else if not $n}}no caller outside the changed files ({{len .Items}} changed symbol{{if ne (len .Items) 1}}s{{end}}){{else}}callers outside the changed files{{end}}
{{with .Note}}  ({{.}})
{{end}}{{if eq .Status "indexing"}}  (the code index is catching up: recent code may be missing)
{{else if eq .Status "empty"}}  (the code graph holds no code for this project yet)
{{end}}{{$i := 0}}{{range .Items}}{{if or .Callers .More}}{{if lt $i 8}}  {{if .Deleted}}deleted {{end}}{{.Kind}} {{.Name}}  {{.Location}}
{{range $j, $c := .Callers}}{{if lt $j 3}}    {{if eq $c.Relation "references"}}ref   {{else if eq $c.Relation "implementations"}}impl  {{else}}caller{{end}}  {{$c.Name}}  {{$c.Location}}
{{end}}{{end}}{{$left := .More}}{{if gt (len .Callers) 3}}{{$left = sub .More (sub 3 (len .Callers))}}{{end}}{{if $left}}    +{{$left}} more
{{end}}{{end}}{{$i = inc $i}}{{end}}{{end}}{{if gt $n 8}}  +{{sub $n 8}} more changed symbol{{if ne (sub $n 8) 1}}s{{end}} with callers outside
{{end}}{{if and $n .Contained}}  {{.Contained}} other changed symbol{{if ne .Contained 1}}s{{end}} with no caller outside
{{end}}{{if .Unindexed}}  not in the code graph: {{range $k, $p := .Unindexed}}{{if lt $k 3}}{{if $k}}, {{end}}{{$p}}{{end}}{{end}}{{if gt (len .Unindexed) 3}} (+{{sub (len .Unindexed) 3}} more){{end}}
{{end}}{{if .MoreFiles}}  (only the first {{.Files}} changed files were checked)
{{end}}{{if .Truncated}}  (cut: the branch changed more symbols than one answer holds)
{{end}}{{end}}{{end}}{{end}}{{if eq .Worktree.State "fresh"}}uncommitted: {{if .Worktree.Clean}}none{{else}}{{len .Worktree.Changed}} file{{if ne (len .Worktree.Changed) 1}}s{{end}}{{end}}
{{end}}{{if eq .PR.State "fresh"}}pr: {{if .PR.Number}}#{{.PR.Number}} {{.PR.Title}}{{if .PR.Draft}} (draft){{end}}{{else}}none{{if .PR.ClosedNumber}} (#{{.PR.ClosedNumber}} {{if eq .PR.ClosedState "MERGED"}}merged{{else}}closed{{end}}: {{.PR.ClosedTitle}}){{end}}{{end}}
{{end -}}
```

It prints, for example:

```
branch: fix/context-report-accuracy → origin/main (merge base 7e0d214, Dec 14 14:58)
commits (2):
  ee4c976 ghprobe: a pull request from another owner's fork never fills pr
  a1b2c3d context: stories the branch touched
files (3, +89 −22):
  collect/ghprobe/ghprobe.go  +88 −21
  b.go ← a.go  +1 −1
  logo.png  binary
stories: 0181-abc Fork pull requests [complete], 0182-def a story the store could not read
plans: 0025-tb2 Implement context report accuracy fixes [complete]
sessions that edited these files:
  398e2f1b  09:55–11:40  10+ files  +590 −140
  aaaabbbb  Dec 14 16:00–today 08:10  1 file  +1 −1
checks:
  passed  11:31  go test -race ./...
impact: callers outside the changed files
  method Activities  session/memsession/memsession.go:1014-1046
    caller  query.(*Service).Verification  session/query/verify.go:111
    ref     query.activitiesOf  session/query/activities.go:84
    impl    fake.Store  session/fake/fake.go:12
    +3 more
  function runDir  session/query/verify.go:266-289
    caller  main.run  cmd/main.go:160
  1 other changed symbol with no caller outside
  not in the code graph: docs/context-templates.md
uncommitted: 2 files
pr: #87 Context report accuracy
```

- At most 20 commits and 30 files are printed, then `…`. The headers count
  every one the source kept: `commits (50+)` and `files (100+, …)` mean
  there are more than the 50 commits or 100 files `.Changes` keeps. The
  line totals always count every changed file.
- A rename is `new ← old`; a binary file prints `binary` instead of line
  counts.
- A story or plan with no `[status]` is one whose status could not be read;
  `[deleted]` is one the branch removed.
- Each session is its id's first 8 characters, its first and last edit of
  the branch's files (`today` marks the end of a span that began on another
  day), how many of those files it edited (`10+`: `.Touches` keeps ten per
  session) and the lines its edits of them added and removed. Sessions in
  other worktrees and clones of the same `origin` count.
- `checks` is the `verify` report's list, with the same limits, without
  the names of the files edited since a run (render `verify` for those).
- `impact` is the `impact` report's answer, shorter: at most 8 changed
  symbols with callers outside the branch's files, 3 callers each (`caller`,
  `ref` for a reference, `impl` for an implementation), then `+N more` for
  the callers and the symbols left out; the count of the other changed
  symbols, with no caller outside; at most 3 paths not in the code graph.
  A line in parentheses says the answer reads another view (the graph did
  not know the session), that the index is catching up or empty, or that
  the branch changed more files or symbols than one answer holds. Changed
  symbols with no caller outside print one line, `impact: no caller outside
  the changed files (N changed symbols)`. A symbol the branch deleted is
  marked `deleted`, at its place on the default branch, as in `impact`.
  Render `impact` for every symbol and for how many of their callers are
  inside the change.
- Each block is printed only when its source is fresh. An unavailable
  source is named in the footer; a disabled one (no session store, `pr` on
  a detached HEAD or without a GitHub remote, `impact` in local mode, on a
  server without the code graph, Clued Cloud's included until it serves
  `graph/impact`, or with no base) drops its block silently. On
  a detached HEAD or with no base the branch line ends in
  `[FALLBACK: BRANCH]` and no commits, files, stories or plans are printed;
  `commits: none against <base>` is a branch with nothing of its own yet.
- Its budget is 8 seconds, as `touches` and `verify` are store lookups and
  `impact` one code graph call; a slower graph is named in the footer as
  unavailable. Its cap is 8000 characters: a brief the size of a real one
  on this repository (about 4300 without `impact`) with a full impact
  block (about 3400) fits; a longer one loses its last lines, the
  uncommitted and pull request lines first.

### `peers`

The other agents working in this repository now, what they edited, and
which of those files this worktree changed too. Render it before editing
files another agent may hold, or when several sessions or subagents work
on one repository:

```tmpl
---
description: Which other agents work in this repository now, what they edited, and which of those files this worktree changed too
maxChars: 2000
budget: 8s
sources: [peers]
---
{{with .Peers}}{{if eq .State "fresh"}}{{if .Items}}other agents in this repository (active in the last {{.Within}} minutes){{if .SelfUnknown}} (current session unknown){{end}}:
{{range .Items}}  {{default "active" .LiveState}}  {{trunc 8 .SessionID}}{{with .Agent}}{{if ne . "claude-code"}} [{{.}}]{{end}}{{end}}{{if .AgentID}}/{{trunc 8 .AgentID}}{{with .AgentType}} {{.}}{{end}}{{end}}  {{.Dir}}{{if and (not .AgentID) .StartedOn}} (started on {{.StartedOn}}){{end}}  last seen {{age .LastSeen}} ago{{with .Host}}, host {{.}}{{end}}
{{if .Files}}{{$f := .Files}}{{if gt (len $f) 5}}{{$f = slice $f 0 5}}{{end}}    edited: {{join $f ", "}}{{if gt .Edited (len $f)}} (+{{sub .Edited (len $f)}}){{end}}
{{end}}{{with .Overlap}}    also changed here: {{join . ", "}}
{{end}}{{end}}{{else if .Note}}other agents: unavailable ({{.Note}})
{{else}}other agents: none active in the last {{.Within}} minutes
{{end}}{{else if .Sentinel}}peers: {{.Sentinel}}
{{end}}{{end -}}
```

It prints, for example:

```
other agents in this repository (active in the last 30 minutes):
  working  398e2f1b/ab12cd34 general-purpose  ~/clued  last seen 2m ago
    edited: collect/ctxsource/touches.go, session/query/touches.go, a.go, b.go, c.go (+2)
    also changed here: session/query/touches.go
  waiting  77c0d1e2  ~/clued (started on main)  last seen 12m ago, host dev
```

- A peer is a session of the repository's git `origin` remote, in any
  worktree or clone and on any machine of the account, that is `working`
  or `waiting` and was seen in the last 30 minutes, or a subagent of one
  of them. A main thread is listed when it wrote or edited a file in those
  30 minutes or its session is working; a subagent when it wrote or edited
  one. Reads, searches and listings never count. The lookup reads at most
  20 sessions and their newest 500 file events.
- Each peer is its session id's first 8 characters, `[codex]` when
  another agent than Claude Code recorded the session, `/` and its agent
  id's for a subagent (with its type), its directory, the branch its
  session started on (for a main thread), when it was last seen and its
  host when that is not this machine. `edited` lists 5 of its files,
  newest first, and counts the others; `also changed here` is those of
  its files that the current session's main thread also edited in the
  window, or that `git status` reports changed in this worktree.
- Two paths name the same file when they are equal or one ends in `/`
  and the other, compared without case, so a file pairs with the same
  file in another worktree or clone.
- The current session is the one the render was given (`--session`,
  `--var session=`, `vars.session` of `render_context`,
  `CLAUDE_SESSION_ID`, or the hook's input for the `prime` hook), else the
  newest captured session whose working directory or project path is
  exactly the render directory. Its main thread is left out and its
  subagents are listed. Without one the header ends in `(current session
  unknown)` and the current session's own main thread can be listed.
- Subagents are told apart by the `agent_id` the session store returns
  with each file event. The local store returns it, and so does a clued
  server of the release that brought this report; Clued Cloud does not
  yet. Without it a subagent's edits are its session's main thread's: the
  current session's subagents are not listed (their edits count as the
  current session's own), and another session's are folded into its main
  thread.
- Whatever another agent recorded (ids, paths, directories, branch, host,
  agent type, live state) is escaped before the template sees it:
  control and format characters, line and paragraph separators and
  invisible code points as `\n`, `\r`, `\t` or `\u{XXXX}`, invalid
  UTF-8 as U+FFFD; ids and short names are cut to 64 bytes and paths to
  200, ending in `…`.
- No peer prints `other agents: none active in the last 30 minutes`;
  outside a repository or without an `origin` remote there are none
  either. Without a session store it prints `peers: store disabled`; a
  clued server that cannot list agent events prints `other agents:
  unavailable (the server has no agent events)`, from `.Peers.Note`.
- It is collected on every render, never cached or warmed. Its budget is 8
  seconds: over a clued server it is two or three store calls.
- It assigns with `=`, so it cannot be copied into a repository's
  directory as it is. It works in your own.

The `peer-guard` listener of `hook run` warns an agent from the same lookup before it
edits a file a peer edited (see the README's
[Hooks served by the binary](plugin.md#hooks-served-by-the-binary)).

### `budget`

How full the context window is, the five-hour and seven-day usage limits,
and what this session and today cost. Render it before starting a large
task or a long series of subagents:

```tmpl
---
description: How full the context window is, the five-hour and seven-day usage limits, and what this session and today cost
maxChars: 800
budget: 8s
sources: [budget]
---
{{with .Budget}}{{if eq .State "fresh"}}{{$sampled := and .HasContext (ne .ContextFrom "transcript")}}budget{{if .Model}} ({{.Model}}{{if $sampled}}, sampled {{age .ContextAt}} ago{{end}}){{else if $sampled}} (sampled {{age .ContextAt}} ago){{end}}:
{{if .HasContext}}  context   {{if .ContextSize}}{{.ContextPct}}% of {{human .ContextSize}}{{else}}{{human .ContextTokens}} tokens{{end}}{{if eq .ContextFrom "transcript"}} (from the transcript){{end}}
{{end}}{{if or .FiveHour .SevenDay}}  limits    {{with .FiveHour}}5h {{.UsedPct}}%{{with clock .ResetsAt}} (resets {{.}}){{end}}{{end}}{{if and .FiveHour .SevenDay}} · {{end}}{{with .SevenDay}}7d {{.UsedPct}}%{{with date .ResetsAt}} (resets {{.}}){{end}}{{end}}
{{else if not .HasContext}}  limits    no status-line samples (statusLine off, or a client without one)
{{else if eq .ContextFrom "transcript"}}  limits    5h and 7d unknown (no status-line sample in the last 6h)
{{end}}  cost      {{if .HasSessionCost}}this session {{if eq .SessionCostFrom "usage"}}~${{printf "%.2f" .SessionCostUSD}} (estimated){{else}}${{printf "%.2f" .SessionCostUSD}}{{end}} · {{end}}today {{if .TodayTokens}}~${{printf "%.2f" .TodayCostUSD}} (estimated{{with len .Unpriced}}, {{.}} unpriced model{{if ne . 1}}s{{end}}{{end}}){{else}}none captured{{end}}
{{else if .Sentinel}}budget: {{.Sentinel}}
{{end}}{{end -}}
```

With a status-line sample of the session it prints, for example:

```
budget (claude-opus-5-5, sampled 2m ago):
  context   37% of 1M
  limits    5h 12% (resets 15:00) · 7d 40% (resets Dec 22)
  cost      this session $164.03 · today ~$212.40 (estimated)
```

In a client without a status line, such as the VSCode extension, the
context and the session's cost come from the transcript and the usage:

```
budget (claude-opus-5-5):
  context   41% of 1M (from the transcript)
  limits    5h 12% (resets 15:00) · 7d 40% (resets Dec 22)
  cost      this session ~$3.20 (estimated) · today ~$212.40 (estimated)
```

With no sample at all:

```
budget:
  limits    no status-line samples (statusLine off, or a client without one)
  cost      today ~$12.50 (estimated, 1 unpriced model)
```

- The status-line samples are the `LimitsSampled` events `hook status`
  records. It runs only as Claude Code's status line, which
  `register-hooks` installs when the config sets `statusLine: true`
  ([README](session-capture.md#configuration)). The VSCode extension runs no
  status-line command, so its sessions have none.
- **Context.** From the session's newest status-line sample, unless the
  transcript's newest main-thread request (its input, cache and output
  tokens) is newer: then from that, marked `(from the transcript)`. The
  window's size then comes from the account's newest sample of the same
  model within 7 days, else 1M for a model tagged `[1m]`; without either
  the line prints tokens only (`412k tokens`).
- **Limits.** Only from status-line samples: the account's newest of the
  last 6 hours that has each window, from any session and machine. A
  window whose reset time has passed is skipped. Claude Code reports the
  limits for Pro and Max accounts only. With the context from the
  transcript and no such sample, the line says `5h and 7d unknown (no
  status-line sample in the last 6h)`; with a sample of the session but no
  limits in it, there is no limits line.
- **Cost.** This session's is Claude Code's own from its sample, else
  estimated from its captured usage (`~$`, `(estimated)`). Today's is
  estimated over every captured message of the account on every machine.
  Usage is kept by UTC day, so "today" starts at the UTC day holding local
  midnight and can include up to the time zone's offset more. A model the
  price table does not know counts no cost and is counted as `unpriced`.
- `sampled 2m ago` is the age of the session's sample; it is not printed
  when the context comes from the transcript.
- The current session is found as for `peers`; without one the report
  has the account's limits and today's cost only.
- It is collected on every render, never cached or warmed. Its budget is 8
  seconds, for up to six store calls.

### `impact`

The symbols the branch changed against its base, committed or not, and the
callers they have outside the changed files, from the clued server's code
graph. Render it before changing a function's signature or behaviour, and
before review, to see who depends on what changed:

```tmpl
---
description: The symbols the branch changed and their callers outside the changed files, from the clued server's code graph
maxChars: 3000
budget: 10s
sources: [impact]
---
{{with .Impact}}{{if eq .State "fresh"}}{{if not .Files}}impact: no code or document changed against {{.Base}}
{{else}}changed symbols with callers outside the branch's files (base {{.Base}}):
{{with .Note}}  ({{.}})
{{end}}{{if eq .Status "indexing"}}  (the code index is catching up: recent code may be missing)
{{else if eq .Status "empty"}}  (the code graph holds no code for this project yet)
{{end}}{{range .Items}}{{if or .Callers .More}}  {{if .Deleted}}deleted {{end}}{{.Kind}} {{.Name}}  {{.Location}}{{if .InChanged}}  (in changed files: {{.InChanged}}){{end}}
{{range .Callers}}    {{if eq .Relation "references"}}ref   {{else if eq .Relation "implementations"}}impl  {{else}}caller{{end}}  {{.Name}}  {{.Location}}
{{end}}{{if .More}}    … {{.More}} more
{{end}}{{end}}{{end}}{{if not .Items}}  none: the changes touch no symbol the code graph knows
{{else if eq .Contained (len .Items)}}  none: no changed symbol has a caller outside the changed files ({{.Contained}} changed)
{{else if .Contained}}  {{.Contained}} other changed symbol{{if ne .Contained 1}}s{{end}} with no caller outside the changed files
{{end}}{{if .Unindexed}}not in the code graph: {{range $i, $p := .Unindexed}}{{if lt $i 10}}{{if $i}}, {{end}}{{$p}}{{end}}{{end}}{{if gt (len .Unindexed) 10}} (+{{sub (len .Unindexed) 10}} more){{end}}
{{end}}{{if .MoreFiles}}(only the first {{.Files}} changed files were checked)
{{end}}{{if .Truncated}}(cut: the branch changed more symbols than one answer holds)
{{end}}{{end}}{{else if .Sentinel}}impact: {{.Sentinel}}
{{end}}{{end -}}
```

It prints, for example:

```
changed symbols with callers outside the branch's files (base origin/main):
  method Activities  session/memsession/memsession.go:1014-1046
    caller  query.(*Service).Verification  session/query/verify.go:111
    ref     query.activitiesOf  session/query/activities.go:84
    impl    fake.Store  session/fake/fake.go:12
    … 3 more
  function runDir  session/query/verify.go:266-289  (in changed files: 1)
    caller  main.run  cmd/main.go:160
  1 other changed symbol with no caller outside the changed files
not in the code graph: docs/context-templates.md
```

and, for a function the branch deleted that unchanged files still call:

```
changed symbols with callers outside the branch's files (base origin/main):
  deleted function Alloc  pkg/alloc.go:3-5  (in changed files: 1)
    caller  main.run  cmd/main.go:12
    … 1 more
```

- It needs remote mode and a clued server that serves the code graph and
  its `graph/impact` route ([code-graph.md](code-graph.md#the-impact-report),
  [PROTOCOL.md](../PROTOCOL.md) section 7.14). In local mode it prints
  `impact: needs a clued server with the code graph`; against a server
  without the route, Clued Cloud's included until it serves it, `impact:
  code graph not available`. On a detached HEAD, without a default branch
  or without common history with it, `impact: no base branch to compare
  with`. A graph that fails prints `impact: code graph unavailable
  (<cause>)` (`unreachable`, `unauthorized`, `graph down`, …) and is named
  in the footer. A branch with no changed code or Markdown file prints
  `impact: no code or document changed against origin/main`.
- **The change.** One `git diff -U0 -M` of the working tree against the
  merge base of HEAD with the default branch (`origin/<default>`, else the
  local branch, as `.Changes`): the branch's commits and the uncommitted
  edits of tracked files. Untracked files are not in it. Only code files
  (a language the parser knows) and Markdown count, binary files never;
  at most 100 files (then `(only the first 100 changed files were
  checked)`), each with at most 50 changed line ranges (past that, the
  closest ranges are merged).
- **The view.** The graph is asked for the current session's view (its
  worktree's synced edits over the branch), the session found as for
  `peers`. When the graph does not know the session (code sync is off for
  the worktree), it reads the branch as pushed and says so in a
  parenthesised line.
- **Symbols.** A changed symbol is one whose own lines (without its
  children's) meet a changed range. Each lists at most 5 callers outside
  the changed files (`caller`, `ref` for a reference, `impl` for an
  implementation) and counts the others (`… 3 more`); callers inside the
  changed files are only counted (`in changed files`). Symbols come
  exported first, then by their callers outside, most first. Those with no
  caller outside are counted in one line.
- **Deleted symbols.** A symbol of the default branch that no changed file
  holds any more is listed with `deleted`, at its place on the default
  branch (a renamed file's old path), with the callers in unchanged files
  that still call it. As the graph's base is the default branch as pushed,
  which may have moved past the merge base, the report keeps a deleted
  symbol only when its name is on a line the diff removed from that file.
- `not in the code graph` names changed paths the view has no file for
  (Markdown, a language the graph does not parse, code not indexed yet),
  10 at most. A parenthesised line says when the index is catching up or
  holds no code for the project yet.
- **Caps.** The route reads at most 200 changed and deleted symbols
  (exported first) and 20,000 edges (with the caller files checked for a
  deleted symbol) in one request; the answer is cut to
  6,000 tokens. Past any of these the report ends in `(cut: the branch
  changed more symbols than one answer holds)`.
- It is cached for 60 seconds under the git fingerprint, so an
  uncommitted edit can take up to a minute to show, and it is not warmed.
  Its budget is 10 seconds, for one diff and one graph call.

`review-brief` prints a shorter form of the same answer; the `code_impact`
MCP tool returns it as JSON, with its own `base` and `paths`
([code-graph.md](code-graph.md#the-agent-tools)).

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
