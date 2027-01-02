package cli

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// A load counts what was stored. What the settings left out it counts apart and says.

// noContent is an answer for the shop that stores no content.
var noContent = map[string]string{"captureContent": "false"}

// inFolder is a session.json of aSession whose folder is dir.
func inFolder(id, dir string) [2]string {
	quoted, _ := json.Marshal(dir)
	return [2]string{id, strings.ReplaceAll(aSession(id, map[string]string{
		"transcript_lines": `{"seq":1,"line":{"type":"user","cwd":"/work"}}`,
	}), `"/work"`, string(quoted))}
}

// storedCounts is what the store has of the sessions, by list.
func storedCounts(t *testing.T, st session.Store, ids ...string) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for _, id := range ids {
		full, err := st.FullSession(context.Background(), testAccount, id)
		if errors.Is(err, session.ErrNotFound) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		for _, list := range []string{session.ListTranscript, session.ListSubagents, session.ListBlobs} {
			docs, _ := full[list].([]session.Doc)
			counts[list] += len(docs)
		}
	}
	return counts
}

// wantLeftOut checks the counts of a load, those of what it left out, and the line that says so.
func wantLeftOut(t *testing.T, got run, counts, leftOut map[string]int) {
	t.Helper()
	res := imported(t, got)
	check := func(where string, have map[string]any, want map[string]int) {
		for name, n := range want {
			if have[name] != float64(n) {
				t.Errorf("%s: %s = %v, want %d", where, name, have[name], n)
			}
		}
	}
	check("the result", res, counts)
	out, _ := res["content_left_out"].(map[string]any)
	if len(out) != 3 {
		t.Errorf("content_left_out = %v, want the three counts", res["content_left_out"])
	}
	check("content_left_out", out, leftOut)
	if strings.Count(got.stderr, "\n") != 1 || !strings.Contains(got.stderr, "captureContent") || !strings.Contains(got.stderr, "not on the server") || !strings.Contains(got.stderr, "Keep the ") {
		t.Errorf("stderr = %q, want one line on what was left out", got.stderr)
	}
}

func TestAnImportCountsOnlyWhatWasStored(t *testing.T) {
	all := []string{"in-repo", "outside"}
	for name, tc := range map[string]struct {
		own             map[string]any
		answer          map[string]string
		counts, leftOut map[string]int
	}{
		"a repository whose copy stores no content": {nil, noContent,
			map[string]int{"lines": 2, "subagent_lines": 1, "blobs": 1}, map[string]int{"lines": 2, "subagent_lines": 1, "blobs": 1}},
		"the machine's own configuration stores none": {map[string]any{"captureContent": false}, nil,
			map[string]int{"lines": 0, "subagent_lines": 0, "blobs": 0}, map[string]int{"lines": 4, "subagent_lines": 2, "blobs": 2}},
	} {
		t.Run(name, func(t *testing.T) {
			shop, outside := checkout(t, shopOrigin), t.TempDir()
			startIn(t, shop)
			r := newClaudeRelay(t, tc.own)
			keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, tc.answer), time.Now())
			got := runSessionConfig(t, r.configPath, "import", sessionsZip(t, inFolder("in-repo", shop), inFolder("outside", outside)))
			wantLeftOut(t, got, tc.counts, tc.leftOut)
			stored := storedCounts(t, r.backing, all...)
			if stored[session.ListTranscript] != tc.counts["lines"] || stored[session.ListSubagents] != tc.counts["subagent_lines"] || stored[session.ListBlobs] != tc.counts["blobs"] {
				t.Errorf("the server has %v, and the result says %v", stored, tc.counts)
			}
		})
	}
	t.Run("nothing is left out", func(t *testing.T) {
		shop := checkout(t, shopOrigin)
		startIn(t, shop)
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, nil), time.Now())
		got := runSessionConfig(t, r.configPath, "import", sessionsZip(t, inFolder("in-repo", shop)))
		const want = `{
  "ok": true,
  "result": {
    "blobs": 1,
    "hook_events": 1,
    "lines": 2,
    "sessions": [
      "in-repo"
    ],
    "subagent_lines": 1
  }
}
`
		if got.code != 0 || got.stdout != want || got.stderr != "" {
			t.Errorf("got %+v\nwant %s", got, want)
		}
	})
	t.Run("local mode", func(t *testing.T) {
		st := memsession.New()
		sessionEnv(t, st)
		config := writeIn(t, filepath.Join(t.TempDir(), "config.json"), `{"captureContent": false}`)
		got := runSessionConfig(t, config, "import", sessionsZip(t, inFolder("here", t.TempDir())))
		if res := imported(t, got); res["lines"] != 0.0 || !strings.Contains(got.stderr, "not in the store") {
			t.Errorf("got %+v, want no line counted and the line on stderr", got)
		}
	})
}

func TestABackfillCountsOnlyWhatWasStored(t *testing.T) {
	t.Run("Claude Code", func(t *testing.T) {
		shop, outside := checkout(t, shopOrigin), t.TempDir()
		startIn(t, shop)
		r := newClaudeRelay(t, nil)
		keep(t, appFor(r.configPath), shopSlug, repoAnswer(shopSlug, noContent), time.Now())
		transcript(t, r.projects, "s-shop", lineIn(shop, "one"), lineIn(shop, "two"))
		transcript(t, r.projects, "s-outside", lineIn(outside, "three"))
		transcript(t, r.projects, "s-both", lineIn(outside, "four"), lineIn(shop, "five"))
		wantLeftOut(t, runSessionConfig(t, r.configPath, "backfill"),
			map[string]int{"lines": 2, "left_out": 0}, map[string]int{"lines": 3, "subagent_lines": 0, "blobs": 0})
		if stored := storedCounts(t, r.backing, "s-shop", "s-outside", "s-both"); stored[session.ListTranscript] != 2 {
			t.Errorf("the server has %v", stored)
		}
	})
	t.Run("Codex", func(t *testing.T) {
		shop, outside := checkout(t, shopOrigin), t.TempDir()
		startIn(t, shop)
		c := newCodexRelay(t, nil)
		keep(t, appFor(c.configPath), shopSlug, repoAnswer(shopSlug, noContent), time.Now())
		in := func(id, dir string) string { return strings.ReplaceAll(rolloutMeta(id), "/work", dir) }
		c.write(codexFile, in(codexSession, shop)+codexSays("one"))
		c.write("rollout-2026-12-22T10-00-00-"+codexSubagent+".jsonl", in(codexSubagent, outside)+codexSays("two"))
		wantLeftOut(t, runSessionConfig(t, c.configPath, "backfill", "--codex"),
			map[string]int{"sessions": 2, "lines": 2, "subagent_lines": 0, "left_out": 0}, map[string]int{"lines": 2, "subagent_lines": 0, "blobs": 0})
		if c.stored(codexSession, "") != "" || c.stored(codexSubagent, "") == "" {
			t.Error("the server has lines of the repository, or none of the other folder")
		}
	})
}
