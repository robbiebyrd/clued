---
id: 0394-w3t
title: Commands and MCP servers apply the settings of their repository
purpose: A client that runs only commands or MCP servers gets the settings too, and renews its copy.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:50:50.116Z"
updated: "2027-01-02T02:56:42.823Z"
started: "2027-01-02T00:20:55.699Z"
completed: "2027-01-02T02:56:42.823Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 8
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/cli/session.go
      - mind-palace/cli/main_test.go
      - mind-palace/cli/session_repo_config_test.go
      - mind-palace/session/sessionmcp/sessionmcp.go
      - mind-palace/session/sessionmcp/sessionmcp_test.go
  stories:
    - ["0393-cfu", "depends"]
  plans:
    - ["0072-bp4", "included", ["3.3"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# Commands and MCP servers apply the settings of their repository

## Problem Statement

Only hooks would apply and renew a copy. An agent without hooks runs clued's commands and MCP servers, and a server that runs for days has to notice a copy that changed.

**Impact:** Users of Cursor, Gemini CLI and Copilot would never get a workspace's tightening values.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 3.3, Step 1.

### 2: Implement

`sessionConfig` of the working directory outside a hook, `startRepoRefresh` with its limits, the copy read again when its file changed, and `sessionmcp.Tools.Current`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./cli/ ./session/sessionmcp/`
- [x] VERIFY: `cd mind-palace && go test -race ./...`
- [x] A command applies the copy of its working directory
- [x] A stale copy starts one detached refresh in 10 minutes for a process, and none in a hook, in the refresh itself or in local mode
- [x] No test starts the test binary: `TestMain` replaces `startRepoRefresh`
- [x] A running process reads a changed copy again

## Files

- `mind-palace/cli/session.go`
- `mind-palace/cli/main_test.go`
- `mind-palace/cli/session_repo_config_test.go`
- `mind-palace/session/sessionmcp/sessionmcp.go`
- `mind-palace/session/sessionmcp/sessionmcp_test.go`

## Work Log

### 2027-01-02T02:56:27.161Z - Built in the worktree on branch feat/0072-phase-3 (five commits on 6c185b78, head 19344547): the task's commit, a correction before the review, and three fix rounds. Outside a hook a command and an MCP server now get the configuration of the repository of their working directory (commandConfig in cli/session_repo.go): it is built once, read again when the copy, the excluded folders or the decisions about checkouts change on disk, and rebuilt after ten minutes. A copy that is missing or older than ten minutes starts one detached "session repo-settings --refresh" for a process in ten minutes; a hook, the refresh itself, local mode, a machine that is not linked and a command that the documents say contacts nobody (plan reviewers, plan review --dry-run and --results, session code-sync status and --dry-run, session status, session otlp-trust) start none. TestMain replaces the start, so no test starts the test binary. The MCP servers read the current configuration for each call (Tools.Current), and a call that stores has an App of its own. More than the plan's text asked, by the rule of task 3.5 that data goes out only under the settings of its own repository: a command or a tool that stores or sends what sessions hold first settles for its folder by the hook's own functions (settle). A repository without an answer is asked for in the foreground, 1.8 s at most; where a hook would make the data wait, the command stores and sends nothing and says why (exit 10). session import and both backfills route each session by its folder, and data that nothing tells the repository of goes through a store that takes the strictest settings again at each write. A checkout without its yes fetches and applies nothing. session daemon refuses on a linked machine, where nothing starts it. With CLUED_NO_CAPTURE=1 nothing is asked. Commands that make a text from sessions or store one (memory run with its roll-ups, digest, memory edit, memory import) got a rule of their own in three fix rounds (cli/session_texts.go). They look at the folders their data names, mask by the patterns of all repositories the machine has settings for, and decide whether a text keeps its text for the project the text is of, by a folder of this machine whose memory key is that project's. Where that cannot be told, or two projects of one run differ, the command refuses before an engine or an editor runs. A memory run passes its engine's agent the settings it settled for (CLUED_RUN_SETTINGS): they count only for what that agent remembers, and can add patterns but take none away. The hook's memory run names the folder of its event. Two of my decisions were wrong on the way and are corrected in the code: that a run over several repositories simply goes by the strictest settings (one repository without content then emptied the memory text of all others), and that one folder of a session's record can speak for a text (the record's folder is that of the session's last event). Both were found by the task's re-reviews with probes before anything was pushed. Checked: the implementer's whole suite with the race detector and MongoDB passes on the head (132 packages); the focused packages were run again by the controller on the same head; gofmt and vet, also for Windows, are clean. The task review and three scoped re-reviews ended with no open Critical or Important finding. Left for the phase's review, on its list: the cost that every note and digest is masked by all repositories' patterns; the refusals on a machine with a repository or an own setting without content; a hook's memory run that refuses leaves no line in hook.log and its note is not made up later; one unreadable copy of any repository stops the memory commands until it is repaired; and the project's own checkout is asked for only where content is at stake.
