---
id: 0171-u3m
title: 'VSCode extension: auto-versioning and Marketplace publishing'
purpose: Release the extension from main on every push that touches it, with the version chosen by Conventional Commits
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-17T16:31:42.920Z"
updated: "2026-12-17T18:38:16.926Z"
started: "2026-12-17T17:43:25.809Z"
completed: "2026-12-17T18:38:16.926Z"
tags:
  - vscode
  - extension
  - ci
  - release
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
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

# VSCode extension: auto-versioning and Marketplace publishing

## Problem Statement

The extension is only installed from a .vsix built by hand. Users should get it from the Visual Studio Marketplace, and each change that reaches main should release a new version without anyone editing package.json.

**Impact:** Without it, every install is manual and the version never moves.

## Steps

### 1: Release tooling

semantic-release 25 with semantic-release-monorepo (only commits touching vscode-extension/ count, tags clued-vscode-v<version>), commit-analyzer and release-notes-generator with the conventionalcommits preset (feat minor, ! or BREAKING CHANGE major, anything else patch), changelog and git (commit package.json, package-lock.json, CHANGELOG.md with [skip ci]); a local plugin release/vsce.mjs packages, runs vsce publish --oidc --skip-duplicate and creates the GitHub release with --latest=false. vsce 4.1.1; Node 22 in mise.toml.

### 2: Workflow

.github/workflows/vscode-extension.yml: a check job (npm ci, typecheck, test, package, upload the vsix) on pull requests and pushes that touch the extension, and a release job on main with contents: write and id-token: write running semantic-release; mind-palace.yml's release ignores vscode-extension/ when it checks whether main moved.

### 3: Docs

vscode-extension/README.md (Install, Releases), README.md, .claude/CLAUDE.md.

### 4: Marketplace setup

The owner creates the robbiebyrd publisher, adds the trusted publishing policy for robbiebyrd/clued and .github/workflows/vscode-extension.yml, and decides whether the first release is 1.0.0 or 0.x (a clued-vscode-v0.1.0 tag on main first).

## Acceptance Criteria

- [x] With no tag, a dry run proposes 1.0.0 from the extension's commits
- [x] After a clued-vscode-v0.1.0 tag, fix and other messages give 0.1.1, feat gives 0.2.0, ! or BREAKING CHANGE gives 1.0.0, and a commit outside vscode-extension/ releases nothing
- [x] The prepare step writes the version into package.json and package-lock.json, packages clued-vscode-<version>.vsix and reaches vsce publish --oidc
- [x] The .vsix carries no release tooling (release/, release.config.mjs)
- [x] VERIFY: cd vscode-extension && npm ci && npm run typecheck && npm test && npm run package
- [x] VERIFY: cd mind-palace && go test ./plugin/
- [x] [MANUAL] The Marketplace publisher and its trusted publishing policy exist
- [x] [MANUAL] The first run on main publishes the extension, commits the release and creates the GitHub release clued-vscode-v<version>, not marked Latest

## Files

- `.github/workflows/vscode-extension.yml` - check and release jobs
- `.github/workflows/mind-palace.yml` - release ignores vscode-extension/
- `vscode-extension/release.config.mjs` - semantic-release configuration
- `vscode-extension/release/vsce.mjs` - package, publish, GitHub release
- `vscode-extension/package.json` - release devDependencies, vsce 4.1.1
- `vscode-extension/.vscodeignore` - leave the release tooling out of the vsix
- `mise.toml` - node 22

## Work Log

### 2026-12-17T16:31:54.767Z - Built on feat/vscode-extension; dry runs in a scratch clone confirmed every bump rule; waiting on the Marketplace publisher and trusted publishing policy

### 2026-12-17T17:14:10.754Z - First version decided: 1.0.0 (no baseline tag). PR #73 renamed to feat(vscode): side panel for plans and stories

### 2026-12-17T17:32:22.831Z - Publisher robbiebyrd created and the trusted publishing policy added (robbiebyrd/clued, vscode-extension.yml, no environment)

### 2026-12-17T17:42:21.294Z - Released: PR #73 merged as 0065738; the release job published robbiebyrd.clued-vscode 1.0.0 to the Marketplace, committed 538641e and created the GitHub release clued-vscode-v1.0.0 (not Latest; v1.2.32 kept it)

### 2026-12-17T17:43:28.254Z - Correction: the upload succeeded but the Marketplace is still verifying the extension; the story stays open until the listing is public

### 2026-12-17T18:38:14.244Z - Released and live: robbiebyrd.clued-vscode 1.0.0 is public on the Visual Studio Marketplace and installs (confirmed by the owner); main's plugin release v1.2.33 also went out with the extension's release commit ignored
