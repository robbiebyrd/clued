---
id: 0155-ugu
title: Header model and link resolver
type: feat
status: complete
priority: "3"
effort: S
created: "2026-12-16T15:17:10.510Z"
updated: "2026-12-16T15:28:04.675Z"
started: "2026-12-16T15:27:46.401Z"
completed: "2026-12-16T15:28:04.675Z"
tags:
  - vscode
  - extension
  - preview
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 1
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/src/preview/header.ts
      - vscode-extension/src/preview/links.ts
      - vscode-extension/src/model/types.ts
      - vscode-extension/src/model/parse.ts
      - vscode-extension/test/header.test.ts
      - vscode-extension/test/links.test.ts
      - vscode-extension/test/parse.test.ts
  plans:
    - ["0018-kzy", "included", ["1.1"]]
    - ["0017-mnl", "included"]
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
---

# Header model and link resolver

## Problem Statement

The preview needs its header rows (labels, dates, links) and a safe decision for every link click, without VSCode.

This is section 1.1 of plan 0018-kzy, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

parse: `parseConfig keeps the long priority label` (plan.priorities[3].long is 'Medium'). header (FullDoc from the story-list fixture's 0130-9ob plus a hand-made plan): `status uses the configured label and the status icon` ({name:'complete',label:'Complete',icon:'pass-filled',color:'charts.green'}); `chips are priority with its long label, effort, type label` (['P3 Medium','Effort S','Feature']); `a story's plans row links every linked plan by id and title, with the relation when not included` (parts text '0014-tqk · Implement…' link {type:'doc',kind:'plan',id:'0014-tqk'}; a depends link reads '0002-abc · T (depends)'; an unknown title shows the bare id); `a plan's stories row links its stories`; `rows appear in order and empty ones are left out` (labels for a full document exactly ['Plans','Stories','Tags','Due','Milestone','Planned','Assignee','Created','Updated','Started','Completed','Specs','Files','Web']; for the bare story ['Created','Updated']); `progress is never shown`; `dates format as '15 Dec 2026'` (formatDate('2026-12-15T19:16:20.012Z') and formatDate('2026-12-15') both give '15 Dec 2026'; a non-date is returned as it is); `specs and repository files link as files, web links as urls` (web {'pull-request': 'https://…'} gives part text 'pull-request'); `values that are not strings are shown as text` (priority 3 as a number gives 'P3 Medium'; an object tag is skipped). links: `clued:doc/story/0130-9ob previews`; `http and https open externally, other schemes and #anchors are ignored`; `a relative .md link to a known document previews it` (docAt returns it); `a relative link to another file opens it`, `clued:file/ paths resolve from the root`, `a leading / resolves from the root`; `query and fragment are dropped and %20 decoded`; `paths that leave the root are ignored`.

### 2: Run them and see them fail

`cd vscode-extension && npx vitest run test/header.test.ts test/links.test.ts test/parse.test.ts`

### 3: Implement

Status, chips and labels reuse the config and `statusIcon`. Months: Jan..Dec, UTC. Relation shown only when not `included`. Spec paths are repository-relative (a leading ./ is dropped). `resolveLink` uses `path.resolve` and `path.relative`; inside means the relative path does not start with '..' and is not absolute.

### 4: Run them and see them pass

`cd vscode-extension && npm run typecheck && npm test`

### 5: Commit

`git commit -s -m "vscode-extension: preview header model and link resolver"`

## Acceptance Criteria

- [x] The header shows the agreed fields in order, with labels, leaving out empty values and progress
- [x] Every link click resolves to preview, open file, open externally or ignore, and nothing outside the workspace opens
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test`

## Files

- `vscode-extension/src/preview/header.ts` - new
- `vscode-extension/src/preview/links.ts` - new
- `vscode-extension/src/model/types.ts` - changed
- `vscode-extension/src/model/parse.ts` - changed
- `vscode-extension/test/header.test.ts` - tests
- `vscode-extension/test/links.test.ts` - tests
- `vscode-extension/test/parse.test.ts` - tests

## Work Log

### 2026-12-16T15:28:02.662Z - Built in 9cd1377: src/preview/header.ts and links.ts, Vocab.long. typecheck clean, vitest 101/101.
