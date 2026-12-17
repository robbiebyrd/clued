---
id: 0132-w1z
title: Fingerprints of git refs and files
purpose: A cheap check tells whether cached context is still true.
type: feat
status: complete
priority: "3"
effort: M
created: "2026-12-15T19:16:28.462Z"
updated: "2026-12-15T19:55:05.472Z"
started: "2026-12-15T19:30:00.861Z"
completed: "2026-12-15T19:55:05.472Z"
tags:
  - context
  - templates
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 3
links:
  repo:
    remote: https://github.com/robbiebyrd/clued.git
    files:
      - mind-palace/collect/fingerprint/fingerprint.go
      - mind-palace/collect/fingerprint/git.go
      - mind-palace/collect/fingerprint/fingerprint_test.go
  plans:
    - ["0014-tqk", "included", ["1.3"]]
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

# Fingerprints of git refs and files

## Problem Statement

Changes made outside Claude Code fire no hook, so cached git and file context has to be checked when it is read, without starting a process.

This is section 1.3 of plan 0014-tqk, which holds the exact types and signatures to build and the constraints every story shares.

## Steps

### 1: Write the failing tests

Real temporary repositories. `TestGitChanges`: the fingerprint differs after a commit, a checkout, a commit to the base branch made from a second worktree, `git fetch origin main:main`, `git pack-refs --all` followed by a commit, and `git remote set-url`. `TestGitStable`: it is equal after `git status`, and after editing a tracked file without staging. `TestGitFromSubdirectoryAndWorktree`: a subdirectory of the repository and a linked worktree both work. `TestGitUnknownLayout`: a repository with `extensions.refStorage = reftable` gives `ok == false`. `TestFiles`: differs when a file is edited, created or removed.

### 2: Run the new tests and see them fail

They fail to compile or on the named assertions, not on setup.

`go test ./collect/fingerprint/`

### 3: Implement

File reads only, no process. Walk up from root to `.git`; a `.git` file names the git dir, whose `commondir` file names the shared one. Hash: `HEAD`; the ref it names; `refs/remotes/origin/HEAD` and the ref it names; `refs/heads/main` and `refs/heads/master`; the local branch that `origin/HEAD` points at; the common `config`. Read each ref as a loose file, else from `packed-refs`. No repository hashes to a constant with `ok == true`. `ok == false` means the caller must collect again.

### 4: Run the tests and see them pass

`go test -race ./collect/fingerprint/`

### 5: Commit

`git commit -s -m "context: fingerprints of git refs and files"`

## Acceptance Criteria

- [x] The git fingerprint changes after a commit, a checkout, a fetch or another worktree moving the base branch, packed refs and a new remote URL
- [x] It does not change after `git status` or an unstaged edit
- [x] An unknown ref storage format makes the caller collect again
- [x] VERIFY: `cd mind-palace && go test -race ./collect/fingerprint/`

## Files

- `mind-palace/collect/fingerprint/fingerprint.go` - new
- `mind-palace/collect/fingerprint/git.go` - new
- `mind-palace/collect/fingerprint/fingerprint_test.go` - tests

## Work Log
