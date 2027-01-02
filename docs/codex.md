# clued in Codex

This guide is for people who use Codex, with or without Claude Code beside
it. clued gives Codex:

- **Tools** to search past sessions, keep notes, and work with
  [plans and stories](plans-and-stories.md), Markdown files in your repository
  that say what is to be done.
- **A report** at the start of each session: the branch, open plans, the last
  session, and the project's notes.
- **Guards** that keep plan and story files valid, warn when another agent
  has just edited the same file, and make the agent go on when it stops early.
- **A record** of your Codex sessions that both Codex and Claude Code can
  search, and that can bring a lost session back for `codex resume`. This part is
  off until you turn it on.

It was checked with codex-cli 0.179.0 on Linux. It is built for macOS too. On
Windows the hooks of step 3 do not work.

## Before you start

You need Codex, `curl`, and a MongoDB that this machine can reach. MongoDB is the
database that holds the sessions and notes. Plans and stories work without it.
It must be version 4.4 or later. If you have none and use Docker, this starts one
that only this machine can reach:

```bash
docker run -d --name clued-mongodb --restart unless-stopped \
  -p 127.0.0.1:27017:27017 -v clued-mongodb:/data/db mongo:7
```

A clued server can take the place of MongoDB. In step 2 write
[`serverUrl` and `serverToken`](other-agents.md#pointing-the-servers-at-a-store)
in place of `mongoUrl`. No daemon runs then. The hooks of step 3 send everything,
Codex's transcripts too, so without them no session is recorded as you work. Where a
step is different with a server, it says so.

If you use Claude Code too, run `/clued-setup` there first. It writes the config
file (step 2). When it finds Codex, it asks whether to install the hooks (step 3),
to turn the record on (step 4) and to import old sessions. What is left for you
is step 1, the [look in `/hooks`](#look-once-in-hooks) and step 5.

## 1. Install the plugin

```bash
codex plugin marketplace add robbiebyrd/clued
codex plugin add clued@clued
```

The plugin brings clued's skills and two MCP servers. An MCP server is a small
program that gives an agent tools: `clued` has the tools for sessions and
notes, `mind-palace` those for plans and stories. The program itself is downloaded
the first time it is needed.

Start Codex in a repository and type `/mcp`. Both servers must be listed as
connected. If one is not, see [When something is wrong](#when-something-is-wrong).

You can also install the program yourself and name the servers in Codex's
`config.toml`: see [Codex](other-agents.md#codex) in the page on other agents.
Use one way or the other, not both. The hooks in step 3 need the plugin, or a
checkout of the clued repository.

## 2. Write the config file

Skip this step if `/clued-setup` has written the file. clued reads the same file
for Codex and for Claude Code, so it is in Claude Code's folder even when you
do not use Claude Code.

```bash
mkdir -p ~/.claude/plugins/data/clued
cat > ~/.claude/plugins/data/clued/config.json <<'JSON'
{
  "mongoUrl": "mongodb://localhost:27017",
  "redactAtCapture": true
}
JSON
chmod 600 ~/.claude/plugins/data/clued/config.json
```

Put the address of your MongoDB in `mongoUrl`. `redactAtCapture` masks API keys
and tokens before anything is stored, and it is off unless you write it. The
other settings are in [Configuration](session-capture.md#configuration).

## 3. Install the hooks

A hook is a command that Codex runs when something happens, such as the start of a
session or the use of a tool. The report, the guards and part of the record
need clued's hooks. The plugin does not install them, so do it once:

```bash
bash ~/.codex/plugins/cache/clued/clued/<version>/hooks/register-hooks --codex
```

`<version>` is the folder you find there. This adds 14 entries to
`~/.codex/hooks.json`, after your own, and marks them as trusted in
`~/.codex/config.toml`. When `CODEX_HOME` is set, both files, and the plugin's
folder, are there.

It worked when a line says `registered the Codex hooks as trusted in` and names the
file. A line before it can say that the program is downloaded. The line after it is
about Claude Code's settings. Ignore it, also when it says
`jq not found, skipping hook registration`. The command may create an empty
`~/.claude/settings.json`.

Your own hooks keep working, but `hooks.json` is written with new indentation
and order.

### Look once in `/hooks`

Codex runs a hook only when it trusts it. Restart Codex, type `/hooks` and look at
the entries that run `clued-hook`. Each must be active, with no review
asked for. If Codex asks for a review, read the entries and approve them there.

This look is the only proof. clued works out the trust mark the way Codex does,
so it cannot tell when Codex has begun to do it another way. Codex then skips
the hooks, and `codex exec` says nothing about it.

You need to look again, and may have to approve the entries, when:

- you changed one of clued's entries by hand;
- you put a hook of your own before clued's (run the command above again; that is
  usually enough);
- you installed the hooks again after a clued update changed them;
- you updated Codex.

An update of the plugin alone needs nothing. The entries run a small script,
`~/.claude/plugins/data/clued/bin/clued-hook`, that finds the current plugin. In
the first session after an update they may still do nothing.

## 4. Turn the record on

Skip this step if you chose the transcripts in `/clued-setup`.

Add `codexCapture` to the config file of step 2, with a comma after the line
before it:

```json
{
  "mongoUrl": "mongodb://localhost:27017",
  "redactAtCapture": true,
  "codexCapture": true
}
```

With a clued server, `serverUrl` and `serverToken` stand in place of `mongoUrl`, and
there is nothing to restart: each hook reads the file.

Without a server, a background program, the daemon, stores the sessions. It reads
the config file only when it starts. Stop it if it runs, now and after each later
change of the file:

```bash
kill "$(head -n1 ~/.claude/plugins/data/clued/daemon.pid)"
```

If this prints an error, no daemon runs. The next session you start in Codex or
Claude Code starts it again.

clued reads Codex's session files from `~/.codex/sessions`, or
`$CODEX_HOME/sessions`. Set `codexSessionsDir` in the config file if yours are
somewhere else. While `codexCapture` is off, neither the daemon nor a hook opens
anything in that folder.

This stores the sessions of the last day and those to come. For the older ones, see
[Import old sessions](#import-old-sessions).

## 5. Check that it works

The commands in this guide start with `mind-palace`. If you have only the plugin,
run this first in each new terminal, or put it in your shell's startup file:

```bash
alias mind-palace=~/.claude/plugins/data/clued/bin/clued-hook
```

If a command prints nothing, the plugin folder that this points to is gone: run the
command of step 3 again, from the current folder. The line `account ID unavailable`
means that the Claude desktop app is not used on this machine. On a machine of your
own you can ignore it.

Start a new Codex session, since an open one does not start the daemon. Send a
prompt, wait a minute, then run:

```bash
mind-palace session find --agent codex
mind-palace session status
mind-palace hook check --agent codex
```

The first lists your session. The second shows `"running": true`, and both of
its lists (`hooks_missing` and `stopped`) are empty. The third shows 14 entries
with the state `ok`.

With a clued server you need not wait: each hook sends what is new. The second
command always shows `"running": false` there. In its place, look at the end of
`~/.claude/plugins/data/clued/hook.log`, where a hook that could not send something
says why.

## What is recorded

The record has two sources, and you can have either without the other. With a
clued server the hooks send Codex's session files too, so there you need the hooks
for both.

| Source | What it gives |
|---|---|
| Codex's session files (`codexCapture`) | Prompts, replies, tool calls and their results, errors, subagents, tokens and cost, usage limits, search over all of that |
| The hooks | The commands and file changes for `search_commands` and `file_history`, whether the session is working, waiting or ended, and the start of the automatic notes. Each event is stored whole, with your prompt, the last reply of a turn or the output of a tool in it, also while `codexCapture` is off |

An automatic note, a summary of the session, needs both, and a session with at
least two prompts.

- Each line is kept as Codex wrote it, except for what `redactAtCapture` masks.
- A subagent's lines are stored with the session that started it.
- The daemon follows files that changed in the last 24 hours. An older session is
  stored, from its start, once you go on with it in Codex or
  [import it](#import-old-sessions).
- With a clued server, each hook sends for at most 3 seconds: first what is new in
  its own session, then in the other files that changed since the last hook, or in
  the last 24 hours for the first one. A long session, or many, takes several hooks.
  A single line that needs longer, such as a large picture on a slow connection, gets
  up to a minute in the background, after everything else.
  What Codex writes after its last hook is sent with the next one, of any session.

Not recorded:

- sessions in a folder that `excludePaths` names. A session that enters such a
  folder, itself, through a subagent or with a command that is started there, is not
  stored any further, its hook events included. One line in `daemon.log`, or with a
  clued server in `hook.log`, names the session. Not noticed is a folder that only
  - a file that Codex has compressed names, or a single line above 16 MB;
  - the text of a command or script names: `cd /private/x && cat notes` in another
    folder is recorded;
- files that Codex has compressed (`.jsonl.zst`);
- titles: a Codex session has none in clued.

`mind-palace session forget --session <id>` deletes a session from clued but not
Codex's own file. The session comes back when that file changes, when the daemon
starts again within 24 hours of the last change, and with the next import. To keep
it out, delete the file, or do this in order: add its folder to `excludePaths`, stop
the daemon as in step 4 (there is none with a clued server), then run
`session forget`.

## Import old sessions

To store the sessions from before you turned the record on, run this once:

```bash
mind-palace session backfill --codex
```

It reads every file in Codex's sessions folder. `codexCapture` can be off, and
the daemon can go on running. Old sessions keep their dates. You can run the
command again at any time, also after you stopped it: a line that is stored is not
stored twice.

An import has only what is in Codex's files. Nothing comes of what the hooks would
have sent (see [the table above](#what-is-recorded)), and old usage limits are not
stored.

The result counts the `files` and `sessions` found, and the `lines` and
`subagent_lines` this run stored.
These parts say what was left out:

| In the result | What it means |
|---|---|
| `stopped` | The files that are not stored, or not to their end, and the folders that cannot be read, each with a `reason`. [When something is wrong](#when-something-is-wrong) says what to do |
| `left_out` | Sessions in a folder that `excludePaths` names, or stored under another account |
| `compressed` | Files that Codex has compressed (`.jsonl.zst`). clued does not read them |
| `too_large` | Lines that are too large to store. The rest of the session is stored |
| `content_left_out` | Lines that are not stored, because the settings that apply store no content (`captureContent`). Keep Codex's files: these lines are nowhere else |
| `not_tried` | Files that were left when MongoDB or the clued server stopped answering. Run the command again |

The import also works with a clued server. When the server is too old to keep
Codex's transcripts, the command says so and sends nothing: update the server first.

Without `--codex` the command imports Claude Code's sessions, and none of Codex's.

## Restore a session

clued can write a stored session back to disk, when Codex's file is gone or
when you want it on another machine that uses the same store:

```bash
mind-palace session restore <session>
```

`<session>` is the id that `mind-palace session find --agent codex` shows. An agent
does the same with the tool `restore_session`. The result names the `files` and the
command that opens the session:

```json
"resume_command": "codex resume <session>"
```

clued writes the files of the session, those of its subagents, and those of the
sessions it was forked from when they are not there. They are what Codex wrote, byte
for byte, as far as it was stored. A file with `"unchanged": true` was there
already. `codexCapture` can be off. When it is on, nothing is stored twice, and what
you add to the session is stored after the rest.

To only look at the files, write them to another folder with
`--codex-sessions-dir <folder>`.

We have seen `codex resume` open a session whose file was gone and put back
unchanged. `scripts/verify-codex.sh` checks with the real Codex that
`codex exec resume` goes on with a restored session in a Codex folder that never
had it, also when the session is masked.

### A masked session

What `redactAtCapture` masked stays masked, because clued never stored it. The
result then has a `notice` that counts the lines with marks, such as
`[REDACTED:<rule>]`. Codex reads the marks as text. When you go on with
the restored session, or fork it, the result can be restored too.

### When it refuses

clued never replaces a file, and it writes all files or none. When it writes none,
the message says why:

| The message has | What to do |
|---|---|
| `session not found` | The id is wrong, or the session belongs to [another account](#several-machines-one-mongodb) |
| `is there already with other content` | Codex's file is still there, so you need no restore: run `codex resume <session>`. The stored text differs when it was masked or when the newest lines are not stored yet. To see it, use `--codex-sessions-dir` |
| `no rollout file of it is stored` | clued has only what the hooks sent. [Import](#import-old-sessions) on the machine that has Codex's file |
| `it was never captured, or it is a subagent of another session` | The session is a fork, and clued does not find what it was forked from. If that was a subagent, first restore the session that started the subagent, then the fork. If not, import on the machine that has the file |
| `masking changed the length of` | Codex finds the start of a fork by its place in the older file, and masking moved that place. The fork can be restored only where the older file is still as Codex wrote it |
| `it was too large for the store, or empty` | A line is missing, so the session cannot be restored. `mind-palace session export --session <session>` still writes a copy to read |
| `needs a server from release` | The clued server is too old to keep Codex's lines. Update it |

The other reasons are in [PROTOCOL.md](../PROTOCOL.md#9-the-command-line).

## Usage and limits

`usage` adds up tokens by session, model or day, for Codex and Claude Code
together. It does not count the tokens of subagents. The cost is an estimate
at OpenAI's list prices, not your bill. A model that clued has no price for is
listed as unpriced; add it with
[`modelPrices`](session-capture.md#configuration).

`get_limits` shows how full the context window is and how much of the five-hour
and seven-day limits is used. clued takes these numbers from the session files
while the daemon runs, so there are none for times when it did not. With a clued
server the hooks take them, from the lines they send. The
context figure is a little higher than Codex's own, because Codex first leaves
out 12,000 tokens. A separate limit that belongs to one model is not
kept.

## What differs from Claude Code

- The skills are not slash commands. Ask for one by name, such as `clued-prime`.
  `clued-setup` and `clued-uninstall` are written for Claude Code.
- A plan or story that you change from Codex does not note which session changed
  it.
- `file_history` counts lines but does not say which ones.
- Tool calls that were refused are marked, but not with who or what refused them.
- There is no status line and no telemetry from Codex.

[Using clued from an agent](agents/using-clued.md#in-codex) says it for each tool
and skill.

## Several machines, one MongoDB

Every clued that shares the database must know Codex's lines, so do it in this
order:

1. Update clued on every machine.
2. Start a new session on each, so that its daemon is replaced. With only Codex on
   a machine, start a second one after it: the hooks of the first may do nothing.
3. Only then set `codexCapture`, or import old sessions, on the first machine.

An older clued takes Codex's lines for Claude Code's, so what it works out from them
is wrong or missing. If you use a clued server, update the server before the
machines.

Without a server, each session belongs to the account of the Claude desktop app on
the machine that stored it, or to the account `unknown` where the app is not used.
A machine finds and restores only the sessions of its own account.

## What does not work yet

- **`session status` with a clued server.** It asks the daemon, and none runs there.
  The files that are not stored further are in `hook.log` only, and there is no list of
  sessions whose hooks do not run.

The Codex extension for editors has not been tried. We do not know whether its
sessions are recorded.

## When something is wrong

**`/mcp` does not show both servers as connected.** The program may not have been
downloaded. Run this, with the version folder you find there:

```bash
~/.codex/plugins/cache/clued/clued/<version>/scripts/clued --locate
```

It downloads the program if needed and prints its path, or says what went wrong.
After a failed download it waits ten minutes before it tries again. Once it prints
a path, restart Codex.

**For everything else, start with these two.** `mind-palace hook check --agent codex`
gives the state of each hook and what to do next. Problems of a hook are lines in
`~/.claude/plugins/data/clued/hook.log`; a hook of clued never stops Codex. The
daemon writes to `daemon.log` in the same folder.

| `hook check` says | What to do |
|---|---|
| `missing`, `outdated` or `untrusted` | Run the command of step 3 again. If `untrusted` stays, look in `/hooks` |
| `unreachable` | The script or the plugin it runs is gone. Run the command of step 3 again, from the plugin's current folder. With only the plugin you see no output at all instead of this word |
| `modified` | You changed the entry. Put it back, or remove it and run the command of step 3 |
| `foreign` | The entry runs clued, but clued has no record of it. Remove it, then run the command of step 3 |

**`session status` lists a session under `hooks_missing`.** The session goes on, but
clued has heard nothing from its hooks. Codex most likely does not trust them:
look in `/hooks`. A session that you started before you installed the hooks is
listed too; restart it.

**`session status` or an import lists a file under `stopped`.** clued stores nothing
more of that file and keeps what it has. With a clued server the same is one line in
`hook.log`: `the Codex rollout file … is not stored further`, with the reason. The
`reason` says why:

- `rewritten` or `shorter`: Codex wrote the file anew. Run
  `mind-palace session forget --session <id>`, which also deletes what the hooks sent
  for the session. The daemon then stores the whole file again within about ten
  minutes, if it follows the file. For an old session, or with a clued server, run the
  import again.
- `store-error` or `unreadable`: MongoDB, or the file or folder, cannot be reached.
  With `excludePaths` set, `unreadable` can also mean that a folder the session was in
  is on a share that does not answer.
  The daemon keeps trying. So do the hooks, every ten minutes for up to 30 days, also
  after the session has ended: once the file can be read again, the next hook of any
  session sends what is missing. An import does not: run it again. With
  `excludePaths` set, one file or folder that cannot be read also stops the sessions
  that it may belong to, since it could be in an excluded folder. Their hook events
  wait in `events.wal` until it can be read, and so do events that name a file while
  the whole sessions folder is away. `daemon.log` or `hook.log` names it.
- `changing`: the file changed while it was imported. Run the import again.
- The other reasons are in
  [PROTOCOL.md](../PROTOCOL.md#431-codex-rollout-files).

**`session status` still shows `"running": false` a minute after you started a
session.** With a clued server that is always so. Without one, the daemon could not
start, most often because it cannot reach MongoDB. `session find` then waits 30 seconds and ends with `server selection error`. Read
the end of `daemon.log`, check that MongoDB runs and that `mongoUrl` is right, then
start a new Codex session.

**A session is not in the list.** Check that `session status` shows
`"capture": true` and `"running": true`, that you restarted the daemon after you
changed the setting, and that `excludePaths` does not name the folder. With a clued
server, check instead that `hook check` shows the hooks as `ok`, and read the end of
`hook.log`. It says once that a server is too old to keep Codex's transcripts:
update the server, and the next hooks send what was left. `line … of the Codex rollout
file … could not be sent within 1m0s` means that the connection is too slow for one
long line. clued tries again every ten minutes, and what comes after that line waits. If older
sessions are gone too, the [account](#several-machines-one-mongodb) may have
changed, as when you begin to use the Claude desktop app.

**The report says `daemon: not running` at the first start.** The report is written
while the daemon starts. Ask `session status` a few seconds later.

**The plan tools say that no repository is known.** A plugin's servers do not
start in your repository, so Codex names it with each call. A Codex that does not do
this needs the servers in [`config.toml`](other-agents.md#codex) instead.

**Some of clued's tools are missing in Codex.** Codex hides tools without a word when all
plugins together have too many. Turn off a plugin that you do not need.

## Remove it

Remove the hooks first, while clued is still there:

```bash
mind-palace hook uninstall --agent codex
codex plugin remove clued@clued
codex plugin marketplace remove clued
```

The first command must print `"uninstalled": true` before you go on. If it prints
nothing, see [step 5](#5-check-that-it-works). An entry that you changed by hand
stays in `hooks.json`; delete it yourself.

The daemon, the config file and the stored sessions stay. If you use Claude Code,
`/clued-uninstall` removes them. If not, stop the daemon as in step 4 and delete
the folder `~/.claude/plugins/data/clued`. The sessions are in the MongoDB
database `claude_sessions`.
