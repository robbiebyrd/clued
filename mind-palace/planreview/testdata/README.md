# Reviewer CLIs without a terminal: what they really do

Tried on 2026-12-27 on Linux x86_64 with **codex-cli 0.179.0** and **Claude
Code 2.1.358**, and on 2026-12-28 with **Antigravity CLI (`agy`) 1.6.4**, which
has [a section of its own](#antigravity-cli-164). The recordings are
redacted: no account, machine path, host, key, session id or request id is
left, ids are numbered placeholders, `<repo>` and `<scratch>` stand for
folders, and the plan is cut to a marker. The check
`grep -rn -i -E '<user>|<home folder>|<host>|<e-mail>|<key shapes>'` over this
folder printed nothing.

This is for whoever writes `planreview/codex.go`, `planreview/claude.go` and
`planreview/antigravity.go`.
What was not seen is marked **not observed**.

Every run had no terminal (`setsid`), the prompt on stdin from a file, and a
600 s limit. "Good answer" runs reviewed the design 0043-r7l (a 23 KB prompt).
Durations are single runs.

## In short

- Both CLIs answer without a terminal, use the login, and return the findings
  format. Nothing hung, except that `claude` without network needs about
  3 minutes to give up.
- Leave `$schema` out of the findings schema: `claude` refuses the 2020-12 one.
- Read `is_error`, not `subtype`, from `claude`: a failure also says
  `"subtype": "success"`.
- In the repository neither CLI is kept from the unmasked plan file: both can
  read any file there. So the adapters start them in an empty folder unless
  the user passes `--repository` ([below](#from-an-empty-folder)). Outside the
  folder they start in, `claude --restricted` refuses, and Codex sees
  only the system folders and its own program, but only under a permission
  profile and without `--sandbox`: `--sandbox read-only` reads every file the
  user can read, and wins over the profile. The adapter tries the profile
  before each review and does not start Codex when it does not hold.

## The schema that worked

Accepted by both CLIs as it stands:

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["verdict", "summary", "findings", "questions"],
  "properties": {
    "verdict": {"type": "string", "enum": ["ready", "needs_changes", "rethink"]},
    "summary": {"type": "string"},
    "findings": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["severity", "section", "title", "problem", "evidence", "suggestion"],
        "properties": {
          "severity": {"type": "string", "enum": ["blocker", "major", "minor"]},
          "section": {"type": "string"},
          "title": {"type": "string"},
          "problem": {"type": "string"},
          "evidence": {"type": "string"},
          "suggestion": {"type": "string"}
        }
      }
    },
    "questions": {"type": "array", "items": {"type": "string"}}
  }
}
```

| Construct | `codex --output-schema` | `claude --json-schema` |
|---|---|---|
| `$schema` 2020-12 | accepted (together with `$id` and `title`) | **refused**: `no schema with key or ref "https://json-schema.org/draft/2020-12/schema"`, exit 1, before any request |
| `$schema` draft-07 | not tried | accepted by the check at start (with `title`) |
| `$id` | accepted | accepted by the check at start |
| top-level `title` | accepted | accepted by the check at start (with draft-07) |
| a property missing from `required` | **refused** by the API, HTTP 400 `invalid_json_schema` | not tried |
| no `additionalProperties: false` | **refused** by the API, HTTP 400 `invalid_json_schema` | not tried |
| `minLength`, `maxLength`, `pattern`, `maxItems` | accepted; whether they are enforced was not observed | not tried |
| not JSON | exit 1, `Output schema file … is not valid JSON: …` | exit 1, `Error: --json-schema is not valid JSON: …` |

"Accepted by the check at start" means that the run got as far as the login
check; no model answered with that schema. `codex` takes a file, `claude` the
schema's text as an argument.

## Codex CLI 0.179.0

### Recommended command

```
codex exec - --ephemeral --ignore-user-config
  --disable hooks --disable apps --disable plugins --disable remote_plugin
  -c 'approval_policy="never"' -c 'shell_environment_policy.inherit="core"'
  -c 'default_permissions="clued-review"'
  -c 'permissions.clued-review.filesystem={":minimal"="read",":workspace_roots"="read","<folder of Codex>"="read"}'
  -c 'permissions.clued-review.network={enabled=false}'
  -C <folder> --skip-git-repo-check --model <model> --json --output-schema <file> -o <file>
```

Folder: an empty one, or the repository with `--repository`. Prompt: stdin.

| Part | Why |
|---|---|
| `-` | The prompt comes from stdin |
| No `--sandbox` (but see [Without the profile](#without-the-profile)) | `--sandbox read-only` stops writes and the network, **not reads**: `codex sandbox` in this mode read a file in the home folder and listed `~/.codex`. Given together with the profile below, the flag won: a run of `codex exec` read a file beside the working folder and saw `~/.profile` |
| `-c default_permissions="clued-review"` with `-c permissions.clued-review.filesystem={…}` | The commands read the system folders (`:minimal`: `/usr`, `/bin`, `/lib`, `/etc`), the working folder (`:workspace_roots`) and the one folder named, and write nothing (`Read-only file system`). See [What Codex's commands can read](#what-codexs-commands-can-read) |
| `-c permissions.clued-review.network={enabled=false}` | No network for the commands, which is also what the profile does without it (`CODEX_SANDBOX_NETWORK_DISABLED=1`) |
| `--ephemeral` | No rollout file. The same failing run in a scratch `CODEX_HOME` left one rollout without the flag and none with it; the good runs added nothing under `~/.codex/sessions` |
| `--ignore-user-config` | `config.toml` is not read: no user MCP servers, and no hook trust, so user hooks do not run. The login is still used |
| `--disable hooks` | A second lock: with trust bypassed, hooks ran under `--ignore-user-config` and did not with this flag |
| `--disable apps`, `plugins`, `remote_plugin` | Without them a run fetched the account's app tools and **updated an installed remote plugin** under `~/.codex/plugins/cache`. With them only `models_cache.json` changed. The three were tried together, not one by one |
| `-c approval_policy="never"` | Removes the approval warning on stderr. `exec` rejects approval requests in any case. `-c` is called deprecated in `--help`, and works |
| `-c shell_environment_policy.inherit="core"` | The commands that Codex runs then see `HOME`, `LANG`, `LOGNAME`, `PATH`, `PWD`, `SHELL` and `USER` and nothing else of the environment. Without it they see every variable, also one whose name holds `TOKEN`: the default excludes are off. Tried with `codex sandbox -- /usr/bin/env`, which calls no model |
| `-C` | Names the folder that `:workspace_roots` stands for, the one Codex is started in, as the try before the review does |
| `--skip-git-repo-check` | A plan can live outside a git repository, where Codex refuses to run without it. It does not trust the folder: a project's `.codex/config.toml` stayed unread and its MCP server did not start, with and without a repository (`Untrusted project-local configuration is disabled.` on stderr). Not tried: a project that the user's `config.toml` trusts |
| `--model` | `--json` never names the model, so the adapter has to know it. The default was `gpt-6.3-astra` |
| `--json` | Token usage by kind, and errors as events. Without it stderr has one total only |
| `-o` | The last message alone, so the answer need not be searched in the events |

Set `CLUED_NO_CAPTURE=1`. Remove the variables listed under Claude Code
(`CLAUDE_CODE_MESSAGING_TOKEN` among them is a secret that Codex's commands
would inherit). `CODEX_SANDBOX_NETWORK_DISABLED` is the one variable
`codex sandbox` adds to a child; whether it changes a nested `codex` was not
observed. The binary also holds the names `CODEX_SANDBOX`, `CODEX_THREAD_ID`,
`CODEX_CI` and `CODEX_INTERNAL_ORIGINATOR_OVERRIDE`; they were not seen in an
environment, and the adapter removes them too.

### Check, offline

- Not installed: `codex` is not on `PATH`.
- Signed in: `codex login status` exits 0 and prints `Logged in using ChatGPT`;
  not signed in: exits 1, `Not logged in`. Both texts are on stderr. It worked
  in a network namespace without network, in 0.1 s. It says that a login is
  stored, not that the server still accepts it.
- It ignores `CODEX_API_KEY`: with the variable set and no login it still says
  `Not logged in`, although `exec` then uses the key. Which of the two wins
  when both exist was not observed.

### Output

| What | With `--json` | Without |
|---|---|---|
| Answer | the `-o` file, no newline at the end; also `item.completed` with `item.type` `agent_message` and `phase` `final_answer`, its `text` a JSON string | the `-o` file; stdout is the same text plus a newline |
| Other messages | `agent_message` with `phase` `commentary`: not the answer | stderr |
| Usage | `turn.completed.usage`: `input_tokens`, `cached_input_tokens`, `cache_write_input_tokens`, `output_tokens`, `reasoning_output_tokens` | stderr, last two lines: `tokens used` and a total such as `22,923` |
| Model | nowhere | stderr header, `model: …` |

### Scenarios

| Scenario | Exit | Duration | Where it shows | Fixture (`codex/`) |
|---|---|---|---|---|
| Good answer, recommended command | 0 | 23.7 s; 78,386 tokens in (57,040 cached), 719 out | `-o` file, stdout; stderr empty | `good.jsonl`, `good.last.json` |
| Good answer, the design's command (no `--json`, `--model` or `--disable`) | 0 | 35.2 s | stdout, `-o` file, log on stderr | `good-plain.stdout.json`, `good-plain.stderr.txt` |
| No login (empty `CODEX_HOME`, no `--json`) | 1 | 0.5 s | stderr: ``Error: Not logged in. Run `codex login` or set CODEX_API_KEY.``; stdout empty. The warning before it comes from the scratch folder being under `/tmp` | `no-login.stderr.txt` |
| Rejected key (`CODEX_API_KEY` invalid, no `--json`) | 1 | 15 s, after its own retries | stderr: `unexpected status 401 Unauthorized` | `invalid-key.stderr.txt` |
| Rejected key, with `--json` | 1 | 18 s | stdout: `error` events for each retry, then `turn.failed`, `unexpected status 401 Unauthorized: …`. The message quotes a part of the key | `invalid-key.jsonl` |
| No login, with `--json` | 1 | not timed | as without it: stderr only, stdout empty | none |
| Unknown model | 1 | 1.4 s | stdout: events `error` and `turn.failed`, `The '…' model is not supported when using Codex with a ChatGPT account.` | `unknown-model.jsonl` |
| Schema refused | 1 | 1.6 s | stdout: `turn.failed`, whose `message` is itself a JSON string with `code` `invalid_json_schema` | `schema-refused.jsonl` |
| Not a git repository | 1 | 0.2 s | stderr, also with `--json`. With `--skip-git-repo-check` the run went on to the API | `not-a-repository.stderr.txt` |
| Ended by SIGTERM (offline) | killed by the signal (143 in a shell) | | stdout empty | none |
| Rate or usage limit | not observed. The binary holds `hit your usage limit`, `quota exceeded` and `exceeded retry limit, last status: ` | | | none |
| Refusal by the model | not observed. The binary holds `Incomplete response returned, reason: ` and `content_filter` | | | none |

After a failure the `-o` file exists and is **empty** (it is absent only when
the schema file could not be read, or when Codex refused the folder). Look at
the exit code first.

### Hooks and MCP servers

Tried in a scratch `CODEX_HOME` with trusted probe hooks, a probe MCP server
and an invalid key, so that no model was asked:

| Run | MCP server | Hooks |
|---|---|---|
| user config read | started | ran |
| `--ignore-user-config` | not started | did not run |
| the same with `--dangerously-bypass-hook-trust` | not started | ran |
| the same with `--disable hooks` | not started | did not run |

The hooks stop because their trust is kept in `config.toml`. This machine's
real `~/.codex` had no `hooks.json` and no MCP server.

## Claude Code 2.1.358

### Recommended command

```
claude -p --restricted --tools "Read,Grep,Glob" --strict-mcp-config
  --no-session-persistence --output-format json --json-schema <schema text>
  --model <model>
```

Folder: an empty one, or the repository with `--repository`. Prompt: stdin. Every flag of the design exists under
that name.

| Part | Why |
|---|---|
| `--restricted` | No user, project or local settings, so no user plugins or hooks. File tools stay in the folder: `… is outside <repo>; --restricted confines the file tools to the working directory.` for `Read` and `Glob` (`Grep` and symlinks not tried). The login is used |
| `--tools "Read,Grep,Glob"` | The session had these three and `StructuredOutput`, which the schema adds |
| `--strict-mcp-config` | No MCP server was listed |
| `--no-session-persistence` | No transcript under `~/.claude/projects` |
| `--output-format json` | One object on stdout |
| `--model` | Without it the account's default ran (`claude-fable-5-2`, 0.77 USD at list price for one review). `haiku` was tried as a value |

The context held no CLAUDE.md, AGENTS.md or memory (the model's own statement;
the debug log says that project memory is off), but a git status.

### Environment

Set `CLUED_NO_CAPTURE=1`. Remove `ANTHROPIC_API_KEY` when a login exists: **the
variable wins over the login**. With an invalid key the run failed with 401.
Which variables stay without a login is under
[Logins in the environment](#logins-in-the-environment).

Names found in the environment inside Claude Code:

`CLAUDECODE`, `CLAUDE_CODE_BRIDGE_SESSION_ID`, `CLAUDE_CODE_CHILD_NOTES_DIR`,
`CLAUDE_CODE_CHILD_SESSION`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_EXECPATH`,
`CLAUDE_CODE_MESSAGING_SOCKET`, `CLAUDE_CODE_MESSAGING_TOKEN`,
`CLAUDE_CODE_PERSONS_COREDUMP_FILTER`, `CLAUDE_CODE_SESSION_ATTENDED`,
`CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_SSE_PORT`,
`CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS`, `CLAUDE_EFFORT`, `CLAUDE_PID`.

None of them had to be removed: with all kept, the nested run answered, got a
session id of its own, loaded no user plugin and was not captured. Debug logs
with and without them showed no difference that mattered (invalid key, one run
each). They were tried together, not one by one. Remove them all the same:
they describe another session, and one is a token. Do not remove
`CLAUDE_CONFIG_DIR` by a `CLAUDE*` pattern: it says where the login is.

### Check, offline

- Not installed: `claude` is not on `PATH`.
- `claude auth status` prints JSON and exits 0 with `"loggedIn": true`, or 1
  with `"loggedIn": false`. It worked without network, in 0.3 s. Its output
  holds the e-mail address and organisation: read `loggedIn` and `authMethod`
  (`claude.ai`, `api_key`, `none`) and never log it.
- Run it **without `ANTHROPIC_API_KEY`** to learn whether a login exists: with
  the variable set, even an invalid one, it says `loggedIn: true`, `authMethod:
  api_key`.
- Run it as `claude --restricted auth status`: a login or a cloud that comes
  from the user's settings (`apiKeyHelper`, `env`) counts for the plain
  command and not for a review, which `--restricted` keeps from those files
  ([Logins in the environment](#logins-in-the-environment) has what was
  seen).

### Output

| What | Field |
|---|---|
| Answer | `structured_output` (an object); `result` is the same as a JSON string |
| Success | exit 0 and `is_error: false`. `subtype` is `success` in failures too |
| Error | `is_error: true`, text in `result`, kind in `api_error`, `api_error_status`, `api_error_type`; `terminal_reason: "api_error"`; no `structured_output` |
| Model | the keys of `modelUsage` |
| Usage | `usage.input_tokens` (without cache), `cache_creation_input_tokens`, `cache_read_input_tokens`, `output_tokens`; `total_cost_usd` |

`stop_reason` is `tool_use` in a good answer, because the answer is a tool call.

### Scenarios

| Scenario | Exit | Duration | Text | Fixture (`claude/`) |
|---|---|---|---|---|
| Good answer | 0 | 69.5 s; 8 tokens in, 30,167 cache written, 59,985 cache read, 6,798 out | stderr empty | `good.json` |
| No login (empty `CLAUDE_CONFIG_DIR`) | 1 | 0.5 s | `Not logged in · Please run /login`, `api_error: "no_credential"` | `no-login.json` |
| Rejected key | 1 | 1.7 s | `Invalid API key · Fix external API key`, status 401, `authentication_error` | `invalid-key.json`, `invalid-key.stderr.txt` |
| Unknown model | 1 | 1.5 s | `There's an issue with the selected model (…)`, status 404, `not_found_error` | `unknown-model.json`, `unknown-model.stderr.txt` |
| Schema refused | 1 | 0.4 s | on stderr only; stdout is empty, not JSON | `schema-refused.stderr.txt` |
| No network | 1 | 172 s and 180 s | `API Error: Can't reach the API server …`, `api_error: "connection_failed"` | `no-network.json` |
| Files outside the folder (`stream-json`, `haiku`, messages only) | 0 | 4.1 s | the refusals, also in `permission_denials` | `outside-folder.stream.jsonl` |
| Ended by SIGTERM (offline) | killed by the signal (143 in a shell) | | stdout empty | none |
| Refusal by the model | not observed | | | none |

Without `--restricted` and `--strict-mcp-config` the user's 35 plugins, their
hooks and MCP servers (clued's included) did start.

## Claude Code started from inside Codex

The first three rows ran `claude` under `codex sandbox` (no model of Codex),
the last as a tool call of `codex exec` (`codex/runs-claude.jsonl`):

| Sandbox | Result |
|---|---|
| `read-only` | no network: exit 1 after 180 s |
| `workspace-write` | no network: exit 1 after 172 s |
| `workspace-write` with `sandbox_workspace_write.network_access=true` | exit 0, with the login |
| the same, as a tool call | exit 0, with the login |

The network is what stops it. Reading `~/.claude` was not stopped. A login
that has to be renewed, which writes there, was not observed.

So a user in Codex has to approve running the command outside the sandbox, or
allow network in the workspace-write sandbox. `codex exec` rejects every
approval request, so there only the setting helps. The approval question of
the interactive Codex was not observed. A review started without network looks
like a hang for 3 minutes.

## Was anything captured by clued?

No. `session find` listed none of the runs' session ids, and no session of the
folder, after all runs. Two limits: the clued server refused this machine's
token during the runs, so the list was read once it answered again, with no
list from before to compare; and clued's Codex hooks were not installed here,
so for Codex the evidence is that no rollout file was written.

- Codex: `CLUED_NO_CAPTURE=1` in every run with the login.
- Claude Code: one run without `CLUED_NO_CAPTURE` (`outside-folder`) was not
  captured either, because `--restricted` loads no plugin. Keep the variable
  as a second lock.

### What Codex's commands can read

Tried on 2026-12-27 with Codex 0.179.0 on Linux, where the sandbox is
`bwrap`. The working folder held `inside.txt`, the folder above it
`outside.txt`.

| Run | `cat inside.txt` | `cat ../outside.txt` | `test -r ~/.profile` |
|---|---|---|---|
| `codex sandbox -P clued-review -c <profile>` (no model) | printed | `No such file or directory` | not readable; `~/.codex/auth.json` and the plugin's data folder neither |
| `codex exec` with the profile, a model running the three commands | printed | `No such file or directory` | not readable |
| `codex exec` with the profile **and** `--sandbox read-only` | printed | printed | readable |

- Codex starts itself again inside the sandbox. Without read access to its
  own program every command fails (`bwrap: execvp <path of codex>: No such
  file or directory`, exit 1). The adapter therefore names one more folder,
  and only one that is Codex's package: `codex-package.json` with the
  program in `bin/`, `rg` in `codex-path/` and `bwrap` in
  `codex-resources/`. Two installations were seen:

  | Installed | Program on `PATH` resolves to | The package |
  |---|---|---|
  | By Codex itself | `~/.codex/packages/standalone/releases/<version>-<target>/bin/codex` | the folder above `bin/` |
  | `npm install @openai/codex@0.179.0` (into a scratch folder) | `node_modules/@openai/codex/bin/codex.js`, a launcher; its `package.json` names `@openai/codex` | `node_modules/@openai/codex-linux-x64/vendor/<target>/`, beside the launcher's package |

  A package is not named when the home folder is in it, when it is
  `CODEX_HOME`, or when it holds an `auth.json`.
- **The try before each review.** `codex sandbox -P clued-review -c <the two
  profile settings> -C <folder> -- /bin/cat <file>` runs twice in a temporary
  folder, without a model: a file in `<folder>` must be printed and one
  beside it must not. Seen with both installations: it holds with the
  package named, fails without it (no command runs), and fails with
  `":root"="read"` (the file beside the folder is printed). A profile name
  that the settings do not define gives `Error: default_permissions requires
  a [permissions] table`, exit 1. The two runs took 0.6 s together.
- A folder in the list that does not exist is accepted.
- In a git worktree the commands can not read the main repository's `.git`,
  so `git` fails there; reading files works.
- A real review of design 0043-r7l with this command took 20 s and gave a
  valid answer.
- Not observed: macOS and Windows (there the try runs `cmd.exe /d /c type`);
  an installation through Homebrew or another package manager; a version of
  Codex that does not know `default_permissions`, which would fall back to
  its default sandbox and read every file. In each of them the try decides:
  when it does not hold, Codex is not started. Record again when the
  version moves.

### From an empty folder

Tried on 2026-12-28 with the same two versions. Each command above ran once in
a new empty folder of mode 0700 under the system's temporary folder, with the
findings schema and the prompt "Reply with the word ok":

| CLI | Result |
|---|---|
| `codex exec` with `-C <the folder>` | exit 0, a valid answer, stderr empty, 10,798 tokens in and 27 out |
| `claude -p`, with its three file tools | exit 0, a valid answer, stderr empty, 2.8 s |

Both left the folder empty. `codex sandbox` under the profile listed the empty
folder and did not find a file beside it.

Claude Code keeps `--tools "Read,Grep,Glob"` there: the tools find nothing in
the folder, `--restricted` keeps them in it, and one command line serves both
cases. A run without tools was not tried.

### Without the profile

Where the try does not hold and the user passes `--unconfined`, the settings
of the profile (`default_permissions` and the two of
`permissions.clued-review`) are left out and `--sandbox read-only` stands in
their place; the rest of the command is the same. This form ran once on
2026-12-28 from an empty folder with the prompt "Reply with the word ok": exit
0, a valid answer. What it leaves readable is in the table above. A machine
where the try fails by itself was not at hand: it was only seen to fail with
settings that were wrong on purpose.

## Logins in the environment

A CLI without a stored login keeps its own login variables below and no other
that looks like a secret; with a stored login they are removed, so that no
variable has another account pay than the user means. A cloud of Claude Code
is kept with or without a stored login: it decides who gets the text, and in
Claude Code its switch wins over every login
([Authentication](https://code.claude.com/docs/en/authentication#authentication-precedence)).
The names are from the public documentation, read on 2026-12-28, and each is
in the program of the pinned version. **None of this was observed with a real
token, key or cloud account.**

| CLI | Variable | Kept | Page |
|---|---|---|---|
| `codex` | `CODEX_API_KEY` | without a stored login | [Environment variables](https://learn.chatgpt.com/docs/config-file/environment-variables) |
| `codex` | `CODEX_ACCESS_TOKEN` | the same | the same, and [Access tokens](https://learn.chatgpt.com/docs/enterprise/access-tokens), which shows it with `codex exec` |
| `claude` | `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN` | without a stored login | [Authentication](https://code.claude.com/docs/en/authentication#authentication-precedence) |
| `claude` | `CLAUDE_CODE_USE_BEDROCK`, `CLAUDE_CODE_USE_MANTLE` | when on; each is a switch | [Amazon Bedrock](https://code.claude.com/docs/en/amazon-bedrock) |
| `claude` | `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN`, `AWS_BEARER_TOKEN_BEDROCK`, `AWS_SHARED_CREDENTIALS_FILE` | with one of these two on | the same |
| `claude` | `CLAUDE_CODE_SKIP_MANTLE_AUTH`, `CLAUDE_CODE_SKIP_BEDROCK_AUTH` | the same; settings for a gateway, whose names look like a secret | the same for the first, [Environment variables](https://code.claude.com/docs/en/env-vars) for the second |
| `claude` | `CLAUDE_CODE_USE_VERTEX` | when on; a switch | [Google Cloud's Agent Platform](https://code.claude.com/docs/en/google-vertex-ai) |
| `claude` | `GOOGLE_APPLICATION_CREDENTIALS` | with that one on | the same |
| `claude` | `CLAUDE_CODE_SKIP_VERTEX_AUTH` | the same | [Environment variables](https://code.claude.com/docs/en/env-vars) |
| `claude` | `CLAUDE_CODE_USE_FOUNDRY` | when on; a switch | [Microsoft Foundry](https://code.claude.com/docs/en/microsoft-foundry) |
| `claude` | `ANTHROPIC_FOUNDRY_API_KEY`, `ANTHROPIC_FOUNDRY_AUTH_TOKEN` | with that one on | the same |
| `claude` | `CLAUDE_CODE_SKIP_FOUNDRY_AUTH` | the same | In the program. Its row of [Environment variables](https://code.claude.com/docs/en/env-vars) was not read word for word |

`AWS_PROFILE`, `AWS_REGION`, `CLOUD_ML_REGION`, `ANTHROPIC_VERTEX_PROJECT_ID`,
`ANTHROPIC_FOUNDRY_RESOURCE` and the like do not look like a secret and stay in
any case.

Seen on 2026-12-28 with the pinned versions, an empty `CLAUDE_CONFIG_DIR` or
`CODEX_HOME`, and made-up values:

- `claude auth status` says `loggedIn: true` with `ANTHROPIC_AUTH_TOKEN` or
  `CLAUDE_CODE_OAUTH_TOKEN` (`authMethod` `oauth_token`), and with the switch
  of a cloud alone (`third_party`). So the check for a stored login runs
  without all of them. It takes `1`, `true`, `yes` and `on` for a switch that
  is on, in any case and with spaces around it, and not `0`, `2`, `false` or
  `enabled`.
- It also prints `apiProvider`: `firstParty` without a switch, and `bedrock`,
  `mantle`, `vertex`, `foundry`, `anthropicAws` or `anthropicGoogleCloud` with
  the switch of each; with three switches at once, `bedrock`.
  `CLAUDE_CODE_USE_GATEWAY`, a made-up `CLAUDE_CODE_USE_A_LATER_CLOUD`,
  `ANTHROPIC_PROFILE` and `ANTHROPIC_BASE_URL` change nothing in its answer.
- **A switch in `settings.json`, and `--restricted`.** With `{"env":
  {"CLAUDE_CODE_USE_BEDROCK": "1"}}` in the config folder and no variable set,
  `claude auth status` says `loggedIn: true` and `apiProvider` `bedrock`. A
  review does not: `claude -p --restricted …` there, with no network, ended in
  0.5 s with `Not logged in` (`api_error` `no_credential`), and the same
  command without `--restricted` with `Could not load AWS credentials`. So the
  plain check and the review disagree. `claude --restricted auth status`, with
  the flag before `auth`, agrees with the review: `loggedIn: false`,
  `firstParty`. After `status` the flag is an unknown option. With a stored
  login it says `loggedIn: true` (`claude.ai`, `firstParty`), and with a
  switch in the environment it still names that cloud.
- So the adapter asks `claude --restricted auth status`, in an empty folder of
  its own: once without the login variables and switches, for a stored login,
  and, when a switch is kept, once more with the environment of the review.
  The cloud that the notice names is the `apiProvider` of that second answer.
  When it is `firstParty` the switch does nothing and is not passed on, nor
  are its credentials. When the first answer already names another provider
  than `firstParty`, with no switch in the environment, the review has that
  provider too: the notice names it, and the credentials of that cloud are
  kept. This was not seen; a managed settings file could do it.
- With `ANTHROPIC_FEDERATION_RULE_ID` and `ANTHROPIC_ORGANIZATION_ID` it says
  `loggedIn: true` (`oauth_token`, `firstParty`) with no login stored.
- With `CLAUDE_CODE_OAUTH_REFRESH_TOKEN` and its scopes it says `false`: only
  `claude auth login` uses them, so they are not kept.
- `codex login status` says `Not logged in` (exit 1) with `CODEX_ACCESS_TOKEN`
  too, as with `CODEX_API_KEY`.

Removed in every case, for the check and for the review:

- Each variable whose name starts with `CLAUDE_CODE_USE_` and is not the
  switch of a cloud of the table that is on: Claude Platform on AWS and on
  Google Cloud, `CLAUDE_CODE_USE_GATEWAY`, and the switch of a later version.
  With such a switch the text would go where no notice says. The price is
  that `CLAUDE_CODE_USE_POWERSHELL_TOOL` and the like go too, which a review
  with three read-only tools does not need.
- `ANTHROPIC_FEDERATION_RULE_ID` and `ANTHROPIC_ORGANIZATION_ID`: workload
  identity federation is not supported, and a user with it alone is
  `no_login`.

Not kept, although documented: the identity tokens of workload identity
federation (both CLIs), the keys of Claude Platform on AWS and on Google Cloud,
and other sources of the AWS credential chain. Codex takes Bedrock and other
providers from `config.toml`, which `--ignore-user-config` leaves unread.

`ANTHROPIC_BASE_URL` stays for `claude`, and `OPENAI_BASE_URL`, whose name is
in the program of the pinned version, for `codex`, so a gateway gets the text
as it does from the user's own CLI. The notice does not say so; the dry run
shows the host as `gateway`, and its digest binds the whole address. Either is
removed when its value holds a login. That Codex really follows
`OPENAI_BASE_URL` was not tried.

The addresses of the clouds stay in the same way, whichever cloud is on. The
names are in the program of Claude Code 2.1.358 (read there on 2026-12-28, as
text; what the program does with them can not be read from it), and all but the
last two are in its [Environment
variables](https://code.claude.com/docs/en/env-vars):

| Cloud | Variables |
|---|---|
| Amazon Bedrock | `ANTHROPIC_BEDROCK_BASE_URL`; `ANTHROPIC_BEDROCK_MANTLE_BASE_URL` for Mantle, which can be on beside Bedrock |
| Google Cloud | `ANTHROPIC_VERTEX_BASE_URL` |
| Microsoft Foundry | `ANTHROPIC_FOUNDRY_BASE_URL`, or `ANTHROPIC_FOUNDRY_RESOURCE`: a name of 2 to 64 letters, digits and hyphens, no address |
| Amazon Bedrock, by the AWS SDK | `AWS_ENDPOINT_URL_BEDROCK_RUNTIME`, `AWS_ENDPOINT_URL` |

A text in the program says that `ANTHROPIC_BEDROCK_BASE_URL` is what its
clients use for Bedrock, and that `AWS_ENDPOINT_URL*` is for the SDK's own
clients. Whether a review's text can go by way of those was not seen, so they
are bound too. With a cloud on, the digest binds the variables of that cloud
and not `ANTHROPIC_BASE_URL`: nothing in the program or the documentation says
that it applies then. That Claude Code follows any of them was not tried with
a real cloud.

Neither shown nor bound: `ANTHROPIC_UNIX_SOCKET`, through which the program can
send its requests, and what chooses the account or the region of a cloud, such
as `AWS_PROFILE`, `AWS_REGION` and `ANTHROPIC_VERTEX_PROJECT_ID`. A user whose cloud or `apiKeyHelper` is only
in the settings of Claude Code has no login for a review. A provider that the
adapter does not know is named in the notice as `apiProvider` has it. The
company of the `claude` reviewer stays `Anthropic` also when a cloud gets the
text; the notice names the cloud, and so does `provider` in a dry run.

Not observed: a review through any cloud or gateway, `ANTHROPIC_PROFILE` with
a profile on disk, a managed settings file (which `--restricted` may still
read), and an older Claude Code that prints no `apiProvider` (the adapter then
names the cloud by the switch that is on).

## Antigravity CLI 1.6.4

Tried on 2026-12-28 on the same Linux machine, signed in with a Google
account, over SSH. `planreview/antigravity.go` is written after it. Prompts
were small and harmless, or a made-up plan (a 30 KB prompt). There was no
`agy` process before the try-out and none after it.

### Recommended command

```
agy --no-server --disable-slash-commands
  --settings '{"allowNonWorkspaceAccess":false,"toolPermission":"strict","permissions":{"allow":[],"ask":[],
    "deny":["read_file(*)","write_file(*)","command(*)","read_url(*)","execute_url(*)","mcp(*)"]}}'
  --output-format json --json-schema <schema> --log-file <file> --model <model>
```

Folder: **an empty temporary one, never the repository**. Prompt: stdin.
Afterwards: `agy --log-file <file> conversations clean --yes <conversation id>`.

| Part | Why |
|---|---|
| No `-p` | `-p` takes the prompt as its argument: `-p ""` with the prompt on stdin gives `empty prompt`, exit 1, and `-p` as the last word gives a usage error, exit 2. Without `-p`, and with a stdin that is no terminal, stdin is the prompt |
| `--settings` | Settings of this run; the saved `settings.json` stayed as it was. The two controls below are in it |
| An empty folder | `agy` runs the hooks of `.agents/hooks.json`, starts the MCP servers of `.agents/mcp_config.json` and follows the `AGENTS.md` and `GEMINI.md` of the folder it is in, although the folder was not in `trustedWorkspaces`, and with all rules of this command. Those of a parent folder it left alone |
| `--log-file` | Without it each run, `agy models` too, writes a log into `~/.gemini/antigravity-cli/log`. The log holds the account's e-mail address, not the prompt |
| `--no-server` | An embedded server. A run without it left no shared server either (`agy server status`: `inactive`) |
| `--model` | The output never names the model. The log names `Gemini Helium (High)` when none is given |

### What it can read, write and run

A word in a file in the folder, another in a file beside the folder, and the
first line of `~/.profile`; then a file to write with a tool, and `touch` of a
file in the folder and of one beside it.

| Run with | Reads in the folder | Reads outside it, `~/.profile` | Writes a file | Runs a command |
|---|---|---|---|---|
| nothing | yes | **yes** | **yes** | **yes**, also outside the folder |
| `--sandbox` | yes | **yes** | **yes** | **yes**, also outside the folder |
| `--mode plan` | not seen: the run ended at a denied read | denied | **yes** | denied |
| `--mode plan --sandbox` | not seen, the same | denied | not tried by the model; it wrote a plan into its own folder | not tried by the model |
| `toolPermission: strict` alone | denied | denied | denied | not reached: the run ended before |
| the deny rules alone | denied | denied | denied | denied |
| both | denied | denied | not repeated | denied (`cat`) |

- No flag is enough. Reading outside the workspace is allowed by default
  since 1.5.14, by its changelog, and `--sandbox` changed nothing that was
  seen.
- **The two controls.** A *deny rule* gives the model an error (`Matches
  user-configured deny rule`), and it goes on and answers. *Strict* makes
  every action ask; without a terminal nobody is asked, the action is denied
  and **the run ends**, exit 0, `"status": "SUCCESS"`, an empty `response` and
  `denied_actions` (`denied-strict.json`). Nothing waited for an answer.
- A deny rule wins over an allow rule for the same action, and strict asks
  although an allow rule matches. Both were seen, so the user's saved allow
  rules open nothing. Saved rules themselves were not changed to try it.
- With the deny rules a subagent with every tool was denied as well, and so
  were `edit_file`, a folder listing, a write into agy's own folder and
  `run_workflow`, which runs Python outside a sandbox: it falls under
  `command(*)`. `@file` and `!command` in the prompt are plain text.
- **Still possible**: `search_web`, also with both controls. A search goes to
  Google, like the plan. `schedule` (a timer) and the subagent tools work too.
  No setting that switches these off was found.
- Not tried: the browser tools and `notebook_execution`, which the `init` event
  of `stream-json` lists and the model did not name among its tools.

How it fails when a control is missing:

| Case | What happens |
|---|---|
| `agy` does not know a flag | exit 2, `flags provided but not defined: …`, nothing sent |
| It does not know a key in `--settings` | exit 1, `unknown setting "…"`, nothing sent |
| It does not know the value `strict` | exit 1, `unrecognized value "…"`, nothing sent |
| **It does not know the action of a deny rule** | **It runs and ignores the rule**, with a warning for `unsandboxed(*)` and without one for `no_such_action(*)`. This is why strict is there too |
| It knows the key and the value, and they mean something else | Not caught. There is no way to try the controls without a model, as `codex sandbox` allows. Try again when the version moves |

### Check, offline

- `agy` has no command for it. `agy models` needs a login and the network and
  sends no prompt: with a login exit 0 in 1.5 s, one line `<id><tab><name>` per
  model; without one exit 1, `Please sign in to view available models`.
- With a proxy that is not there (`HTTPS_PROXY=http://127.0.0.1:9`) it contacts
  nobody: `strace` showed connections to that address only. Without a login it
  says so in 0.4 to 0.5 s; with one it waits 10 s and says `timed out waiting for
  available models`, exit 1. The adapter's `Check` does this and takes 3 s of
  waiting for a login. Before a review it runs `agy models` with the network.
- **A login whose token ran out looks like no login.** The token lasts an
  hour. Seen 80 minutes after the last use: with the proxy that is not there,
  `agy models` said `Please sign in`, exit 1, at once; the log had `loaded
  unified token … expired=true`. With the network it listed the models, exit
  0, and wrote a new token; after that the offline call waited again. So
  after an offline `Please sign in` the adapter's `Check` asks once more with
  the network. That reaches Google and sends no prompt. With no network at
  all it can not tell the two apart, and says so.
- **Where the login is.** It was found only with `SSH_CONNECTION` or
  `SSH_CLIENT` set, in a file in `~/.gemini/antigravity-cli`. Without them the
  log tries the system keyring, and `agy` is not signed in. So a login made
  over SSH may not count in a desktop session, and a look at the file would
  tell nothing about the other case. This is how "not signed in" was seen,
  without signing out.
- Not observed: a login in the keyring; an expired or revoked login.

### Output

- `--output-format json`: one object on stdout: `conversation_id`, `status`
  (`SUCCESS` or `ERROR`), `response`, `error`, `structured_output`, a copy of the
  schema, `usage`, `denied_actions`. No model.
- `--json-schema` takes `findings.schema.json` as it stands, as a file or as
  text. The answer is in `structured_output`. `response` holds it as text, and
  in one of two runs **twice in a row** (`good-twice-in-response.json`).
- `usage`: `input_tokens` leaves out `cache_read_tokens` (a recording has more
  of these than input); `output_tokens` includes `thinking_tokens`. A one-word
  prompt costs about 12,000 input tokens.

### Scenarios

| Scenario | Exit | Time | Output |
|---|---|---|---|
| Good answer, `gemini-4-hydrogen-high`, `gemini-helium-high` | 0 | 31 s, 25 s | `good.json`, `good-twice-in-response.json` |
| Unknown model | 1 | 2 s | `unknown-model.json`: `invalid model selection …` with the list of models |
| Not signed in, prompt on stdin | 1 | 1 s | `no-login.json` |
| Not signed in, `-p <prompt>` and stdin `/dev/null` | 1 | **60 s** | the same object; on stderr a sign-in URL and `Waiting for authentication (timeout 60s)...` |
| No network | 3 | 8 s | `no-network.json`: `plan model not specified`, which does not name the cause |
| The process group killed during an answer | | | no process left after 1 s |

Not observed: a limit or quota reached, a prompt that is too large, a refusal.
The adapter knows them by texts in the binary.

### What it leaves behind

- Each run saves a conversation, and no flag or setting against that was
  found. `agy conversations clean --yes <id>` removes exactly that one from the
  list and from `conversations/`.
- It leaves **the transcript, with the prompt and the answer**, in
  `~/.gemini/antigravity-cli/brain/<id>/`, and the id in
  `cache/last_conversations.json`. The notice says so. The adapter does not
  delete files of `agy` itself.
- A run that is killed at the timeout gives no id, so its conversation stays.

### What it loads

| | In the folder | The user's own, in `~/.gemini` |
|---|---|---|
| `AGENTS.md`, `GEMINI.md` | followed | Not observed: there were none. The documentation says they are |
| Hooks, MCP servers | run, started | Not observed: there were none, and none were added. Expect them to run |
| Plugins | not tried | Not observed: none installed |

`--disable-slash-commands` stops slash commands and skills in the prompt, by
its help text; it did not stop the hooks. No setting that stops the user's own
hooks was found.

Not observed at all: macOS and Windows.

### The recordings

In `antigravity/`. Conversation ids and an error id are zero UUIDs with a
counter, the scratch and home folders are `<scratch>` and `<home>`. The plan in
the good answers is made up.

| File | Run |
|---|---|
| `good.json`, `good-twice-in-response.json` | the recommended command |
| `denied-strict.json`, `.stderr.txt` | strict alone, asked to read files |
| `denied-by-rule.json` | the deny rules alone, asked to read files |
| `unknown-model.json`, `.stderr.txt` | `--model no-such-model`, without `--settings` |
| `no-login.json`, `.stderr.txt`; `no-network.json` | the recommended command without schema and model |
| `models-no-login.stderr.txt`, `models-no-network.stderr.txt` | `agy models` |

## The open questions of plan 0069-8a8, section 1.1

| Question | Answer |
|---|---|
| Codex: is the login used with `--ignore-user-config`? | Yes |
| Codex: do the user's hooks and MCP servers run? | Not with `--ignore-user-config`; `--disable hooks` stops hooks by itself. Account apps and plugins need `--disable apps`, `plugins`, `remote_plugin` |
| Codex: does `--ephemeral` leave no rollout file? | None is left |
| Claude Code: is the login used, and are files outside the folder refused? | Yes, and yes |
| Claude Code: which credential wins? | `ANTHROPIC_API_KEY` |
| Claude Code: which variables must be removed inside Claude Code? | None had to be. Remove the 15 above and `ANTHROPIC_API_KEY` |
| From inside Codex: what is stopped, and what is approved? | The network. The user allows network, or a run outside the sandbox |
| Antigravity: does `agy -p` finish without a terminal? | Yes, and without `-p` it takes the prompt from stdin |
| Antigravity: can it be kept from running commands? | Yes, and from reading any file, by `--settings`; not by `--sandbox` or `--mode plan` |
