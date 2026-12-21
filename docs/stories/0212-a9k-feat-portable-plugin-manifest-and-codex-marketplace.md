---
id: 0212-a9k
title: Portable plugin manifest and Codex marketplace
purpose: clued installs as a Codex plugin and carries a manifest on the open agent-plugins.org schema.
type: feat
status: complete
priority: "3"
created: "2026-12-21T14:50:35.538Z"
updated: "2026-12-21T15:32:12.877Z"
started: "2026-12-21T15:24:21.073Z"
completed: "2026-12-21T15:32:12.877Z"
tags:
  - packaging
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
  plans:
    - ["0032-z7t", "included", ["2.3"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 7c25eee7-c342-4b6e-a22a-120c4b07846d
---

# Portable plugin manifest and Codex marketplace

## Problem Statement

clued has only `.claude-plugin/plugin.json`; Codex installs from a root `plugin.json` (agent-plugins.org schema) and `.agents/plugins/marketplace.json`, and the release job must bump every manifest together.

## Steps

### 1: Failing tests

`TestManifestVersionsAgree` extended and `TestPortableManifest`.

### 2: Write the manifests

Root `plugin.json` with `extensions.com.openai` (no hooks), `mcp.json`, `.agents/plugins/marketplace.json`.

### 3: Release bump

`scripts/release-plan.sh` and the release job bump the new files.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test ./plugin`
- [x] VERIFY: `claude plugin validate . --strict`
- [x] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log

### 2026-12-21T15:29:20.702Z - Added root plugin.json (schema-validated), mcp.json, .agents/plugins/marketplace.json; release bump and release-plan guard extended; mcp.json commands ./scripts/clued pending Phase 1 check (story 0209).

### 2026-12-21T15:30:54.929Z - Fix round 1: removed root mcp.json (fail closed: ./scripts/clued could resolve against cwd); test asserts it is absent until story 0209-tdt verifies an anchored form; per-file version check in workflow.
