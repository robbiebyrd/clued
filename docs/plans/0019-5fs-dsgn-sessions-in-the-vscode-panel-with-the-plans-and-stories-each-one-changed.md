---
id: 0019-5fs
title: Sessions in the VSCode panel, with the plans and stories each one changed
type: dsgn
status: complete
priority: "3"
effort: M
created: "2026-12-16T17:56:24.615Z"
updated: "2026-12-18T17:41:43.674Z"
completed: "2026-12-18T17:41:43.674Z"
tags:
  - vscode
  - extension
  - sessions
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

# Sessions in the VSCode panel, with the plans and stories each one changed

## Summary

**Goal:** A third section in the VSCode panel, Sessions, lists the Claude Code sessions clued captured for the repository. Choosing one filters Plans and Stories to the documents that session created or changed; All sessions shows everything again.

**Problem:** Nothing links a session to the documents it worked on. Plan and story front matter has no session field, mind-palace does not record who wrote what, and the activity feed the CLI exposes drops tool arguments (a `story_create` call shows with an empty detail), so the extension cannot work the link out itself.

**Approach:** mind-palace records the writing session in each document's front matter from now on (a `sessions` list), and the extension lists sessions with `session find` and filters the trees by the field. Sessions from before the release are listed but filter to nothing.

---

# Part 1 — Design

## Current State

- Plan and story front matter (`schema/plan.schema.json`, `schema/story.schema.json`, `additionalProperties: false`) has no session field. Every write goes through `Service.save` in `service/service.go`, which stamps `updated`, validates, writes through the store fan-out and publishes an event.
- Claude Code sets `CLAUDE_CODE_SESSION_ID` in the environment of the Bash commands a session runs and of the stdio MCP servers it starts (checked on this machine: both `mind-palace mcp` and `mind-palace session mcp` processes carry it). The CLI already reads `CLAUDE_SESSION_ID` for `context` (`cli/context.go`).
- `mind-palace session find --project-path <re>` lists a repository's sessions in about 0.3 s with `session_id`, `title`, `live_state`, `last_seen`, `started_at`, `cwd`, `model`, `pr_link`, `hotness`. Sessions from other worktrees of the same repository share its `project_path`.
- The session store's `FullSession` returns a session's hook events with `tool_name`, `tool_input` and `tool_response`, in local and remote mode (remote over the existing `server/sessionapi` route). `Activities` does not carry MCP tool inputs.
- The extension (PR #73) lists documents with `plan list` / `story list`, whose entries carry the whole front matter (`Doc.frontMatter`).

## Decisions

1. **Record from now on; no backfill.** The user first chose recording plus a backfill from captured history, then dropped the backfill once it was clear the history shows only a fraction of the writes (scripts, loops and piped output hide most of them; one session showed about 4 of ~19 documents).
2. **Where:** a top-level front matter field `sessions`: a list of session ids (strings), deduplicated, in the order the sessions first wrote the document. Top level, not under `links`, because `links` are document-to-document. Omitted when empty. Builder's call: the exact schema pattern (`^[A-Za-z0-9-]{8,64}$` proposed).
3. **When:** `Service.save` appends the service's session id, when it has one and the list lacks it, on every write (create, update, every setter, links, criteria, work log, claim). Reads never stamp. The stamp rides on a write that happens anyway, so it adds no extra writes; the only churn is one line per document per new session.
4. **Which session:** the service gets the id through an option set at construction; the CLI and the MCP server set it from `CLAUDE_CODE_SESSION_ID`. The HTTP/WebSocket server, the clued server's store API and the GitHub sync never stamp (they have no session). The extension removes `CLAUDE_CODE_SESSION_ID` from the environment of the CLI processes it runs, so a status move made in VSCode is never credited to a session.
5. **The extension:** a Sessions tree view under Stories; one selection per workspace; the filter applies to both trees, Archived group included.

### Rejected alternatives

- Deriving the link at read time only, or backfilling from captured history: both depend on the same history, which misses most script-driven writes.
- Backfilling with broad matching (any id in a write command's text or output): better coverage, but false credits.
- Linking by time (a document updated while a session was live): wrong whenever two sessions run at once, which is the normal case here.
- A field under `links`: `links` holds document-to-document links and repository files.

## Design

### The `sessions` field

Added to both schemas and to `model.FrontMatter` as `Sessions []string` (`yaml:"sessions,omitempty"`, `json:"sessions,omitempty"`). Validation: unique strings matching the pattern. `plan list` and `story list` return it like any other field. Kinds behave the same, so no `kind/` flag is needed.

The field is service-managed (the planner's call): `create` input ignores it, `patchFrontMatter` and `update` cannot change it (it joins `kind.Immutable`'s fields, or is carried over from the stored document the way `created` is), and only stamping writes it. A wrong credit is not corrected by hand.

### Stamping

`service` gains an option (e.g. `WithSession(id string)`) stored on the palace or service. `save` appends the id before validation when the id is non-empty and not already in the list. The CLI's service construction and `mcp` (the mind-palace MCP server) read `CLAUDE_CODE_SESSION_ID` once at start. Remote mode needs nothing else: the field travels with the front matter to the clued server.

Known limit: after `/clear`, Claude Code starts a new session id but keeps the MCP server running, so MCP writes until the next restart are stamped with the earlier id. Bash CLI calls get the new id. Accepted.

### The extension's Sessions view

- **Data:** `mind-palace session find --git-origin ^<escaped origin>$ --limit 100 --compact`, with the origin from `git -C <folder> remote get-url origin` (the planner's call: the origin, not `project_path`, so Claude Code cloud sessions and every worktree of the repository are listed). Without an origin, `--project-path` with the folder's git common directory's parent. Sessions with no events and no title (headless runs that recorded nothing) are left out.
- **Worktrees** (the planner's call): every session of the repository is listed, and a session that ran in another folder says so in its description (`in .worktrees/x`). The filter uses the documents of the checkout the window has open, so a session that changed documents on an unmerged branch filters to what this checkout has (often nothing) until the branch merges. Two branches that stamp the same document can conflict on the `sessions` lines, as they already can on `updated`.
- **Rows:** first **All sessions**, then sessions by `last_seen`, newest first. Label: the title, else the first eight characters of the id. Description: live state and how long ago it was last seen (`working · now`, `waiting · 8m`, `ended · 2d`), and the number of documents it changed among those loaded (`· 3 docs`). Icon by live state (working, waiting, ended), a check on the selected row. Tooltip: id, started, last seen, model, folder, PR.
- **Selecting** a row (click) sets the filter; All sessions clears it. The choice is kept per workspace (workspace state), and reset to All sessions when the chosen session is no longer listed.
- **Filtering:** Plans and Stories keep only documents whose `sessions` contains the id, in every group including Archived. Each tree's description shows the session's title (after the folder name in a multi-root workspace); an empty tree shows "No plans changed in this session." (stories likewise). Plan group titles for stories still come from all plans.
- **Refresh:** with the panel's own reload, the Sessions view's refresh button, and every 60 s while the Sessions view is visible (live states change).
- **Errors:** a failing `session find` (no session store configured, server down) shows its message in the Sessions view only; Plans and Stories keep working unfiltered.

### Error Handling

- No session id in the environment: nothing is stamped; writes behave as today.
- The extension treats a missing `sessions` field as an empty list, so it works with older mind-palace releases (every session then filters to nothing).

### Edge Cases

- Subagent tool calls carry the parent session's id and are credited to the parent.
- A document deleted after a session wrote it: absent from the trees.
- A session from before the release: listed, filters to empty trees.
- A session that only read documents: listed in Sessions, filters to an empty tree.
- Two worktrees of one repository: one Sessions list (shared `project_path`).

## Considerations

- **Session ids end up in git.** The front matter is committed, so every plan and story file in the repository (and on GitHub when it is public) lists the ids of the sessions that changed it. Ids are random UUIDs, not secrets, and say nothing about the session by themselves; with access to the clued store they lead to the captured transcript.
- **Churn:** one added line per document per new session, inside a write that already changes `updated`.
- **Release:** the Go changes reach plugin installs through the automatic patch release on merge; the extension reads the field whenever it is there.

## Testing

- Go: `save` stamps once per session and never on reads; the schema accepts the field and rejects duplicates; CLI and MCP construction read the env var; `create`, `update` and `patchFrontMatter` input cannot set or clear `sessions`.
- Extension (vitest): parsing `session find`; the Sessions tree rows and selection; filtering both trees including Archived and plan grouping; persistence and reset; the env var stripped from child processes; a failing `session find` leaves the trees alone.
- By hand: a real session in this repository stamps its writes (MCP tools and the CLI in Bash); the panel in a real window.

## Scope

In: the field, stamping, the Sessions view and filter, docs (README, PROTOCOL.md for the field, the extension README).
Out: a backfill of earlier sessions; resuming or opening a session from the panel; showing a session's transcript; filtering by more than one session; stamping from the HTTP server or GitHub sync.
