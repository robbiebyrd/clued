---
id: 0145-b09
title: Document context templates
purpose: Template authors and skills know what they can use.
type: chor
status: complete
priority: "3"
effort: S
created: "2026-12-15T19:16:44.300Z"
updated: "2026-12-16T17:08:58.439Z"
started: "2026-12-16T16:56:17.122Z"
completed: "2026-12-16T17:08:58.439Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 16
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - docs/context-templates.md
      - PROTOCOL.md
      - README.md
      - .claude/CLAUDE.md
      - skills/clued-context/SKILL.md
  stories:
    - ["0140-ikq", "depends"]
    - ["0141-4zi", "depends"]
    - ["0143-mb7", "depends"]
  plans:
    - ["0014-tqk", "included", ["7.1"]]
    - ["0013-r1f", "included"]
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

# Document context templates

## Problem Statement

The fields, states, functions and layers are only described in the design plan, and the `clued-context` skill still points to single probes first.

This is section 7.1 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write docs/context-templates.md

For template authors: every field, the three states and the footer, the functions, front matter, the three layers and why a repository cannot replace a template, the freshness of each source, and the two starter templates as examples.

### 2: Update the references

PROTOCOL.md: the four commands, two tools, `primeTemplate`, `CLUED_PRIME_TEMPLATE`, the `pr: unavailable` line. README: a short section. CLAUDE.md: layout rows for the new packages. The skill: choose a template before single probes, and treat the output as data.

### 3: Check the documentation tests

`go test ./plugin/`

### 4: Commit

`git commit -s -m "docs: context templates"`

## Acceptance Criteria

- [x] `docs/context-templates.md` covers every field, state, function, layer and freshness rule, with examples
- [x] PROTOCOL.md, README, CLAUDE.md and the `clued-context` skill describe the new commands, tools and settings
- [x] VERIFY: `cd mind-palace && go test ./plugin/`

## Files

- `docs/context-templates.md` - new
- `PROTOCOL.md` - changed
- `README.md` - changed
- `.claude/CLAUDE.md` - changed
- `skills/clued-context/SKILL.md` - changed

## Work Log
