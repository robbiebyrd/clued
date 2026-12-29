---
id: 0377-xdd
title: After a daemon restart a session that was in an excluded folder is stored again until its transcript is read
purpose: A Claude Code session that was in a folder under excludePaths stays out of the store across a restart of the daemon.
type: bugs
status: complete
priority: "2"
effort: M
created: "2026-12-29T03:54:03.305Z"
updated: "2026-12-29T06:24:10.018Z"
started: "2026-12-29T03:56:21.209Z"
completed: "2026-12-29T06:24:10.018Z"
tags:
  - privacy
  - daemon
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
      - mind-palace/session/daemon/codexgate.go
      - mind-palace/session/daemon/daemon.go
      - mind-palace/session/ingest/ingest.go
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
  "4":
    status: complete
  "5":
    status: complete
---

# After a daemon restart a session that was in an excluded folder is stored again until its transcript is read

## Problem Statement

The store remembers which sessions are excluded only in memory (`redact.Store.excluded`; PROTOCOL.md says `in that process`). After a restart the first event that the daemon sees counts as the session's first. Reproduced by the lead on 2026-12-29 with a second daemon over the same store and the same transcripts. Of a Claude Code session that began in an excluded folder the first daemon stores nothing, also not an event from another folder. The second daemon stores the first hook event from outside the folder, with its prompt, a `SessionStateChanged` event and the session's record (`cwd`, `transcript_path`, whose folder is the encoded name of the folder that the session began in). Then the transcript reader comes to a line that names the folder, and the session is excluded again: a later event from outside is dropped and no line is stored. A session that entered the folder later, and was excluded from there, is in the same case. Nothing from inside the folder is stored. A Codex session is not in this case: the Codex gate looks through the session's files before it stores a hook event, in each process.

**Impact:** After each restart (an update, a reboot, a crash) one or a few events, with a prompt or a tool's input, and the record of a session that the user keeps out of the store get into it, and in remote mode to the server.

## Steps

### 1: Decide

Decided by Robbie on 2026-12-29 in the question dialog: read the transcript first. Before the daemon stores anything of a Claude Code session that it has not seen in this run, it reads the session's transcript for excluded folders, as the Codex gate does for Codex. Not chosen: a file that remembers the ids of excluded sessions.

### 2: Reproduce

A failing test: a second daemon over the same store and transcripts, a session whose transcript names an excluded folder, an event from another folder.

### 3: Build

In `session/`, behind `ingest.Service.MayStore` as the Codex gate is. Only with `excludePaths` set. The folders of a line are those the store reads from it. An event that cannot be judged in its time waits in the write-ahead log, as an event of Codex does. Say what happens when the transcript is missing, not there yet, or cannot be read, and measure the cost for the first event of a session after a restart. No new entrypoint, flag or config key.

### 4: Other paths

Which other processes store hook events of a Claude Code session (a relay without the daemon, the flush of the write-ahead log, remote mode, a server with its own excludePaths), whether each is covered, and what stays.

### 5: Docs

PROTOCOL.md (the `excludePaths` row, and the section of the daemon's event route) and the capture guide in the same commit.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/...`
- [x] VERIFY: A test restarts the daemon over the same store: of a session whose transcript names an excluded folder the second daemon stores nothing, neither an event nor the record nor a line
- [x] VERIFY: A session whose transcript names no excluded folder is stored by the second daemon as before, and the time its first event waits is measured for a small and for a large transcript

## Files

- `mind-palace/session/daemon/codexgate.go`
- `mind-palace/session/redact/store.go`
- `mind-palace/session/ingest/ingest.go`

## Work Log

### 2026-12-29T03:54:05.420Z - Filed on 2026-12-29 by Robbie's answer in the question dialog (file and fix it), found by the lead in the review of 0375-msv and reproduced with a scratch test in session/daemon: the first daemon stored nothing of a session that began in /secret; a second daemon over the same store stored the prompt event from another folder, a SessionStateChanged event and the record, and after the transcript reader met the line of /secret it dropped a later event from outside; no line was stored. Design decided by Robbie in a second question: read the transcript first, as the Codex gate does; not a file of excluded ids. The agent starts when pull request 234 (0375) has merged, since both change session/redact/store.go and session/ingest.

### 2026-12-29T03:56:23.590Z - Started on 2026-12-29 with an Opus agent in its own worktree, branch fix/0377-excluded-across-a-restart, on main at 722d419c (the merge of 0375).

### 2026-12-29T04:27:08.586Z - Built for local mode by the Opus agent in one commit, 2d3ef8f4, not pushed. A gate behind ingest.Service.MayStore (session/daemon/transcriptgate.go) reads a session's transcript and those of its subagents before the daemon stores the first thing of it, by the store's own rule for a line (redact.Store.LineExcluded), once in a run, and tells the store. In the reproduction the second daemon stored the prompt, a SessionStateChanged event and the record before, and nothing after. Waits measured by the agent: 2 to 3 ms for 100 kB, 40 to 49 ms for 5 MB, 347 to 378 ms for 50 MB; after 1 s the event waits in the write-ahead log and the read goes on. Decided by Robbie on 2026-12-29 in the question dialog: (1) hold this story until remote mode is fixed too, so that one release closes both (not chosen: to merge it now and fix remote mode next, or to leave remote mode documented); (2) telemetry records that cannot be judged in time are stored as built (not chosen: to answer 503 so that the exporter sends again). An automated security review named two places that fail open: the telemetry, which is Robbie's answer (2), and the search for a transcript by its session's name, which passes over a folder that cannot be listed. The lead has the second changed: an error of the projects directory itself and any error that is not 'not there', 'no folder' or 'no permission' make the event wait.

### 2026-12-29T04:40:44.078Z - The lead rebased the branch on main (v1.2.110) as f8c2f089 on 2026-12-29: build, vet and go test -race of session/daemon, redact, tail, ingest and catchup pass. The agent goes on, on the same branch, with the change to the search by the session's name and with 0379-yer.

### 2026-12-29T05:54:49.021Z - Rebased by the lead on main at v1.2.111 as f9ab53ae (four commits with 0379-yer), pull request 238 opened on 2026-12-29 at about 05:57 UTC. The full race suite passes in a network namespace of its own but for TestTrustedLinkOwner, which fails there because root's files show as nobody's, and passes on the host; the MongoDB suite passes.

### 2026-12-29T06:24:09.015Z - Merged as fe56d340 (pull request 238, 19 checks passed) and released in v1.2.113 on 2026-12-29; all jobs of the release run passed. The race suite of the module and the MongoDB suite pass on the merged tree.
