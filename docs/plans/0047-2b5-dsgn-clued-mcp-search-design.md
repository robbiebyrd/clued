---
id: 0047-2b5
title: clued MCP Search Server Design
type: dsgn
status: complete
priority: "3"
created: "2026-12-27T19:51:01.639Z"
updated: "2026-12-27T19:55:27.751Z"
completed: "2026-12-27T19:55:27.750Z"
tags:
  - historical
  - design
  - mcp
  - search
  - typescript
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
sessions:
  - 35de523a-31a2-4123-bef7-537c750f28a6
---

# clued MCP Search Server Design

## Summary

**Goal:** `clued` gains a persistent MCP server (`src/mcp.mjs`) that exposes session history search tools to Claude Code, so Claude Code can autonomously search past sessions by project, git origin and command history across machines.

**Problem:** Claude Code has no way to reach cross-machine context — for example, when resuming work on a repository that was last touched on a different computer — because the daemon only records sessions and offers no search.

**Approach:** A standalone MCP HTTP+SSE server runs alongside the existing daemon, is self-healed by the `session-start` hook, and exposes four tools (`find_sessions`, `get_session_context`, `search_commands`, `read_transcript`) that start with excerpts and summaries and allow drill-down to the full transcript, streamed progressively with MCP progress notifications.

---

# Part 1 — Design

## Current State

Converted on 2026-12-27 from the design document docs/superpowers/specs/2026-09-23-clued-mcp-search-design.md (written 2026-09-23). It describes the intent at the time; the current behaviour is documented in README.md and mind-palace/README.md.

`clued` gains a persistent MCP server (`src/mcp.mjs`) that exposes session history search tools to Claude Code. Claude Code discovers and autonomously calls these tools when it needs cross-machine context — for example, when resuming work on a repository that was last touched on a different computer.

The server uses the MCP HTTP+SSE transport, runs alongside the existing daemon, and is self-healed by the `session-start` hook.

## Decisions

- **The server is a standalone Node.js ESM process (`src/mcp.mjs`) that shares `loadConfig()` and `createClient()` with the daemon but runs independently — separate PID, separate MongoDB connection, separate port.** — Keep the existing daemon unchanged — recording and search are separate concerns.
- **Transport is MCP HTTP+SSE: `GET /sse` held open by the client with an `endpoint` event, `POST /message?sessionId=<id>` for JSON-RPC 2.0 messages answered with `202 Accepted` and the result pushed down the SSE channel, plus `GET /health`.** — It is the spec's standard persistent transport, and the `sessionId → SSE response` map lets the server route POST results back to the right client.
- **`git_origin` is the preferred cross-machine identifier for `find_sessions` and `search_commands`, and `sessions.git_origin` gets an index.** — The git remote URL is stable across machines, whereas `project_path` is machine-local; the index supports efficient `git_origin`-filtered queries.
- **Start with excerpts and summaries (`get_session_context` is the primary "excerpt first" tool); allow drill-down to the full transcript on demand with `read_transcript`.** — Enough to understand what was done without loading the full transcript.
- **`read_transcript` streams large reads progressively: when the caller passes `_meta.progressToken`, the server fetches lines in batches of 50 and sends a `notifications/progress` event per batch (numeric-only) before the final result.** — The client sees lines arriving before the full result is ready; without the token the server waits for all pages before sending the result.
- **`session-start` health-checks and self-heals the daemon and the MCP server independently before triggering backfill, preserving the existing fast-exit pattern.** — A failed MCP server does not prevent backfill from running, and when both services are already healthy each check is a single fast health-check that succeeds immediately.
- **Users register the server in `~/.claude/settings.json` under `mcpServers.clued` as `{ "type": "sse", "url": "http://127.0.0.1:8086/sse" }` via `clued-setup`; `mcpPort` defaults to `8086` and is overridable via `CLUED_MCP_PORT` or `config.json`.** — Claude Code discovers and autonomously calls the tools once the server is registered.

## Design

### Repository Changes

| Path | Status | Responsibility |
|---|---|---|
| `src/mcp.mjs` | Create | MCP HTTP+SSE server — tool registry, request routing, SSE lifecycle |
| `src/config.mjs` | Modify | Add `mcpPort: 8086`, `CLUED_MCP_PORT` env override |
| `src/mongo.mjs` | Modify | Add index on `sessions.git_origin` |
| `hooks/session-start` | Modify | Health-check + self-heal MCP server alongside daemon |
| `skills/clued-setup.md` | Modify | Add step to register `mcpServers.clued` in `~/.claude/settings.json` |
| `test/integration/mcp.test.mjs` | Create | Integration tests — real MongoDB, real HTTP |

### Section 1: Architecture

`src/mcp.mjs` is a standalone Node.js ESM process. It shares `loadConfig()` and `createClient()` with the daemon but runs independently — separate PID, separate MongoDB connection, separate port.

**Transport:** MCP HTTP+SSE — the spec's standard persistent transport. The protocol uses two channels:

- `GET /sse` — client holds this open. On connection, the server sends an SSE `endpoint` event carrying the POST URL for this session (e.g., `http://127.0.0.1:8086/message?sessionId=<uuid>`). All subsequent server→client messages (tool results, progress notifications, errors) are pushed down this channel.
- `POST /message?sessionId=<id>` — client sends JSON-RPC 2.0 messages here (tool calls, initialize, ping). Server responds with `202 Accepted` immediately, then pushes the actual result as an SSE `data:` event on the client's open GET channel, routed by `sessionId`.
- `GET /health` — returns 200 `ok` for liveness checks.

Each `GET /sse` connection gets a unique `sessionId` (UUID). The server maps `sessionId → SSE response` to route POST results back to the right client. When a client disconnects, its session is removed.

**Lifecycle:** `session-start` health-checks and self-heals both the daemon and the MCP server independently before triggering backfill — see Section 5 for the updated hook flow.

**Registration:** Users add the server to `~/.claude/settings.json` via `clued-setup`:
```json
"mcpServers": {
  "clued": { "type": "sse", "url": "http://127.0.0.1:8086/sse" }
}
```

**Config:** `mcpPort` defaults to `8086`. Overridable via `CLUED_MCP_PORT` env var or `mcpPort` in `config.json`.

### Section 2: MCP Tools

#### `find_sessions`

Finds sessions matching a project or repository. `git_origin` is the preferred cross-machine identifier — the git remote URL is stable across machines, whereas `project_path` is machine-local.

**Input:**
```json
{
  "project_path": "string (optional, regex, case-insensitive)",
  "git_origin":   "string (optional, regex, case-insensitive)",
  "query":        "string (optional, searches project_path + cwd)",
  "limit":        "number (optional, default 10)"
}
```

**Output:** Array of session objects (empty array if no matches):
```json
{
  "session_id":    "string",
  "project_path":  "string",
  "git_origin":    "string | null",
  "cwd":           "string",
  "started_at":    "ISO date",
  "last_seen":     "ISO date",
  "event_count":   "number"
}
```

---

#### `get_session_context`

Returns a summary of a session — enough to understand what was done without loading the full transcript. This is the primary "excerpt first" tool.

**Input:**
```json
{ "session_id": "string" }
```

**Output:**
```json
{
  "session":      "{ session_id, project_path, git_origin, cwd, started_at, last_seen }",
  "top_commands": "string[] (up to 10 distinct Bash commands, most recent first)",
  "first_lines":  "object[] (first 20 transcript lines)",
  "last_lines":   "object[] (last 20 transcript lines)"
}
```

Returns MCP error `"session not found"` if `session_id` is unknown.

---

#### `search_commands`

Searches Bash tool invocations across sessions. Useful for recalling a specific command or flag used in the past.

**Input:**
```json
{
  "pattern":    "string (regex, applied to tool_input.command)",
  "session_id": "string (optional, scope to one session)",
  "git_origin": "string (optional, regex — scope to all sessions for a repo)",
  "limit":      "number (optional, default 20)"
}
```

**Output:** Array of matches (empty array if no matches):
```json
{
  "session_id":   "string",
  "project_path": "string",
  "git_origin":   "string | null",
  "command":      "string",
  "created_at":   "ISO date"
}
```

`project_path` is included so results are human-readable when `git_origin` is null (i.e., sessions not inside a git repository).

---

#### `read_transcript`

Returns paginated transcript lines for a session. For large transcripts, the server sends MCP progress notifications (`notifications/progress`) as each page is fetched, so the client sees lines arriving before the full result is ready. The caller includes `_meta.progressToken` in the tool call to opt in to progress events; without it, the server waits for all pages before sending the result.

**Input:**
```json
{
  "session_id": "string",
  "offset":     "number (optional, default 0)",
  "limit":      "number (optional, default 200)"
}
```

To receive progress notifications, the client passes `_meta.progressToken` in the `params` of the `tools/call` JSON-RPC request (transport-level — not part of the tool's `arguments`):
```json
{
  "method": "tools/call",
  "params": {
    "name": "read_transcript",
    "arguments": { "session_id": "...", "offset": 0, "limit": 200 },
    "_meta": { "progressToken": "token-abc" }
  }
}
```

**Output:** Array of transcript line objects:
```json
{
  "seq":        "number",
  "line":       "object (parsed JSONL content)",
  "created_at": "ISO date"
}
```

Returns MCP error `"session not found"` if `session_id` is unknown.

**Progress notifications** (sent when `progressToken` is present): as each batch of 50 lines is fetched from MongoDB, the server sends a `notifications/progress` event with `{ progressToken, progress, total }` — where `progress` is the count of lines fetched so far and `total` is the estimated total (total transcript lines for the session). The final tool result contains all fetched lines.

### Section 3: Streaming

The MCP HTTP+SSE transport protocol:

1. Client opens `GET /sse`. Server sends an SSE `endpoint` event: `data: http://127.0.0.1:<mcpPort>/message?sessionId=<uuid>`.
2. Client sends JSON-RPC messages via `POST /message?sessionId=<uuid>`. Server responds `202 Accepted` immediately.
3. Server pushes the actual JSON-RPC response as an SSE `data:` event on the client's open GET channel, matched by `sessionId`.
4. Progress notifications (`notifications/progress`) follow the same channel — pushed as SSE `data:` events before the final result.

For `find_sessions`, `get_session_context`, and `search_commands`: single result event, no progress notifications.

For `read_transcript` when `_meta.progressToken` is present (passed in `params._meta` of the `tools/call` request): the server fetches lines in batches of 50 from MongoDB, sends a `notifications/progress` event per batch with `{ progressToken, progress, total }` (numeric-only — no line data in the notification), then sends the final tool result containing all fetched lines. If the client disconnects mid-stream, the MongoDB cursor is aborted and the session is cleaned up.

### Section 5: Configuration Changes

**`src/config.mjs`** gains one new field:

```json
{
  "mcpPort": 8086
}
```

Environment variable override: `CLUED_MCP_PORT`.

**`src/mongo.mjs`** gains one new index in `createClient()`:

```js
db.collection('sessions').createIndex({ git_origin: 1 }),
```

Added to the `Promise.allSettled` block alongside the existing indexes. Supports efficient `git_origin`-filtered queries in `find_sessions` and `search_commands`.

**`hooks/session-start`** updated flow — preserves the existing fast-exit pattern for both services:

1. Read `port` and `mcpPort` from config (via `jq` + env override, same pattern as current hook).
2. If daemon is NOT healthy: spawn daemon detached, poll up to 3s.
3. If MCP server is NOT healthy: spawn MCP server detached, poll up to 3s.
4. Trigger backfill detached.
5. Exit 0.

If both services are already healthy (the common case after first startup), steps 2 and 3 are each a single fast health-check that succeeds immediately, preserving the fast-exit behaviour. Each service is checked and healed independently — a failed MCP server does not prevent backfill from running.

**`skills/clued-setup.md`** gains a new step (after writing `config.json`, before verifying daemon):

> Register the MCP server in `~/.claude/settings.json` under `mcpServers`:
> ```json
> "clued": { "type": "sse", "url": "http://127.0.0.1:8086/sse" }
> ```
> Do not duplicate if it already exists.

### Error Handling

| Scenario | Behaviour |
|---|---|
| MongoDB unreachable at startup | Exit code 1, log to stderr; `session-start` logs warning, exits 0 |
| MongoDB drops during a tool call | Return MCP error with message; server stays alive |
| Tool returns no results | Return empty array — not an error |
| `get_session_context` / `read_transcript` with unknown `session_id` | Return MCP error: `"session not found"` |
| `read_transcript` client disconnects mid-stream | Abort MongoDB cursor, remove session mapping — no crash |
| `EADDRINUSE` on startup | Exit 0 — another instance won the race |
| Malformed tool call input | Return MCP error with validation message |

## Testing

`test/integration/mcp.test.mjs` — integration tests using a test port (`18086`) and a unique test DB (`clued_mcp_test_<timestamp>`). The test `before` hook spawns the MCP server process (same pattern as `daemon.test.mjs`), waits for `/health`, and creates a direct MongoDB client for seeding data and assertions.

**Tests:**
- `GET /health` returns 200
- `GET /sse` establishes SSE connection and receives `endpoint` event
- `find_sessions` returns sessions matching `git_origin` filter
- `find_sessions` returns sessions matching `project_path` filter
- `find_sessions` returns empty array when no sessions match
- `get_session_context` returns metadata + top commands + first/last lines
- `get_session_context` returns error for unknown `session_id`
- `search_commands` returns matching commands across sessions
- `search_commands` scoped by `git_origin` returns only matching sessions
- `search_commands` returns empty array when pattern matches nothing
- `read_transcript` returns paginated lines
- `read_transcript` with `progressToken` (in `params._meta`) sends at least one `notifications/progress` SSE event (with numeric `progress` and `total` fields, no line data) on the SSE channel before the final `tools/call` result event arrives
- `read_transcript` returns error for unknown `session_id`

## Scope

**In scope:**

- Let Claude Code autonomously search past sessions by project, git origin, and command history.
- Support the cross-machine continuity use case: same git remote → find relevant past sessions regardless of which machine ran them.
- Start with excerpts and summaries; allow drill-down to full transcript on demand.
- Stream large transcript reads progressively using MCP progress notifications.
- Keep the existing daemon unchanged — recording and search are separate concerns.

**Out of scope:**

- Full-text search across transcript content (MongoDB text indexes, semantic search) — regex on commands is sufficient for MVP.
- Authentication or access control on the MCP endpoint.
- Exposing the MCP server to non-localhost clients.
- Tool results cached between calls.
