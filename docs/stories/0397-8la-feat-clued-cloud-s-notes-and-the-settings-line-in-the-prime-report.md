---
id: 0397-8la
title: Clued Cloud's notes and the settings line in the prime report
purpose: Agents read a workspace's and a project's notes as facts, and see which settings the cloud changed.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:50:56.561Z"
updated: "2027-01-02T15:36:53.367Z"
started: "2027-01-02T08:47:23.769Z"
completed: "2027-01-02T09:51:28.425Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 11
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/collect/ctxdata/ctxdata.go
      - mind-palace/collect/prime/prime.go
      - mind-palace/collect/prime/prime_test.go
      - mind-palace/collect/ctxtmpl/builtin/prime/107-cloud-notes.tmpl
      - mind-palace/collect/ctxtmpl/builtin/prime/020-clued.tmpl
      - mind-palace/collect/ctxtmpl/builtin/prime/main.tmpl
      - mind-palace/cli/context.go
      - mind-palace/cli/hook_prime_golden_test.go
      - mind-palace/session/sessionmcp/sessionmcp.go
      - docs/context-templates.md
  stories:
    - ["0393-cfu", "depends"]
    - ["0395-ndj", "depends"]
  plans:
    - ["0072-bp4", "included", ["4.3"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# Clued Cloud's notes and the settings line in the prime report

## Problem Statement

The prime report has no place for text entered in Clued Cloud and does not say which settings came from there. Context templates have no source for either.

**Impact:** Notes entered in the app would reach nobody.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 4.3, Step 1, the report as golden text.

### 2: Implement

`ctxdata.Cloud`, `prime.Collector.Cloud`, the section file `107-cloud-notes.tmpl` and the line in `020-clued.tmpl`, added the way the `Links` source was.

### 3: The guide

`docs/context-templates.md` gets the `.Cloud` source and the new section.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./cli/ ./collect/... ./session/sessionmcp/`
- [x] The section `CLOUD NOTES` stands before `MEMORY`, names who may have written it, and is removed by `cloudContext: false`
- [x] A note with a forged heading stays inside its section
- [x] The `CLUED` section names the settings the cloud changed, and says when the server was not reached
- [x] `docs/context-templates.md` describes the `.Cloud` source

## Files

- `mind-palace/collect/ctxdata/ctxdata.go`
- `mind-palace/collect/prime/prime.go`
- `mind-palace/collect/prime/prime_test.go`
- `mind-palace/collect/ctxtmpl/builtin/prime/107-cloud-notes.tmpl`
- `mind-palace/collect/ctxtmpl/builtin/prime/020-clued.tmpl`
- `mind-palace/collect/ctxtmpl/builtin/prime/main.tmpl`
- `mind-palace/cli/context.go`
- `mind-palace/cli/hook_prime_golden_test.go`
- `mind-palace/session/sessionmcp/sessionmcp.go`
- `docs/context-templates.md`

## Work Log

### 2027-01-02T09:51:14.831Z - Built in the worktree on branch feat/0072-phase-4 (commits ce77d4ad, 4907f882, 4103c68d, 344866a9 on df8fae6b). The prime report has a section CLOUD NOTES before MEMORY (template 107-cloud-notes.tmpl): its first line is what reposettings.Author gives (written in clued cloud by members of workspace "Acme", the name in quotes), the workspace's note stands before the project's, each under its name and every line set in. The section is gone with cloudContext off, with an expired copy and where there are no notes, and it is cut with the rest of the report by the budget. The CLUED section has a line cloud settings: that names each key Clued Cloud changed with its source; a value that is held back says so, and at the session start whose notice announces a value the line still says held back, since that event goes without it (the report takes the state that the call already has). The data comes from a new source, .Cloud (ctxdata.Cloud with Notes, Changed, Author, Workspace, Line, FetchedAt, Unreached, and Capture and Reason), filled by the hook from the call's own state and elsewhere by repocall.Process.ShownFor for the folder; the prime_context tool gets it through Tools.Cloud, and its description is unchanged. What the report shows in which state is a rule and lives in session/repocall/shown.go; cli and the collector translate. New beside the plan: the CLUED section says what becomes of the capture, with the reason that hook.log gets, from the same function. In a hook: capture: waiting, <reason and remedy>, or capture: under the strictest settings this machine has, <reason>. Outside a hook (context prime, prime_context) no request is made, so the line says waiting only where a hook waits whatever the server answers (the folders file can not be read; git is missing and the strictest settings can not be read; the repository's own configuration does not load), and otherwise the condition: depends on the server (a damaged copy, the folder repositories, the file of decisions) or depends on the next hook (git that was slow here), with the reason and the remedy. Where nothing is captured there is no such line: a folder that the machine's own excludePaths cover, and CLUED_NO_CAPTURE=1. The implementer sorted each case by a run with the server answering, and the table is in PROTOCOL.md. Two texts of session/reposettings are right now: a repositories.seq or repositories.lock that can not be written is named as that file, not as the folder of the config file, and the repair of an unreadable folder of copies says its order (the two files first, then the folder). The reason for a repository configuration that does not load now says "the repository's mind-palace.config.yaml, or the file in its place". Documents: PROTOCOL.md, docs/context-templates.md (the source and its fields), docs/context.md, docs/session-capture.md, the README's map and two skills that list the report's sections. Reviews: the task review ran a session start with hostile notes (forged headings after unusual line breaks, a fake clued header, a fake trimmed mark, template syntax, a workspace name with a quote and line breaks) and no line of them left its indent; it found the line about the capture untrue in two situations (outside a hook it said waiting while hooks were sending; in an excluded folder it said that data goes out), fixed in round 1 with a correction of the controller's own list (the folders file), and the re-review by the same reviewer with an 11-state probe found both addressed. Checks: gofmt, go vet also for Windows, go build, go test -race for every package with MongoDB (the controller on 4907f882 and on 344866a9). Left open, on the list for the review of the phase: server not reached is missing from the settings line when the failure itself could not be recorded; the configuration reason does not name the file that is there; hook.log still says in an excluded folder that data goes out; a lock or repositories.seq that can not be written has no line outside a hook; most of the collector's tests were written after the code; one test of the slow git depends on a real one-second sleep. context prime and prime_context store the whole report, so the notes are stored in the account of whoever ran it, masked and left out like any event: decided to stay, documented in the next story, and named for the owner at the end.

### 2027-01-02T15:36:53.367Z - Merged with phase 4 of plan 0072-bp4 in pull request #254 (squash dba844f6) and released as v1.2.123 on 2027-01-02. The commit ids that earlier entries name are those of the branch before it was rebased and squashed. After the review of the whole phase (plan 0072-bp4, "The review of the phase and its wave") eight commits followed; what they changed for this story is in that paragraph. The release run failed once on a test of timing that phase 3 had made tight (story 0408-a0j) and passed when the job was run again.
