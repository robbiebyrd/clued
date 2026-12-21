---
id: 0211-sef
title: Skills as Agent Skills
purpose: Every clued skill and slash command is usable from any agent that reads Agent Skills.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:33.889Z"
updated: "2026-12-21T15:23:56.255Z"
started: "2026-12-21T15:01:23.462Z"
completed: "2026-12-21T15:23:56.255Z"
tags:
  - skills
  - agents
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
  plans:
    - ["0032-z7t", "included", ["2.2"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Skills as Agent Skills

## Problem Statement

The four slash commands exist only for Claude Code, `skills/clued-setup.md` is a loose file rather than an Agent Skill folder, and `plan-storage` / `clued-context` assume Claude Code's tools without saying so.

## Steps

### 1: Failing test

`TestSkillsAreAgentSkills` in `mind-palace/plugin/skills_test.go`.

### 2: Write the skills

`clued-setup`, `clued-uninstall`, `clued-prime`, `clued-remember` as `skills/<name>/SKILL.md`; generalize the two existing skills.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./plugin -run TestSkillsAreAgentSkills`
- [x] VERIFY: `claude plugin validate . --strict`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-21T15:10:30.050Z - Four setup/uninstall/prime/remember skills as skills/<name>/SKILL.md (generated from the commands, CLUED_PLUGIN_ROOT convention); commands now load the skill; clued-context and plan-storage marked Claude Code-only parts; TestSkillsAreAgentSkills added; plugin validate --strict passes

### 2026-12-21T15:20:50.955Z - Removed the four commands (the skills are the slash commands, /clued:<name>); kept the original ! pre-run lines in clued-setup and clued-uninstall; skills use ${CLAUDE_PLUGIN_ROOT} as the commands did
