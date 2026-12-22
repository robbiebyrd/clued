# Upstream

Adapted from github.com/speakeasy-api/agenthooks v0.7.7, Copyright (c) 2026
Speakeasy, MIT licence (`LICENSE.agenthooks`, verbatim from upstream).

## Files taken

| Here | Upstream |
|---|---|
| `codec.go` | `codec.go`, `codec_codex.go`, `event.go` (`CanonicalToolFor`, `ParseMCPName`, `SynthesizeToolID`) |
| `capability.go` | `capability.go` (the Codex row of `capMatrix`) |
| `trust.go` | `install/trust.go` (`DefinitionHash`, the event label table) |
| `testdata/payloads/{post_tool_use,pre_tool_use,session_start,stop,user_prompt_submit}.json` | `agenthookstest/fixtures/codex/*.json` (5 files, verbatim) |
| `trust_test.go` | the two vectors of `install/install_test.go` (`TestDefinitionHashCodexAlgorithm`) |

## What changed

- Produces `agenthook` types (one `Event`, one `Response`) instead of
  upstream's typed events and decisions; `Encode` takes a merged `Response`.
- "No opinion" is empty output, not `{}`.
- `PermissionRequest` replies use `hookSpecificOutput.decision` (`behavior`
  allow or deny, `message` on deny), not `permissionDecision`. Codex has no
  ask: `Lower` turns it into deny, and `Encode` writes any ask that still
  reaches it as deny. Context-only replies carry no decision key.
- Added events: `Interrupt` (`agent.interrupt`), `PreModelRequest`
  (`model.request`) and `PostModelRequest` (`model.response`, `Usage` from the
  payload's `usage` object); their trust labels are `interrupt`,
  `pre_model_request` and `post_model_request`.
- `Tool.Command` is the argv rendered by `CommandString` (a shell wrapper
  gives its script); `apply_patch` calls, and shell calls that run
  `apply_patch` (argv `["apply_patch", patch]` or a heredoc), fill
  `Tool.Files` from `ParsePatch`. Upstream has neither.
- Dropped: detection, variants, the `notify` transport, `updatedInput` and
  replaced output, and every other provider.
- `ContextLimit` is 10000, unverified (plan 0037-krm 2.2 Step 1).

- The apply_patch heredoc detector is clued's own, and so is the third
  vector of `TestDefinitionHashUpstreamVectors` (`interrupt`). The vectors
  re-hash the identity JSON rather than paste upstream's literal digests.

## Fixtures not recorded

These payloads are hand-built and carry `"_fixture": "assumed"`; stories
0208-8fw and 0209-tdt will record real ones: `interrupt`, `pre_model_request`,
`post_model_request`, `permission_request`, `apply_patch_pre`,
`apply_patch_heredoc`, `apply_patch_malformed`. The three extra events' labels
and field names are assumptions.

## Original files

Clued's own code, not copied (no attribution header): `argv.go`, `entry.go`, `patch.go`;
tests are `codex_test.go`, `patch_test.go`, `argv_test.go` and `trust_test.go`.
