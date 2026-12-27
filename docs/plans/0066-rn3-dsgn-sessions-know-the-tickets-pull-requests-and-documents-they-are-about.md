---
id: 0066-rn3
title: Sessions know the tickets, pull requests and documents they are about
type: dsgn
status: complete
priority: "2"
created: "2026-12-27T19:59:16.420Z"
updated: "2026-12-27T20:21:32.900Z"
completed: "2026-12-27T20:21:32.900Z"
tags:
  - capture
  - context
  - skills
  - design
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
---

# Sessions know the tickets, pull requests and documents they are about

## Summary

**Goal:** A session's metadata names the tickets, pull requests, documents and designs it is about, and every context template can show them.

**Problem:** The next session on a branch learns what was done, but not which ticket or specification it was done for. That stands in prompts and commands, where nobody looks for it.

---

# Part 1 — Design

## Current State

A session's fields hold the pull request Claude Code records (`pr_link`) and the branch it started on. Nothing holds a ticket or a document, and templates see neither.

## Decisions

- **Two session fields, `links` (detected) and `user_links` (added and removed by the user), set through `SetSessionMeta`** — The route, the redaction and the metadata-only rule of a session's fields apply without a new collection or route. What the user says is never overwritten by a detection.
- **Each field is an object by a hash of the artifact, merged by attribute** — Hooks run side by side. A list would need a read before each write and lose links.
- **The detection reads prompts, commands and calls that act, not files, searches and pages read** — A page that names forty tickets says nothing of what the session is about.
- **A bare key counts unless its project is a known other name; `ticketProjects` narrows it** — It works without configuration, and one setting ends false finds.
- **`.Links` is the links of the branch's sessions in every clone; on the default branch those of the current session and the newest other one of the directory** — A branch is one piece of work. The default branch holds everyone's.
- **The skill asks only for what is missing or wrong** — The detection answers the rest.

### Rejected alternatives

- **An enricher over the stored lines** — It runs later than the next session start may be, sees Claude Code's lines only, and sets no session field.
- **Reading titles from Jira or Confluence** — It needs credentials of each service in the hooks. An agent that has read the ticket can give its title.

## Design

### `session/links`

The form of a link, reading one from an address or a key, and the scanner over neutral hook events.

### `session/ingest`

Stores what the scanner finds beside the event, also on replay.

### `session/query`

`Links` reads and changes a session's links; `WorkLinks` gathers those of a branch.

### `collect`

The `links` source, the LINKS section of `prime`, and up to five links in `work`.

### `session_links`, `session links` and the clued-link skill

The three ways to see and change them.

## Considerations

- **Security:** Titles and addresses are data from elsewhere: a template prints them on one line without control characters. Links are content, so metadata-only capture stores none, redaction masks them, and spans marked private are not read. The server takes only known attributes under hashed keys.

## Testing

A conformance case every session store passes for the merge, tables for addresses and keys, and tests of ingest, replay, redaction, the route, an older server, the query, the source, both templates, the command and the tool.

## Scope

**In scope:**

- Claude Code and Codex hook events
- Jira, Linear, GitHub, GitLab, Bitbucket, Confluence, Google Docs, Notion and Figma addresses

**Out of scope:**

- Links on the pages of Clued Cloud — The cloud stores them once it pins a release with this change; showing them is its own work
- Links in sessions captured before — Only a key in the branch name and the recorded pull request are read from those
