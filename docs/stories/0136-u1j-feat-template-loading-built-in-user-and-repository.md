---
id: 0136-u1j
title: 'Template loading: built-in, user and repository'
purpose: Users and teams add templates without a clued release.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-15T19:16:32.799Z"
updated: "2026-12-15T20:23:49.798Z"
started: "2026-12-15T20:19:57.993Z"
completed: "2026-12-15T20:23:49.798Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 7
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/ctxtmpl/load.go
      - mind-palace/collect/ctxtmpl/builtin/git-brief.tmpl
      - mind-palace/collect/ctxtmpl/builtin/work.tmpl
      - mind-palace/collect/ctxtmpl/load_test.go
  plans:
    - ["0014-tqk", "included", ["3.1"]]
    - ["0013-r1f", "included"]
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

# Template loading: built-in, user and repository

## Problem Statement

Templates come from three places with different trust: a repository's files run on every machine that checks it out.

This is section 3.1 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

`TestUserReplacesBuiltIn`; `TestRepoCannotReplace` (a repository `git-brief.tmpl` is ignored, and `List` reports it with `Ignored == "name taken by built-in"`; the same for a user template); `TestRepoAdds`; `TestNameIsValidated` (`../x`, `a/b`, `A`, empty give an error that names the template); `TestRepoSymlinkOutsideIsRefused`; `TestFrontMatter` (every key; no front matter; CRLF line endings; an unknown key is ignored; a bad value is an error naming the file); `TestLimits` (a file over 256 KiB is refused; a repository template's `budget` over 10s is cut to 10s).

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/ctxtmpl/`

### 3: Implement

Names match `^[a-z0-9][a-z0-9_-]*$`, with the inline `filepath.IsLocal` guard CodeQL needs. Open user and repository files with `os.OpenInRoot`. Built-ins are embedded. `git-brief`: branch, clean or changed files (first 20), PR, last 5 commits, `maxChars` 1500. `work`: branch, active stories, active plans, newest handoff or pinned note, `maxChars` 2500.

### 4: Run the tests and see them pass

`go test -race ./collect/ctxtmpl/`

### 5: Commit

`git commit -s -m "context: template loading, built-in, user and repository"`

## Acceptance Criteria

- [x] A user template replaces a built-in one; a repository template never replaces either, and the list says it is ignored
- [x] A name or symlink that leaves the template directory is refused
- [x] `git-brief` and `work` ship built in
- [x] VERIFY: `cd mind-palace && go test -race ./collect/ctxtmpl/`

## Files

- `mind-palace/collect/ctxtmpl/load.go` - new
- `mind-palace/collect/ctxtmpl/builtin/git-brief.tmpl` - new
- `mind-palace/collect/ctxtmpl/builtin/work.tmpl` - new
- `mind-palace/collect/ctxtmpl/load_test.go` - tests

## Work Log
