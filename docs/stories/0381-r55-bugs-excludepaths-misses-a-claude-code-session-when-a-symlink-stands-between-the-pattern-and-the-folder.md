---
id: 0381-r55
title: excludePaths misses a Claude Code session when a symlink stands between the pattern and the folder
purpose: A folder under excludePaths is excluded whichever of its names the pattern and the agent use, for Claude Code as for Codex.
type: bugs
status: complete
priority: "2"
effort: M
created: "2026-12-29T05:07:09.675Z"
updated: "2026-12-29T14:29:43.918Z"
started: "2026-12-29T06:16:01.328Z"
completed: "2026-12-29T14:29:43.918Z"
tags:
  - privacy
  - excludePaths
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/redact/store.go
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

# excludePaths misses a Claude Code session when a symlink stands between the pattern and the folder

## Problem Statement

The store matches a folder against `excludePaths` by its name (`redact.Store.covers`: `value.Folder` and `Paths.Excludes`). The Codex capture and its gate use `redact.ExcludedFolder`, which also takes the patterns that a symlink in their fixed part makes (`Paths.Real`) and the folder that the symlinks of a name lead to (`realFolder`). So for a Claude Code session a symlink between the pattern and the folder defeats the exclusion. Shown by the lead on main at v1.2.110 on 2026-12-29 with a store from `redact.FromConfig` and one hook event: with the pattern written by the link (`<link>/client-*`) and the event's `cwd` by the real path the event is stored; with the pattern by the real path and the `cwd` by the link it is stored too; `ExcludedFolder` excludes both; with the same name on both sides nothing is stored. An agent reports the folder it runs in by its real path, so a pattern such as `~/work/client-*` excludes nothing of Claude Code when `~/work` is a link to another volume. Found by an automated review of the gates of 0377-xdd and 0379-yer, which use the store's rule on purpose; the gap is older than they are.

**Impact:** A user whose pattern or folder goes through a symlink believes a project is kept out of the store, and in remote mode off the server, while all of its Claude Code sessions are captured.

## Steps

### 1: Reproduce

Done by the lead for a hook event; the agent adds a transcript line, a session record and the two gates.

### 2: Build

On the user's machine (the daemon, the relay of remote mode, the commands that write from a process of their own) the store's rule for a folder is that of `ExcludedFolder`: one function for both, so that the Codex capture, the store and the gates of 0377-xdd and 0379-yer cannot disagree. A server judges the paths of another machine and must not resolve them on its own file system: say how the store knows which of the two it is, and leave the server's rule as it is. Measure what an event and a line cost more, and keep what a lookup of a link costs out of the path of every line where it can be.

### 3: What stays

A server with its own excludePaths; a link that is made or changed after a session was judged; a folder that is gone when it is asked.

### 4: Docs

PROTOCOL.md (the `excludePaths` row) and the capture guide in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/... ./cli`
- [x] VERIFY: A test shows that nothing is stored of a Claude Code session in a folder that the pattern names by a link and the agent by its real path, and the other way round: no event, record or line, in local mode and through the relay of remote mode
- [x] VERIFY: A store that a server builds matches by the name only, as before

## Files

- `mind-palace/session/redact/store.go`

## Work Log

### 2026-12-29T05:07:12.546Z - Filed by the lead on 2026-12-29 at about 05:10 UTC, not yet put to Robbie. An automated review of the remote mode gate (0379-yer) said that it matches by the name where the Codex gate also resolves symlinks. The lead checked on main: the gap is in the store's own rule and older than the gates, which use that rule on purpose. It waits for the pull request of 0377-xdd and 0379-yer, which changes the same file (session/redact/store.go); the gates take the fix with the rule.

### 2026-12-29T06:16:02.667Z - Started on 2026-12-29 at about 06:20 UTC with an Opus agent in a worktree of its own on main at fe56d340, now that 0377-xdd and 0379-yer have merged.

### 2026-12-29T12:03:32.305Z - First commit of the agent on main at 4c68a332: 9314dc98. Not accepted yet: an automated review found, and the lead confirmed in the code, that a folder whose file system does not answer goes by its name for Codex (on main that look blocked), in the marker of Codex and in the two readers of waiting events. The agent makes these cases wait.

### 2026-12-29T13:54:13.823Z - Built by the agent as 04fcb118, rebased as dfc6e750 on main at v1.2.116, reviewed by the lead, pull request 242. Nine points of automated reviews were confirmed in the code and fixed, each with a test. Decided by the lead and told to Robbie: a pattern whose file system does not answer counts as written until it resolves, so that a share which is away does not stop the capture of all sessions.

### 2026-12-29T14:25:36.795Z - Merged as 9538f378 (pull request 242, 19 checks passed). CodeQL raised two path-injection alerts, 50 and 51, on the code that reads where a link leads. Both paths were traced: a server store has no link rule, which a test guards, and on the user's own machine the look is the purpose and opens no file. Robbie decided on 2026-12-29 in the question dialog to dismiss both as false positives and to merge; not chosen: to fix the Windows case below first, to hold the pull request.

### 2026-12-29T14:29:43.061Z - Released in v1.2.117 at 2026-12-29T14:26:19Z; all jobs of the release run passed.
