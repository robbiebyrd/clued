---
id: 0321-lz8
title: Sessions are linked to their tickets, pull requests and documents
purpose: The next session on a branch should start with the ticket and the documents the work is about.
type: feat
status: complete
priority: "2"
created: "2026-12-27T20:10:15.768Z"
updated: "2026-12-27T20:21:16.225Z"
started: "2026-12-27T20:10:15.768Z"
completed: "2026-12-27T20:21:16.225Z"
tags:
  - capture
  - context
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  web:
    PR 195: https://github.com/robbiebyrd/clued/pull/195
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

# Sessions are linked to their tickets, pull requests and documents

## Problem Statement

A session's metadata does not say which ticket, pull request, Confluence page or design it is about, so no context template can show them.

**Impact:** The next session, or a person, looks for the ticket in old prompts.

## Steps

### 1: Detect

Find artifacts in the prompts, commands and acting calls of both agents, and store them in the session's metadata, on replay too.

### 2: Ask

The clued-link skill, the `session_links` tool and `session links` show, add and remove links. What the user says holds over what was detected.

### 3: Show

`.Links` for templates, a LINKS section in `prime`, and the first five in `work`.

### 4: Documents

PROTOCOL.md section 4.7.1, the guides and the settings `captureLinks` and `ticketProjects`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./cli -run TestAPromptsTicketReachesTheNextSessionsReport`: a ticket named in one session's prompt is in the next one's report
- [x] VERIFY: `cd mind-palace && go test -race ./session/links ./session/ingest ./session/query ./session/redact`: detection, removal by the user, masking, and nothing stored by metadata-only capture
- [x] VERIFY: `cd mind-palace && go test -race ./plugin`: the skill, the documents and the budget of the tools' text
- [x] VERIFY: `cd mind-palace && MIND_PALACE_TEST_MONGODB_URI=mongodb://127.0.0.1:27017 go test -race ./...`: links are merged in MongoDB too

## Work Log

### 2026-12-27T20:10:32.639Z - Detection, storage, the tool, the command, the skill, the LINKS section and the documents are in. The suite passes with the race detector; MongoDB is left to CI.

### 2026-12-27T20:21:13.201Z - Merged with PR 195. The MongoDB suite passed in its CI.
