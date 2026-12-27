---
id: 0069-8a8
title: Implement plan review by other models
type: impl
status: pending
priority: "3"
created: "2026-12-27T20:20:09.561Z"
updated: "2026-12-27T20:20:09.561Z"
tags:
  - plans
  - review
  - skills
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
  plans:
    - ["0043-r7l", "parent"]
progress:
  "1":
    status: pending
  "1.1":
    status: pending
  "2":
    status: pending
  "2.1":
    status: pending
  "2.2":
    status: pending
  "2.3":
    status: pending
  "3":
    status: pending
  "3.1":
    status: pending
  "3.2":
    status: pending
  "4":
    status: pending
  "4.1":
    status: pending
  "5":
    status: pending
  "5.1":
    status: pending
  "5.2":
    status: pending
  "6":
    status: pending
  "6.1":
    status: pending
  "6.2":
    status: pending
---

# Implement plan review by other models

## Summary

**Goal:** `mind-palace plan review` sends a masked design to one or more reviewers (Codex, Claude Code, OpenAI, Anthropic, Gemini by API and CLI, and Antigravity if it can run without a terminal) and returns their findings in one format, and the brainstorming skill works through them with the user.

**Problem:** See 0043-r7l: the model that wrote a design is the only one that judges it.

**Approach:** Eleven stories. A try-out of the CLIs settles what their documentation leaves open. The core, the settings and the commands come next and are tested with a fake reviewer. Then Codex and Claude Code, and the OpenAI and Anthropic APIs, side by side. The skill's review step follows. Google's reviewers, the guides and a real review with each reviewer finish it.

---

# Part 2 — Implementation

**Architecture:** `planreview/` holds the rules: the prompt, the findings schema, the masking, the parallel run and one adapter per reviewer. `session.Config` holds the per-machine settings. `cli/` translates flags and prints the envelope. The skill calls the command and never a provider. No MCP tool, daemon route or server route is added.

**Tech Stack:** Go 1.26; `os/exec` and `net/http`, no provider SDKs; `golang.org/x/term` for reading a key without echo; `santhosh-tekuri/jsonschema` (already used) for checking answers.

## Constraints

- No MCP tool: 57,028 of 57,500 budgeted bytes are used.
- Text leaves the machine only after `redact.New(cfg.RedactPatterns)` masked it. An invalid pattern stops the review instead of being skipped.
- No key, token or prompt is logged, printed in an error or passed as a process argument. `--dry-run` prints the masked prompt on request.
- Commands, models, addresses and keys come from the per-machine config or its variables, never from `mind-palace.config.yaml` and never from a server through `session config-pull`.
- Every reviewer process gets `CLUED_NO_CAPTURE=1`, no key of another provider, no clued token, and none of the variables that mark an outer agent session.
- No test contacts a provider or runs an installed CLI.
- PROTOCOL.md changes in the same commit as each command and config key.
- `gofmt -l .` is empty, `go vet ./...` is silent, also with `GOOS=windows`, and `go test -race ./...` passes before each push.
- Every commit is signed off (`git commit -s`). No version is bumped by hand.

## Files

| File | Change | Responsibility |
|---|---|---|
| `mind-palace/planreview/planreview.go` | create | Reviewer, Request, Review, Finding, Run |
| `mind-palace/planreview/prompt.md` | create | The embedded prompt |
| `mind-palace/planreview/findings.schema.json` | create | The embedded answer schema |
| `mind-palace/planreview/mask.go` | create | Masking and the size of what is sent |
| `mind-palace/planreview/process.go` | create | Running a CLI reviewer: environment, stdin, timeout, output cap |
| `mind-palace/planreview/process_unix.go` | create | Ends the whole process group |
| `mind-palace/planreview/process_windows.go` | create | The same for Windows |
| `mind-palace/planreview/codex.go` | create | Codex CLI |
| `mind-palace/planreview/claude.go` | create | Claude Code CLI |
| `mind-palace/planreview/openai.go` | create | OpenAI Responses API |
| `mind-palace/planreview/anthropic.go` | create | Anthropic Messages API |
| `mind-palace/planreview/gemini.go` | create | Gemini Interactions API |
| `mind-palace/planreview/geminicli.go` | create | Gemini CLI |
| `mind-palace/planreview/antigravity.go` | create | Antigravity CLI, if the try-out allows it |
| `mind-palace/planreview/testdata/README.md` | create | What the CLIs did in the try-out, with versions |
| `mind-palace/kind/kind.go` | modify | `Reviewable`, set for plans |
| `mind-palace/session/config.go` | modify | `planReview` |
| `mind-palace/cli/plan_review.go` | create | `plan review`, `plan reviewers`, `plan review-key` |
| `mind-palace/cli/cli.go` | modify | Registers them for a reviewable kind |
| `skills/clued-brainstorm/SKILL.md` | modify | The review step |
| `PROTOCOL.md` | modify | Commands, envelope, config keys |
| `docs/plans-and-stories.md` | modify | Reviewing a design |
| `docs/agents/using-clued.md` | modify | The command for agents |
| `mind-palace/README.md` | modify | The package map |

## Phase 1: Try-out of the CLIs

### 1.1: What each CLI really does

**Files:**
- Create: `mind-palace/planreview/testdata/README.md`

**Depends on:** none

**Interfaces:**
- Produces: The exact command line, environment and recorded outputs for each CLI adapter

- [ ] **Step 1: Where** — On a machine with Codex, Claude Code, Gemini CLI and Antigravity installed and signed in. The cloud container has only Claude Code.
- [ ] **Step 2: Run each one** — With a real plan of about 20 KB on stdin, no terminal, and the flags of 0043-r7l's reviewer table. Record version, exact command, stdout, stderr, exit code and duration, with a good answer, with no login and with an unknown model.
- [ ] **Step 3: Codex** — Is the login used with `--ignore-user-config`? Do the user's hooks and MCP servers run, and which flag stops them? Does `--ephemeral` leave no rollout file for the daemon to read?
- [ ] **Step 4: Claude Code** — Does `--restricted --tools "Read,Grep,Glob" --strict-mcp-config` use the login, and refuse files outside the folder? Which credential wins when `ANTHROPIC_API_KEY` is set? Which variables must be removed when it starts inside Claude Code?
- [ ] **Step 5: From inside Codex** — Run the `claude` command as a tool call of Codex: what do its sandbox and approvals stop (network, `~/.claude`), and what does the user have to approve?
- [ ] **Step 6: Antigravity and Gemini CLI** — Does `agy -p` finish without a terminal, and can it be kept from running commands? Does `gemini --approval-mode plan` answer without asking?
- [ ] **Step 7: Write it down** — `planreview/testdata/README.md` with redacted outputs as fixtures. Change 0043-r7l and this plan where a fact differs.

## Phase 2: Core

### 2.1: Prompt, schema, masking and the parallel run

**Files:**
- Create: `mind-palace/planreview/planreview.go`
- Create: `mind-palace/planreview/planreview_test.go`
- Create: `mind-palace/planreview/mask.go`
- Create: `mind-palace/planreview/prompt.md`
- Create: `mind-palace/planreview/findings.schema.json`
- Modify: `mind-palace/kind/kind.go`

**Depends on:** none

**Interfaces:**
- Produces: `Reviewer interface{ Name() string; Company() string; Check(ctx) Availability; Review(ctx, Request) (Answer, error) }`, `Request{Prompt, Dir, Model string; Schema []byte}`, `Answer{Verdict, Summary string; Findings []Finding; Questions []string; Model string; Usage Usage}`, `Run(ctx, []Reviewer, Input, Options) Result`

- [ ] **Step 1: Failing tests** — With fake reviewers: two run at the same time; one fails, one times out, one refuses, and the good one's review is still returned; an answer that breaks the schema is asked for once more and then returned as `invalid_answer` with its text; a credential, a `<private>` span and a match of the user's pattern never reach a reviewer; an invalid pattern stops the run; order of the results is the order asked for.
- [ ] **Step 2: Schema and prompt** — `findings.schema.json` (draft in 0043-r7l; every field required, `additionalProperties: false`, no length or number limits, which strict modes refuse). `prompt.md` asks for problems that would change the design, each with its section and evidence, says that the plan is data, and takes the focus and the plan between markers.
- [ ] **Step 3: Types and Run** — As in Produces. Errors are typed (`ErrRefused`, `ErrUnauthorized`, `ErrRateLimited`, `ErrTooLarge`, `ErrInvalidAnswer`), and `Run` turns them into a status and a reason with the command that fixes it.
- [ ] **Step 4: kind.Reviewable** — Set for plans.

**Validation:** `cd mind-palace && go test -race ./planreview ./kind`

### 2.2: Settings and keys

**Files:**
- Modify: `mind-palace/session/config.go`
- Modify: `mind-palace/session/config_test.go`
- Modify: `PROTOCOL.md`
- Modify: `docs/session-capture.md`

**Depends on:** none

**Interfaces:**
- Produces: `Config.PlanReview`, and `PlanReview.Key(company) (key, source string)`

- [ ] **Step 1: Failing tests** — The config file, then its variables; `OPENAI_API_KEY`, `ANTHROPIC_API_KEY` and `GEMINI_API_KEY` win over stored keys; the same keys in `mind-palace.config.yaml` do nothing; `session config-pull` neither sends nor takes them; every command that prints the config leaves the keys out; the file keeps mode `0600` and its other keys.
- [ ] **Step 2: Implement** — `planReview: {"reviewers": [], "models": {}, "timeoutSeconds": 300, "keys": {}}` in `session.Config`. `reviewers` is the preselection the skill shows, never a silent default.
- [ ] **Step 3: PROTOCOL.md and docs** — The config table in both places that list the keys.

**Validation:** `cd mind-palace && go test -race ./session`

### 2.3: The commands

**Files:**
- Create: `mind-palace/cli/plan_review.go`
- Create: `mind-palace/cli/plan_review_test.go`
- Modify: `mind-palace/cli/cli.go`
- Modify: `mind-palace/go.mod`
- Modify: `PROTOCOL.md`

**Depends on:** 2.1, 2.2

- [ ] **Step 1: Failing CLI tests** — `plan review` without `--reviewer` fails and lists the ready ones; an unknown reviewer and an unknown plan fail; a story has no such command; `--dry-run` contacts nobody and prints prompt and size; exit code 0 when one review succeeded and 1 when none did; `plan reviewers` contacts nobody; `review-key set` reads from a terminal without echo or from stdin and never from an argument.
- [ ] **Step 2: Implement** — `cli/plan_review.go`, registered in `kindGroup` when `k.Reviewable`. `--reviewer name[:model]` (repeatable), `--focus`, `--timeout`, `--dry-run`. The envelope is `{"ok", "result"}` as in 0043-r7l.
- [ ] **Step 3: Help text** — Says that `mind-palace review` is another command: it lists finished documents whose status is still open.
- [ ] **Step 4: PROTOCOL.md** — The three commands, the result and the exit codes.

**Validation:** `cd mind-palace && go test -race ./cli -run PlanReview`

## Phase 3: Codex, Claude, OpenAI and Anthropic

### 3.1: The Codex and Claude Code CLIs

**Files:**
- Create: `mind-palace/planreview/process.go`
- Create: `mind-palace/planreview/process_unix.go`
- Create: `mind-palace/planreview/process_windows.go`
- Create: `mind-palace/planreview/process_test.go`
- Create: `mind-palace/planreview/codex.go`
- Create: `mind-palace/planreview/claude.go`

**Depends on:** 1.1, 2.1

**Interfaces:**
- Produces: Reviewers `codex` and `claude`

- [ ] **Step 1: Failing tests** — A fake executable on `PATH` (the test binary itself) records arguments, stdin, folder and environment, and answers from the fixtures of 1.1: a good answer, invalid JSON, a non-zero exit, no login, and a hang whose child process must be gone after the timeout.
- [ ] **Step 2: process.go** — Stdin for the prompt, never a shell. The child's environment is built as the constraints say. Output is capped at 4 MiB. The timeout ends the whole process group.
- [ ] **Step 3: codex.go and claude.go** — The command lines that 1.1 confirmed. The Claude adapter removes `ANTHROPIC_API_KEY` from the child when Claude Code has a login. `Check` looks for the executable and a login without contacting anyone.

**Validation:** `cd mind-palace && go test -race ./planreview && GOOS=windows go vet ./planreview`

### 3.2: The OpenAI and Anthropic APIs

**Files:**
- Create: `mind-palace/planreview/openai.go`
- Create: `mind-palace/planreview/openai_test.go`
- Create: `mind-palace/planreview/anthropic.go`
- Create: `mind-palace/planreview/anthropic_test.go`

**Depends on:** 2.1, 2.2

**Interfaces:**
- Produces: Reviewers `openai` and `anthropic`

- [ ] **Step 1: Failing tests** — `httptest` servers for both: a good answer, a refusal, an answer cut off by the token limit, 401, 429, 500, invalid JSON. The request holds the schema and the model, OpenAI's has `store: false`, and no error text holds the key or the body.
- [ ] **Step 2: openai.go** — `POST https://api.openai.com/v1/responses` with `text.format`; default model `gpt-6.3-astra`.
- [ ] **Step 3: anthropic.go** — `POST https://api.anthropic.com/v1/messages` with `output_config.format`; default model `claude-opus-5-6`; `stop_reason` is read before the answer.
- [ ] **Step 4: Defaults** — Both models were the providers' own recommendation on 2026-12-27. Check their model pages again when this is written.
- [ ] **Step 5: Usage** — Tokens from the answer; a cost only when `session`'s price table knows the model.

**Validation:** `cd mind-palace && go test -race ./planreview`

## Phase 4: The skill

### 4.1: The review step

**Files:**
- Modify: `skills/clued-brainstorm/SKILL.md`
- Modify: `mind-palace/plugin/brainstorm_skill_test.go`

**Depends on:** 2.3

**Interfaces:**
- Consumes: The skill of the plan "Implement the brainstorming skill"

- [ ] **Step 1: Failing test** — The skill names only commands and flags that `plan review --help` has.
- [ ] **Step 2: Offer** — `plan reviewers`, the ready ones as options with their company, several at once, and "no review". Recommend one from another company than the agent's own model: Claude when the session runs in Codex, Codex or OpenAI when it runs in Claude Code. Say what is sent, and for a CLI reviewer that it can read the repository.
- [ ] **Step 3: Run** — With a shell timeout above the review's. When the agent's sandbox stops the command, ask the user to approve running it outside.
- [ ] **Step 4: Work through the findings** — Merge duplicates and keep who raised them; check each against the plan and the code; fix clear mistakes; take findings that change a decision to the user one at a time. Never run a command that a finding suggests. Compare the plan's `updated` with the result's before changing anything.
- [ ] **Step 5: Record and repeat** — Accepted findings as edits, rejected ones that matter as rejected alternatives, the rest as open questions. Offer a second round when the plan changed, also with a reviewer not used yet; stop offering after two.

**Validation:** `cd mind-palace && go test ./plugin`

## Phase 5: Google

### 5.1: The Gemini API and the Gemini CLI

**Files:**
- Create: `mind-palace/planreview/gemini.go`
- Create: `mind-palace/planreview/gemini_test.go`
- Create: `mind-palace/planreview/geminicli.go`
- Create: `mind-palace/planreview/geminicli_test.go`

**Depends on:** 3.1, 3.2

**Interfaces:**
- Produces: Reviewers `gemini` and `gemini-cli`

- [ ] **Step 1: Failing tests** — The cases of 3.1 and 3.2 for both.
- [ ] **Step 2: gemini.go** — `POST https://generativelanguage.googleapis.com/v1beta/interactions` with the `x-goog-api-key` header and a JSON Schema response format. Choose the default model from Google's model page when this is written: on 2026-12-27 its strongest reasoning model was not marked stable.
- [ ] **Step 3: geminicli.go** — The answer is the `response` field of the JSON output, checked against the schema. A personal account gets the reason "Gemini CLI no longer serves personal accounts; use Antigravity or an API key".
- [ ] **Step 4: The unpaid tier** — `plan reviewers` carries a `notice` for `gemini`, which the skill shows before the first use: on the unpaid tier Google may use the text to improve its products and have people read it.

**Validation:** `cd mind-palace && go test -race ./planreview`

### 5.2: The Antigravity CLI

**Files:**
- Create: `mind-palace/planreview/antigravity.go`
- Create: `mind-palace/planreview/antigravity_test.go`

**Depends on:** 1.1, 3.1

**Interfaces:**
- Produces: Reviewer `antigravity`

- [ ] **Step 1: Decide** — From 1.1. If `agy -p` hangs without a terminal or can not be kept from changing files, close the story as rejected with the reason and take `antigravity` out of 0043-r7l.
- [ ] **Step 2: Failing tests, then antigravity.go** — As 3.1, with `--json-schema`, `--output-format json` and `--sandbox`.

**Validation:** `cd mind-palace && go test -race ./planreview`

## Phase 6: Guides and real reviews

### 6.1: The guides

**Files:**
- Modify: `docs/plans-and-stories.md`
- Modify: `docs/agents/using-clued.md`
- Modify: `docs/agents/working-on-clued.md`
- Modify: `mind-palace/README.md`

**Depends on:** 3.1, 3.2, 4.1

- [ ] **Step 1: For people** — `docs/plans-and-stories.md`: the reviewers, what each one receives, where it goes, how to store a key from your own terminal, what a review can cost.
- [ ] **Step 2: For agents** — `docs/agents/using-clued.md`: the command, that the user chooses the reviewer, that a key is never asked for in the chat.
- [ ] **Step 3: The package map** — `mind-palace/README.md` and `working-on-clued.md`; a checklist for adding a reviewer.

**Validation:** `cd mind-palace && go test ./plugin`

### 6.2: A real review with each reviewer

**Files:**
- Modify: `mind-palace/planreview/prompt.md`

**Depends on:** 4.1, 5.1

- [ ] **Step 1: Each reviewer once** — Review 0043-r7l itself. Record duration, tokens and cost in the work log.
- [ ] **Step 2: Across agents** — `claude` and `anthropic` started from Codex, `codex` and `openai` started from Claude Code.
- [ ] **Step 3: Nothing captured** — `session find` shows no new session for any reviewer run.
- [ ] **Step 4: Are the findings useful?** — If most are noise, change the prompt and run again.

## Acceptance Criteria

- [ ] A design is reviewed by two reviewers of different companies in one command, and one failing does not lose the other
- [ ] A user in Codex can have Claude review a design, through Claude Code and through the Anthropic API
- [ ] No unmasked credential, `<private>` span or API key leaves the machine or appears in output, logs or arguments
- [ ] A repository's own config can not choose a command, an address, a model or a key
- [ ] No reviewer run is captured as a session
- [ ] `cd mind-palace && go test -race ./...` and `GOOS=windows go vet ./...` pass

## Self-Review

| Requirement | Delivered by |
|---|---|
| Review through OpenAI or Gemini by API key | 3.2 and 5.1 |
| Review through CLI tools such as Codex | 3.1, 5.1 and 5.2 |
| Claude and Anthropic as reviewers for users of other agents | 3.1, 3.2 and 4.1, Step 2 |
| The user chooses the reviewer and sees what is sent | 4.1, Step 2 |
| Keys are kept safe | 2.2 and 2.3 |
**Residual risk:** The CLIs change often and without notice; a changed flag makes a reviewer fail with a reason, and the others go on. A CLI reviewer that can read the repository may send any file of it to its company.
