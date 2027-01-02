---
id: 0396-nc3
title: 'The cloud-settings listener: notice, question and guidance at a session start'
purpose: A loosened setting is announced before it applies, on Claude Code and on Codex, and the guidance reaches the agent.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:50:55.034Z"
updated: "2027-01-02T15:36:51.622Z"
started: "2027-01-02T07:33:16.380Z"
completed: "2027-01-02T08:47:13.963Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 10
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/cli/hook_cloud.go
      - mind-palace/cli/hook_cloud_test.go
      - mind-palace/cli/hook_listeners.go
      - mind-palace/cli/hook_run_test.go
      - PROTOCOL.md
      - docs/session-capture.md
  stories:
    - ["0393-cfu", "depends"]
    - ["0395-ndj", "depends"]
  plans:
    - ["0072-bp4", "included", ["4.2"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# The cloud-settings listener: notice, question and guidance at a session start

## Problem Statement

Nothing tells the user that the cloud loosened a key, so such a value is held back for ever, and the guidance has no way into a session. Codex shows no message of a hook at a session start, so there the message to the user comes with the first prompt.

**Impact:** Until this is built no loosening value of a workspace or a project ever applies, and no guidance is read.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 4.2, Step 1, for both agents.

### 2: Implement

`listenCloudSettings` in `cli/hook_cloud.go` and its entry in `hookRegistry`: synchronous, priority 15, 500 ms, on `session.start` and `prompt.submitted`.

### 3: PROTOCOL.md and the guide

The listener in section 2.6 and the notice in `docs/session-capture.md`, in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./cli/ ./plugin/ ./agenthook/...`
- [x] VERIFY: `cd mind-palace && go test ./cli/ -run 'TestHooksJSONIsGenerated|TestCodexSyncDeadlinesFitTheEntryTimeout'`
- [x] The notice is not removed by `primeOnStart`, `primeTemplate` or `cloudContext`
- [x] The user is told only when the set of loosened values changed
- [x] Codex gets the notice as context at its session start and as a message with its first prompt, and the value is recorded only then
- [x] An announced value applies from the next hook call
- [x] `cloudContext: false` removes the guidance block
- [x] The guidance block counts against the context budget before the prime report

## Files

- `mind-palace/cli/hook_cloud.go`
- `mind-palace/cli/hook_cloud_test.go`
- `mind-palace/cli/hook_listeners.go`
- `mind-palace/cli/hook_run_test.go`
- `PROTOCOL.md`
- `docs/session-capture.md`

## Work Log

### 2027-01-02T08:46:59.497Z - Built in the worktree on branch feat/0072-phase-4 (commits ad2f2de0, ec48e498, 69f78eea, df8fae6b on ed44c7f3). The listener cloud-settings runs at a session start and at a prompt (sync, priority 15, 0.5 s, skipped where nothing is captured). What it tells is decided in mind-palace/session/repocall/tell.go (Process.Tell decides, Process.Keep writes) and cli/hook_cloud.go only turns the result into the hook's reply. At a session start in Claude Code the context gets the notice of values that loosen what leaves the machine, the line for folders that Clued Cloud no longer excludes, and the guidance; the user gets the notice when a value in it is new, the line, and the question for a checkout whose project name does not come from its origin (only when the checkout is undecided, the copy names its authority and the answer sets something; not while the file of decisions can not be read). Codex shows no message at a session start, so there the context gets the texts and nothing is recorded; its first prompt carries the notice, the line and the question to the user. Where the step before the listeners could not tell the repository, or went on under the strictest settings, the listener adds, says and records nothing. Three things were decided while building it. First, the order: nothing that says "the user was told" is written before the reply was written. The listener hands its writes to the dispatcher in Response.AfterReply, and the dispatcher, which prints the reply, runs them after it within what is left of the listener's half second; a reply that could not be written, a cancelled run or no time left record nothing, so the notice comes again. Before this the record was written by the listener itself, up to four seconds before the reply (the context report runs after it), and an agent that ended the hook in between would have left a value counted as announced that nobody saw. Second, found by the task review with whole hook runs: the event that tells was itself captured under what it told (Codex's first prompt was stored with its token unmasked; a waiting event of a second clone went out unmasked in the start that announced the value; a freed folder's older lines left with the event that named it). Now the record of a value and of a freed folder holds a hash of the telling event and the time, and a call goes without what was told when it began before that time or is the background run of that event; a later event has another hash and begins later; the hold ends after ten minutes. A freed folder's entry stays in repositories-folders.json with that mark until the next write after the hold, and an older clued that reads it keeps the folder excluded. Third, found by the implementer: the capture of the session start that announces a value did not count as a call of that start; it does now. The time of a session start is 2 + 3 + 0.5 + 4 = 9.5 s and of a prompt 5.5 s for both agents, inside Codex's 10 s (TestCodexSyncDeadlinesFitTheEntryTimeout passes); hooks/hooks.json is regenerated from the registry (SessionStart 30 s, UserPromptSubmit 24 s). PROTOCOL.md section 2.6 and docs/session-capture.md say the listener, the order and the rule; three sentences of the guide that were true of v1.2.122 only are gone ("In this release a value can only make the capture stricter", "can tighten", "No version of clued reads the key yet"), as the design has it. The first commit holds the five points that the review of the move left: who may set the exported fields of repocall.Process, CallFolder and Process.SendByFolder moved out of cli, one row of the table of lasting reasons, two old names, two files in the README's row. Reviews: the task review (two Important findings, one cause), fix round 1, and the re-review by the same reviewer with its probes run again (both addressed, nothing new of weight). Checks: gofmt, go vet also for Windows, go build, go test -race for every package with MongoDB (the controller on 69f78eea and on df8fae6b). Left open, on the list for the review of the phase: session backfill, which hooks/session-start also starts, does not know the event and can import a named folder's older sessions if it begins after the record; a command that already ran for more than ten minutes when the user is told is not held; two Codex sessions side by side are asked again at each prompt; an agent that ends the hook between the record and the process's end can discard a reply it already has. The question names session repo-settings --allow and --deny, which the story 0398-jrj adds, so this is released only together with it. Whether each agent really shows the message is a check for a person: added to story 0285-bbw.

### 2027-01-02T15:36:51.622Z - Merged with phase 4 of plan 0072-bp4 in pull request #254 (squash dba844f6) and released as v1.2.123 on 2027-01-02. The commit ids that earlier entries name are those of the branch before it was rebased and squashed. After the review of the whole phase (plan 0072-bp4, "The review of the phase and its wave") eight commits followed; what they changed for this story is in that paragraph. The release run failed once on a test of timing that phase 3 had made tight (story 0408-a0j) and passed when the job was run again.
