---
id: 0236-td7
title: Design an agent-neutral transcript model
purpose: Plan how transcript readers stop depending on Claude Code's line shapes and read a standardized, agent-neutral payload instead.
type: task
status: in_progress
priority: "3"
created: "2026-12-22T14:51:57.150Z"
updated: "2026-12-23T06:29:33.850Z"
started: "2026-12-23T06:29:33.430Z"
tags:
  - agents
  - codex
  - transcripts
  - design
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  stories:
    - ["0217-mo2", "blocks"]
    - ["0220-52i", "blocks"]
  plans:
    - ["0030-nrn", "included"]
progress:
  "1":
    status: in_progress
  "2":
    status: in_progress
  "3":
    status: pending
sessions:
  - 59c992dc-7e02-4959-a73e-087c3c15b1de
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Design an agent-neutral transcript model

## Problem Statement

About 30 non-test files read captured transcript lines in Claude Code's shape: `line.type`, `message.content` blocks (`text`, `thinking`, `tool_use`, `tool_result`), `message.usage`, `toolUseResult`, `attachment`, and Claude's metadata line types. They include `session/text.go`, `session/model.go`, `session/render`, `session/sidecar`, `session/sessionevents/transcript.go`, `session/structpatch`, `session/query/budget_report.go`, `mongosession.LastModelBefore`, and most of `session/enrichers` (activity-kind, line-classifier, error-flag, rejections, tool-result-detail, tool-use-summary, skill-detector, thinking-stats, message-stats, usage, code-language-detector, embedding, attachment-extractor, file-snapshot-extractor, system-record, search-text, intent-classifier, hook-linker).

Plan 0030 handles Codex by translating rollout records into Claude Code's line shape. That keeps these readers working, but it makes Claude Code's format the de facto schema for every agent, and each new agent needs a lossy translation into it.

The agent-neutral hook event design (the hook adapter library, brainstormed 2026-12-22) deliberately leaves transcripts out of scope. This story is the follow-up: decide whether transcripts should get a standardized payload as well, and how.

**Impact:** Without it, every new agent's transcript is forced into Claude Code's shape. Claude Code format changes ripple into every reader, and agent-specific detail that has no Claude equivalent is lost or hidden under a side field.

## Steps

### 1: Survey existing standards

Look for a standard transcript or conversation-trace format that fits: OpenTelemetry GenAI semantic conventions (gen_ai events and spans), the Agent Client Protocol's session updates, MCP sampling messages, the OpenAI Responses and Anthropic Messages item models, and any agent-trace formats in use. Record what each covers: messages, reasoning, tool calls and results, usage, attachments, subagents, compaction.

### 2: Inventory what readers need

From the reader list in the problem statement, list the fields each reader actually uses, and which are Claude-only (file-history snapshots, sidecar metadata lines, `toolUseResult`).

### 3: Write a dsgn plan

Create a `dsgn` plan with `plan_create`, linked to 0030-nrn and to the hook adapter design. It proposes the neutral transcript model, either adopting a standard from step 1 or a documented clued schema, and how it sits next to the raw line: stored alongside, as with hook events, or computed on read. It also covers migrating existing sessions, the effect on restore and export (which need the raw agent format), and the order in which readers move. It records the alternatives considered.

## Acceptance Criteria

- [ ] [MANUAL] A `dsgn` plan exists, linked to 0030-nrn, that names a standardized transcript payload (or explains why none fits) and covers storage, migration, restore/export and reader order.
- [ ] [MANUAL] The plan lists every transcript reader from step 2 and the fields it needs.

## Work Log

### 2026-12-23T06:29:10.066Z - Started (2026-12-23): the standards survey and the reader inventory run in parallel; the dsgn plan follows as a draft for Robbie's review. This story blocks 0217, 0218, 0220, 0223, 0224, 0225 and 0232.

### 2026-12-23T06:29:33.850Z - Dependency corrected (2026-12-23): this story was marked as depending on plan 0030-nrn, but 0030 cannot finish until the stories this one blocks are done, so it could never start. It is now included in 0030.
