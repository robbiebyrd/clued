---
id: 0163-0ii
title: Session data, the origin lookup and the env strip
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-16T18:09:44.373Z"
updated: "2026-12-16T18:37:23.372Z"
started: "2026-12-16T18:37:17.474Z"
completed: "2026-12-16T18:37:23.372Z"
tags:
  - vscode
  - extension
  - sessions
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 3
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - vscode-extension/src/model/sessions.ts
      - vscode-extension/test/sessions.test.ts
      - vscode-extension/test/fixtures/session-find.json
      - vscode-extension/src/model/types.ts
      - vscode-extension/src/model/parse.ts
      - vscode-extension/src/cli/dataSource.ts
      - vscode-extension/src/cli/run.ts
      - vscode-extension/test/parse.test.ts
      - vscode-extension/test/dataSource.test.ts
      - vscode-extension/test/run.test.ts
  plans:
    - ["0020-bnk", "included", ["2.1"]]
    - ["0019-5fs", "included"]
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

# Session data, the origin lookup and the env strip

## Problem Statement

The extension cannot list a repository's sessions, read a document's sessions, or keep its own writes from being credited to a session.

This is section 2.1 of plan 0020-bnk, which holds the exact types, signatures, test names and constraints.

## Steps

### 1: Write the failing tests

parse: `toDocs reads sessions, missing gives []`. sessions.test.ts (fixture: three entries from a real `session find`, one with event_count 0 and no title): `parseSessions keeps titled or active sessions, newest first`; `originPattern anchors and escapes` (originPattern('https://github.com/robbiebyrd/clued') is `^https://github\.com/robbiebyrd/clued(\.git)?$` and matches the URL with and without .git, not '…/clued2'); `ago` cases (30 s 'now', 8 min '8m', 3 h '3h', 2 d '2d'); `sessionRow label falls back to the id prefix` ('352f2a42'); `sessionRow description` ('working · now · 3 docs'; '· 1 doc' singular; no count at 0; 'in .worktrees/x' when cwd is another folder of the repository, the path relative to the common parent); `sessionRow icon by live state` (working 'pulse', waiting 'bell', ended 'circle-outline'; the selected row 'check'). dataSource: `sessions passes the git-origin pattern and limit`, `sessions falls back to project-path`, `origin uses git remote, then the common dir, then the root` (fake runner). run: `the child does not see CLAUDE_CODE_SESSION_ID` (spawn `node -e` printing the variable with it set in process.env: prints 'undefined'); `childEnv keeps everything else`.

### 2: Run them and see them fail

`cd vscode-extension && npx vitest run test/sessions.test.ts test/parse.test.ts test/dataSource.test.ts test/run.test.ts`

### 3: Implement

Session fields come from snake_case keys (`session_id`, `live_state`, `last_seen`, `started_at`, `pr_link`, `event_count`). The origin lookup uses the same Runner with bin 'git' and a 10 s timeout; a non-zero exit or empty output moves to the next fallback.

### 4: Run them and see them pass

`cd vscode-extension && npm run typecheck && npm test`

### 5: Commit

`git commit -s -m "vscode-extension: session data, origin lookup, and no session id in child processes"`

## Acceptance Criteria

- [x] Sessions parse from `session find`, empty headless ones dropped, newest first
- [x] The repository's origin (or its common directory) selects the sessions
- [x] Child processes never see CLAUDE_CODE_SESSION_ID
- [x] VERIFY: cd vscode-extension && npm run typecheck && npm test

## Work Log
