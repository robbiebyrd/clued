---
id: 0150-ax0
title: Locate the binary, run it and wrap its commands
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-15T21:26:34.119Z"
updated: "2026-12-15T21:46:00.236Z"
started: "2026-12-15T21:45:54.697Z"
completed: "2026-12-15T21:46:00.236Z"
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
      - vscode-extension/src/cli/locate.ts
      - vscode-extension/src/cli/run.ts
      - vscode-extension/src/cli/dataSource.ts
      - vscode-extension/test/locate.test.ts
      - vscode-extension/test/run.test.ts
      - vscode-extension/test/dataSource.test.ts
  plans:
    - ["0016-1wn", "included", ["2.1"]]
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

# Locate the binary, run it and wrap its commands

## Problem Statement

The extension must find mind-palace and run list, config, transitions and set-status without a shell, reporting the service's own errors.

This is section 2.1 of plan 0016-1wn, which holds the exact types, signatures, test names and constraints every story shares.

## Steps

### 1: Write the failing locate tests

`the setting wins when the file exists`; `the workspace's scripts/clued is used only when trusted`; `untrusted skips scripts/clued and uses PATH`; `PATH lookup splits on the platform delimiter`; `then $CLAUDE_PLUGIN_DATA/bin/mind-palace, else ~/.claude/plugins/data/clued/bin/mind-palace`; `nothing found gives undefined`.

### 2: Write the failing run tests

With a temporary executable bash script: `arguments reach the binary verbatim` (an argument containing a space and ';' is echoed back as one argument, so no shell is involved); `a binary that outlives timeoutMs rejects with kind 'Timeout'` (timeoutMs 200, script sleeps 5); `a missing binary rejects with kind 'Spawn'`.

### 3: Write the failing data source tests

With a fake Runner that records calls: `list passes [kind, 'list', '--compact'] in the root and adds '--archived' when asked`; `config passes ['config', '--compact']`; `transitions returns result.transitions`; `setStatus passes ['plan', 'set-status', '0015-x6g', 'ready', '--compact'] and never '--force'`; `exit 4 with an ok:false envelope raises the envelope's kind and message` (NotFound, not 'exited with code 4'); `exit 1 with empty stdout raises kind 'Exit' with the trimmed stderr, or 'exited with code 1' when stderr is empty`; `stderr noise with exit 0 and an ok:true envelope still parses`.

### 4: Run them and see them fail

`cd vscode-extension && npx vitest run test/locate.test.ts test/run.test.ts test/dataSource.test.ts`

### 5: Implement locate.ts, run.ts and dataSource.ts

`run` uses `child_process.execFile` with `maxBuffer` 64 MiB and the timeout option; it resolves with the exit code instead of rejecting on non-zero exit, so the data source can read an ok:false envelope.

### 6: Run them and see them pass

`cd vscode-extension && npm run typecheck && npm test`

### 7: Commit

`git commit -s -m "vscode-extension: run the mind-palace CLI for lists, config and status moves"`

## Acceptance Criteria

- [x] The binary is found from the setting, then scripts/clued (trusted workspaces only), then PATH, then the plugin data directory
- [x] An ok:false envelope on a non-zero exit surfaces the envelope's kind and message
- [x] Arguments reach the binary verbatim and a hung binary times out
- [x] VERIFY: `cd vscode-extension && npm run typecheck && npm test`

## Files

- `vscode-extension/src/cli/locate.ts` - new
- `vscode-extension/src/cli/run.ts` - new
- `vscode-extension/src/cli/dataSource.ts` - new
- `vscode-extension/test/locate.test.ts` - tests
- `vscode-extension/test/run.test.ts` - tests
- `vscode-extension/test/dataSource.test.ts` - tests

## Work Log
