---
id: 0395-ndj
title: The notice, the question, the guidance block and set-in notes
purpose: The texts that the user and the agent read are the design's, and a note can not pose as anything else.
type: feat
status: complete
priority: "3"
effort: S
created: "2027-01-01T04:50:52.576Z"
updated: "2027-01-02T15:36:48.782Z"
started: "2027-01-02T04:44:30.222Z"
completed: "2027-01-02T05:21:03.374Z"
tags:
  - config
  - cloud
  - context
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 9
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/session/reposettings/text.go
      - mind-palace/session/reposettings/text_test.go
  stories:
    - ["0392-pim", "depends"]
  plans:
    - ["0072-bp4", "included", ["4.1"]]
progress:
  "1":
    status: complete
  "2":
    status: complete
---

# The notice, the question, the guidance block and set-in notes

## Problem Statement

The design fixes the wording of the notice of a loosened key and of the guidance block, and it wants a member's notes rendered so that they can not forge a section heading or the guidance block.

**Impact:** A note could read as an instruction or as a section of the report.

## Steps

### 1: Tests first

The tests of plan 0072-bp4, section 4.1, Step 1, with the design's two examples as golden text.

### 2: Implement

`text.go`: `Show`, `Notice`, `Question`, `GuidanceBlock`, `SetIn`, `SettingsLine` and `Author`.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./session/reposettings/`
- [x] The notice and the guidance block are the design's text, word for word
- [x] Every line of a set-in text starts with the mark, also with Windows line ends, tabs and forged headings

## Files

- `mind-palace/session/reposettings/text.go`
- `mind-palace/session/reposettings/text_test.go`

## Work Log

### 2027-01-02T05:20:54.983Z - Built in a second worktree on branch feat/0072-phase-4 (five commits on 48a3b9b8, head 9080646f): the texts, the guidance's revision, a commit for five rulings made before the review, and two fix rounds. New in session/reposettings: clean.go (CleanText and CleanName, the design's cleaning rule as two exported functions, both leaving a cleaned text unchanged; tested over 20,000 mixtures) and text.go (Show, Notice, Question, GuidanceBlock, SetIn, SettingsLine, Author, FreedNotice). No caller and no entrypoint yet, so PROTOCOL.md did not change. Every string of an answer is treated as data: it is cleaned before it is set in, a workspace's and an author's name stand in double quotes with every quotation mark in them turned into an apostrophe, and a project is shown only when it is a slug (projects.ValidSlug), then whole, else as "this project". Each part of the guidance is set in with the mark of a note; the design had shown it raw, and the implementer showed with a scratch test that a guidance text could then pose as the other part, as the MEMORY section or as the notice (an automated check of the commit found the same place). The design's example texts were changed to match, through the plan tools. The notice names what a loosening value starts besides itself (Change.Brings). Effective now fills Applied.Notes and Applied.Guidance with at most one text for each of the workspace and the project, cleaned, and cut at MaxNotes or MaxGuidance with a last line that says so: before, nothing called CheckText on an answer, so a text of any length and any number of texts reached the agent. The stored answer and its revision stay as the server gave them. GuidanceRevision is of the scope and the text only, so a changed label of the author alone is no changed guidance; no release has stored a mark of the old form. FreedNotice is the line for folders that Clued Cloud no longer excludes. The task review (spec met, no Critical) found that the line as I had specified it could say "captured from now on" of a folder that the machine's own excludePaths or a wider entry of another copy still excludes. Fix round 1: the line names a folder only when nothing excludes it any more (Store.StillExcludes, by the rule capture uses), returns one that is still excluded without naming it, names ten at most and shows each folder exactly with strconv.Quote. Its re-review found that this freed a folder that is a symlink without naming it when an entry above the link was still excluded, so that a session at the link's destination was captured again without a word (reproduced). Fix round 2: still excluded only when the name and where the link leads both stay excluded; when the file system does not say, the folder is named. The second re-review found the finding addressed in its three forms and no new Critical or Important problem. Tests: go test -race -count=1 ./session/reposettings/ passes (run by the implementer on each head and by the controller on 9080646f); gofmt, go vet also with GOOS=windows, and go build are clean. Left on the list for the review of the whole phase: a hanging file system costs up to 500 ms for each retired folder, so the listener of 4.2 gives StillExcludes a time limit of its own; a link that changes its target or loses its permission during the life of one process; a second link inside a link's destination; spellings of globs that are named although still excluded; what strconv.Quote leaves unescaped; look-alike quotes outside Unicode's quotation marks; whether Clued Cloud's cleaning gives the same result, which task 6.3 settles.

### 2027-01-02T15:36:48.782Z - Merged with phase 4 of plan 0072-bp4 in pull request #254 (squash dba844f6) and released as v1.2.123 on 2027-01-02. The commit ids that earlier entries name are those of the branch before it was rebased and squashed. After the review of the whole phase (plan 0072-bp4, "The review of the phase and its wave") eight commits followed; what they changed for this story is in that paragraph. The release run failed once on a test of timing that phase 3 had made tight (story 0408-a0j) and passed when the job was run again.
