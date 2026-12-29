# Plans and stories

`mind-palace` manages two document kinds in the repository you run it in:

- **Plans** (`docs/plans`): design and implementation plans with numbered
  phases and sections, per-section progress, links to specs, stories and
  other plans, and a status workflow.
- **Stories** (`docs/stories`): bugs, features, improvements, chores and
  tasks with numbered steps, acceptance criteria that gate completion, an
  append-only work log, and links to the plan sections they implement.

Every operation is available as `mind-palace plan …` / `mind-palace story …`,
over HTTP, WebSockets and MCP (`plan_*` and `story_*` tools, served by the
plugin's `mind-palace` MCP server), and can mirror documents into SQLite,
PostgreSQL, MySQL, ClickHouse, MongoDB, Firestore, a WebDAV folder
(Nextcloud, ownCloud, a NAS) or a clued server (the `clued-server` store
remote mode adds) next to the files.
Configuration lives in `mind-palace.config.yaml` in the repository (the
example file in `mind-palace/` documents every key).

```bash
mind-palace plan template get              # the layout a plan body must follow
mind-palace plan create --input plan.json  # JSON matching `mind-palace plan schema`
mind-palace story create --input story.json
mind-palace story set-status 0002-a3f in_progress
mind-palace story check 0002-a3f 1         # tick acceptance criterion 1
mind-palace serve                          # HTTP + WebSocket + MCP on 127.0.0.1:8087
```

`mind-palace review` lists the plans whose linked stories are all complete
and the stories whose steps and acceptance criteria are all done while their
own status is still open; the `status-review` hook
([plugin.md](plugin.md#hooks-served-by-the-binary)) runs it for you.

Every entrypoint exposes the same operations with the same parameters for
both kinds. `mind-palace ops` lists every operation of every kind with its
parameter JSON Schema (`mind-palace plan ops` and `mind-palace story ops`
list one kind's); `mind-palace call <operation> --kind plan|story --params
'{…}'` invokes any of them by name, the parameters read from inline JSON, a
file or `-` for stdin (`--kind` defaults to `plan`).

The full reference (front matter, workflow, every operation, storage plugins,
templates, error codes) is in [`mind-palace/README.md`](../mind-palace/README.md).

## Plans and stories are written by mind-palace

With the plugin installed, any planning tool (Claude Code's own plan mode,
the superpowers `writing-plans` skill, or Claude deciding to "just write the
file") has to go through mind-palace's templates and CRUD interface. The
`write-guard` hook runs before every `Write`, `Edit`, `MultiEdit`,
`NotebookEdit` and `Bash` call, works out which directories hold the plans
and stories of the hook's `cwd` (from `mind-palace.config.yaml`, else
`docs/plans` and `docs/stories`; `docs/superpowers/plans/` is blocked
wherever it appears, and so is a new file under `docs/superpowers/specs/`)
and answers with a `permissionDecision` of `deny` whose
reason names the MCP tool and the CLI command to use instead:

| Call | Decision |
|---|---|
| `Write` or `Edit` of a file that does not exist yet in a plans or stories directory | Denied: fetch the layout with `plan_getTemplate` / `plan_getSchema` and create it with `plan_create` (`story_*` for stories) |
| `Write` (or `NotebookEdit`) over an existing document | Denied: `plan_update` replaces the content; front matter goes through the setters |
| `Edit` whose `old_string` touches the front matter | Denied: `plan_setStatus` (with `plan_getTransitions` for the allowed moves), `plan_setTitle`, `plan_setPriority`, `plan_setType`, the link and progress tools |
| `Edit` of the H1, or of a story's `## Acceptance Criteria` or `## Work Log` | Denied: `plan_setTitle`; `story_setCriterion` / `story_addCriterion` / `story_removeCriterion`; `story_appendWorkLog` |
| `Edit` elsewhere in the body | Allowed, with context reminding the assistant that `plan_update` keeps progress keys consistent; on a shared project, that the edit reaches the server at the next `mind-palace` command on that document and that `plan_update` sends it now |
| Anything under `templates/` | Denied: `plan_createTemplate` / `plan_updateTemplate` |
| `Write`, `Edit` or a `Bash` redirect creating a file under `docs/superpowers/specs/`, wherever it appears | Denied: a design is a plan of type `dsgn` (`drft` while incomplete), created with `plan_create`; its implementation plan links it as `["<id>", "parent"]` in `links.plans`. The designs already there stay editable |
| An existing file in those directories that is not a document (a README) | Not the guard's business |
| `Bash` that redirects into, or runs `rm`, `mv`, `cp`, `tee`, `touch`, `sed -i`, `perl -i`, `git rm`, … against, one of those directories without invoking `mind-palace` | Denied: `plan_update`, `plan_setStatus`, `plan_delete` and friends |
| `Bash` running `git commit` with `closes`, `fixes`, `resolves` or `completes` and the id of a story that is not complete | Denied: finish its steps and criteria, then `story_setStatus complete`, or drop the closing keyword |
| `EnterPlanMode`, `ExitPlanMode` | Allowed, with context: fetch `plan_getTemplate` first and save the finished plan with `plan_create`, then break it into stories |

On a project a Clued Cloud workspace shares, the server holds the primary
copy of each plan and story and the files are copies. A body edit made to a
file is not lost: before any `mind-palace` command (CLI or MCP) reads or
writes that document (`get`, `validate`, a setter, `set-progress`, a story
link to a plan section, …) it compares the file with what mind-palace last
wrote there (a hash kept per document under
`~/.claude/plugins/data/clued/local-edits/`) and, when the file changed but
still carries the `updated` mind-palace wrote, sends it to the server as
`plan_update` would, only while the server's copy is still the one the edit
was made on. When another member changed the server's copy since, the
command stops with a `Conflict` naming the file, writes nothing, and says
how to go on: `mind-palace plan update <id> --content <file>` keeps the
edit over the other change, restoring the file keeps the other change. A
file whose `updated` differs (an older copy from a git checkout) is not an
edit and is replaced by the next write, as before. The guard learns that a
project is shared from the marker the last `mind-palace` command left
there, never from the server, and says so in its answer to a body edit.

Read-only tools are never touched, and the guard prints nothing for calls it
does not concern. `skills/plan-storage` tells Claude the same workflow from
the other side: fetch a template with `plan_getTemplate`, save with
`plan_create` or `plan_update`, save a design (a brainstorm's output) as a
`dsgn` plan that the `impl` plan links as its parent, and read plans back
with `plan_get`. An `impl` plan must link its design on creation: a parent
link to a `dsgn` plan, or a file in `links.specs` (`plan_addSpec`) for a
design kept as a file. The `mind-palace` MCP server starts in the project
directory, so plans go to that project's `docs/plans`; `check-setup` warns at
session start when the binary is missing.

This repository uses it on itself: the plans that drove each piece of work
are under `docs/plans`, the story tracker under `docs/stories`, its designs
are `dsgn` plans there too, and the design documents written before designs
were plans are `dsgn` plans tagged `historical`.

## From an idea to a design

`/clued:clued-brainstorm <idea>` interviews you and saves the result as a
design, a plan of type `dsgn`. In an agent without slash commands, ask for the
skill by name. It writes no code.

- **It reads first**: the branch with its active plans and stories, plans and
  stories with a similar title, memory and past sessions, the session's linked
  tickets and documents, and the code the idea touches. Its first message says
  what it found and where, and asks whether that is right. It offers to
  continue a draft that overlaps, to split an idea that is several projects,
  and to write a story instead when the change is small.
- **Then it asks**, one question at a time, from a checklist taken from the
  design schema: the problem, the goal, limits, the approach, the parts,
  failures, testing and what is left out. Where the choices can be listed you
  get two to four, the recommended one first. It stops when no required topic
  is open and no assumption is left that would change a decision.
- **It saves as it goes.** Once goal and problem are agreed the plan exists as
  a draft (type `drft`), and each settled decision is written to it.
- **Say "enough" to stop early.** What is left becomes a stated assumption or
  an open question in the plan. If a required part is missing, the plan stays
  a draft.
- **Continue a draft** with `/clued:clued-brainstorm <id>`. Settled decisions
  are not asked again.

At the end it shows you the design for corrections, sets the type to `dsgn`,
and offers to write the implementation plan that links the design as its
parent. It does not start implementing. It can also have the design
[reviewed by other models](#a-review-by-other-models).

## A review by other models

The model that wrote a design is a poor judge of it. `mind-palace plan review`
sends a design to one or more other AI models and prints what they would
change, in one format. It helps most before the implementation plan is
written, while a change is still cheap. Only a design can be reviewed: a plan
of type `dsgn`, or a draft of one (`drft`).

**The text leaves your machine for each reviewer's company.** Look at the
[reviewers](#who-receives-what) and at the dry run before you send anything.

```bash
mind-palace plan reviewers                             # who is ready; nothing of a plan is sent
mind-palace plan review 0043-r7l --reviewer codex --reviewer openai --focus "the error handling" --dry-run
                                                       # the exact text, who would get it, and a digest; contacts no reviewer
mind-palace plan review 0043-r7l --reviewer codex --reviewer openai --focus "the error handling" --expect sha256:…
                                                       # sends what that dry run showed
mind-palace plan review 0043-r7l --results sha256:…    # what a run that was cut short has so far; sends nothing
mind-palace plan review-key set openai                 # store an API key; asks for it
```

A review takes two commands: a dry run, then the same command with the
`digest` that it printed in `--expect` in place of `--dry-run`. Without
`--expect` nothing is ever sent. `--dry-run` prints the whole text as `prompt`,
its size as `bytes`, under `masked` the names of the masking rules that found
something, and under `recipients` each reviewer with its company and model. A
recipient also has a `provider` when a [cloud](#a-login-in-the-environment)
gets the text in place of the company, and a `gateway`, the host only, when
a [variable](#a-login-in-the-environment) sets another address. With `--repository`, `repository_path` is the folder that opens. If
the plan, the focus, the masking, a reviewer, its model, who gets the text,
that folder or `--unconfined` is another one than in the dry run, the command
stops and sends nothing. The model counts also when it comes from your settings; the order of
the reviewers does not. A dry run without `--reviewer` shows the text only and
prints no `digest`. With `--repository`, in both commands, `codex` and `claude`
may also read the repository, unmasked. `--reviewer` can be repeated and takes
a model after a colon (`openai:<model>`). This is not `mind-palace review`,
which lists finished plans and stories whose status is still open.

### Who receives what

| Reviewer | Company that receives the text | Signs in with | Can read | Default model |
|---|---|---|---|---|
| `codex` | OpenAI | The login of the installed Codex CLI (`codex login`); without one, `CODEX_API_KEY` or `CODEX_ACCESS_TOKEN` | Only the text that is sent, from an empty folder. With `--repository` also **every file in the repository**, the unmasked plan file and files that git ignores included. Outside the folder it starts in only the system folders and Codex's own program: clued checks that before each review, and does not start Codex when it does not hold ([more](#when-codex-is-not-confined)) | `gpt-6.3-astra` |
| `claude` | Anthropic | The login of the installed Claude Code (`claude auth login`); without one, `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN`. A [cloud](#a-login-in-the-environment) that is switched on gets the text in place of Anthropic | Only the text that is sent, from an empty folder. With `--repository` also **every file in the repository**, the unmasked plan file and files that git ignores included | `claude-opus-5-6` |
| `antigravity` | Google | The login of the installed Antigravity CLI (`agy login`) | Only the text that is sent: it runs in an empty folder and is denied every file and command. It can search the web | `gemini-helium-high` |
| `openai` | OpenAI | `OPENAI_API_KEY`, or the stored key `openai` | Only the text that is sent | `gpt-6.3-astra` |
| `gemini` | Google | `GEMINI_API_KEY`, or the stored key `gemini` | Only the text that is sent | `gemini-4-neon` |
| `anthropic` | Anthropic | `ANTHROPIC_API_KEY`, or the stored key `anthropic` | Only the text that is sent | `claude-opus-5-6` |

The text is clued's instructions to the reviewer, your `--focus` and the plan
without its front matter. Masking covers only this text. `codex` and `claude`
start in an empty folder that is removed afterwards. With `--repository` they
start in the repository and can check the plan against the code, but what they
read there is not masked and can go to their company. The flag is for one run,
and no setting turns it on; `antigravity` and an API reviewer get the text
alone in any case.
All three installed CLIs are started so that they
change no files, and without the variables of your environment that look like
a secret by name or by value; the commands that `codex` runs see only `HOME`,
`PATH` and the like. None of them reads your files outside the folder it starts in: the
plugin's config file with its stored keys is out of their reach. `plan
reviewers` prints these warnings as `notice`.

Three things to know about `antigravity`. `agy` keeps a transcript of each
review, the text and the answer, in `~/.gemini/antigravity-cli/brain` on your
machine; clued removes the conversation from the list of `agy`, but not after a
review that ran into the time limit. The hooks, MCP servers and `GEMINI.md` of
your own Antigravity settings can still be loaded. And a login made over SSH
may not be found in a desktop session: sign in there too.

For `gemini` the notice is about Google's terms:

> On the unpaid tier of the Gemini API, Google may use what is sent to improve
> its products, and human reviewers may read it: do not send confidential text
> there. With a key of a project that has active billing, Google does not use
> it to improve its products.

### A login in the environment

`codex` and `claude` use their stored login. With one, every variable that
could sign them in at their company in another way is removed, so that a key
in your shell does not pay for what your subscription covers. Without a stored
login they keep the login variables of the table above.

A cloud is another matter, because it decides who gets the plan. When
`CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_MANTLE`, `CLAUDE_CODE_USE_VERTEX`
or `CLAUDE_CODE_USE_FOUNDRY` is on, `claude` keeps that switch and the
credentials of that cloud, with or without a stored login, as your own Claude
Code does: the AWS access key, session token, Bedrock API key and
`AWS_SHARED_CREDENTIALS_FILE`, or `GOOGLE_APPLICATION_CREDENTIALS`, or
`ANTHROPIC_FOUNDRY_API_KEY` and `ANTHROPIC_FOUNDRY_AUTH_TOKEN`. The plan then
goes to that cloud and not to Anthropic itself, and the `notice` and the dry
run say so.

The switch has to be a variable of your environment. One that is only in
Claude Code's `settings.json`, like an `apiKeyHelper` there, does not count: a
review leaves your Claude Code settings unread, so that no plugin or hook of
yours runs in it. `claude` then reviews with its stored login, or is
`no_login`.

The switch of any other provider, such as Claude Platform on AWS or on Google
Cloud, and the variables of workload identity federation are removed:
`claude` then reviews with its stored login, or is `no_login`.
`ANTHROPIC_BASE_URL` stays, so a gateway that you set up gets the plan as it
does from your own Claude Code, and so does `OPENAI_BASE_URL` for `codex`. The
`notice` does not mention it; the dry run shows its host as `gateway`, and a
send to another address than the confirmed one is refused. An address with a
login in it is removed. With a cloud on, the same holds for the address
variables of that cloud in place of `ANTHROPIC_BASE_URL`:
`ANTHROPIC_BEDROCK_BASE_URL`, `ANTHROPIC_BEDROCK_MANTLE_BASE_URL`,
`AWS_ENDPOINT_URL` and `AWS_ENDPOINT_URL_BEDROCK_RUNTIME`;
`ANTHROPIC_VERTEX_BASE_URL`; or `ANTHROPIC_FOUNDRY_BASE_URL` and
`ANTHROPIC_FOUNDRY_RESOURCE`, whose name is shown as it is. Other ways to
redirect a CLI, such as a proxy or its own settings, are not checked.

The `notice` names the variables that a reviewer is given, never their
values, and a value that the CLI repeats is taken out of the result.

### When Codex is not confined

clued tries Codex's confinement with `codex sandbox`, which asks no model.
Where it does not hold, such as with a Codex that does not know permission
profiles, `plan reviewers` says `not_confined`, and Codex is not started.
Update Codex, or choose `openai`, which gets only the text.

`plan review --unconfined`, in the dry run and in the send, starts Codex there
all the same, for that run. Its
commands can not write and have no network then, but **they can read every file
that you can read**, your logins and keys included, and what they read can go
to OpenAI. The review has a `warning` that says so. Where the confinement
holds, the flag changes nothing. No setting turns it on.

### What is masked

| In the text | Becomes |
|---|---|
| A credential that a built-in rule knows: an API key that starts with `sk-`, an AWS access key id, a JWT, a GitHub or Slack token, a PEM private key, the login in an address | `[REDACTED:<rule>]` |
| A private span, `<private>…</private>`, also with [tags written as escapes](session-capture.md#private-spans) | `[PRIVATE]` |
| A match of one of your [`redactPatterns`](session-capture.md#configuration) | `[REDACTED:pattern-<n>]` |

- Masking finds credentials, **not business secrets**. A customer's name or an
  unannounced product is sent as it stands, unless it is in a private span or
  one of your patterns matches it.
- Private tags must pair up. A plan or a focus with a span that is never
  closed, a span inside another, or a closing tag alone is not sent: the
  command stops and names the line. That also happens to a plan that only
  names the opening tag, so write the tag in another way there. An escape such
  as `\u003cprivate\u003e` is a tag too, but it does not close a `<private>`.
- These rules always apply to a review, whatever `redactAtCapture` says. When
  one of your patterns is invalid, or the config file can not be read, nothing
  is sent.
- What a reviewer answers is masked before it is printed, with the same rules
  and against what the plan's private spans hold, since a reviewer that reads
  files can quote a secret or a private span. This finds a quote as it
  stands, not a part of a private line or a secret written in another form.

### API keys

`openai`, `gemini` and `anthropic` need a key. Store it yourself, in a terminal
of your own and not through an agent, whose session clued records:

```bash
mind-palace plan review-key set openai      # type or paste the key; it is not shown
<command that prints the key> | mind-palace plan review-key set openai
mind-palace plan review-key remove openai
```

The key is never taken from an argument, where the shell's history would keep
it. It is stored in the plugin's config file
(`~/.claude/plugins/data/clued/config.json`), which is written with mode
`0600`, and is never printed. The provider's own variable (`OPENAI_API_KEY`,
`ANTHROPIC_API_KEY`, `GEMINI_API_KEY`) wins over a stored key; `plan reviewers`
says under `key_source` which one is used. `codex` and `claude` do not use
stored keys.

### Settings

These are in the same config file, never in the repository's
`mind-palace.config.yaml`: a cloned repository can not choose where your plan
goes.

| Key | Variable | What it sets |
|---|---|---|
| `planReview.reviewers` | `CLUED_PLAN_REVIEW_REVIEWERS` (`codex,openai`) | The reviewers marked as preselected when a review is offered. The command itself always needs `--reviewer` |
| `planReview.models` | `CLUED_PLAN_REVIEW_MODELS` (`codex=<model>,claude=<model>`) | The model of a reviewer in place of its default; `--reviewer name:model` wins over it |
| `planReview.timeoutSeconds` | `CLUED_PLAN_REVIEW_TIMEOUT_SECONDS` | The time limit of every reviewer; unset, each has its own ([time and cost](#time-and-cost)). `--timeout 10m` wins over it |

### Time and cost

The reviewers run at the same time, each with its own limit: 15 minutes
for `gemini`, which can think for long on a hard prompt, and 5 minutes for the
others, unless you set another. `plan reviewers` shows it as `timeout_seconds`. A review
takes as long as its slowest reviewer.

At the limit, and when you stop the command, clued ends an installed CLI
with the processes that the CLI started, also those in a process group or
session of their own. Some can keep running after the review: a process that
left the CLI's process group and whose own parent has already ended (a daemon
does this), and one that runs as another user. On Windows any process whose
parent has already ended stays. On a machine so busy that its processes can not
be listed within a second, those outside the CLI's process group can stay too.
A CLI that ends by itself can also leave a process running that it put in a
group or session of its own; on Windows, any process.

`codex` and `claude` spend from your subscription or key, the API reviewers from the key's
account. An answer that is not in the asked format is asked for once more,
within the same limit, and that costs tokens too.

The command prints one result when all have ended. When it is ended before
that, by Ctrl-C or by the time limit of an agent's shell, the reviews that were in
are not lost. `plan review <id> --results <digest>`, with the digest of the
dry run that you gave in `--expect`, prints them and names under `unfinished` the reviewers that are still
`running` or were `stopped`. When a command was killed outright, clued can not
see that, and shows a reviewer as `running` until its limit has passed by a
minute.

For that, each review is kept as it finishes in `plan-reviews/` in clued's
data folder (`~/.claude/plugins/data/clued/`), masked and readable by you
alone, without the text that was sent. The file goes when the command has
printed its result, when `--results` has shown a run that has ended, or after a
day. Read it before you send the same review again, which replaces it. To ask
only the reviewers that are missing, do a dry run with those.

The result has the tokens of each review when the reviewer reports them, and
`cost_usd`, an estimate and not a bill, only when clued's price table knows
the model. Of Google's models the built-in table has `gemini-4-carbon`,
`gemini-4-neon`, `gemini-4-hydrogen` and `gemini-helium`;
[`modelPrices`](session-capture.md#configuration) adds others.

### The result

Each reviewer that succeeded gives a `verdict` (`ready`, `needs_changes` or
`rethink`), a `summary`, `findings`, each with a `severity` (`blocker`, `major`
or `minor`), the section, the evidence and a suggestion, and `questions` for
you. Findings are the claims of another model: check them before you change
the plan.

One reviewer failing does not stop the others. Its `status` is then not `ok`,
and `reason` says why:

| `status` | Meaning |
|---|---|
| `failed` | Not ready (then nobody was contacted), a login or key that was not accepted, a rate limit, a plan too large for the model, or another error |
| `timeout` | No answer within the limit |
| `refused` | The model refused to review the plan |
| `invalid_answer` | Twice not in the asked format; `answer` has the text |

The exit code is 1 when no reviewer gave a review. The exact JSON and the other
exit codes are in [PROTOCOL.md](../PROTOCOL.md#9-the-command-line).

### From the brainstorming skill

`clued-brainstorm` offers a review once the design is written. It lists the
reviewers that are ready with their companies, and recommends one from another
company than the agent's own model, which shares fewer of its blind spots. It
sends nothing before you have chosen. Whether `codex` or `claude` may read the
repository is a question of its own, and no answer means no. Then it checks the findings against the
plan and the code, and works through them with you: those that would change a
decision come to you one at a time.

## Session ids in documents

When an agent writes a plan or a story, mind-palace can record which
session it was, in the document's `sessions` front matter field. The VSCode
panel uses it to show what a session wrote. The file is then committed, and
the id is of use only to the person whose sessions clued captured, so by
default it stays out of the documents of a repository that is not known to
be private. The key `sessionIds` in the repository's
`mind-palace.config.yaml` decides, for everybody who works in the
repository:

```yaml
sessionIds: auto    # auto (the default), always or never
```

- `auto` records the id when the files are in no git repository, in a
  repository without a remote, or in one whose remotes are all known to be
  private. One remote that is public, or whose visibility mind-palace cannot
  learn, leaves the id out; so a private fork with the public repository as
  `upstream` records none.
- `always` records it. Use it for a private repository on a host that
  mind-palace cannot ask, such as GitLab or GitHub Enterprise Server.
- `never` records none.

Ids already in a document stay as they are, whatever the setting is.

For `auto`, mind-palace asks GitHub with the `gh` CLI, so `gh` has to be
installed and logged in (`gh auth status`). It asks on the first write and
then remembers the answer on this machine: a day for a private repository, a
week for a public one, and 15 minutes when there was no answer. That first
write takes as long as `gh` does, 2 seconds at most; without an answer it
goes through without the id. When a repository changes between private and
public, delete the folder `~/.claude/plugins/data/clued/repo-visibility/` to
have it asked again at once.

The setting also decides for the copy on a clued server, private or not.
There is always a file next to that copy, and both hold the same document.
The sessions the server captured are not affected: they are stored in full,
only the link from the document to them is missing. A session itself always
knows the stories and plans it worked on
([Linked artifacts](session-capture.md#linked-artifacts)).

A clued from before this key refuses a config file that has it. Before you
commit `sessionIds`, update clued for everybody, and also the clued server
if its GitHub App syncs the repository: an older server stops syncing the
repository's plans and stories until it is updated.

## VSCode side panel

`vscode-extension/` is a VSCode extension that shows a repository's plans
and stories in a sidebar, with a Plans section and a Stories section. Each
one groups by type, status, priority or effort (stories also by plan), sorts
by type, status, priority, effort, created, updated, tags, milestone, due
date or order, hides the statuses and types checked in its Show/Hide menu (Archived
to begin with; shown, archived documents are a group of their own), moves a
document to one of its workflow's next statuses, and archives every
document of its Complete group at once. A click on a row opens a formatted preview with the front matter
as a header, and Open as Text opens the Markdown file. A Sessions section
lists the repository's Claude Code sessions, and choosing one narrows both
sections to the documents that name it in their `sessions` field
([Session ids in documents](#session-ids-in-documents)). It
reads and writes through the `mind-palace` CLI. Install it from the
Visual Studio Marketplace (`robbiebyrd.clued-vscode`); see
[vscode-extension/README.md](../vscode-extension/README.md) to build it, and
for how each push to main releases it.
