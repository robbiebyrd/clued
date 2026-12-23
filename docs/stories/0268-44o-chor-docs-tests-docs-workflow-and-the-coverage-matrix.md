---
id: 0268-44o
title: Docs tests, docs workflow and the coverage matrix
purpose: A dead link, an oversized AGENTS.md or a tool missing from the agent guide fails a test that CI runs on Markdown-only changes.
type: chor
status: complete
priority: "2"
effort: M
created: "2026-12-23T03:31:35.623Z"
updated: "2026-12-23T04:28:08.955Z"
started: "2026-12-23T03:59:09.375Z"
completed: "2026-12-23T04:22:20.990Z"
tags:
  - docs
  - agents
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
links:
  repo:
    remote: https://github.com/robbiebyrd/clued
    local: ~/clued
    pull_request: https://github.com/robbiebyrd/clued/pull/102
  plans:
    - ["0040-q5c", "included", ["1.1", "1.2", "1.3"]]
progress:
  "1":
    status: pending
  "2":
    status: pending
  "3":
    status: pending
sessions:
  - 7d27cf17-fb92-477e-b060-e69bfbeb42bb
---

# Docs tests, docs workflow and the coverage matrix

## Problem Statement

Nothing checks the repository's Markdown: a moved page leaves dead links, and the main workflow ignores Markdown by design (story 0235-03j), so even a test would not run on a docs-only pull request. The restructuring in plan 0040-q5c moves a dozen pages and needs both the check and a list of what must be documented where (the coverage matrix) before anything moves.

**Impact:** Without the test, the move in phases 2 and 3 cannot be proven whole; without the matrix, completeness is a feeling.

## Steps

### 1: docs_test.go: the link checker

Plan 0040-q5c section 1.1: `TestDocsLinksResolve` and `TestHeadingSlugs` in `mind-palace/plugin/docs_test.go`, with the helpers `markdownFiles`, `headingSlugs`, `markdownLinks`, `sessionToolNames`; fix any dead link the test reports on the current tree.

### 2: .github/workflows/docs.yml

Plan section 1.2: one job that runs `go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'` on pull requests and pushes to main touching `**.md`, `.claude/**` or `docs/**`.

### 3: The coverage matrix

Plan section 1.3: every PROTOCOL.md heading, CLI command, MCP tool, skill, hook event and config key with its human page and agent page or a GAP note, appended to this story's work log.

## Acceptance Criteria

- [x] VERIFY: cd mind-palace && go test ./plugin/ -run 'TestDocs|TestHeadingSlugs'
- [x] VERIFY: test -f .github/workflows/docs.yml && grep -q "TestDocs" .github/workflows/docs.yml
- [x] [MANUAL] The work log holds the coverage matrix, one line per row, every GAP line naming a page

## Work Log

### 2026-12-23T03:51:41.309Z - Coverage matrix (plan 0040-q5c 1.3), format `row | human page#anchor | agent page#anchor or -`, GAP marks a missing home; one entry per block follows. PROTOCOL.md: 1 Conventions (1.1 envelope, 1.2 error kinds, 1.3 modes) | PROTOCOL.md only, modes also README.md#remote-mode | - ; 2.1 to 2.5 hooks (registrations, event-relay, session-start, check-setup, remove-remember-listener, uninstall) | docs/plugin.md#where-the-hooks-are-registered and #what-the-plugin-installs | docs/agents/working-on-clued.md#hooks ; 2.6 hooks the binary serves (write-guard, peer-guard, stop-guard, status-review, prime, capture, context-warm) | docs/plugin.md#hooks-served-by-the-binary | working-on-clued.md#hooks, using-clued.md#peers and #do-not ; 3 shim | docs/plugin.md#how-scriptsclued-finds-the-binary | AGENTS.md#map ; 4.1 to 4.3 daemon | docs/session-capture.md#daemon, #running-the-daemon-by-hand | - ; 4.4 catch-up | README.md#remote-mode | - ; 4.4.1 code sync | docs/code-sync.md#code-sync | - ; 4.5 to 4.7 model, live state, metadata | docs/session-capture.md#data-model | using-clued.md (find_sessions row) ; 4.8 context cache | docs/context.md | - ; 5 memory events | docs/memory.md | using-clued.md#memory ; 5.1 limits | docs/session-capture.md#configuration (statusLine), #mcp-tools-clued-server (get_limits) | using-clued.md ; 5.2 digests | docs/session-capture.md#session-commands | using-clued.md (get_digest) ; 6.1 session tools | docs/session-capture.md#mcp-tools-clued-server | using-clued.md#which-tool-for-which-question ; 6.1.1 to 6.1.6 enrichments | docs/session-capture.md#enrichers | - ; 6.1.7 code tools | docs/code-graph.md | using-clued.md ; 6.2 plan and story tools | docs/plans-and-stories.md | using-clued.md#plans-and-stories ; 6.3 operations (ops, call) | GAP: a paragraph in docs/plans-and-stories.md (mind-palace/README.md#operations today) | - ; 7.1 to 7.9 and 7.11 server | docs/server.md | - ; 7.10 telemetry /v1/logs | docs/plugin.md#where-the-hooks-are-registered, docs/session-capture.md#configuration (otlpPort) | - ; 7.12 code transport | docs/code-sync.md | - ; 7.13 GitHub webhook | docs/github-app.md | - ; 7.14 code graph reads | docs/code-graph.md | - ; 7.15 events | docs/session-capture.md#live-events, docs/events/asyncapi.yaml | - ; 8 remote client | README.md#remote-mode, docs/server.md#client-setup | - ; 9 command line | docs/session-capture.md#session-commands, docs/plans-and-stories.md, docs/development.md, mind-palace/README.md | using-clued.md ; 10 document model | docs/plans-and-stories.md | using-clued.md#plans-and-stories ; 11.1 plugin config | docs/session-capture.md#configuration | working-on-clued.md#configuration-and-secrets ; 11.2 mind-palace.config.yaml | docs/plans-and-stories.md, mind-palace/README.md#configuration | working-on-clued.md#configuration-and-secrets

### 2026-12-23T03:51:47.189Z - Matrix, CLI groups (mind-palace --help: call completion config context events hook mcp ops plan review schema serve server session stores story sync): plan, story and subcommands | docs/plans-and-stories.md | using-clued.md#plans-and-stories ; session activities backfill daemon digest export find forget full import limits report restore search search-commands search-memory transcript usage | docs/session-capture.md#session-commands | - ; session memory (edit export forget import remember run show status) | docs/memory.md | using-clued.md#memory ; session code-sync | docs/code-sync.md | - ; session context | docs/context.md | - ; session login logout whoami config-pull | README.md#remote-mode, docs/server.md#client-setup | - ; session otlp-env otlp-trust otel-export | docs/plugin.md#where-the-hooks-are-registered, docs/session-capture.md#configuration (otelEndpoint) | - ; session mcp | docs/session-capture.md#mcp-tools-clued-server, docs/other-agents.md | - ; session migrate agent-events | GAP: one sentence in docs/session-capture.md#session-commands | - ; server run init trust, token (create grant list revoke), device (approve deny list), graph (rebuild status) | docs/server.md, graph also docs/code-graph.md | - ; hook run generate install check uninstall status | docs/plugin.md#hooks-served-by-the-binary | working-on-clued.md#hooks, AGENTS.md#rules ; context (prime render refresh templates session data, probe commands) | docs/context.md, docs/context-templates.md | - ; events tail conformance | docs/session-capture.md#live-events | - ; mcp serve ops call schema config stores sync review completion | mind-palace/README.md (Entrypoints, Operations) | -

### 2026-12-23T03:51:52.562Z - Matrix, session MCP tools (29, session/sessionmcp; mode any / local only / needs an embedder / remote with a code graph): find_sessions get_session_context get_full_session read_transcript get_lines search_transcripts search_commands file_history find_errors get_activities get_digest usage get_limits (any) | docs/session-capture.md#mcp-tools-clued-server | using-clued.md#which-tool-for-which-question ; search_memory remember (any) | docs/memory.md | using-clued.md#memory ; forget_memory forget_session restore_session export_session prime_context render_context list_context_templates (local only) | docs/session-capture.md#mcp-tools-clued-server, prime and render also docs/context.md | using-clued.md marked local ; search_semantic (needs an embedder) | docs/session-capture.md#enrichers | using-clued.md marked ; code_search code_symbol code_neighbors code_outline code_context code_impact (remote mode with a code graph) | docs/code-graph.md | using-clued.md marked. mind-palace MCP tools plan_* story_* sync getConfig watch | docs/plans-and-stories.md | using-clued.md#plans-and-stories. Skills clued-setup clued-uninstall (user-invoked) clued-prime clued-remember clued-context plan-storage | README.md#install (setup), docs/plugin.md#what-the-plugin-installs | using-clued.md#skills. Hooks (hooks/hooks.json: 29 events through event-relay; SessionStart also check-setup, session-start and hook run; PreToolUse, UserPromptSubmit, Stop also hook run) | docs/plugin.md#where-the-hooks-are-registered | working-on-clued.md#hooks

### 2026-12-23T03:52:02.090Z - Matrix, environment and config: plugin config overrides (CLUED_CAPTURE_CONTENT CODE_SYNC CODE_SYNC_MAX_FILE_BYTES CODEX_CAPTURE CODEX_SESSIONS_DIR DB_NAME DIR FILE_HISTORY_DIR MEMORY MEMORY_BUDGET MEMORY_ENGINE MONGO_URL NO_CAPTURE OTEL_ENDPOINT OTLP_PORT OTLP_TRUST PEER_GUARD PORT PRIME_ON_START PRIME_TEMPLATE PROJECTS_DIR REDACT_AT_CAPTURE SERVER_URL SERVER_TOKEN SERVER_CA_FILE SERVER_INSECURE SERVER_KEY SOCKET_PATH STATUS_LINE WAL_PATH CLAUDE_APP_CONFIG_PATH REMEMBER_ROOTS) | docs/session-capture.md#configuration | working-on-clued.md#configuration-and-secrets ; shim (CLUED_PLUGIN_VERSION RELEASE_URL CA) | docs/plugin.md#how-scriptsclued-finds-the-binary | - ; server (CLUED_SERVER_ADDR TLS_CERT TLS_KEY BEHIND_PROXY TOKENS CODE_STORE GRAPH DIR EVENTS_*, CLUED_PUBLIC_PORT) | docs/server.md | - ; eval, bench, verify (CLUED_EVAL*, CLUED_BENCH_*, CLUED_VERIFY_PRIME) | GAP: docs/development.md names scripts/eval-codesearch.sh, scripts/verify-prime.sh and the hook benchmark with their switches | - ; test-only (CLUED_FAKE_EVENTS, CLUED_TEST_*) | no page | - ; plugin config keys (budgetTokens captureContent claudeAppConfigPath codeSync codeSyncExclude codeSyncMaxFileBytes codexCapture codexSessionsDir dbName disabledEnrichers enabledEnrichers engine exclude excludePaths fileHistoryDir maxRunsPerDay memory minPrompts model modelPrices mongoUrl otelEndpoint otelHeaders otlpPort peerGuard port primeOnStart primeTemplate projectsDir redactAtCapture redactPatterns retentionDays serverCaFile serverInsecure serverKey serverToken serverUrl socketPath statusLine walPath) | docs/session-capture.md#configuration, memory.* keys docs/memory.md | working-on-clued.md#configuration-and-secrets ; repository config (mind-palace.config.yaml: storage plans stories types statuses workflow priorities efforts remote.project github.* codeSync server) | mind-palace/README.md#configuration, docs/plans-and-stories.md, github.* docs/github-app.md, codeSync docs/code-sync.md | -. Open GAPs: 3 (ops and call in docs/plans-and-stories.md; session migrate in docs/session-capture.md; eval, bench and verify-prime in docs/development.md).

### 2026-12-23T04:22:07.244Z - Coverage matrix closed (plan 0040-q5c 5.1 step 1). The three GAP lines of the 1.3 matrix now name sections that exist: 6.3 operations (ops, call) | docs/plans-and-stories.md, the paragraph starting "`mind-palace ops` lists every operation of every kind" (line 36) | - ; session migrate agent-events | docs/session-capture.md#session-commands, the row `session migrate agent-events [--requeue-skipped]` (line 181) plus the fill-job sentence at line 64 | - ; eval, bench, verify (CLUED_EVAL*, CLUED_BENCH_*, CLUED_VERIFY_PRIME) | docs/development.md#evaluation-and-benchmarks (line 87) | -. Every other row keeps the home the 1.3 entries assigned; the verification pass (story 0271-i33) checked each home page against the code. Struck rows: none. Test-only variables (CLUED_FAKE_EVENTS, CLUED_TEST_*) stay without a page on purpose: they are read by tests only. Open GAPs: 0.
