---
id: 0235-8nh
title: Faster CI, and a shim download lock that holds
type: chor
status: complete
priority: "3"
created: "2026-12-21T16:32:25.276Z"
updated: "2026-12-21T16:32:33.225Z"
started: "2026-12-21T16:32:32.349Z"
completed: "2026-12-21T16:32:33.225Z"
tags:
  - ci
  - shim
milestone: ""
due_date: ""
planned_start: ""
planned_end: ""
order: 0
progress:
  "1":
    status: complete
  "2":
    status: complete
  "3":
    status: complete
sessions:
  - 398e2f1b-59a5-4cae-bfe7-7a5bab963ba4
---

# Faster CI, and a shim download lock that holds

## Problem Statement

The CI pipelines were slow: clued took about 9 minutes per push (one `go test -race ./...` job with MongoDB and FalkorDB, then the binaries, image and release in sequence) and clued-cloud about 19 (its image compiled the Go code under QEMU for arm64).

While the clued tests were being split into shards, `TestShimConcurrentHooksDownloadOnce` failed on GitHub's Ubuntu 26.04 runners. A trace showed two hooks running `mkdir .lock` within 50 µs, and `mkdir` told both of them it had made the folder, so every concurrent hook downloaded the release binary. Users on a system with that `mkdir` had the same race.

**Impact:** Slow feedback on every pull request and push to main, and on Ubuntu 26.04 each hook that fires at session start downloads the binary itself instead of waiting for one download.

## Steps

### 1: Shard the clued pipeline

`.github/workflows/mind-palace.yml`: a `lint` job (gofmt, vet, build, go-licenses) beside a `test` matrix of three shards (the plugin package alone with no services, and the other packages split in two by their position in `go list`); module and build caches per job through actions/cache, saved only on pushes to main; `release` needs lint, test, binaries and image. `.claude/CLAUDE.md` describes the jobs (clued PR #91).

### 2: Build clued-cloud's binaries on the runner

New `scripts/build-binaries.sh` cross-compiles `clued-cloud` per architecture with the version stamped and saves the third-party licences; the Dockerfile takes `BINARIES=dist` to copy them in instead of compiling; `ci.yml` runs lint, test and image side by side, keeps a from-source image build as a check, and the release pushes the image from runner-built binaries (clued-cloud PR #54).

### 3: Take the shim's download lock with O_EXCL

`scripts/clued` creates `.download.lock` with bash's noclobber (`set -C; : >"$lock"`) instead of `mkdir .lock`, so no outside command decides who holds it; the new name leaves a stale `.lock` of an older shim harmless. `TestShimConcurrentHooksDownloadOnceWhenMkdirNeverFails` runs the hooks with a `mkdir` that never reports an existing folder; PROTOCOL.md updated.

## Acceptance Criteria

- [x] [MANUAL] clued's pipeline on main runs lint, three test shards, the binaries and the image side by side, and releases
- [x] [MANUAL] clued-cloud's release builds the image from runner-built binaries and the deployed server reports the stamped version
- [x] VERIFY: `go test ./plugin/ -run TestShimConcurrentHooksDownloadOnce` passes, and the `mkdir`-never-fails variant fails against the old shim

## Files

- `.github/workflows/mind-palace.yml` - lint job, sharded test matrix, per-job caches
- `scripts/clued` - O_EXCL lock file `.download.lock`
- `mind-palace/plugin/shim_test.go` - stderr on failure, the mkdir-never-fails test
- `mind-palace/plugin/session_start_test.go` - waits on `.download.lock`
- `PROTOCOL.md` - the shim's lock file
- `.claude/CLAUDE.md` - the CI jobs

## QA

clued PR #91: all checks green; on main the first run took 6 minutes wall time (lint 2.0, test shards 2.9–3.8, binaries 1.2–1.6, image 1.1, release 1.9) and released v1.2.44. The mkdir-never-fails test failed 5 of 5 runs on the old shim and passed 20 of 20 on the new one; the plugin package passed with -race locally. clued-cloud PR #54: checks green; its first release on main (v0.2.29) is live and `/health` reports `v0.2.29`.

## Work Log

### 2026-12-21T16:32:30.807Z - Done in clued PR #91 (merged, released v1.2.44) and clued-cloud PR #54 (merged, released v0.2.29). clued's pipeline went from about 9 minutes to 6.
