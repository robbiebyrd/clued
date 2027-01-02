# Session capture

## Daemon

`mind-palace session daemon` listens on a Unix socket in the owner-only
config folder (`~/.claude/plugins/data/clued/daemon.sock`, `socketPath`) and
on `127.0.0.1:<port>` (default 8085). Capture data (hook events, the events
local commands forward) and `events tail --daemon` go to the socket only,
so no other user of the machine can receive them by binding the port while
the daemon is down; the port serves Claude Code's OTLP export, the
[live events](#live-events) for editors and browsers, and the health probe.
A lock next to the socket keeps one daemon per user, and the port is
optional: when another process holds it, the daemon still captures over
the socket. Windows has no socket and uses the port for everything.
On a machine that is linked to a server the daemon does not start: there the
hooks send the sessions.

- `POST /event` (socket) stores a hook event. The first event for a session starts a
  tailer on its transcript (`transcript_path`) and watchers on its subagent
  JSONL files, subagent meta files, tool-result blobs and file-history
  backups, so those land in the database as they are written. The agents that a
  workflow started are among them (see [Data model](#data-model)).
- `GET /health` (socket and port) is what the hooks and the setup wizard
  probe; the hooks take only the socket's answer for a running daemon.
- `POST /publish` (socket) takes the live events a local writer (the stdio
  MCP tools, the session commands) raised after writing to the store itself
  and republishes them on the daemon's stream, storing nothing; it needs the
  publish-only token `events.publish.token` next to the config file.

Store writes happen off the request path, so hooks return immediately.
Guards: session ids must be a single path element, transcripts are tailed
only under `projectsDir`, requests with a browser `Origin` are refused, and
bodies are capped at 16 MiB. Events that reach the write-ahead log (daemon
down or MongoDB unreachable) are replayed on start and every 60 seconds; the
log and its directory are private (`0600`/`0700`). An event can also wait in
a file of its own beside the log (`events.wal.*.event`), and the log has two
small lock files there.

Each session document records the Claude account (`lastKnownAccountUuid`
from the Claude desktop app's config), the host (hostname, user, platform,
primary IP and MAC) and the git origin and branch of the working directory.
Every query and restore is scoped to the current account. When the account id
is empty or cannot be read the daemon logs a warning and stamps `unknown`;
every machine in that state shares that id, so on a database shared between
people make sure `claudeAppConfigPath` is readable on each of them (or give
them separate databases).

When a daemon first sees a session it stamps the session record with its
current account id, but lines, blobs and hook events already stored keep the
id they were stored with. If the id changes during a session (capture began
as `unknown` and you then logged in to the desktop app, or you switched
accounts), `get_full_session`, `session export`, `session otel-export` and
restore return only the part stored under the current id, without a warning.
The earlier part stays in the database, and `session forget` under the
current id does not delete it.

This is how a local store works, where every writer is the same person. A
clued server never moves a document from one account to another: see
"Account" in [server.md](server.md).

### Codex sessions

With `codexCapture` on, the transcripts of Codex sessions are stored too, from the
files Codex keeps under `codexSessionsDir`, as Codex wrote them. The local daemon
does it, and in [remote mode](../README.md#remote-mode), where no daemon runs,
Codex's hooks send them to the server. It is off by default. `session backfill --codex` imports old sessions, and
`session restore` writes a session back for `codex resume`.
[clued in Codex](codex.md) says how to do all three, what is recorded, what does
not work yet and what to do when a session or a hook is missing;
[PROTOCOL.md](../PROTOCOL.md#431-codex-rollout-files) has the exact rules, with
[those of remote mode](../PROTOCOL.md#442-codex-rollout-files-remote-mode).

## Data model

Collections in `dbName` (default `claude_sessions`): `sessions`,
`hook_events`, `transcript_lines`, `subagent_lines`, `blobs`, plus the
`session_full` view that joins them. Transcript lines are keyed by
`{session_id, seq}` so restarts and backfills never duplicate them. Blobs
hold tool results and subagent meta files as UTF-8 and file-history backups
as base64.

A subagent is stored under the name of its file, `agent-<id>`. Claude Code keeps
the agents that a workflow started in a folder for each run,
`subagents/workflows/<run>/`; they are stored as `<run>.agent-<id>` (for example
`wf_1a2b.agent-c3d4`), and `session restore` puts them back into that folder.
The `journal.jsonl` of a run is not stored. These transcripts take space: a
session that uses many workflows can store several times as many subagent lines
as one that does not. `session forget` and `retentionDays` remove them with the
rest of the session. `session backfill` loads no subagents of Claude Code, of
either kind.

A session's repository address is stored without the user name and password
that it can have (`https://me:secret@host/a.git` is `https://host/a.git`).
Each time the daemon starts, it does the same in the background to the
sessions that an earlier version stored; `server run` does it for a server's.

With `redactAtCapture` on, every write is masked first (see
[Configuration](#configuration)): the store, the server and every backup
hold `[REDACTED:<rule>]` where the secret was, and the document lists the
rules under `redacted`. One thing is stored as it is: a file of Claude
Code's file history, the copy it keeps of a file before an agent edits it.
Masking would change the file that `session restore` writes back, so no rule
and no `<private>` span is applied to it: a key in a `.env` file that an
agent edited is in the store, and on the server, in clear. Only
`excludePaths` and `captureContent` keep these copies out, and both keep out
all of them. Sessions under `excludePaths` are not written at all. Symlinks do
not matter: when `~/work` is a link, `~/work/client-*` also covers the folders by
their real path, which is the one an agent reports, and a pattern with the real
path covers them by the link. Only when a folder that `*` stands for is itself a
link, add the folder it leads to. Code sync goes by the names as they are, so add
the real path too when you use it. A clued server that has `excludePaths`
of its own goes by the names as well, and so does `session import` for a session of a zip that names
another machine, and for a folder on the network whatever the file names: symlinks here say nothing of the
one, and a file must not make clued contact a host. Of a session
that enters such a folder later, what was stored before stays, with the session's
record as its first event made it, and nothing more is written, also after the
daemon was started again: before it stores anything of a session, it looks for
such a folder in the session's transcript and those of its subagents. A folder that
only a hook named is in no transcript. For such a session the daemon keeps one small private
file, `catchup/<session>-excluded.json` next to the config file (`catchup/codex-<hash>-excluded.json`
for Codex), with the folder that the hook named, or that Codex named one that cannot be told,
a hash of your `excludePaths` and one of the folder where the session's transcript was seen, and nothing else of the session. An empty lock file can stand beside
it. The daemon, or in remote mode the start of a session, removes both when the transcript is gone and nothing was heard of the
session for 30 days. Whatever cannot be told keeps the file: a transcript that clued never saw or that was
deleted before clued looked, a folder of transcripts that is away, empty or another one than before,
and for Codex `codexCapture` off or any compressed session file. Such a file stays until you uninstall clued or delete it. A session that you leave open
for more than 30 days, whose transcript is deleted meanwhile, can be stored again when you go on in a folder that is not excluded. When the look for an excluded folder
takes more than a second, or one of them cannot be read, the events wait in the
write-ahead log, a private file, until it is known. A record of Claude Code's
telemetry has no log to wait in: when it is not known within a second, it is
stored. In remote mode the
hooks do the same: each looks through what is new in the transcripts before it
sends anything, and keeps on disk what it found, in the same files. When you change `excludePaths`,
a session that was in a folder which is still covered stays out; one whose folder
is no longer covered is stored again, with the lines written meanwhile. `session forget` takes back what was stored, and `retentionDays`
bounds how long MongoDB keeps the rest. With `captureContent` set to `false` only metadata is
written: sessions, which events and tools ran, file paths, timestamps,
models and usage, but no transcript, prompt, tool input or output, title or
link.

## Linked artifacts

clued links each session to the tickets, pull requests, documents and designs
it is about. It detects them in your prompts, in the commands and the fetch
and MCP calls that run, in the branch name and in the pull request Claude
Code records: addresses of Jira, Linear, GitHub, GitLab, Bitbucket,
Confluence, Google Docs, Notion and Figma, and bare ticket keys such as
`ACME-123`. Files and pages that are only read are left out, and so is what
stands in a [private span](#private-spans) of a prompt, a command or a call.

It links the session to clued's own [stories and plans](plans-and-stories.md)
too: those that a prompt names with the word (`story 0002-a3f`) or by their
file, and those that the session creates or changes with the `story_*` and
`plan_*` tools, the command line or an edit. One that is only read is left out.
Unlike the `sessions` field of a document, this link is kept with the session
and not in the repository, so it is there for public repositories as well.

With `redactAtCapture`, a link holds nothing that masking hides in the text it
was found in. A hidden part of its address is a mark there and the title made
from it is left out; behind a hidden host only the ticket's key or
`owner/repo#7` stays. When its name itself is hidden, the link is not stored.
Links stored by older versions stay as they are. In remote mode, a server that
masks treats the links it receives in the same way, but does not see the text
around them: switch masking on in your own config too when a pattern needs that
text, such as `project HID-\d+`.

The name of the git branch a session started on is stored as it is, also with
`redactAtCapture`, so you can still find sessions by their branch. Only the link
made from it obeys the rules: with the pattern `HID-\d+`, a session on
`feature/HID-12-rename` keeps that branch name and has no link `HID-12`. Do not
put a secret in a branch name.

`/clued-link` asks you for what is missing or wrong. You can also do it from
a shell:

```bash
scripts/clued session links                         # what the current session is linked to
scripts/clued session links --add ACME-123 --title "Log in with a passkey"
scripts/clued session links --add https://acme.atlassian.net/wiki/spaces/ENG/pages/123456
scripts/clued session links --add 0002-a3f --kind story
scripts/clued session links --remove OPS-7
```

What you add stays apart from what was detected, and what you remove stays
off the session even when it is detected again. The links are part of the
session's metadata (`links` in `find_sessions` and `get_session_context`), the
prime report shows those of the branch in its LINKS section, and
[context templates](context-templates.md) read them as `.Links`. Both show a
story or a plan with the title and status it has now, finished ones included.

If other names in your prompts look like ticket keys, list your projects in
`ticketProjects`; `captureLinks: false` turns the detection off. With
`captureContent` set to `false` no links are stored.

## Enrichers

A fill job beside it (every 10 minutes, `session migrate agent-events` runs
one pass by hand) gives hook events stored without one their `agent_event`
projection. An enrichment loop runs inside the daemon every 5 seconds and stores results
under `enrichments.<name>` on each matching document. Documents an enricher
does not apply to are marked skipped so they leave its queue; transient write
failures are retried; an enricher that cannot answer for now (a rate-limited
or unreachable provider) leaves its documents pending and the next pass
reads the same range again, for up to 10 passes in a row, after which they
wait for the next sweep; a panicking enricher is recorded, not fatal. Once an
enricher's queue is empty it asks only for documents stored since its last
query (an `_id` index read), and sweeps its whole queue again every 15
minutes, a batch a pass in `_id` order, which is when a retried write or a
requeued document is picked up. Disable
any of them with `disabledEnrichers` in the config; switch on the ones that
ship disabled (`privacy-redact`, which also switches on its sibling
`privacy-redact-memory`) with `enabledEnrichers`. A name in both lists stays
off.

These read only Claude Code's lines and skip or find nothing in Codex's:
`attachment-extractor`, `code-language-detector`, `file-snapshot-extractor`,
`hook-linker`, `intent-classifier`, `line-classifier`, `message-stats`,
`skill-detector`, `thinking-stats` and `tool-use-summary`.

| Enricher | Collection | Records |
|---|---|---|
| `bash-binaries` | `hook_events` | The binary invoked by each stage of a Bash command |
| `bash-outcome` | `hook_events` | Whether a Bash call wrote to stderr and how much it printed |
| `edit-diff-stats-v2` | `hook_events` | Per file a finished tool call wrote, edited, deleted or moved (Claude Code's Edit, Write, MultiEdit; a Codex `apply_patch`): the op, lines added and removed, and the span (`L10-12`) when the hook carried the patch (Claude Code only: a Codex patch has no line numbers); zero counts when the event was stored without content |
| `file-tracker-v2` | `hook_events` | Per file a tool call is about to touch: the op (`read`, `list`, `write`, `edit`, `delete`, `move`), its language and artifact kind (plan, spec, doc, test, config, code) |
| `prompt-features` | `hook_events` | Word count, slash-command name and intent of a user prompt |
| `tool-classifier` | `hook_events` | A category and read-only flag for each tool call |
| `activity-kind` | `transcript_lines` | What the agent was doing: `user`, `response`, `thinking`, `bash`, `commit`, `edit`, `read`, `task`, `tool`, `result`, `compaction`, `api_error`, `turn` or `other`, with a label (the tool's name) and a detail (the prompt or reply's start, the command, the file's base name, the pattern, the sub-agent's description, the commit message's first line); for `get_activities` |
| `attachment-extractor` | `transcript_lines` | Path, language and size of an attached file |
| `code-language-detector` | `transcript_lines` | Languages of fenced code blocks |
| `error-flag` | `transcript_lines` | Lines that report an error (failed hook, failed tool, error text); a tool result that is the harness's refusal (denied permission, blocked by a hook, invalid input, declined by the user, symlink) is also `rejected` with its `rejection` and `tool_use_id`, and `search_commands`, `file_history` and `get_activities` leave such calls out unless `include_rejected` |
| `file-snapshot-extractor` | `transcript_lines` | Files and languages in a file-history snapshot |
| `hook-linker` | `transcript_lines` | Links a line to the hook events of the tool calls it mentions, within its own session and account |
| `intent-classifier` | `transcript_lines` | question, instruction, feedback, correction, approval or slash_command |
| `line-classifier` | `transcript_lines` | user_prompt, assistant, tool_result, hook_success, hook_error, session_meta or unknown |
| `message-stats` | `transcript_lines` | Characters, words and content blocks |
| `model` | `transcript_lines` | The model in use when the line was written: the one the line names itself (an assistant line of Claude Code, a `turn_context` or `token_usage_record` of Codex), else carried from the nearest preceding line of the same session and account that names one (`source`: `line`, `carried` or `unknown`) |
| `hook-model` | `hook_events` | The model in use when the event happened: the event's own (`event`), the newest line of the same session and account that names one, stored by then (`carried`), else the session's latest (`session`) |
| `system-record` | `transcript_lines` | The subtype and payload of a `system` record of Claude Code, or of a Codex line about the end of a turn or a compaction: a turn's duration, an API error's status and message, a compaction's trigger and tokens, a stop-hook summary |
| `skill-detector` | `transcript_lines` | Skill tool invocations of an assistant line |
| `thinking-stats` | `transcript_lines` | Size of the thinking and text of an assistant line |
| `tool-result-detail` | `transcript_lines` | The facts of a tool's result (Claude Code's `toolUseResult`, or a Codex line that holds a result or an exit code): an edit's file, hunks, span (`L10-12`), lines added and removed and unified diff (16 KB); a command's stdout and stderr (4 KB each), exit code and interruption; a read's range; a sub-agent's description, status and result; with a one-line summary |
| `tool-use-summary` | `transcript_lines` | The tools an assistant line calls and whether it thinks |
| `usage` | `transcript_lines` | The token usage of an assistant line of Claude Code or a `token_usage_record` of Codex, unless that names another thread (input, cache writes, one-hour cache writes, cache reads, output, input context) with its model, message id and UTC day, for the `usage` tool |
| `search-text` | `transcript_lines` | The readable text of the line (message text, tool calls and results, no thinking; of a part Codex added to a message, such as `AGENTS.md`, the first 1,024 characters, but a message between agents whole), at most 16 KB, with the patterns of `privacy-redact` except the e-mail addresses masked; MongoDB keeps a text index on it for `search_transcripts` |
| `privacy-redact` | `transcript_lines` | A copy of the raw line with five patterns masked (`sk-…` API keys, `AKIA…` AWS access key ids, JWTs, the login in an address such as `https://user:password@host`, and e-mail addresses) in its texts and keys, also in those of JSON inside a text; a key or JWT also right after a written escape such as `\n`; stored under `enrichments.privacy-redact.redacted_line`; the raw line itself is kept unchanged. **Off by default**: add it to `enabledEnrichers` to run it |
| `embedding` | `transcript_lines` | Not registered: a server holding an embedder (`enrichers.Embedding`, e.g. over `session/embed/voyage`) adds it. The int8 vector of a prompt or reply of at least 24 characters (no tool calls or results, nothing the harness wrote: Claude Code's `isMeta` lines and its task notifications, the text Codex added), credentials masked, for `search_semantic` |
| `privacy-redact-memory` | `hook_events` | The same masked copy of the text of each memory record (`MemorySaved` event: native records, already redacted before they are stored, digests, and claude-remember records captured before native memory); switched on and off together with `privacy-redact` |

## MCP tools (`clued` server)

| Tool | Does |
|---|---|
| `find_sessions` | Find previous sessions, newest first; regex filters on project path, cwd and git origin, or one `live_state` (`working`, `waiting`, `ended`) or `hotness` (`hot`: active in the last 30 minutes, `warm`: the last hour, `cool`: earlier today, `cold`: before); or a `title` regex, or an `agent` (`claude-code`, `codex`); each session carries its `agent`, current `model`, `live_state` and `hotness` once known, and the title, slug, permission mode, pull request link, worktree, entrypoint and Claude Code version its transcript's records set |
| `get_session_context` | Metadata, the most recent distinct Bash commands, the first and last transcript lines, the session's latest memory records, and its token usage and estimated cost; with the session's model, state, title and pull request link once known, and its turns (count, total, mean and longest duration) |
| `get_full_session` | The record: metadata, transcript, subagent lines, blob metadata and hook events, or only the `sections` asked for; only what was stored under the current account id |
| `session_links` | The tickets, pull requests, documents and designs a session is linked to; `add` and `remove` change them first (see [Linked artifacts](#linked-artifacts)) |
| `search_commands` | Search the shell commands run in previous sessions (Claude Code's Bash, Codex's shell tool: events whose `agent_event.tool.kind` is `shell`); rejected calls left out unless `include_rejected` |
| `search_memory` | Search clued's memory across every session and machine of the account (session notes, day, recent and archive roll-ups, notes, handoffs, pinned notes, checkpoints, digests, and the claude-remember records captured before native memory): regex over the text, optional `kind`, `project` (a project key), `include_private`, `session_id`, `git_origin` or `project_path` scope (see [Native memory](#native-memory)) |
| `remember` | Write a note, a `handoff` for the next sessions or the project's `pinned` note; `private` keeps it out of every bundle and export; `project` defaults to the server's working directory's |
| `forget_memory` | Delete the project's memory records, and digests of the account, by `ids` or a `pattern`; a dry run unless `dry_run` is false; not offered by the server's `/mcp` |
| `get_limits` | The context-window and usage-limit samples of Claude Code's status line and of Codex's session files (`LimitsSampled` events): used percentage and window size, the five-hour and seven-day limits with their reset times, model and cost, newest first; scoped by `session_id`, `git_origin`, `project_path` or `since` |
| `get_activities` | The timeline of what the agent did, newest first: each line's activity kind, label and detail, the session's state changes (`state` entries: working, waiting, ended), consecutive repeats of one tool activity collapsed into an entry with a count; scoped by `session_id`, `git_origin`, `project_path`, `kinds` or `since`; built from the `activity-kind` enrichment and the `SessionStateChanged` events |
| `file_history` | Which sessions touched a file (regex over the path): per session the files, how often it read, edited or wrote them, the lines its edits added and removed, the spans they touched, first and last touch; built from the `file-tracker-v2` and `edit-diff-stats-v2` enrichments, with the neutral operations `read`, `list`, `write`, `edit`, `delete` and `move` (a Codex `apply_patch` counts each file it names; an edit counts with 0 lines until `edit-diff-stats-v2` has measured it; a server older than the client reports that it needs an upgrade) |
| `find_errors` | Transcript lines that reported an error (failed hook, API error record, failed tool result, error text), newest first, optionally of one type and scoped to a session, repository or project; built from the `error-flag` enrichment |
| `search_transcripts` | Search what was said in previous sessions (prompts, replies, tool calls and results) by words, best match first, with a snippet of each line: any word matches, `"quoted phrases"` must appear, `-words` are excluded; optionally scoped to a session, repository or project. Built from the `search-text` enrichment and, in MongoDB, its text index |
| `search_semantic` | Search prompts and replies by meaning rather than by words, best match first, in the shape of `search_transcripts`; offered only by a server built with an embedder (the `embedding` enrichment and `CluedOptions.Semantic`, as Clued Cloud does), not by `server run` or the local daemon |
| `usage` | Token usage and estimated cost (US dollars at list prices) by session, model or day, each message counted once, optionally scoped to a session, repository, project or range of days; built from the `usage` enrichment. The built-in prices are the ones on Anthropic's pricing page (Claude 5.x and 4.x, with each model's cache-read price and Claude Haiku 5.5's price for prompts over 100,000 tokens) and on OpenAI's, for the GPT models Codex 0.179 lists (GPT-6.x, 5.6 and 5.5, with their price for prompts over 272,000 tokens), the last one listed for Claude Haiku 3.5, and the ones on Google's for `gemini-4-carbon`, `gemini-4-neon`, `gemini-4-hydrogen` and `gemini-helium`; other models have no cost until `modelPrices` names them |
| `get_digest` | The stored retro digest of a day or a range (what `session digest` wrote), with its engine, model and cost; null when none |
| `read_transcript` | Transcript lines in order, paginated by offset and limit (default 200, max 500) |
| `get_lines` | Whole transcript lines by their seq numbers: search first (`search_transcripts`, `find_errors`), then fetch only the lines needed |
| `restore_session` | Rebuild the main JSONL, subagent files, tool-result blobs and file-history backups on this machine; for a Codex session [Codex's own files](codex.md#restore-a-session) |
| `export_session` | Write one session to a redacted Markdown, HTML or JSONL file and return its path; not offered by the server's `/mcp` |
| `forget_session` | Delete captured sessions (by id, project path or last seen before a day) with everything stored for them; not offered by the server's `/mcp` |
| `prime_context` | The context collector's `prime` report for a `cwd` (see [Context collector](context.md)); `no_store`, `no_docs` and `no_snapshot` mirror the CLI flags; not offered by the server's `/mcp` |
| `render_context` | Fill a [context template](context-templates.md) (the user's, a built-in one or the repository's) with freshly checked context and return its text; not offered by the server's `/mcp` |
| `list_context_templates` | The templates `render_context` fills: name, layer and description; not offered by the server's `/mcp` |

Results are cut to a token budget (`max_tokens`; about 4,000 tokens for
searches and lists, 8,000 for reads). A list that does not fit comes back
as `{"items", "truncated": true, "next"}`; pass `next` as `cursor` to
continue. An item too large for the budget alone is returned with its
longest strings clipped.

In remote mode, when the server indexes the project, the server also lists
the code tools `code_search`, `code_symbol`, `code_neighbors`,
`code_outline`, `code_context` and `code_impact` ([Code graph](code-graph.md)).

## Session commands

The same operations from the shell, via `mind-palace session` (or
`scripts/clued session`). Every command takes `--config` (default
`~/.claude/plugins/data/clued/config.json`) and, except `daemon` and `mcp`,
prints JSON.

| Command | Does |
|---|---|
| `session find [--project-path re] [--git-origin re] [--query re] [--title re] [--live-state s] [--hotness h] [--agent a] [--limit n]` | Find sessions, newest first |
| `session search-commands <pattern> [--session id] [--git-origin re] [--include-rejected] [--limit n]` | Search the Bash commands run in sessions |
| `session search <words…> [--session id] [--git-origin re] [--project re] [--limit n]` | Ranked search over the text of transcript lines (what `search_transcripts` does) |
| `session export [--session id]... [--project re] [--since day] [--format md\|html\|jsonl\|zip] [--out path] [--force] [--raw]` | Write sessions to Markdown, a self-contained HTML page, the agent's JSONL, or a zip of many (which `session import` reads back); redacted unless `--raw`; only what was stored under the current account id. Codex lines are written with their exact text; those without one are written as decoded and counted as `lines_without_original`. From a clued server the session is read in parts, so its size does not matter as long as each part comes within 5 minutes: a single line, the lines of one subagent, the blobs; a server from before `POST /hook-events/query` sends it as one answer, for which the command waits up to 5 minutes. The session is written as it is read, so a very large one does not fill the memory; the folder of `--out` needs room for about twice its size meanwhile |
| `session otel-export [--session id]... [--project re] [--since day]` | Send sessions to `otelEndpoint` as traces (older sessions, or after an outage; spans sent before are skipped) |
| `session import <file.jsonl\|export.zip>` | Read a Claude Code JSONL transcript or a zip export back into the store (a Codex session only from a zip: its JSONL is refused); a line too large to store is skipped and counted as `too_large`. Where the settings that apply store no content (`captureContent`), the lines and blobs are not stored: `content_left_out` counts them, and a line on stderr tells you to keep the file. A session that was ever in an excluded folder, by its record, a line of its transcript or of a subagent, a hook event in the zip, or what a hook named while it was captured here, is left out whole (what is stored of it stays), and so is one that a server holds for another account; both are counted as `left_out`. A JSONL has no subagent lines and no events, so there only its own lines and what a hook named count. A session of which that cannot be told is not imported. A session of a zip that cannot be imported is named in `failed` with the reason, the others are still imported, and the exit code is 10; when the database or the server does not answer, or refuses the login, the import stops, and `not_tried` counts what is left. Upgrade clued before you import a zip with Codex sessions: a release that does not know their exact text reports success, but loses that text and which agent the session is from |
| `session forget [--session id]... [--project re] [--before day] [--limit n]` | Delete captured sessions from the store (local MongoDB or the server) with everything stored for them; at least one criterion; `--limit` deletes the oldest n and reports `more` when others match |
| `session usage [--by session\|model\|day] [--session id] [--git-origin re] [--project re] [--since day] [--until day] [--limit n]` | Token usage and estimated cost (what `usage` does) |
| `session limits [--session id] [--git-origin re] [--project-path re] [--since t] [--limit n]` | The context and usage-limit samples (what `get_limits` does) |
| `session links [session] [--add ref [--kind k] [--title t]] [--remove ref]` | The tickets, pull requests and documents a session is linked to, and your changes to them (what `session_links` does); the session defaults to the current one |
| `session activities [--session id] [--git-origin re] [--project-path re] [--kind k]... [--since t] [--include-rejected] [--limit n]` | What the agent did, newest first, repeats collapsed (what `get_activities` does) |
| `session report [--day d \| --from d --to d] [--include kinds] [--format markdown\|json] [--project-path re] [--git-origin re]` | The activity report of a day or a range: one section per session, one `[HH:MM] <icon> <label>: <detail>` row per activity, sub-agents with what they returned, the size in tokens |
| `session digest [--day d \| --from d --to d] [--engine claude\|none] [--model m] [--force] [--show]` | The first-person retro of a day or a range, written by `claude -p` from the report and kept as a memory record of kind `digest` (`get_digest`, `search_memory`, the prime report's MEMORY section); `--engine none` prints the report and the prompt |
| `session search-memory [pattern] [--kind k] [--project key] [--include-private] [--session id] [--git-origin re] [--project-path re] [--limit n]` | Search memory records (what `search_memory` does) |
| `session memory run [--project p \| --cwd d \| --all] [--session id [--checkpoint]] [--engine e] [--model m] [--delay d] [--quiet]` | Bring memory up to date: session notes, then the day, recent and archive roll-ups (what the SessionEnd and PreCompact hooks start) |
| `session memory status [--project p \| --cwd d \| --all]` | Records per layer, engine runs today against the cap, cost this month, the engine |
| `session memory show [--kind k]... [--include-private] [--bundle [--compact]]` | List the project's records, or the bundle the prime report injects |
| `session memory edit` | Edit the project's records as Markdown in `$VISUAL`/`$EDITOR` |
| `session memory remember [--kind note\|handoff\|pinned] [--private] text…` | Write a note |
| `session memory forget [--id id]... [--pattern re] [--yes]` | Delete the project's records, and digests of the account (a dry run without `--yes`) |
| `session memory export [--all] [--out file]` / `session memory import file` | JSONL backup and restore of memory (private notes never exported) |
| `session context <session>` | Metadata, recent commands, first and last transcript lines |
| `session full <session>` | The session joined with its transcript, subagents, blobs and hook events |
| `session transcript <session> [--offset n] [--limit n]` | Read transcript lines |
| `session restore <session> [--project-path p] [--projects-dir d] [--codex-sessions-dir d]` | Rebuild the session's files for Claude Code; writes only under the projects and file-history directories. For a Codex session: [Codex's own files](codex.md#restore-a-session), only under `codexSessionsDir` or the folder given |
| `session backfill` | Load every Claude Code transcript under `projectsDir` into the store (idempotent); a session that was ever in an excluded folder, by its transcript or by what a hook named, is left out whole, also when it entered it later (what is stored of it stays), and so is one that a server holds for another account; both are counted as `left_out`. One of which that cannot be told, because a file cannot be read, is not stored in that run and counted as `untold`. A line too large to store is skipped and counted as `too_large`, and one that is not stored because the settings that apply store no content is counted in `content_left_out` |
| `session backfill --codex` | Load every Codex session under `codexSessionsDir` instead ([Import old sessions](codex.md#import-old-sessions)) |
| `session migrate agent-events [--requeue-skipped]` | One pass of the fill job: give the stored hook events their `agent_event` projection now; `--requeue-skipped` also requeues the events the Claude Code-only enrichers skipped |
| `session daemon [--addr host:port]` | Run the capture daemon (local mode only) |
| `session status` | How the daemon's capture of Codex sessions goes: sessions without hook events, and files that are not stored further with the reason |
| `session mcp [--mcp-tool-prefix p]` | Serve only the session tools over stdio |
| `session repo-settings [--cwd dir] [--refresh] [--allow \| --deny] [--accept]` | Remote mode: [what Clued Cloud sets for the repository](#settings-that-clued-cloud-gives-a-repository), what of it applies here and why not, with the notes and the guidance. Without a flag it changes nothing. `--refresh` asks the server first, `--allow` and `--deny` answer for a checkout whose project is not from its git origin, and `--accept` records that you were told of the values that let more out and of the folders that are captured again |
| `session whoami` | Remote mode: ask the server who the token is (name, account, projects, server version), and name the `project` the plan and story tools use in this folder; exit 2 when no server is configured, 10 when it is unreachable or rejects the token |

The remote-mode commands are described with the server: `session login` and
`session logout` under [Device login](server.md#device-login), `session
config-pull` under [Client setup](server.md#client-setup) and `session
code-sync` in [Code sync](code-sync.md). `session otlp-env` prints the
environment that points Claude Code's telemetry at the daemon's receiver and
`session otlp-trust [--check] [--remove]` puts its CA in the system's trust
store (see [below](#running-the-daemon-by-hand)).

## Native memory

clued keeps a memory of the project: notes, handoffs, a pinned note and the day, recent (a rolling seven days) and archive (monthly) roll-ups it writes itself. [memory.md](memory.md) describes the records, the engines and the `session memory` commands.

## Configuration

`~/.claude/plugins/data/clued/config.json` (written by `/clued-setup`):

```json
{
  "mongoUrl": "mongodb://localhost:27018",
  "dbName": "claude_sessions",
  "port": 8085,
  "projectsDir": "~/.claude/projects",
  "fileHistoryDir": "~/.claude/file-history",
  "disabledEnrichers": [],
  "enabledEnrichers": []
}
```

| Field | Default | Environment override | Description |
|---|---|---|---|
| `mongoUrl` | `mongodb://localhost:27018` | `CLUED_MONGO_URL` | MongoDB connection string (`/clued-setup` writes `27017` for a local install, `27018` for Docker) |
| `dbName` | `claude_sessions` | `CLUED_DB_NAME` | Database name |
| `port` | `8085` | `CLUED_PORT` | Daemon HTTP port (live events, health; capture data only on Windows) |
| `otlpPort` | `8087` | `CLUED_OTLP_PORT` | The daemon's HTTPS port on 127.0.0.1 for Claude Code's telemetry (OTLP), with a certificate of its own CA under `otlp-tls/` next to the config file |
| `socketPath` | `daemon.sock` next to the config file | `CLUED_SOCKET_PATH` | The daemon's Unix socket, where hooks and local commands send capture data; an absolute path or `~/…` (a relative one is ignored) in a folder of its own that only you can open (`chmod 700`; the daemon tightens only the default config folder and refuses any other wider folder, a `--config` file's included); ignored on Windows |
| `projectsDir` | `~/.claude/projects` | `CLUED_PROJECTS_DIR` | Where Claude Code keeps transcripts; the daemon only tails files under it |
| `fileHistoryDir` | `~/.claude/file-history` | `CLUED_FILE_HISTORY_DIR` | Claude Code's file-history backups |
| `disabledEnrichers` | `[]` | | Enricher names to skip |
| `enabledEnrichers` | `[]` | | Enricher names to switch on among those that ship disabled (`["privacy-redact"]`); `disabledEnrichers` wins when a name is in both |
| `claudeAppConfigPath` | the Claude desktop app's `config.json` | `CLUED_CLAUDE_APP_CONFIG_PATH` | Where the account id is read from |
| `walPath` | `events.wal` next to the config file | `CLUED_WAL_PATH` | Write-ahead log, where events wait while the daemon or the server cannot take them; an absolute path or `~/…` (a relative one is ignored, and on Windows so is `/c/…`: write `C:/…`) in a folder of yours that you can write to and not everyone can: clued makes lock files and event files beside the log, and without them no event can wait. Restart the daemon after changing it; events still in the old file are not moved |
| `devRepoPath` | | | Source checkout that `scripts/clued` builds and runs instead of an installed binary (plugin developers) |
| `serverUrl` | | `CLUED_SERVER_URL` | Switches to [remote mode](../README.md#remote-mode): the clued server everything is sent to; `mongoUrl` is then ignored |
| `serverToken` | | `CLUED_SERVER_TOKEN` | The bearer token the server minted; the file is written `0600` because of it |
| `serverKey` | | `CLUED_SERVER_KEY` | An environment key (`server token create --environment`, or the cloud's Linked clients page): with no `serverToken`, each client trades it for a short-lived token of its own, cached in `server-token.json` next to this file; meant for a Claude Code cloud environment's settings |
| `serverCaFile` | | `CLUED_SERVER_CA_FILE` | PEM bundle trusted in addition to the system roots (a private CA) |
| `serverInsecure` | `false` | `CLUED_SERVER_INSECURE` | Allow a plain `http://` server URL off loopback; never set it outside a network you trust |
| `redactAtCapture` | off; `/clued-setup` writes `true` | `CLUED_REDACT_AT_CAPTURE` | Mask API keys, AWS access key ids, JWTs, GitHub and Slack tokens, PEM private keys, the login in an address and `<private>…</private>` spans in everything captured before it is written or sent to the server, also right after a written escape such as `\n` and in the keys of an object. Of an address only the login is masked: `https://me:secret@host/a.git` becomes `https://[REDACTED:url-login]@host/a.git`. The user name of `ssh://git@host` stays. Write the special characters of a password as percent codes (`%5C` for a backslash): with some of them as they are, the login is not recognised ([which ones](../PROTOCOL.md#111-the-plugin-config-claudepluginsdatacluedconfigjson)). How tags that do not pair up are read: [Private spans](#private-spans). The name of a session's git branch is stored as it is; only the [link](#linked-artifacts) made from it obeys the rules |
| `redactPatterns` | `[]` | | More regular expressions to mask with `redactAtCapture` (e-mail addresses, internal host names), in texts, not in the keys of an object: [What a pattern sees](#what-a-pattern-sees) |
| `codexCapture` | `false` | `CLUED_CODEX_CAPTURE` | `true` stores the transcripts of Codex sessions too: the daemon in local mode (restart it after you change this), Codex's hooks in remote mode (see [clued in Codex](codex.md)). `/clued-setup` asks when Codex is installed |
| `codexSessionsDir` | `~/.codex/sessions` | `CLUED_CODEX_SESSIONS_DIR` | Where Codex keeps its session files (`$CODEX_HOME/sessions` when `CODEX_HOME` is set) |
| `excludePaths` | `[]` | | Globs over the session's directory (`["~/work/client-*"]`): sessions in or below a match are never stored, also through a symlink, and one that enters a match later is stored only up to there; restart the daemon after you change it |
| `captureContent` | `true` | `CLUED_CAPTURE_CONTENT` | `false` captures metadata only: no transcript lines or artifact files, hook events without prompts, tool inputs (file paths aside) or responses, no session titles or links. In remote mode the server sets it (`session config-pull`) when it keeps metadata only for the account |
| `captureLinks` | `true` | `CLUED_CAPTURE_LINKS` | `false` stops the detection of [linked artifacts](#linked-artifacts); you can still add them |
| `ticketProjects` | `[]` | `CLUED_TICKET_PROJECTS` | The projects whose bare keys count as tickets (`["ACME", "OPS"]`); empty: any key that is not a known other name such as `UTF-8` |
| `codeSync` | off | `CLUED_CODE_SYNC` | Remote mode only: `true` uploads the source of every git repository Claude Code works in to the server's code store; see [Code sync](code-sync.md) |
| `codeSyncMaxFileBytes` | `1048576` | `CLUED_CODE_SYNC_MAX_FILE_BYTES` | Files larger than this are sent as path and size only |
| `codeSyncExclude` | `[]` | | Globs relative to the repository root kept out of code sync (`["*.gen.go", "web/dist"]`) |
| `retentionDays` | `0` | | MongoDB deletes captured documents after this many days |
| `otelEndpoint` | (none) | `CLUED_OTEL_ENDPOINT` | An OTLP/HTTP collector (Grafana Alloy, Langfuse, Phoenix, an OpenTelemetry Collector) that receives each session as a trace when it ends: a span per prompt turn, tool use and subagent, with token usage, under the GenAI conventions |
| `otelHeaders` | `{}` | | Headers for the collector (`Authorization`); never logged |
| `modelPrices` | (none) | | Prices for the `usage` cost estimates by model id prefix, in US dollars per million tokens: `{"<model id prefix>": {"input": 3, "output": 15}}`, optionally with `cacheRead` (default 0.1× `input`), `cacheWrite` (default 1.25× `input`) and `longPrompt` (`{"input", "output", "cacheRead", "cacheWrite"}` for messages whose prompt is over `longPromptTokens`, default 100,000). They come before the built-in table, so they also correct it |
| `primeOnStart` | `true` | `CLUED_PRIME_ON_START` | Start every session (and every session after compaction) with the prime report as context; `false` leaves it to `/clued-prime` |
| `primeTemplate` | `prime` | `CLUED_PRIME_TEMPLATE` | The [context template](context-templates.md) that session start renders |
| `statusLine` | `false` | `CLUED_STATUS_LINE` | `true` makes `mind-palace hook status` Claude Code's status line (`register-hooks` writes it into `settings.json`, since a plugin cannot set one, and keeps running the status line configured before it after the sample); it posts the `LimitsSampled` events behind `get_limits`. `/clued-setup` asks |
| `peerGuard` | `true` | `CLUED_PEER_GUARD` | Warn an agent before it edits a file another live agent of the repository edited in the last 30 minutes (the `peer-guard` listener of `hook run`); `false`, or `CLUED_PEER_GUARD=off`, turns it off |
| `cloudContext` | `true` | `CLUED_CLOUD_CONTEXT` | `false`, or `CLUED_CLOUD_CONTEXT=off`, keeps the guidance and the notes that Clued Cloud holds for a repository out of your sessions |
| `memory.engine` | `extract` | `CLUED_MEMORY_ENGINE` | What writes the [memory](#native-memory) notes: `extract` (free), `claude` (your own `claude -p`), `hosted` (Clued Cloud Pro) or `off` |
| `memory.model` | `haiku` | | The model of the `claude` engine |
| `memory.maxRunsPerDay` | `20` | | Engine calls a UTC day before the work falls back to `extract` (`-1`: no cap) |
| `memory.minPrompts` | `2` | | Fewest prompts a session needs for a note |
| `memory.budgetTokens` | `1500` | `CLUED_MEMORY_BUDGET` | Token budget of the prime report's MEMORY bundle |
| `memory.exclude` | `[]` | | Project path globs (the `excludePaths` syntax) whose sessions get no memory; `CLUED_MEMORY=off` in a session's environment keeps that one session out |
| `planReview.reviewers` | `[]` | `CLUED_PLAN_REVIEW_REVIEWERS` | The reviewers preselected when a plan review by other models is offered (`["codex", "gemini"]`; the variable: `codex,gemini`); you always see and confirm the choice. The names are `codex`, `claude`, `antigravity`, `openai`, `gemini` and `anthropic` ([who receives what](plans-and-stories.md#who-receives-what)). No `planReview` setting can come from a repository's `mind-palace.config.yaml` or from a server through `session config-pull`, and none is sent to one |
| `planReview.models` | `{}` | `CLUED_PLAN_REVIEW_MODELS` | The model a reviewer uses instead of its default (`{"<reviewer>": "<model>"}`); the variable, `<reviewer>=<model>` pairs separated by commas, replaces the whole map |
| `planReview.timeoutSeconds` | (none) | `CLUED_PLAN_REVIEW_TIMEOUT_SECONDS` | Time limit of every reviewer, in seconds; unset, each has its own: 900 for `gemini`, 300 for the others |
| `planReview.keys` | `{}` | `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `GEMINI_API_KEY` | API keys by provider (`openai`, `anthropic`, `gemini`), stored by `mind-palace plan review-key set`; the provider's own variable wins over the stored key. Never printed or logged; the file is written `0600` |

`otelEndpoint` sends clued's own traces out. The other direction, Claude
Code's OpenTelemetry events (API requests with cost and tokens, API errors,
tool results), comes in at `/v1/logs` on the clued server or the local
daemon (over HTTPS on its `otlpPort`) and shows under `telemetry` in
`get_session_context`; see
[Claude Code telemetry](server.md#claude-code-telemetry).

A leading `~/` is expanded in every path. Unknown keys are ignored, so a
config file from the earlier Node implementation keeps working; its
`mcpPort` is no longer read (the session tools are served over stdio, not
SSE on port 8086).

`cloudContext: false` keeps the text that Clued Cloud holds for a repository
out of your sessions: its guidance, which an agent is to follow, and its
notes, which it reads as facts. It is on by default. `CLUED_CLOUD_CONTEXT`
overrides the file; it takes a boolean or `on`, `off`, `yes`, `no`. Sessions get
the guidance at their start, and the notes as the section `CLOUD NOTES` of the
[prime report](context.md#the-prime-report). The notice of a setting that
lets more leave this machine does not depend on this key, and neither do the settings.

Whether plans and stories name the session that wrote them is set per
repository, not here: see
[Session ids in documents](plans-and-stories.md#session-ids-in-documents).

### Settings that Clued Cloud gives a repository

On a machine that is linked to Clued Cloud, a workspace or a project can set these keys of
the configuration for its repositories:

| What | Keys |
|---|---|
| What is masked and left out | `redactAtCapture`, `redactPatterns`, `excludePaths` |
| What is captured and sent | `captureContent`, `captureLinks`, `codeSync`, `codeSyncMaxFileBytes`, `codeSyncExclude`, `ticketProjects` |
| How your sessions begin and run | `primeOnStart`, `primeTemplate`, `peerGuard`, `memory.budgetTokens` |

Nothing else of an answer is taken. The hooks fetch these settings, and commands and MCP servers
renew them in the background; a copy is kept beside the config file.

- **Order.** A value of the workspace wins over one of the project, and both win over the file on
  your machine. A `CLUED_*` variable wins over all of them. What a policy of a workspace enforces wins over the
  workspace's value, and never lets more leave your machine than your own configuration does.
- **Lists.** `excludePaths`, `redactPatterns` and `codeSyncExclude` are joined: a workspace and a
  project can only add to yours. A folder that you excluded stays excluded, whatever they set, and
  a folder that they exclude in one repository is excluded everywhere on your machine.
- **Stricter or looser.** A value that makes the capture stricter than your own settings applies at
  once. One that lets more leave this machine waits until you were told (below).
- **24 hours.** When the server has not answered for that long, only what protects still applies: the stricter
  values and the three lists. The rest, the notes and the guidance come back with its next answer.
- **Which checkouts.** The settings are for the project that the git origin names. In any other
  checkout nothing of them applies without your yes (below).

`session repo-settings` shows all of it for the repository you are in: each key with its value, yours, where it is
from, and why it does not apply when it does not; the texts; and the folders. It changes nothing unless you add a flag.
`session logout` removes the copies, your answers and the list of folders.

As long as your Clued Cloud does not serve such settings, your own apply alone.

**A value that lets more leave this machine** than your own (code sync on, redaction
off, content captured, a larger file size) is held back until clued has told you:

```
clued cloud changed what leaves this machine in this repository: codeSync on (project github.com/acme/shop, machine: off); redactAtCapture off (workspace "Acme", machine: on). CLUED_CODE_SYNC and CLUED_REDACT_AT_CAPTURE override it.
```

- Claude Code shows you this at a session start. Codex shows no message of a hook at a
  session start, so there it comes with your first prompt.
- clued cannot tell whether anybody reads the message. A session that nobody watches, for example
  `claude -p` or a scheduled run, counts as told: the values apply after it, and the folders that it named are captured again.
- The value applies from the next turn on, and in other sessions from their next hook on. The session start or
  the prompt that told you is still captured with your own value, the prompt as an event and as a line of the
  transcript, because every hook of that turn goes by your own value. So does what clued sends with them,
  such as an event that was waiting.
- A line of that turn can still go out with the new value in three cases: when the agent ends the turn without another
  hook, so that the first hook of the next turn or the end of the session sends the line; when the next hook of the turn
  comes more than ten minutes later; or when a hook of another Codex session sends the line first.
- You see it again when a value in it is new or changes, or comes from another source. Your agent
  gets the line at each session start. Nothing that Clued Cloud sets turns it off.
- To keep your own value, set the variable that the line names. It wins over the config file and
  over Clued Cloud:

| Setting | Lets more out when | Variable that overrides it |
|---|---|---|
| `redactAtCapture` | off | `CLUED_REDACT_AT_CAPTURE` |
| `captureContent` | on | `CLUED_CAPTURE_CONTENT` |
| `captureLinks` | on | `CLUED_CAPTURE_LINKS` |
| `codeSync` | on | `CLUED_CODE_SYNC` |
| `codeSyncMaxFileBytes` | larger | `CLUED_CODE_SYNC_MAX_FILE_BYTES` |

**A folder that is captured again.** When Clued Cloud no longer excludes a folder, it stays
excluded until a line of the same message has named it: `clued cloud no longer excludes
"/src/shop/fixtures" on this machine; …`. The session start that showed you the line, or the whole turn of the prompt that did,
sends nothing of the folder, but for the same three cases as for a value (above). From then on sessions in it are captured, also
those that were in it before; the import of older sessions that a start of Claude Code also begins
can send them too when it begins after the line was shown. A line names ten folders at most, the next one the others.
To keep a folder out, add it to your own `excludePaths` when you read the line: from the next hook on nothing more of it is captured,
and a session that was in it is not sent any further. What was sent in between stays on the server until you delete it there.

**A question about a checkout.** When the project of a folder is not from its git origin but from
a configuration file or the folder's name, nothing of the settings applies there until you
decide. When Clued Cloud has a setting, a note or a guidance for that project, a message names
the project, whose settings they are and the two commands, `session repo-settings --allow` and
`session repo-settings --deny`. The answer holds for the whole checkout, for that project and for the workspace or account that the settings are from;
when one of them changes, you are asked again. Until then `session repo-settings` shows what a yes would bring.
Claude Code shows the question at each session start until you answer, Codex with your first prompt of a session. Two
Codex sessions side by side in one repository ask again at each prompt until you answer, and each names the next ten folders that are captured again.

**An agent without hooks** shows you none of these messages. `session repo-settings --accept` stands in for them: it prints the values
that let more out and the folders that are captured again, and records that you were told. In a checkout that needs your yes and has none
it accepts the folders alone, and `not_accepted` says why the values wait and what to run. When it cannot print, nothing is recorded as accepted; with `--allow --accept` the yes
stands all the same, and the message says so ([other agents](other-agents.md#what-works-without-capture)).

**Guidance.** Your agent also gets the guidance that the admins of the workspace wrote for the repository, at each
session start and before the prime report; `cloudContext: false` keeps it out.

**Notes and the settings line.** The prime report has the notes that members of the workspace
and of the project wrote, as the section `CLOUD NOTES`; `cloudContext: false` keeps them out too.
Its section `CLUED` names every setting that Clued Cloud changed here, the stricter ones
too:

```
cloud settings: codeSync on (project, held back); peerGuard off (project)
```

`held back` is for a value that you are only now being told of. When the server could not be
reached, the line ends in when it last answered.

You may notice it in these ways. A hook that cannot tell a repository's settings now
keeps its data on this machine until a later hook can. Where waiting would not
help (git is not on the agent's `PATH`, git refuses the folder, or you may not write
in the config folder) the data goes out under the strictest settings that this machine
has of any repository. Where what this machine keeps of the settings is there and
cannot be read (a damaged copy, or a folder `repositories` beside the config file that
belongs to another user, as after a run as root), the data waits, since stricter
settings can be in there, and the line says what to do. For the folder that is to make
the files `repositories.lock` and `repositories.seq` beside it yours again and then the
folder, or to remove all three in that order, after which the settings are fetched again.
The order matters: with the folder first, a hook in between can send data under the
strictest settings known instead of waiting. And a command that stores or sends what sessions hold, such
as `session import`, fails with `nothing was stored or sent` and the reason. The
report at a session start says it in its section `CLUED`, as `capture: waiting, …` or
`capture: under the strictest settings this machine has, …`, with the reason.

When the server cannot be asked about a repository that this machine never got settings
for, your sessions there are captured under your own settings.
clued says so in the report, as `capture: under the machine's own settings, …`, and in
`hook.log`, and no longer once the server answered.

The reasons of the hooks are also in `~/.claude/plugins/data/clued/hook.log`, one line for a
session, with what ends the problem (an older kind of line, `catch-up: …` or
`WAL flush: …`, comes with each hook). `session repo-settings` says the same for one repository, in `capture` and `problem`.
It asks no server, so it can say that the capture `depends on the server (…)`; with `--refresh` it asks, and says what that settled, or
which file beside the config file cannot be written.

### What a pattern sees

A rule, built in or one of your `redactPatterns`, reads each string of a record
on its own, as the record holds it. Some strings of a Codex session are JSON
themselves, in which a quote is written `\"` and a line break `\n`: the arguments
of a call, the input of a custom tool and, from older versions, the output of a
command. When such a string is a JSON object, the rules read it as it is and also
the text that each string in it stands for. So `password\s*=\s*"[^"]+"` finds
`password = "…"` in a command of Codex as it does in one of Claude Code. Only the
match is masked, and the string stays valid JSON unless a pattern also matches
over the quote that ends one of its strings (`password.*`).

| Not found, unless the pattern matches the text as it is written there | Why |
|---|---|
| A text with a quote or a line break in a script for Codex's tool `exec` | A script is JavaScript, which clued does not decode |
| The same in JSON inside a shell command, or inside a string of the arguments | clued decodes only the arguments |
| The same in arguments that are not valid JSON (a private span that is not closed takes their end, but they are also read [with what it holds](#private-spans)) | They are read as one text |
| A match from one string of the arguments into the next | Each is a text of its own |
| `^` or `$` at the start or end of a string of the arguments that has no escape in it | Such a string is read only as part of the arguments |

### Private spans

With `redactAtCapture` on, `<private>…</private>` and all between the two tags
is stored as `[PRIVATE]`.

| The tags in a text | What is masked |
|---|---|
| A span inside another | From the first opening tag to the closing tag that pairs with it, under one mark |
| An opening tag that no closing tag pairs with | Everything from it to the end of the text |
| A closing tag with no opening tag before it | Nothing, unless it stands in a credential: the tag and what is before it are stored |
| `<private>`, closed only by a tag with escapes (below) | Everything from it to the end of the text |

A tag also counts when its signs are written as escapes, as in JSON or a
script that is held in a text: `\u003cprivate\u003e`.

| Sign | Is also read when written as |
|---|---|
| `<` | `\u003c`, `\u{3c}`, `\x3c`, `\74` or `\074` |
| `>` | `\u003e`, `\u{3e}`, `\x3e`, `\76` or `\076` |
| `/` of the closing tag | `\/`, `\u002f`, `\u{2f}`, `\x2f`, `\57` or `\057` |

Each sign can be written in its own way, with small or capital letters in its
number and with more than one backslash. The backslashes are masked with the
tag. The word `private` must be in plain small letters: `\u0070rivate` is no
tag, and neither are `&lt;private&gt;` and `%3Cprivate%3E`.

An opening tag also counts where a text only names it, with escapes too: the
rest of such a prompt, command output or file is masked. Close the span, or
write the tag in another way there, such as `< private >`.

A tag inside a credential does not uncover the rest of it. The rules, built in
and your `redactPatterns`, read a text with a tag in three ways: with `[PRIVATE]`
in the place of its spans, without the tags but with what they hold, and as it is.
What one of these finds is masked, and so is what a span holds:

| Text | Is stored as |
|---|---|
| `https://me:pa<private>ss@host and more</private> tail` | `https://[REDACTED:url-login][PRIVATE] tail`: a match and a span that overlap in part give both marks |
| `https://me:pa<private>ss</private>word@host/` | `https://[REDACTED:url-login]@host/`: a span within a match gets the mark of the rule |
| `https://<private>me:pass</private>@host/` | `https://[PRIVATE]@host/`: a match within a span gets the mark of the span |

In a patch or a diff such a match is masked line by line, so its lines stay.

[Code sync](code-sync.md) masks a file by the same rules.

A text is one string of what the agent records, such as a prompt, a command
or a tool's output. When a string leaves a span open, the span runs on, to its
closing tag or to the end, through:

| Where | What is masked |
|---|---|
| The lines of an edit that Claude Code records one by one (`structuredPatch`) | Each private line, in all changed parts of the file. The `+`, `-` or space before it stays: `+[PRIVATE]`. Removed and added lines are read apart, as the file was and as it is |
| A list of strings, such as the arguments of a command | Each later string of the list |
| The content blocks of one message or tool result | The `text` of each later block, and no other field |

A span does not run on anywhere else, so put both tags into the same string
there: from one field to another (the old and the new text of an edit), from a
block's `text` to a tool's input or output, or from one message to the next. An
edit inside a private part of a file is stored in clear when the opening tag
is not among the lines recorded with it.

Codex records what an edit did to a file as one string, a diff
(`unified_diff`). Its lines are read and masked as those of `structuredPatch`
are, the headers of its parts (`@@ -1,2 +1,3 @@`) stay, and a span ends with
the diff of its file. Codex also records the patch that the model wrote
(`*** Begin Patch`), as the input of the tool `apply_patch`, in the tool call
and in the hook events. It is read in the same way: removed and added lines
apart, and a span ends with the part of its file. The `***` lines stay, and
only a span inside the name of a file is masked there.

In its default mode Codex does not call `apply_patch` itself: the model writes a
script for the tool `exec`, and the script calls it. In such a script a private
span never ends. Everything from the first `<private>` to the end of the script
is stored as one `[PRIVATE]`, also what follows a closing tag, so the rest of
that script is not stored: neither the rest of the patch nor the commands after
it. What stands before the tag stays. The hook events and the diff of the same
edit are masked as above and keep the lines that are not private.

A patch or a diff in any other text is read as one plain text: a closing tag on
a removed line also ends the span for the lines added after it, and these are
stored in clear there. That is so for a patch inside a shell command
(`apply_patch <<'EOF'`) and for the output of `git diff`.

[Links](#linked-artifacts) are detected in the text without its private spans,
also where a span runs on as above, and also with `redactAtCapture` off.

## Running the daemon by hand

Either let the hook do what every session start does:

```bash
bash "${CLAUDE_PLUGIN_ROOT}/hooks/session-start"
```

or, when no daemon is running on the port (a second one fails to bind), run
it in the foreground to see its output:

```bash
"${CLAUDE_PLUGIN_ROOT}/scripts/clued" session daemon
```

The most common failure is MongoDB not being reachable at `mongoUrl`; check
with `nc -z <host> <port>`. The daemon's log is
`~/.claude/plugins/data/clued/daemon.log`.

The socket is checked before the daemon listens, and it refuses to start
(the reason is the log's last line, which `session-start` shows) when:

- the socket path is longer than a Unix socket allows (107 bytes on Linux,
  103 on macOS), which happens with a very long home directory: set
  `socketPath` in `config.json` (or `CLUED_SOCKET_PATH`) to a shorter path
  in a folder of its own, such as `~/.clued/daemon.sock`;
- the folder of a custom `socketPath`, or of a `--config` file, lets other
  users in (mode wider than `0700`): the daemon never changes a folder
  other than the default config folder (`~/.claude/plugins/data/clued`);
  `chmod 700` it, or remove `socketPath`;
- `daemon lock: …`: the folder's file system does not support `flock`
  (some network home folders; see below);
- `CLUED_WAL_PATH` is relative (it must be absolute), or the folder of the
  WAL (`walPath` or `CLUED_WAL_PATH`) can be written by every user;
- the path is a symlink, a file that is not a socket, or a socket or folder
  another user owns: remove it after checking what it is.

`clued daemon already running (another clued daemon holds …/daemon.lock)`
means a daemon of yours is running already (the lock is next to the socket
and next to the WAL, so one daemon runs per socket and per WAL; the message
names the running daemon's pid and socket). A daemon started while an old
one is still stopping, its socket gone, waits up to 15 seconds for the old
one's lock. A socket left by a daemon that died is replaced on the next
start. The daemon writes its pid in `daemon.pid` next to its lock;
`session-start` (after a plugin update), Codex's session start (the same
rules, see [plugin.md](plugin.md#hooks-served-by-the-binary)) and
`uninstall` stop the daemon by that pid, after checking it is your
`mind-palace session daemon`, never by name.

**Home folder on NFS or SMB.** The lock is a `flock`. With a home shared
between hosts, one host's daemon holds it and the other hosts' hooks write
the WAL for that daemon to replay, when the file system carries the lock
across hosts; when it does not, two daemons can share the WAL; and where
`flock` is not supported at all (some network file systems, macOS network
homes among them) the daemon refuses to start with `daemon lock: …`. Give
each host local paths: `socketPath` in a `chmod 700` folder on a local
disk (on Linux, `/run/user/<uid>`), and an absolute `walPath` in a folder
of yours on a local disk (not `/run/user/<uid>`, which is cleared at
logout). The hosts share `config.json` too: where one path is not local on
each of them, set `CLUED_SOCKET_PATH` and `CLUED_WAL_PATH` in the
environment Claude Code starts with instead.

When another process holds the daemon's port, capture goes on over the
socket; `scripts/clued context daemon-status` then says `port 8085
unavailable, held by another process`, and the editors' live events are
off until it lets go: the daemon tries the port again every 30 seconds and
takes it once it is free (`daemon-status` then says `port 8085` again).
Check who holds it with `lsof -iTCP:8085 -sTCP:LISTEN`.

**Claude Code's telemetry goes over HTTPS.** Claude Code cannot use the
daemon's socket for its OpenTelemetry export, so the daemon receives it on
its own port, `https://127.0.0.1:8087` (`otlpPort`), with a certificate
signed by a CA of yours that it keeps in
`~/.claude/plugins/data/clued/otlp-tls/` (a `0700` folder, keys `0600`,
renewed before they expire). `/clued-setup` (or
`hooks/otlp-settings --on`) writes the settings and puts that CA in your
system's trust store (`scripts/clued session otlp-trust`: the login
keychain on macOS, the system store on Linux, the user Root store on
Windows), which is where Claude Code's exporter looks for it. The CA is
name-constrained to `localhost`, `127.0.0.1` and `::1`, so it vouches for
nothing else, and another user who binds the port while the daemon is down
cannot complete the handshake and receives nothing. `daemon-status` ends with `OTLP https://127.0.0.1:8087` when the
receiver runs; otherwise:

- `OTLP port 8087 unavailable, held by another process`: the telemetry is
  off (that process cannot read it) until the port is free; the daemon
  tries again every 30 seconds. Check with `lsof -iTCP:8087 -sTCP:LISTEN`.
- `OTLP off`: the certificate could not be made; the daemon log says why
  (a symlink, a file of another user's, or a folder it cannot write).
  Remove `otlp-tls/` after checking what is there, and restart the daemon.
- A settings line `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:8085` (from
  older docs; also `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=…:8085/v1/logs`) is
  moved to HTTPS at the next session start: that key alone changes (a logs
  endpoint keeps `/v1/logs`) and the CA variable is added; your other
  telemetry settings stay as they are. `--keep` moves a stale endpoint to
  the daemon's HTTPS port; it never removes it, even with
  `CLAUDE_CODE_ENABLE_TELEMETRY` off or unset (a terminal's shell may turn
  it on). In remote mode, or when the certificate cannot be made, it moves
  without the CA variables, so the export fails rather than going in plain
  HTTP to OTel's default `localhost:4318`. The daemon's plain port answers such an export with `403` and
  logs `refused an OTLP export over plain HTTP`. One set in your shell or a
  project's settings is not edited: remove it there, since it reaches
  whoever holds port 8085 while the daemon is down.
- With a collector of your own in `OTEL_EXPORTER_OTLP_ENDPOINT`,
  `otlp-settings --on` leaves it and sends only the logs to the daemon
  (`OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`); a logs endpoint of your own is never
  replaced (`--on` says so and changes nothing). `--off` puts back what
  `--on` replaced, as recorded in
  `~/.claude/plugins/data/clued/otlp-settings.json`. After `--off` (and
  uninstall), an `otlp` exporter that is left without an endpoint once
  clued's endpoint is removed is turned off.
- On Linux the system store needs root: without passwordless `sudo`,
  `otlp-settings --on` prints the two commands to run. Until the CA is
  trusted the export fails its handshake and nothing is sent; the session
  start notice says so. `NODE_EXTRA_CA_CERTS` in `settings.json` does not
  work for this (Claude Code reads it too late for its exporter), so clued
  no longer writes it and removes the one clued 1.2.37 wrote; a proxy's CA
  file you set is left alone. Set `CLUED_OTLP_TRUST=off` if you trust the
  CA another way (a `NODE_EXTRA_CA_CERTS` file in the environment Claude
  Code starts with that holds it also counts).
- On Windows the CA key is protected only by your profile folder's
  permissions: there are no file modes or owners to check.

## Live events

Every change the clued server, the capture daemon or `mind-palace serve`
makes to sessions, plans, stories, code and the code graph is also published
as a CloudEvents 1.0 event on a WebSocket (`/ws`, subprotocol
`clued.events.v1`) or Server-Sent Events (`GET /api/v1/events`), with resume,
per-topic subscriptions and tickets for browsers. `mind-palace events tail
[--daemon]` prints the stream. The contract is in [PROTOCOL.md section
7.15](../PROTOCOL.md#715-events) and the AsyncAPI document
[`docs/events/asyncapi.yaml`](events/asyncapi.yaml); `mind-palace events
conformance` checks a server against it.
