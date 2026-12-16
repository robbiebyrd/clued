---
id: 0147-qm2
title: Scaffold, types and CLI output parsing
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-15T21:26:23.593Z"
updated: "2026-12-15T21:45:35.557Z"
started: "2026-12-15T21:45:30.468Z"
completed: "2026-12-15T21:45:35.557Z"
tags:
  - vscode
  - extension
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 1
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/package.json
      - vscode-extension/tsconfig.json
      - vscode-extension/.vscodeignore
      - vscode-extension/src/model/types.ts
      - vscode-extension/src/model/parse.ts
      - vscode-extension/test/fixtures/plan-list.json
      - vscode-extension/test/fixtures/story-list.json
      - vscode-extension/test/fixtures/config.json
      - vscode-extension/test/parse.test.ts
  plans:
    - ["0016-1wn", "included", ["1.1"]]
    - ["0015-x6g", "included"]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
  "4":
    status: pending
  "5":
    status: pending
  "6":
    status: pending
  "7":
    status: pending
---

# Scaffold, types and CLI output parsing

## Problem Statement

The extension has no package and no way to read the CLI's JSON into documents and the configured vocabulary.

This is section 1.1 of plan 0016-1wn, which holds the exact types, signatures, test names and constraints every story shares.

## Steps

### 1: Scaffold the package

package.json: name `clued-vscode`, displayName `Clued: Plans and Stories`, publisher `robbiebyrd`, license `Apache-2.0`, `engines.vscode` `^1.90.0`, `main` `./dist/extension.js`; devDependencies typescript, esbuild, vitest, @types/vscode (^1.90.0), @types/node (^20), @vscode/vsce; scripts `build` (`esbuild src/extension.ts --bundle --platform=node --format=cjs --external:vscode --outfile=dist/extension.js`), `typecheck` (`tsc --noEmit`), `test` (`vitest run`), `package` (`vsce package --no-dependencies`). tsconfig strict, target ES2022, module commonjs. Leave `contributes` empty until 3.1. `cd vscode-extension && npm install`

### 2: Capture the fixtures

From this repository: `scripts/clued plan list --compact`, `scripts/clued story list --compact`, `scripts/clued config --compact`, trimmed to about six documents per kind. Keep 0130-9ob (two included plan links) and add by hand one story with no `links`, no `effort`, no `tags`, no `order`, one story whose `links.plans` holds a `depends` link, and one archived plan and story.

### 3: Write the failing tests

`parseEnvelope returns result on ok:true`; `parseEnvelope throws CliError kind 'NotFound' with the envelope message on ok:false`; `parseEnvelope throws CliError kind 'BadOutput' on non-JSON`; `toDocs fills defaults` (no effort/tags/links/order gives '', [], [], 0); `toDocs keeps only included plan links` ([["0014-tqk","included",["1.1"]],["0013-r1f","included"],["0002-abc","depends"]] gives ['0014-tqk','0013-r1f']); `parseConfig reads order and labels` (story.statuses[3] is {name:'in_progress',label:'In Progress'}; plan.priorities[2] is {name:'2',label:'P2'}; story.types[0] is {name:'bugs',label:'Bug'}; efforts[0] is {name:'XS',label:'XS'}; plan.dir is 'docs/plans', story.dir 'docs/stories').

### 4: Run them and see them fail

`cd vscode-extension && npx vitest run test/parse.test.ts`

### 5: Implement types.ts and parse.ts

Priority label is `labels[0]` (P0..P5), effort label is its name, type and status labels are `label`. `config` output is `result.config.plans` and `result.config.stories`.

### 6: Run them and see them pass

`cd vscode-extension && npm run typecheck && npm test`

### 7: Commit

`git commit -s -m "vscode-extension: scaffold, document model and CLI output parsing"`

## Acceptance Criteria

- [x] The CLI's list and config output becomes typed documents and per-kind vocabularies in configured order, with labels
- [x] Missing optional fields get empty defaults, and only `included` plan links count as membership
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test`

## Files

- `vscode-extension/package.json` - new
- `vscode-extension/tsconfig.json` - new
- `vscode-extension/.vscodeignore` - new
- `vscode-extension/src/model/types.ts` - new
- `vscode-extension/src/model/parse.ts` - new
- `vscode-extension/test/fixtures/plan-list.json` - new
- `vscode-extension/test/fixtures/story-list.json` - new
- `vscode-extension/test/fixtures/config.json` - new
- `vscode-extension/test/parse.test.ts` - tests

## Work Log
