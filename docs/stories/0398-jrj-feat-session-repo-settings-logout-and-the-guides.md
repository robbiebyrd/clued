---
id: 0398-jrj
title: session repo-settings, logout and the guides
purpose: A user can see what the cloud sets in a repository, allow or refuse a checkout, and accept a loosened value without hooks.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T04:50:58.375Z"
updated: "2027-01-02T15:36:54.416Z"
started: "2027-01-02T09:51:34.749Z"
completed: "2027-01-02T10:53:55.304Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 12
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/cli/session_repo.go
      - mind-palace/cli/session_repo_test.go
      - mind-palace/cli/session.go
      - mind-palace/cli/session_login.go
      - mind-palace/cli/session_login_test.go
      - PROTOCOL.md
      - docs/session-capture.md
      - docs/server.md
      - docs/other-agents.md
  stories:
    - ["0394-w3t", "depends"]
    - ["0395-ndj", "depends"]
  plans:
    - ["0072-bp4", "included", ["4.4"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
---

# session repo-settings, logout and the guides

## Problem Statement

Nothing shows what applies in a repository and why. A checkout whose slug is not from its origin has no way to be allowed, a client without hooks no way to accept a loosening value, and a logout leaves the copies behind.

**Impact:** The yes for a checkout and the record of an announced value could not be given by a person.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 4.4, Step 1.

### 2: Implement

`session repo-settings [--cwd dir] [--refresh] [--allow | --deny] [--accept]` in `cli/session_repo.go`, and `Store.Logout` in `session logout`.

### 3: The guides

PROTOCOL.md sections 9 and 11.3, `docs/session-capture.md`, `docs/server.md` and `docs/other-agents.md`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./...`
- [x] VERIFY: `cd mind-palace && go vet ./... && GOOS=windows go vet ./...`
- [x] Without a flag the command sends nothing and writes nothing
- [x] Logout removes the copies and the decisions, with and without `--keep-config`, and a fetch that ends after it writes nothing
- [x] `--accept` accepts no value and no guidance in a checkout that needs a yes and has none, and says the true reason with a way out that works; folders that Clued Cloud no longer excludes are named and freed in every state of the checkout
- [x] PROTOCOL.md describes the command (section 9) and every file of the store beside the config file (section 11.3), and the guides are updated

## Files

- `mind-palace/cli/session_repo.go`
- `mind-palace/cli/session_repo_test.go`
- `mind-palace/cli/session.go`
- `mind-palace/cli/session_login.go`
- `mind-palace/cli/session_login_test.go`
- `PROTOCOL.md`
- `docs/session-capture.md`
- `docs/server.md`
- `docs/other-agents.md`

## Work Log

### 2027-01-02T10:53:09.047Z - Built in the worktree on branch feat/0072-phase-4 (commits 17786e3c, b692a8a6, 8732970d, 3de76dda on 344866a9). session repo-settings [--cwd dir] [--refresh] [--allow | --deny] [--accept] prints what applies in a repository: project, source, root, workspace, authority, allowed, state (local, none, other, undecided, fresh, expired), last_answered, settings (each key with its value, its source, the machine's own value, whether it applies, whether it is held back and why), notes, guidance, cloud_context, and beside the plan's fields folders (what the copy excludes, and the retired folders of every checkout) and capture with its reason (what the report of a session start says outside a hook, from the same function; with --refresh what the request settled, also a repositories.seq or lock that can not be written). The rules are in session/repocall/report.go (Process.Report) and session/reposettings/standing.go; cli/session_repo.go keeps the flags, the printing and the exit codes. Without a flag the command writes nothing: until now even the look wrote repositories-folders.json, and a test now compares the bytes of every file in nine states. --allow and --deny record the answer for a checkout whose project name is not from its origin; they ask the server first when no copy names an authority, and record nothing without one, for an excluded folder, or where the origin names the project. --accept is the notice for an agent without hooks: it prints the loosened values, the guidance and the line for folders that are captured again, and only then records and frees, through the listener's own functions; with an output that can not be written nothing is recorded and the exit code is 10 (with --allow --accept the yes is recorded before, stands, and the error says so). What is told applies from the next call on. session logout removes everything the machine keeps of any repository's settings: the copies, the failure records, the decisions, the folders file, repositories.seq and temporary files of a write that was cut off; only repositories.lock stays, since it is held during the removal, and the test lists the config folder and excepts it by name. A fetch that ends after a logout writes nothing. The first commit puts a rule right that phase 3 left: a waiting event of a subfolder of a repository without an origin goes by the project of that folder, whichever hook sends it. Two things were found by the task review, both with probes, and fixed in round 1. A hook whose fetch number disappeared while the answer was on its way (repositories.seq removed by hand, or a logout on a machine that stays linked) dropped the answer and sent its event under the machine's own configuration, unmasked; now such an answer is one that could not be kept, so the hook goes by it for that call, nothing is written, and the next call asks again (also for a stale copy confirmed by a 304 after a logout, which the implementer found). And --accept refused to free a folder in a checkout without a yes, also where a yes was on record and the server no longer knew the project, with a false reason and a remedy that failed; now it names and frees folders in every state of the checkout, as the listener does, and for values and guidance that wait it says the true reason (undecided, refused, no authority) and a way out that works (accepted.not_accepted). This replaces the plan's "refused in a checkout without a yes" for folders. A test pins what PROTOCOL.md says of a repositories-folders.json that can never be replaced: each call sends its own event and ends, all waiting events and the session's new lines stay until the file is repaired, nothing is lost. Documents: PROTOCOL.md (the command in section 9 with its result and exit codes, a new section 11.3 for the files of the store, sections 2.6 and 8 made exact), docs/session-capture.md (what a workspace and a project can set, the order, the joined lists, the 24 hours, the yes, what a person sees at a session start in Claude Code and in Codex), docs/server.md, docs/other-agents.md, docs/context.md (a stored report holds the notes), two skills. The sentence of PROTOCOL.md that the command's output holds no text of the answer and no path of a folder is gone, since the design's result holds values, notes and guidance; that is put to the owner before the phase merges. Reviews: the task review (two Important), fix round 1, the re-review by the same reviewer with its probes run again (both addressed, nothing new of weight). Checks: gofmt, go vet also for Windows, go build, go test -race for every package with MongoDB (the controller on b692a8a6 and on 3de76dda). Left open, on the list for the review of the phase: a fetch number can be reused after logout --keep-config; at equal numbers an answer in hand wins over a newer copy on disk in a long-lived process; a retired folder that an answer in hand excludes again is named and freed; "holds for the whole checkout" is untrue where a folder's name gives the project; applies is wrong for a list with one unusable entry; a look does not show a folder that no hook has retired yet; the folders file that can never be replaced is named only in hook.log.

### 2027-01-02T15:36:54.416Z - Merged with phase 4 of plan 0072-bp4 in pull request #254 (squash dba844f6) and released as v1.2.123 on 2027-01-02. The commit ids that earlier entries name are those of the branch before it was rebased and squashed. After the review of the whole phase (plan 0072-bp4, "The review of the phase and its wave") eight commits followed; what they changed for this story is in that paragraph. The release run failed once on a test of timing that phase 3 had made tight (story 0408-a0j) and passed when the job was run again.
