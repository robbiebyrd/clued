package export_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest/remotetest"
)

// session.json is written piece by piece, and is what encoding/json makes of
// the whole: a release from before reads and compares it as its own.
func TestSessionJSONIsWrittenAsOneDocument(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		for name, n := range map[string]int{"full": 1203, "empty": 0} {
			for _, agent := range []string{"", session.AgentCodex} {
				id := name + agent
				seedWhole(t, st, id, agent, n, false)
				for _, raw := range []bool{true, false} {
					got := unzipped(t, run(t, st, export.Zip, raw, id).Path)["session.json"]
					var whole any
					must(t, json.Unmarshal([]byte(got), &whole))
					want, err := json.MarshalIndent(whole, "", "  ")
					must(t, err)
					if got != string(want) {
						t.Errorf("%s, raw %v: the text differs%s", id, raw, firstDifference(got, string(want)))
					}
				}
			}
		}
	})
}

// Each format asks the server only for what it writes.
func TestAFormatReadsOnlyWhatItWrites(t *testing.T) {
	st := memsession.New()
	seedWhole(t, st, "s1", session.AgentCodex, 20, false)
	srv := remotetest.New(t, st, account)
	for format, reads := range map[string]map[string]bool{
		export.Markdown: {"/transcript-lines/query": true},
		export.HTML:     {"/transcript-lines/query": true},
		export.JSONL:    {"/transcript-lines/query": true, "/transcript-lines/originals": true},
		export.Zip: {"/transcript-lines/query": true, "/transcript-lines/originals": true, "/subagents": true, "/subagent-lines/query": true,
			"/hook-events/query": true, "/blobs/query": true},
	} {
		run(t, srv.Store(0), format, false, "s1")
		requests := srv.Requests()
		for _, route := range []string{"/transcript-lines/query", "/transcript-lines/originals", "/subagents", "/subagent-lines/query", "/hook-events/query", "/blobs/query", "/full"} {
			asked := false
			for _, r := range requests {
				path, _, _ := strings.Cut(r.Route, "?")
				asked = asked || strings.HasSuffix(path, route)
			}
			if asked != reads[route] {
				t.Errorf("%s asks for %s: %v", format, route, asked)
			}
		}
	}
}

// Lines that come in among those already written are in every file, once.
func TestEveryFileHasTheLinesThatArriveMeanwhile(t *testing.T) {
	for _, format := range []string{export.JSONL, export.Zip, export.Markdown} {
		st := memsession.New()
		must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, Cwd: "/repo"}))
		said := func(seq int, text string) session.TranscriptLine {
			return session.TranscriptLine{SessionID: "s1", Seq: seq, AccountID: account, Line: map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}}}
		}
		var lines []session.TranscriptLine
		for i := range 1100 {
			lines = append(lines, said(2*i, "early"))
		}
		must(t, st.UpsertTranscriptLines(ctx, lines))
		srv := remotetest.New(t, st, account)
		pages := 0
		srv.Before = func(r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/transcript-lines/query") {
				if pages++; pages == 3 {
					must(t, st.UpsertTranscriptLines(ctx, []session.TranscriptLine{said(1, "late"), said(901, "late")}))
				}
			}
		}
		path := run(t, srv.Store(0), format, true, "s1").Path
		files := map[string]string{format: ""}
		if format == export.Zip {
			files = unzipped(t, path)
		} else {
			files[format] = readFile(t, path)
		}
		for name, text := range files {
			if early, late := strings.Count(text, "early"), strings.Count(text, "late"); early != 1100 || late != 2 {
				t.Errorf("%s, %s: %d lines and %d late ones, want 1100 and 2", format, name, early, late)
			}
		}
	}
}

// An export that fails leaves nothing behind, and the file it was to replace as
// it was.
func TestAnExportThatFailsLeavesNoFile(t *testing.T) {
	for _, format := range []string{export.Markdown, export.JSONL, export.Zip} {
		st := memsession.New()
		seedWhole(t, st, "s1", "", 1203, false)
		srv := remotetest.New(t, st, account)
		srv.Before = func(r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/transcript-lines/query") {
				_, err := st.DeleteSessions(ctx, session.ForgetQuery{AccountID: account, SessionIDs: []string{"s1"}})
				must(t, err)
			}
		}
		dir := t.TempDir()
		out := filepath.Join(dir, "out")
		must(t, os.WriteFile(out, []byte("before"), 0o600))
		_, err := export.Run(ctx, srv.Store(0), account, export.Options{SessionIDs: []string{"s1"}, Format: format, Out: out, Force: true})
		if !errors.Is(err, session.ErrNotFound) {
			t.Errorf("%s of a session forgotten meanwhile: err = %v, want ErrNotFound", format, err)
		}
		left, err := os.ReadDir(dir)
		must(t, err)
		if len(left) != 1 || readFile(t, out) != "before" {
			t.Errorf("%s: %d files are left, and the one before reads %q", format, len(left), readFile(t, out))
		}
	}
}

// Whatever the order of a session.json, and nothing of one that is cut off.
func TestImportReadsAnyOrderAndNothingOfADamagedFile(t *testing.T) {
	const lists = `"hook_events":[{"hook_event_name":"Stop"}],"other":{"a":[1]},"transcript_lines":[{"seq":0,"line":{}}],"blobs":null,"subagent_lines":[{"seq":0,"subagent_id":"a","line":{}}]`
	const head = `"session":{"session_id":"s1"},"format":"clued-session/1"`
	for text, ok := range map[string]bool{
		`{` + lists + `,` + head + `}`:                                        true,
		`{` + head + `,` + lists + `}`:                                        true,
		`{` + head + `,` + lists:                                              false,
		`{` + head + `,"transcript_lines":[{"seq":0,"line":{}}],"blobs":[1]}`: false,
		`{` + head + `,"transcript_lines":{}}`:                                false,
		`{"transcript_lines":[{"seq":0,"line":{}}]}`:                          false,
		`[]`: false,
	} {
		st := memsession.New()
		got, err := export.Import(ctx, st, account, zipOf(t, [2]string{"s1", text}))
		if ok != (err == nil) || ok && (got.Lines != 1 || got.Subagents != 1 || got.HookEvents != 1 || got.Blobs != 0) {
			t.Errorf("%s: imported = %+v, %v", text, got, err)
		}
		if _, err := st.GetSession(ctx, account, "s1"); ok != (err == nil) {
			t.Errorf("%s: the session is stored: %v", text, err == nil)
		}
	}
}
