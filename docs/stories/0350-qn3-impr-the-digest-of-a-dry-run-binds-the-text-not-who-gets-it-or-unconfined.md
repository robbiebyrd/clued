---
id: 0350-qn3
title: The digest of a dry run binds the text, not who gets it or --unconfined
purpose: A send goes only to the reviewers, and with the access, that the user confirmed.
type: impr
status: complete
priority: "3"
effort: M
created: "2026-12-28T15:59:00.679Z"
updated: "2026-12-28T17:45:51.982Z"
started: "2026-12-28T16:24:31.761Z"
completed: "2026-12-28T17:23:30.596Z"
tags:
  - review
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    files:
      - mind-palace/planreview/planreview.go
      - mind-palace/cli/plan_review.go
      - skills/clued-brainstorm/SKILL.md
      - PROTOCOL.md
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

# The digest of a dry run binds the text, not who gets it or --unconfined

## Problem Statement

`plan review --expect <digest>` refuses a text that is not the one of the dry run. The digest is of the masked prompt alone. It changes with `--repository`, because the prompt says whether the repository can be read, but not with the list of reviewers or with `--unconfined`. `--expect` is optional. All three reviewers of the real review of design 0043-r7l on 2026-12-28 (codex, claude, antigravity) named this.

**Impact:** With the digest of a dry run a send can name another reviewer, so the text goes to a company that the user did not confirm, or add `--unconfined`. The binding then rests on the agent following the skill's text.

## Steps

### 1: Decide

With the user: what the digest binds (the reviewers and their models, `--unconfined`), whether the dry run then needs `--reviewer`, and whether a send without `--expect` is refused, asked about on a terminal, or allowed as today.

### 2: Tests first

A send with the digest of a dry run for other reviewers, or with `--unconfined` added, is a Conflict and starts nobody.

### 3: Build

The digest in `planreview`, the dry run's output, the command's checks.

### 4: Skill, guides and protocol

The skill passes the same reviewers to the dry run; PROTOCOL.md and the guide say what the digest binds. Design 0043-r7l says the same.

## Acceptance Criteria

- [x] VERIFY: `cd mind-palace && go test -race ./planreview ./cli ./plugin`
- [x] VERIFY: A test shows that a send with the digest of a dry run for other reviewers, or with `--unconfined` added, is refused and contacts nobody

## Files

- `mind-palace/planreview/planreview.go`
- `mind-palace/cli/plan_review.go`
- `skills/clued-brainstorm/SKILL.md`
- `PROTOCOL.md`

## Work Log

### 2026-12-28T16:24:34.728Z - Step 1, decided by Robbie on 2026-12-28 in the question dialog. The digest binds the masked text, the reviewers with their models, --repository and --unconfined: a send that differs in any of them is refused and contacts nobody, and the dry run takes the same --reviewer flags as the send. A send without --expect is always refused, also by hand. Started by an Opus agent on branch feat/0350-digest-binds-recipients, from main at 1a87126d (clued v1.2.88); the lead reviews, pushes and opens the pull request.

### 2026-12-28T16:49:21.818Z - Built by an Opus agent; commit a93958d4 on feat/0350-digest-binds-recipients, not pushed yet. The digest is versioned and covers one record for each reviewer: name, company, model, --repository, --unconfined and the masked text. A send without --expect is a BadRequest (exit 2), a send that differs from its dry run a Conflict (exit 9); in both cases no reviewer is checked or started. The dry run shows recipients and unconfined, and prints no digest without a reviewer. An automated security review of the commit and the agent's own report named two gaps, which the agent is closing in a second commit on the lead's word: the folder that --repository opens is bound and shown, and who really gets the text from claude (a cloud, a gateway) is bound and shown. The plan's id joins the digest too, because 0351-2hr keys a run's file by it.

### 2026-12-28T17:18:53.511Z - Finished by its agent in two more commits and reviewed by the lead; rebased onto main (71d6c786), pull request 212. The digest (now clued plan review v4) is taken of the requests themselves and also covers the plan's id, the resolved folder of --repository, the cloud that gets the text from claude in place of Anthropic, and the address variables that reach a CLI: ANTHROPIC_BASE_URL and OPENAI_BASE_URL, and with a cloud on that cloud's own (Bedrock with Mantle and the two AWS endpoint variables, Vertex, Foundry with its resource). The dry run shows them as provider, gateway and repository_path. Reviewers start in the resolved folder; its path becomes <repository> in what a reviewer writes; a reason is cut at 1000 bytes after it is masked (TestAReasonIsMaskedBeforeItIsCut). Two automated security reviews of the commits and the agent of 0351-2hr named the gaps that these commits close. Not bound, and stated in PROTOCOL.md: a CLI's own settings files, a proxy, a cloud's account or region, ANTHROPIC_UNIX_SOCKET. Not tried: a real send, a real cloud or gateway.

### 2026-12-28T17:23:13.325Z - Merged on 2026-12-28 as 5cfac47f, pull request 212, after all 19 checks passed. Criteria: go test -race ./planreview ./cli ./plugin passed on the agent's machine, on the lead's after the rebase, and in CI; the tests of binding_test.go and cli/plan_review_binding_test.go show that a send with the digest of a dry run for other reviewers, another model, another folder or cloud, or with --unconfined added, is a Conflict and starts nobody, and that a send without --expect is refused.

### 2026-12-28T17:45:51.982Z - Released in clued v1.2.91.
