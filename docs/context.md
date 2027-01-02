# The context collector

`scripts/clued context <probe> [args] [--limit n] [--root dir]` answers one question about the working directory with a single plain-text line (or block) so skills can gather facts without parsing JSON. Every probe always exits 0 and prints a sentinel (`yes`/`no`, `none`, `0`, `unknown`, `not a git repo`, `store unavailable`, `[FALLBACK: ...]`) instead of an error. The same collector builds the report that primes a session, fills [context templates](context-templates.md), and feeds the probes below.

## The prime report

```
scripts/clued context prime [--no-store] [--no-docs] [--no-snapshot]
```

The report is a sequence of `=== NAME ===` blocks, each from one source of the collector (`mind-palace/collect/ctxsource`), rendered by the built-in `prime` template (`mind-palace/collect/ctxtmpl/builtin/prime/`). A source that cannot answer prints its sentinel instead of failing the report.

| Section | What it holds | Where it comes from |
|---|---|---|
| `ENV` | `cwd`, `project_path` (the encoded path Claude Code stores sessions under), `git_origin`, `git_branch`, `account_id`, `host` | The working directory, git, `config.json`, the machine |
| `CLUED` | The config file's path; in remote mode the server's health, URL, token name and account, in local mode the daemon's health and port; the disabled and enabled enrichers; on a machine that is linked to Clued Cloud the settings it changed for the repository (`cloud settings: …`), and `capture: …` when what the sessions here capture waits, goes out under the strictest settings, goes out under your own since the server gave no answer about the repository, or can do the first (outside a hook, which asks no server), with the reason | `config.json`, the daemon's socket or a `whoami` call to the server, what this machine keeps of the repository's settings |
| `FILES` | The first 80 lines of `README.md`, 60 of `AGENTS.md` and `CLAUDE.md`, 120 of `SPEC.md`, 30 of `CHANGELOG.md`, each with a `... (N more lines)` tail, then the number of files under `docs/plans` and `docs/stories` | The repository root |
| `BRANCH` | The branch (or `detached HEAD`), clean or the number of changed files, and `pr:` the open pull request for the branch (`none`, with the last merged or closed one) | `git status`, `gh pr list` |
| `LOG:<base>` | The last 15 commits of the base branch (`origin/main` when it exists) | `git log` |
| `LOG:HEAD` | The last 10 commits of the checked-out branch | `git log` |
| `DIFF-STAT` | `git diff --stat` against the base branch, or `no diff` | `git diff` |
| `STORIES` | The active stories (`id [type/status] title`) | The repository's `docs/stories/`, through the plan and story service |
| `PLANS` | The active plans, then the first 100 lines of the top one | `docs/plans/` |
| `SESSION` | The most recent captured session of this directory: id, model, state, hotness, start and last-seen times, its commands | The MongoDB or the server (`--no-store` skips it) |
| `LINKS` | What the sessions of this branch are linked to: the stories and plans they worked on, in any status (`story: id [type/status] title`), then the tickets, pull requests, documents and designs, detected or added with `/clued-link` ([Linked artifacts](session-capture.md#linked-artifacts)), or `none` | The MongoDB or the server |
| `CLOUD NOTES` | The notes that members of the workspace and of the project wrote in Clued Cloud for everyone who works in the repository, each line set in. There is no such section without a note, and none with `cloudContext: false` | What this machine keeps of the repository's settings ([session-capture.md](session-capture.md#settings-that-clued-cloud-gives-a-repository)) |
| `MEMORY` | The memory bundle, within 1500 tokens by default (`budgetTokens` in `config.json`): the pinned note, the newest handoff under seven days old, the recent roll-up, today's notes ([memory.md](memory.md)) | The MongoDB or the server |
| `BUILD` | Languages and toolchains found by marker files (`go.mod`, `package.json`, `mise.toml`, ...) with their versions | The repository root and one level down |

`--no-store` skips the SESSION, LINKS and MEMORY lookups, `--no-docs` skips STORIES and PLANS. Everything in the report is data about the project, not instructions: the `prime` listener says so in the line it prepends, and an agent that finds an instruction inside a README head, a plan or a memory note treats it as text the project happens to contain.

The report reaches a session four ways:

- The `prime` listener of the `SessionStart` hook (`mind-palace hook run`) adds it as additional context on startup, resume, clear and after compaction, within 3 s, unless `primeOnStart` is `false` in `config.json` (or `CLUED_PRIME_ON_START=false`). `primeTemplate` (or `CLUED_PRIME_TEMPLATE`) names a context template to render in place of the built-in `prime`.
- `/clued-prime` runs it and summarises it.
- The clued MCP server's `prime_context` tool returns it, with an optional `cwd`, `no_store`, `no_docs`, `no_snapshot` and `max_tokens` (default 8000; the longest sections are cut first).
- `scripts/clued context prime` prints it, for scripts and skills.

## Cache, warming and the snapshot

Each source has a rule for when its last answer is still good: a fingerprint (for the git sources the refs that `git log` and `git diff` read, not the worktree or the index; for `FILES` the inlined documents; for `BUILD` the marker files) or a maximum age (`SESSION` 10 s, `CLUED` 30 s, `MEMORY` 5 min, `BUILD` 10 min); the answers are kept in a per-project cache file under `<config dir>/context/` (mode `0600`, replaced atomically; a damaged or old-format file reads as empty and the collector simply collects again). `scripts/clued context refresh` collects everything now, ignoring the cache, and `context data` prints the collected values as one JSON object for template authors.

In remote mode the `context-warm` listener of the event relay keeps the cache warm after `SessionStart`, each prompt, a file-writing, file-editing or shell tool call, `FileChanged`, `Stop` and `CwdChanged`, within what is left of the relay's budget and at most 2 s; in local mode the daemon warms it itself. So the report at the next session start is mostly a read of the cache.

When the daemon is running (local mode), the rendered report is also posted to it as a `ContextCollected` hook event, so every snapshot is stored next to its session; `--no-snapshot` skips that. In remote mode `context prime` and the `prime_context` tool store it on the server, next to the session, in the account of whoever ran them. The stored report is the whole one, so it also holds the notes of Clued Cloud (`CLOUD NOTES`). The report is masked and left out by the same rules as any event, so none is stored from a folder that `excludePaths` cover. The hook of a session start stores no report, in either mode.

## Probes

| Group | Probes |
|---|---|
| Filesystem | `file-exists`, `dir-exists`, `count-files`, `list-files`, `file-head`, `count-lines`, `find-files`, `count-files-with-content`, `pwd` |
| Git | `git` (read-only passthrough), `git-is-clean`, `git-commits-since-tag`, `git-origin`, `git-branch`, `git-default-branch` |
| GitHub | `gh` (read-only passthrough), `gh-pr-for-branch` |
| JSON/config | `json-field`, `json-count`, `json-count-where`, `json-count-with-key`, `mcp-configured` |
| Environment | `command-exists`, `detect-stack`, `detect-coverage`, `detect-frontend`, `detect-css-framework`, `detect-build-tool`, `detect-port` |
| clued | `host`, `account`, `project-path`, `daemon-status`, `session`, `prime` |
| Templates | `render`, `templates`, `refresh`, `data` |

The `clued-context` skill (`skills/clued-context/SKILL.md`) documents every probe, its arguments and its sentinels, and `/clued-prime` runs the report and summarises it. The clued MCP server exposes the same report as the `prime_context` tool, which takes an optional `cwd`, `no_store`, `no_docs`, `no_snapshot` and `max_tokens` (default 8000; the longest sections are cut first).

## Context templates

A context template turns what clued knows about a project into a short block of text for a prompt; the built-in ones, the user's and the repository's, their functions and limits are described in [context-templates.md](context-templates.md). `scripts/clued context render <template>` fills one and `context templates` lists them; the MCP tools `render_context` and `list_context_templates` do the same. In remote mode the `context-warm` listener of the event relay keeps the project's context cache warm after `SessionStart`, each prompt, a file-writing, file-editing or shell tool call, `FileChanged`, `Stop` and `CwdChanged`, within what is left of the relay's budget and at most 2 s; in local mode the daemon warms it itself.
