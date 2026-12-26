---
id: 0234-03j
title: Codex and agents documentation
purpose: Users and contributors can find how Codex support works and what changed in the protocol.
type: chor
status: complete
priority: "3"
created: "2026-12-21T14:51:03.706Z"
updated: "2026-12-26T05:29:40.603Z"
started: "2026-12-24T01:51:44.590Z"
completed: "2026-12-26T05:29:39.853Z"
tags:
  - docs
  - codex
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
  specs:
    - docs/plans/0030-nrn-dsgn-clued-for-codex-and-other-agents-through-open-standards.md
    - docs/plans/0032-z7t-impl-implement-clued-for-codex-and-other-agents.md
  web:
    PR 164: https://github.com/robbiebyrd/clued/pull/164
  plans:
    - ["0033-tlp", "included", ["8.2"]]
    - ["0040-q5c", "depends"]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# Codex and agents documentation

## Problem Statement

PROTOCOL.md, the agent instruction files and the human guides do not describe Codex support: the hooks `mind-palace hook install --agent codex` writes, the trust table in `config.toml`, capture, limits, restore and what differs from Claude Code. The documentation is being split into two trees by plan 0039-u8z (README.md and `docs/*.md` for people; `AGENTS.md`, `docs/agents/working-on-clued.md` and `docs/agents/using-clued.md` for agents), so the Codex pages must land in that structure, not in README.md or `.claude/CLAUDE.md`.

## Steps

### 1: Write `docs/codex.md`

A human guide in the *Using clued* group of README's Guides table: install the binary and the skills plugin, register the two MCP servers (`docs/other-agents.md#codex` keeps the `config.toml` snippet and points here for everything else), `mind-palace hook install --agent codex`, the `/hooks` review in Codex, the trust table, what is captured and what is not, limits, restore, troubleshooting (`hook check`, `<config dir>/hook.log`). `docs/other-agents.md#codex` loses its capture caveat and links this page.

### 2: PROTOCOL.md

Every new flag, key, route and package of plans 0032-z7t, 0033-tlp, 0037-krm and 0042-xa0, in the sections that already hold their kind: 2 (hooks: `hook run --agent codex`, `hook install|check|uninstall`, the Codex payloads), 9 (the command line) and 11 (the trust keys in `config.toml`, the config file keys). Plan 0042-xa0 documents its line fields, the capability `transcriptLines` and the route of the original text (7.3) itself; check that they are complete.

### 3: The agent tree

`AGENTS.md` names the Codex adapter where its Rules and Map tables name the Claude Code one (the hook command, `hook generate|install|check|uninstall`, the `TestCodexSyncDeadlinesFitTheEntryTimeout` rule); `docs/agents/working-on-clued.md` carries the full conventions (`agenthook/codex`, fixtures in `mind-palace/session/agents/codex/testdata/README.md`, the entry timeout); `docs/agents/using-clued.md` marks, per tool and skill, what works in Codex. `go test ./plugin/ -run TestDocs` keeps the links and the `AGENTS.md` line cap.

## Acceptance Criteria

- [x] [MANUAL] `docs/codex.md` exists, README's Guides table and `docs/other-agents.md#codex` link it, and `go test ./plugin/ -run TestDocs` passes
- [x] [MANUAL] PROTOCOL.md names every new entrypoint, flag, key and route of plans 0032-z7t, 0033-tlp, 0037-krm and 0042-xa0, with the new line fields and the capability `transcriptLines`
- [x] [MANUAL] `AGENTS.md` and `docs/agents/working-on-clued.md` name the Codex adapter, its hook commands and its test rule; `docs/agents/using-clued.md` says what works in Codex

## Work Log

### 2026-12-22T17:52:11.700Z - Blocked (2026-12-22): runs last, after plan 0037-krm, plan 0038-vw4 and the transcript stories behind 0236-td7.

### 2026-12-23 - Re-scoped to the two-tree documentation structure of design 0039-u8z: `docs/codex.md` in the human tree, Codex facts in `AGENTS.md` and `docs/agents/`, nothing in README.md or `.claude/CLAUDE.md`; also depends on the implementation plan of 0039-u8z.

### 2026-12-24T01:51:43.622Z - Unblocked and started 2026-12-24: what it depends on is finished (sections 1.3 and 6.4 of plan 0033-tlp, plan 0040-q5c, plan 0042-xa0). What import, remote mode and restore add to the pages follows when 0225-17h, 0224-mcw and 0232-cau are merged.

### 2026-12-24T02:38:20.510Z - 2026-12-24: the guide docs/codex.md and the agent pages are written and checked; import and restore are being added to them.

### 2026-12-26T05:12:58.817Z - 2026-12-26: import and restore are being added to the guide; remote mode follows with 0224-mcw.

### 2026-12-26T05:29:40.603Z - 2026-12-26: merged (PR 164). The document tests passed, the commands of the guide were run against a MongoDB of their own, and the pages were compared with the criteria. What remote mode changes in the pages belongs to 0224-mcw.
