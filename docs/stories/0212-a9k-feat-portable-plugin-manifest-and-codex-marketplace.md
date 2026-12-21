---
id: 0212-a9k
title: Portable plugin manifest and Codex marketplace
purpose: clued installs as a Codex plugin and carries a manifest on the open agent-plugins.org schema.
type: feat
status: pending
priority: "3"
created: "2026-12-21T14:50:35.538Z"
updated: "2026-12-21T14:50:35.538Z"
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
    status: pending
  "2":
    status: pending
  "3":
    status: pending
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

- [ ] VERIFY: `cd mind-palace && go test ./plugin`
- [ ] VERIFY: `claude plugin validate . --strict`
- [ ] VERIFY: `cd mind-palace && test -z "$(gofmt -l .)" && go vet ./... && go test -race ./...`

## Work Log
