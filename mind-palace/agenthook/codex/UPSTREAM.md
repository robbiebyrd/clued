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
  payload's `token_usage` object); their trust labels follow the snake_case rule (`interrupt`,
  `pre_model_request`, `post_model_request`); no recording shows their state keys.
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

## Fixtures: recorded and assumed

`testdata/payloads/rec_*.json` are copies of real payloads recorded from
codex-cli 0.179.0 (`session/agents/codex/testdata/hooks/<scenario>/NN-<Event>.json`,
redacted there; stories 0208-8fw, 0209-tdt). Not hand-built, not code:
`rec_apply_patch_{pre,post}` (c-apply-patch 12, 14), `rec_pre_tool_use{,_mcp,_collab}`
(b-shell 05, i-env-mcp 05, d-subagent 04), `rec_post_tool_use` (b-shell 06),
`rec_{pre,post}_model_request` (a-plain 03, 04), `rec_session_start`,
`rec_user_prompt_submit`, `rec_stop`, `rec_session_end` (a-plain),
`rec_session_start_{resume,fork,compact}` (f-resume 01, g-fork 01, e-compact 10),
`rec_{pre,post}_compact` (e-compact 06, 09), `rec_subagent_{start,stop}` (d-subagent 08, 17),
`rec_interrupt` (h-interrupt 06), `rec_permission_request` (i-env-mcp 06).
`recorded_test.go` also decodes every recording of every scenario straight
from `session/agents/codex/testdata/hooks`.

Still assumed (`"_fixture": "assumed"`, kept for cases no recording has): the
`apply_patch_heredoc` and `apply_patch_malformed` shell/patch edge cases. The
five upstream payloads and `pre_tool_use` (argv `command`) stay as they are:
real Codex sends `Bash` with a string `command`, but the argv form is still
decoded.

## Original files

Clued's own code, not copied (no attribution header): `argv.go`, `entry.go`, `patch.go`;
tests are `codex_test.go`, `patch_test.go`, `argv_test.go` and `trust_test.go`.
