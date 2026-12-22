# Upstream

Adapted from github.com/speakeasy-api/agenthooks v0.7.7, Copyright (c) 2026
Speakeasy, MIT licence (`LICENSE.agenthooks`, verbatim from upstream).

## Files taken

| Here | Upstream |
|---|---|
| `codec.go` | `codec.go`, `codec_claudecode.go` |
| `tools.go` | `event.go` (`CanonicalToolFor`, `ParseMCPName`, `SynthesizeToolID`) |
| `capability.go` | `capability.go` (the Claude Code row of `capMatrix`) |
| `matcher.go` | `matcher.go` (`ToolMatcher`, `CompileMatcher` for Claude Code) |
| `testdata/payloads/` | `agenthookstest/fixtures/claude/*.json` (12 files, verbatim) |

## What changed

- Produces `agenthook` types (one `Event`, one `Response`) instead of
  upstream's typed events and decisions; `Encode` takes a merged `Response`.
- "No opinion" is empty output, not `{}`.
- `PermissionRequest` replies use Claude Code's `hookSpecificOutput.decision`
  (`behavior` allow or deny, `message` on deny); upstream answered like
  `PreToolUse`. Ask and context-only give no decision.
- Added kinds and mappings: `CwdChanged` (the event's `Session.CWD` is
  `new_cwd`), `WorktreeCreate`, `WorktreeRemove`, `StopFailure`,
  `PermissionDenied`.
- `Tool.Files` and `Tool.Command` are filled for Write, Edit, MultiEdit,
  NotebookEdit, Read, Glob and LS; `FileChanged` carries its path as one edit op.
- Dropped: detection, variants, Claude skill output backfill, `updatedInput`
  and replaced output, and every other provider.
- `ContextLimit` is 10000, unverified (plan 0037-krm 2.2 Step 1).
- The payload's `error` is read as any JSON value (`errorText`): a string as
  it is, null as none, anything else as its compact JSON text, so an odd
  value never fails the whole decode.

## Fixtures not recorded

These payloads are built from Claude Code's documented hook payload shapes and
carry `"_fixture": "assumed"`: `write_post`, `edit_post`, `multiedit_post`,
`notebookedit_post`, `read_post`, `glob_post`, `ls_post_no_id`, `cwd_changed`,
`file_changed`, `stop_failure`.

## Original files

Clued's own code, not copied (no attribution header): none; tests are
`claudecode_test.go`.
