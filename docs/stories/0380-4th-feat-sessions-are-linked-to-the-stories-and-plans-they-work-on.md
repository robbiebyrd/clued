---
id: 0380-4th
title: Sessions are linked to the stories and plans they work on
purpose: The next session on a branch should see which stories and plans the work is about, finished ones included.
type: feat
status: complete
priority: "2"
effort: M
created: "2026-12-29T04:58:50.577Z"
updated: "2026-12-29T05:38:17.637Z"
started: "2026-12-29T05:17:02.445Z"
completed: "2026-12-29T05:38:17.637Z"
tags:
  - capture
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  stories:
    - ["0321-lz8", "depends"]
  plans:
    - ["0066-rn3", "included"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
---

# Sessions are linked to the stories and plans they work on

## Problem Statement

A session's links hold its tickets, pull requests and documents, but not the stories and plans of clued it works on. The STORIES and PLANS sections of the context templates list what is active in the whole repository, whatever session worked on it. The `sessions` field of a document is left out of public repositories, and no template reads it.

**Impact:** A story that a session finished is in no later report, and an active one is not told apart from the others.

## Steps

### 1: Detect

Link the stories and plans that a prompt names, and those that a tool, a command or an edit makes or changes. One that is only read is not linked.

### 2: Show

`.Links.Stories` and `.Links.Plans` for templates, with the title and status of the document as it is now, in the LINKS section of `prime` and in `work`.

### 3: Change

The `session_links` tool, `session links` and the clued-link skill add and remove them too.

### 4: Document

PROTOCOL.md section 4.7.1 and the guides.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./cli -run TestAStoryWorkedOnReachesTheNextSessionsReport`: a story that one session finished is in the next one's report, with its title and status
- [x] VERIFY: `cd mind-palace && go test -race ./session/links ./session/ingest ./session/query ./collect/...`: detection, masking, an older server, the limits and both templates
- [x] VERIFY: `cd mind-palace && go test -race ./plugin ./session/sessionmcp`: the tool, the documents and the budget of the tools' text

## Work Log

### 2026-12-29T05:16:38.846Z - Detection, the older-server fallback, .Links.Stories and .Links.Plans, both templates, the tool, the command and the guides are in. The suite passes with the race detector apart from tests that fail in the cloud container without this change too. MongoDB is left to CI.
