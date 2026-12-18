---
id: 0013-r1f
title: Context templates over a fresh context snapshot
type: dsgn
status: complete
priority: "3"
created: "2026-12-15T19:06:43.628Z"
updated: "2026-12-18T04:37:29.498Z"
completed: "2026-12-18T04:37:29.498Z"
tags:
  - context
  - templates
  - prime
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
sessions:
  - 21681597-40e7-5be6-97ba-c17e552bd882
---

# Context templates over a fresh context snapshot

## Summary

**Goal:** Hooks and skills render a small, task-specific block of context into an LLM prompt by naming a template, read from a background-collected snapshot that is checked for freshness before every render.

**Problem:** Callers today choose between the whole prime report (12 sections, up to 8000 characters), which floods a prompt with what the task does not need, and a run of single `clued context <probe>` calls, each its own process, with every skill reinventing the formatting. Wrong context is worse than none: the model acts on an old branch, a finished plan or a merged PR with confidence.

**Approach:** One data model of all collected context, kept warm in a per-project snapshot by the daemon (local mode) and `hook relay` (remote mode). Every source records a fingerprint or a maximum age; `render` checks the sources a template uses, recollects what changed, and never exposes a value that is neither confirmed nor within its source's maximum age. Templates are Go `text/template` files, built in or added by the user or the repository; today's prime report becomes the built-in `prime` template.

---

# Part 1 — Design

## Current State

Collecting and formatting are fused. Each section function in `collect/prime/prime.go` (`branch()`, `plans()`, `SessionBody()`, …) builds its text as it reads, and `collect.Section` holds only the finished string, so the typed values (`SessionSnapshot`, `MemoryNote`, `DocSummary`, commits) are lost. The report reaches the model through `hook prime` (SessionStart, 3 s budget, capped at 8000 characters by `collect.Report.Capped`), `/clued-prime`, the `prime_context` MCP tool and the `ContextCollected` snapshot event.

In local mode a daemon receives every hook event except `SessionStart`, which `hooks/session-start` uses to launch it. In remote mode there is no resident process: `hooks/event-relay` runs `mind-palace hook relay` per event, async, and it exits (`hooks/session-start`). A Claude Code cloud container without a server runs neither, so nothing warms a snapshot there and every render is cold.

Today's probes hide failure: `ghprobe.PRForBranch` answers `none` when `gh` fails, and `gitprobe.DiffStat` answers an empty string on any git error. The SESSION section is the most recent captured session of the directory, not the caller's, and the memory bundle is per project.

The repository already templates with `text/template` in two places: `session/digest/digest.go` and `session/memory/layers.go` embed built-in templates and let a `TemplateDir` override them by name; `render/render.go` adds a shared FuncMap and `missingkey=zero`.

## Decisions

- **Approach A: a snapshot validated on read** — Background collection makes rendering fast; checking each used source's fingerprint or age on every render makes it correct, including after changes made outside Claude Code (a terminal checkout, an editor save, another session's commit, a merged PR).
- **An unavailable source exposes no data** — A source that cannot be refreshed within the budget has empty fields and state `unavailable`, and `render` appends a footer naming it unless the template declares it handles that. No template can print a value known to be stale or past its maximum age, even one that never checks the state. Within a maximum age a change elsewhere can go unseen; `CollectedAt` lets a template show the age.
- **The snapshot stays on the machine** — It describes one working tree. One 0600 JSON file per project under `<config dir>/context/`, written atomically, keeps reads lock-free and fast and sends nothing new to the server.
- **Warm from where clued already runs per event** — The daemon (local) and `hook relay` (remote, async) already see every event, so warming adds no resident process to remote mode and no synchronous step to any hook. Correctness never depends on warming.
- **Templates are Go text/template; a repository adds templates but replaces none** — Matches the digest and memory templates and `render/render.go`; per-repository templates let a team share task templates without a clued release. Only the user layer replaces a built-in, so cloning a repository cannot silently change what the model sees at session start (decided by Robbie, 2026-12-15). Functions are pure formatters, because a repository's templates run on every machine that checks it out.
- **The PR, plans and stories are asked for on every render that uses them** — They are never served from the snapshot: a merged PR or a finished plan is the error that matters most (decided by Robbie, 2026-12-15). Only the session, memory and health keep a maximum age.
- **The prime report becomes the built-in `prime` template with the same output** — Byte for byte on the success and sentinel paths. Timeouts may differ for the better: today a slow `gh` loses the whole BRANCH section, with separate sources only the PR line is lost. One deliberate change: when `gh` fails the line says `pr: unavailable`, where today it says `pr: none` and so claims there is no PR. `hook prime`, `/clued-prime`, `prime_context` and the `ContextCollected` event otherwise keep their output; a new `primeTemplate` config key makes the session-start context itself a choice of template.
- **Leave the digest and memory templates alone** — They template model prompts and roll-ups over their own fixed structs, not collected context. Sharing their ~10-line embedded-or-override loader is a separate cleanup.

### Rejected alternatives

- **B. Hooks mark sources dirty, render recollects them** — Blind to every change made outside Claude Code, which is the error that matters most here. Its hook triggers survive as the warming mechanism of A.
- **C. A file watcher in a resident process** — Needs a resident process remote mode does not have, cannot see GitHub or server state, and runs into inotify watch limits.
- **D. Collect on every render, no snapshot** — Always fresh but takes seconds with `gh` and a remote store; the background collection was asked for.

## Design

### Data model

A new package (working name `collect/ctxdata`) defines the template root (`.`), one field per source:

| Field | Holds | From today's section |
|---|---|---|
| `.Env` | cwd, project path, git origin, account id, host | ENV |
| `.Clued` | config path, daemon or server health, enrichers | CLUED |
| `.Files` | key documents (README, SPEC, CHANGELOG, AGENTS, CLAUDE): name, head lines, line count | FILES |
| `.Worktree` | clean, changed files (the file list is new) | BRANCH |
| `.Git` | branch, default branch, origin, base and HEAD logs (sha, subject, author, time), committed diff stat against the base branch (author and time are new) | BRANCH, LOG:*, DIFF-STAT |
| `.PR` | open PR for the branch: number, title, url, state (url and state are new) | BRANCH `pr:` |
| `.Stories`, `.Plans` | active stories and plans (`DocSummary`), the in-progress plan's content | STORIES, PLANS |
| `.Session` | the most recent captured session of the directory, as today (`SessionSnapshot`) | SESSION |
| `.Memory` | the memory bundle (`MemoryNote` list) | MEMORY |
| `.Build` | build tool and toolchain versions | BUILD |
| `.Vars` | the caller's `--var key=value` pairs | (new) |

`.Worktree` is separate from `.Git` because the two have different freshness rules. The list sources (`.Stories`, `.Plans`, `.Memory`, `.Files`) hold their entries in `.Items`, because a Go template cannot both range over a value and read its state.

Every source field carries `State` (`fresh`, `unavailable`, `disabled`), `CollectedAt` and `Error`. When a source is unavailable its data fields are empty.

- `fresh`: collected, including "there is none" (no open PR).
- `unavailable`: collection failed this time. Listed in the footer.
- `disabled`: the source cannot work here (`gh` missing or logged out, not a git repository) or the caller switched it off (`--no-store`, `--no-docs`). Not listed in the footer.

The collectors therefore need variants of the probes that return errors; the plain-text probes stay as they are on top of them.

### Sources and freshness

A source is registered once with a name matching its field, a collect function (built from today's probes and the `SessionSource`, `MemorySource` and `DocSource` ports, returning typed data), and a freshness rule: a fingerprint function or a maximum age. The renderer and templates see only the registry, so a new source plugs in without touching them.

| Source | Rule (defaults; maximum ages configurable) |
|---|---|
| `git` refs and logs | fingerprint: `HEAD`, the ref it names, the base branch ref and `refs/remotes/origin/HEAD` (loose files or `packed-refs`), and the git config (origin); worktree-aware. Covers the logs and the committed diff stat |
| `worktree` | always recollected on render: no cheap fingerprint covers unstaged edits. Run with `GIT_OPTIONAL_LOCKS=0` |
| `files` | mtime and size of each key document |
| `build` | mtime and size of the marker files the build probe reads, and a maximum age of 10 min (toolchain versions change without them) |
| `plans`, `stories` | always asked on render |
| `env` | always (cheap) |
| `clued` | config file mtime, and a maximum age of 30 s (health) |
| `pr` | always asked on render |
| `session` | maximum age 10 s; keyed by server and account; not warmed (it would cost a store query per event) |
| `memory` | maximum age 5 min, per project; the server, the account, the compact bundle (after a compaction) and the token budget are part of the key; invalidated after `remember` and the PreCompact/SessionEnd memory runs |

### Snapshot

One JSON file per project root: `<config dir>/context/<first 16 hex of sha256(root)>.json`, mode 0600 in a 0700 directory. Per source: data, state, fingerprint, `collectedAt`; plus a schema version (a mismatch is ignored and rebuilt). Written by temp file and rename, so readers take no lock. Writers take a per-project lock file (the `session/catchup` pattern, stale after a timeout); a writer that cannot get it skips, because the holder is already refreshing.

### Keeping the snapshot warm

A refresh is the same operation as the check in `render`: compare fingerprints and ages, recollect what changed, write the snapshot. Sources that are always asked are not in the snapshot and are not warmed.

- **Local mode:** in the daemon when it starts and on `UserPromptSubmit`, `PostToolUse`, `CwdChanged`, `FileChanged` and `Stop` for the event's cwd, debounced per project (one in flight, at least 2 s apart), and on a 60 s timer for projects with a live session.
- **Remote mode:** last in `hook relay` for the same events, under a time budget, as `session/codesync` runs there today. The relay is async, so no hook waits.

Warming only makes renders faster; `render` checks freshness itself.

### Templates

- **Syntax:** Go `text/template` with the `render/render.go` FuncMap (which has `join`) plus `head n`, `trunc n`, `default`, `age`, and `missingkey=zero`. No function runs a command, reads a file or uses the network.
- **File:** `<name>.tmpl` with optional YAML front matter: `description`, `maxChars`, `budget`, `vars` (declared, with defaults), `sources` (overrides detection), `handlesUnavailable`.
- **Lookup, first wins by name:** user `<config dir>/context-templates/`, then built-in (embedded), then repository `<repo>/.clued/context-templates/`. A repository template whose name is taken is ignored, and `context templates` says so.
- **Used sources** are found by walking the parse tree for root fields (`.Git…`, `$.Plans…`); when the walk cannot tell (the root passed to a function or a nested template) every source counts as used. A source this binary does not know (a template written for a newer clued) counts as unavailable. Only used sources are checked and recollected.
- **Sections:** `{{section "NAME"}}` starts a section, printed as `=== NAME ===`. Sections are tracked by the renderer, not found by searching the output, because a README or plan body can contain such a line.
- **Size cap:** output over `maxChars` with sections is trimmed like `collect.Report.Capped` (longest section halved first); other output is cut at a line break with the trimmed marker. The unavailable footer is never trimmed.
- **Built-ins:** `prime`, plus starter templates for common tasks.

Example:

```
---
description: Branch, changes and active story for a commit message
maxChars: 1500
sources: [git, worktree, stories]
---
Branch: {{.Git.Branch}} ({{if .Worktree.Clean}}clean{{else}}{{len .Worktree.Changed}} changed{{end}})
{{range .Stories.Items}}- {{.ID}} {{.Title}} [{{.Status}}]
{{end}}
```

### Entry points

- **CLI:** `mind-palace context render <template> [--root dir] [--session id] [--var k=v]… [--max-chars n] [--budget d] [--strict]` prints the text and exits 0 like every probe; `--strict` exits 1 when a used source is unavailable. `context templates` lists templates in effect (name, layer, description); `context refresh` refreshes now; `context data` prints the collected data as JSON for template authors ("snapshot" already names the `ContextCollected` event in the CLI).
- **Session id:** `--session`, else `CLAUDE_SESSION_ID`, else the hook input's `session_id`.
- **MCP:** `render_context` (template, vars) and `list_context_templates` on the stdio session server, local-only like `prime_context` (`localTools`).
- **Hooks:** `hook prime` renders the template named by a new config key `primeTemplate` (default `prime`). Skills and other hooks call `clued context render <name>`.

### Moving prime onto templates

The section functions of `collect/prime` become source collectors returning typed data; their formatting moves into the `prime` template. A golden test renders `prime` and compares it byte for byte with today's output over the fixtures in `collect/prime/prime_test.go` for the success and sentinel paths and `Capped` trimming; timeout paths get their own tests. The `ContextCollected` event keeps its payload; it is always built from the built-in `prime` template, with its `sections` map taken from the template's sections. The single probes stay as they are.

### Future: context records from messages

Next, a scanner will read every message of a session and record important context it finds (a Jira ticket id or URL) as a context record of that session. This design leaves room for it: a `records` source (`{kind, value, url, sessionId, seq, at}`, rendered with `{{range .Records.Items}}`). Clued already sees every message (the daemon locally, `hook relay` with `session/catchup` remotely), so the scanner belongs at capture time, not in an enricher: enrichers run asynchronously (a 5 s loop locally, on the server in remote mode), so a ticket mentioned in one prompt could miss the next render. Records would live in the session store with the session, so they follow it across machines.

### Documentation

`PROTOCOL.md` (new CLI, MCP tools, `primeTemplate`), the `clued-context` skill (render before reaching for single probes), README, and a new `docs/context-templates.md` for template authors: data model, states, functions, lookup and examples.

### Left to the builder

Package names and exact field names within the shape above; the starter templates beyond `prime`; the exact default maximum ages and debounce intervals; the parse-tree walk, provided it errs towards all sources; how the source registry maps onto the template root.

### Error Handling

Every source collects under the render budget; one that fails, panics or runs out of time is `unavailable` with its error, and the others still render. `render` exits 0 and prints its text (with the unavailable footer) unless `--strict`. A template that is unknown or fails to parse or execute prints `[FALLBACK: template <name>: <reason>]` (exit 1 with `--strict`); `hook prime` falls back to the built-in `prime`, so a broken template cannot blank the session start. A corrupt or wrong-version snapshot is discarded and rebuilt. A refresh that cannot take the lock skips.

### Edge Cases

Git worktrees (`.git` is a file naming the gitdir); a detached HEAD; packed refs; a repository with no origin or no default branch; a directory that is not a repository; two sessions on one repository refreshing at once; a branch switch between refreshes (the `pr` source asks for the current branch); a template that passes `.` to a function (all sources used); a repository template named `prime` (ignored).

## Considerations

- **Security:** The snapshot holds README heads, commands and memory notes: 0600 in a 0700 directory, never sent anywhere new. A template may write an endless loop that prints nothing: output is capped and rendering is abandoned at the budget, which ends with the process. Repository templates are untrusted input run on every checkout, so the FuncMap is pure formatting: no commands, files or network. Memory is already redacted at capture.
- **Performance:** A warm render reads one file, stats a handful of paths and runs `git status` when the template uses it. The target is under 100 ms on a typical repository; not yet measured. A template that uses the PR, or plans and stories held on a server, also pays one network call for each, run side by side. A cold render pays only for the sources its template uses, within its budget.

## Testing

Unit tests per source for its fingerprint (a temp repository: commit, checkout, stage, edit; the base branch moved from another worktree or by a fetch; a moved ref in `packed-refs`; a worktree). A render after a change made with no hook shows the new value without a refresh. An unavailable source never shows its old value and adds the footer. Template lookup across the three layers, a repository template never replacing another. The used-source walk, including the fall-back to all sources. The `prime` golden test against today's output. Concurrent refreshes do not corrupt the snapshot. Hook tests in `plugin/` for `hook prime` with `primeTemplate`.

## Scope

**In scope:**

- The data model, source registry, freshness rules and snapshot
- Warming in the daemon and `hook relay`
- `context render`, `context templates`, `context refresh`, `context data`
- `render_context` and `list_context_templates` MCP tools
- Moving prime onto the `prime` template and the `primeTemplate` key
- Documentation

**Out of scope:**

- Scanning messages for context records — Planned next; this design only leaves room for the `records` source.
- Refactoring the digest and memory templates — Different purpose; a shared loader may follow as a separate cleanup.
- Summarising context with a model — Templates select and format; they do not call an LLM.
- Sending the snapshot to the clued server — It describes one machine's working tree.
