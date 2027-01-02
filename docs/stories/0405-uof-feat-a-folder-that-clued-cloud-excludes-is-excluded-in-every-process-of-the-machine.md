---
id: 0405-uof
title: A folder that Clued Cloud excludes is excluded in every process of the machine
purpose: A session that was in a folder Clued Cloud excludes stores nothing, whichever repository its later events are in.
type: feat
status: complete
priority: "3"
effort: M
created: "2027-01-01T20:07:32.891Z"
updated: "2027-01-01T20:54:21.897Z"
started: "2027-01-01T20:17:15.913Z"
completed: "2027-01-01T20:54:21.897Z"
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
      - mind-palace/session/reposettings/folders.go
      - mind-palace/session/reposettings/folders_test.go
      - mind-palace/session/reposettings/copy.go
      - mind-palace/session/reposettings/apply.go
      - mind-palace/cli/hook_repo.go
      - mind-palace/cli/session.go
      - PROTOCOL.md
  stories:
    - ["0393-cfu", "depends"]
  plans:
    - ["0072-bp4", "included", ["3.4"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# A folder that Clued Cloud excludes is excluded in every process of the machine

## Problem Statement

The capture keeps what it knows of an excluded session by the hash of `excludePaths`, and it is built from the configuration of the hook's repository. With a list that differs between repositories, a session that was in a folder Clued Cloud excludes in one repository and then changes into another is judged by the other's list alone, and its whole transcript is sent.

**Impact:** A workspace that excludes a folder would still get what was typed there, once the session changes into another repository.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 3.4, Step 1.

### 2: Implement

`Applied.Excluded`, `Store.Folders` and `Store.KeepFolders` with the file `repositories-folders.json`; `repoFor` keeps its checkout's folders; every configuration of a linked machine joins all of them; PROTOCOL.md.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/reposettings/ ./cli/ ./plugin/`
- [x] VERIFY: `cd mind-palace && go test -race ./...`
- [x] A folder that the copy of one repository excludes is in `excludePaths` of a hook in another repository, and the hash of the list is the same in both
- [x] A session that was in such a folder and has its present event in another repository sends nothing
- [x] The folders hold when the repository of an event can not be told, and when the step was abandoned
- [x] Local mode reads nothing, and a folder that only Clued Cloud excludes is still asked for
- [x] A folder that an answer no longer excludes, also after a cleared copy or a no to the checkout, stays excluded as a retired one until `FreeFolders` removes it; a checkout that is gone keeps its folders; `Store.Logout` removes the file
- [x] A file of folders that is there and can not be read is an error (`ErrFoldersUnknown`), and nothing writes over it; an answer for one project of a checkout leaves the folders of another project there

## Files

- `mind-palace/session/reposettings/folders.go`
- `mind-palace/session/reposettings/folders_test.go`
- `mind-palace/session/reposettings/copy.go`
- `mind-palace/session/reposettings/apply.go`
- `mind-palace/cli/hook_repo.go`
- `mind-palace/cli/session.go`
- `PROTOCOL.md`

## Work Log

### 2027-01-01T20:45:42.912Z - Built in the worktree on branch feat/0072-phase-3 (commits d2700a16 and 5db539c4 on 6e4beded). New file session/reposettings/folders.go: the config folder holds repositories-folders.json (mode 0600), one entry for each login, checkout and project with the folders that Clued Cloud's answer excludes there. Every process of a linked machine joins them to its own excludePaths through JoinFolders (hooks and their background runs, commands, MCP servers), so the hash of the rules is the same everywhere and a session that left such a folder for another repository stays excluded. The rule that was decided while building, after the implementer's report and an automated check of the first commit showed three ways in which a folder would have become free unnoticed: a folder that Clued Cloud excluded on this machine becomes free only by something the user does or is told. So a checkout that is gone keeps its folders; an answer for one project of a checkout never touches another project's; a folder that an answer no longer excludes (also after a cleared copy or a no to the checkout) is retired and still counts, until FreeFolders removes it, which nothing calls before the session-start notice of phase 4; a file that is there and cannot be read is an error (ErrFoldersUnknown), nothing writes over it, and the next story makes the capture wait in that case. Excluded() is every folder the copy excludes, also one the machine's own list holds. Local mode and an unlinked machine read, write and log nothing of it. PROTOCOL.md describes the file. Review (task): approved, no critical or important finding; six small points go to the phase's fix wave, among them that Told can be true for a login the server never answered, a path that is not valid UTF-8, and four PROTOCOL.md sentences that say slightly more than the code keeps. Checks on 5db539c4: gofmt, vet (also for windows), build, go test -race for session/reposettings, agenthook and internal pass; the implementer reports cli, session and plugin passing with -race.
