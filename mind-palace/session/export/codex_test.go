package export_test

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

// rollouts are the recorded rollouts of Codex.
const rollouts = "../agents/codex/testdata/rollouts"

// codexSession is what a recorded session was stored from: the text of its
// transcript and of each subagent's file, by thread.
type codexSession struct {
	session.Session
	transcript string
	subagents  map[string]string
}

// readRollouts reads the files of one recording as capture is to place them:
// by the thread and the session that the first line names, and a second file of
// one thread after the first. The recordings share sessions, so the name of
// the recording is part of the id.
func readRollouts(t *testing.T, recording string) map[string]*codexSession {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(rollouts, recording, "*.jsonl"))
	must(t, err)
	if len(files) == 0 {
		t.Fatalf("no rollout in %s", recording)
	}
	out := map[string]*codexSession{}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		must(t, err)
		first, _, _ := strings.Cut(string(raw), "\n")
		var meta struct {
			Payload struct {
				ID        string `json:"id"`
				SessionID string `json:"session_id"`
				Cwd       string `json:"cwd"`
			} `json:"payload"`
		}
		must(t, json.Unmarshal([]byte(first), &meta))
		p := meta.Payload
		id := recording + "." + p.SessionID
		s := out[id]
		if s == nil {
			s = &codexSession{subagents: map[string]string{}, Session: session.Session{SessionID: id, AccountID: account, Agent: session.AgentCodex,
				Cwd: p.Cwd, ProjectPath: p.Cwd, LastSeen: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}}
			out[id] = s
		}
		text := &s.transcript
		if p.ID != p.SessionID {
			text = new(string)
		}
		head := sha256.Sum256([]byte(first))
		s.RolloutFiles = append(s.RolloutFiles, session.RolloutFile{ThreadID: p.ID, Name: filepath.Base(path),
			FirstSeq: strings.Count(*text, "\n"), Head: hex.EncodeToString(head[:])})
		*text += string(raw)
		if p.ID != p.SessionID {
			s.subagents[p.ID] = *text
		}
	}
	return out
}

// linesOf are the lines of a rollout's text. Each third one is as masking left
// it: it has the length from before.
func linesOf(t *testing.T, s session.Session, text string) []session.TranscriptLine {
	t.Helper()
	var out []session.TranscriptLine
	for i, original := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		l := session.TranscriptLine{SessionID: s.SessionID, Seq: i, AccountID: s.AccountID, Agent: s.Agent, Cwd: s.Cwd, Original: original}
		must(t, json.Unmarshal([]byte(original), &l.Line))
		if i%3 == 1 {
			l.OriginalBytes = len(original) + 7
		}
		out = append(out, l)
	}
	return out
}

func subagentLines(lines []session.TranscriptLine, id string) []session.SubagentLine {
	var out []session.SubagentLine
	for _, l := range lines {
		out = append(out, session.SubagentLine{SessionID: l.SessionID, SubagentID: id, Seq: l.Seq, AccountID: l.AccountID, Line: l.Line, Agent: l.Agent, Cwd: l.Cwd,
			Original: l.Original, OriginalBytes: l.OriginalBytes})
	}
	return out
}

func (s *codexSession) store(t *testing.T, st session.Store) {
	t.Helper()
	must(t, st.UpsertSession(ctx, s.Session))
	must(t, st.UpsertTranscriptLines(ctx, linesOf(t, s.Session, s.transcript)))
	for id, text := range s.subagents {
		must(t, st.UpsertSubagentLines(ctx, subagentLines(linesOf(t, s.Session, text), id)))
	}
}

// recordings are the names of the folders of recorded rollouts.
func recordings(t *testing.T) []string {
	t.Helper()
	dirs, err := os.ReadDir(rollouts)
	must(t, err)
	var out []string
	for _, d := range dirs {
		out = append(out, d.Name())
	}
	return out
}

// originals are the exact texts of a transcript or, with an id, of a
// subagent's.
func originals(t *testing.T, st session.Store, id, subagent string) []session.OriginalLine {
	t.Helper()
	var out []session.OriginalLine
	for from := 0; ; from = out[len(out)-1].Seq + 1 {
		page, err := st.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: id, SubagentID: subagent, FromSeq: from})
		must(t, err)
		if len(page) == 0 {
			return out
		}
		out = append(out, page...)
	}
}

// asJSON is v as JSON decodes it, so that two stores can be compared.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	must(t, err)
	var out any
	must(t, json.Unmarshal(raw, &out))
	return out
}

func run(t *testing.T, st session.Store, format string, raw bool, id string, patterns ...string) export.Result {
	t.Helper()
	res, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{id}, Format: format, Raw: raw, RedactPatterns: patterns,
		Out: filepath.Join(t.TempDir(), "out."+format)})
	must(t, err)
	return res
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	must(t, err)
	return string(raw)
}

// unzipped are the files of a zip by the ends of their names.
func unzipped(t *testing.T, path string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	must(t, err)
	defer zr.Close()
	out := map[string]string{}
	for _, f := range zr.File {
		r, err := f.Open()
		must(t, err)
		raw, err := io.ReadAll(r)
		must(t, err)
		name := filepath.Base(f.Name)
		if name != "session.json" {
			name = filepath.Ext(name)
		}
		out[name] = string(raw)
	}
	return out
}

func TestZipRoundTripKeepsEveryByte(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, inner session.Store) {
		st := linestore.Wrap(inner)
		for _, recording := range recordings(t) {
			for id, s := range readRollouts(t, recording) {
				s.store(t, st)
				res := run(t, st, export.Zip, true, id)
				if res.LinesWithoutOriginal != 0 {
					t.Errorf("%s: %d lines without an original", id, res.LinesWithoutOriginal)
				}
				if got := unzipped(t, res.Path)[".jsonl"]; got != s.transcript {
					t.Errorf("%s: the zip's JSONL is not the rollout", id)
				}
				fresh := memsession.New()
				for range 2 { // the second import changes nothing
					imported, err := export.Import(ctx, linestore.Wrap(fresh), account, res.Path)
					must(t, err)
					if imported.TooLarge != 0 || imported.Lines != strings.Count(s.transcript, "\n") {
						t.Errorf("%s: imported = %+v", id, imported)
					}
					want, err := st.GetSession(ctx, account, id)
					must(t, err)
					got, err := fresh.GetSession(ctx, account, id)
					must(t, err)
					for _, k := range []string{"agent", "cwd", "rollout_files"} {
						if want[k] == nil || !reflect.DeepEqual(asJSON(t, got[k]), asJSON(t, want[k])) {
							t.Errorf("%s: %s = %v, want %v", id, k, got[k], want[k])
						}
					}
					texts := map[string]string{"": s.transcript}
					for subagent, text := range s.subagents {
						texts[subagent] = text
					}
					for subagent, text := range texts {
						var lines []session.OriginalLine
						for _, l := range linesOf(t, s.Session, text) {
							lines = append(lines, session.OriginalLine{Seq: l.Seq, Original: l.Original, OriginalBytes: l.OriginalBytes})
						}
						if !reflect.DeepEqual(originals(t, fresh, id, subagent), lines) {
							t.Errorf("%s: the originals of %q changed", id, subagent)
						}
					}
				}
			}
		}
	})
}

// With nothing to mask the masked export is the rollout too.
func TestJSONLOfACodexSession(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		for _, recording := range recordings(t) {
			for id, s := range readRollouts(t, recording) {
				s.store(t, st)
				for _, raw := range []bool{true, false} {
					res := run(t, st, export.JSONL, raw, id)
					if got := readFile(t, res.Path); got != s.transcript || res.LinesWithoutOriginal != 0 {
						t.Errorf("%s, raw %v: the file is not the rollout; %d lines without an original", id, raw, res.LinesWithoutOriginal)
					}
				}
			}
		}
	})
}

// The originals come in pages of a limited number of lines and bytes.
func TestExportReadsEveryPageOfOriginals(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		s := &codexSession{Session: aCodexSession(t)}
		s.transcript = strings.Repeat(`{"type":"event_msg", "n":1.0}`+"\n", 2*session.MaxOriginalLines+1) +
			strings.Repeat(`{"type":"event_msg", "text":"`+strings.Repeat("x", session.MaxOriginalBytes*2/3)+`"}`+"\n", 2)
		s.subagents = map[string]string{"child": strings.Repeat("{ }\n", session.MaxOriginalLines+1)}
		s.store(t, st)
		if got := readFile(t, run(t, st, export.JSONL, true, s.SessionID).Path); got != s.transcript {
			t.Errorf("the file of %d bytes is not the rollout of %d", len(got), len(s.transcript))
		}
		if n := run(t, st, export.Zip, true, s.SessionID).LinesWithoutOriginal; n != 0 {
			t.Errorf("%d lines without an original", n)
		}
	})
}

// secretLines gives lines of a recorded session with a secret, and each as an
// export is to write it when token=.* is masked too.
func secretLines(t *testing.T, s session.Session) (lines []session.TranscriptLine, want []string) {
	t.Helper()
	const recorded = `"cwd":"/tmp/scratch/codex-scratch"`
	first, _, _ := strings.Cut(readRollouts(t, "b-shell")[s.SessionID].transcript, "\n")
	if strings.Count(first, recorded) != 1 {
		t.Fatalf("the recorded line has no %s", recorded)
	}
	var text string
	for _, c := range [][2]string{
		{`"say \"` + secret + `\", then\nstop"`, `"say \"[REDACTED:api-key]\", then\nstop"`},
		{`"{\"cmd\":\"echo\\n` + secret + `\"}"`, `"{\"cmd\":\"echo\\n[REDACTED:api-key]\"}"`},
		{`"a \u003cprivate\u003ehunter2 \"q\"\u003c/private\u003e b"`, `"a [PRIVATE] b"`},
		{`"token=hunter2, and \"more\"","after":"kept"`, `"[REDACTED:pattern-1]","after":"kept"`},
		{`"x","nested":{"done":true},"later":"` + secret + `"`, `"x","nested":{"done":true},"later":"[REDACTED:api-key]"`},
	} {
		text += strings.Replace(first, recorded, recorded+`,"said":`+c[0], 1) + "\n"
		want = append(want, strings.Replace(first, recorded, recorded+`,"said":`+c[1], 1))
	}
	lines = linesOf(t, s, text)
	for i := range lines {
		lines[i].OriginalBytes = 0
	}
	return lines, want
}

// aCodexSession is the record of the recorded session b-shell.
func aCodexSession(t *testing.T) session.Session {
	t.Helper()
	for _, s := range readRollouts(t, "b-shell") {
		return s.Session
	}
	panic("unreachable")
}

func TestExportMasksTheOriginal(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		s := aCodexSession(t)
		s.RolloutFiles = []session.RolloutFile{{ThreadID: "t-" + secret, Name: "rollout-" + secret + ".jsonl", FirstSeq: 3, Head: "<private>hunter2</private>"}}
		must(t, st.UpsertSession(ctx, s))
		must(t, st.SetSessionMeta(ctx, account, s.SessionID, session.Doc{"title": `Use "` + secret + `" and token=hunter2`}))
		lines, want := secretLines(t, s)
		must(t, st.UpsertTranscriptLines(ctx, lines))
		must(t, st.UpsertSubagentLines(ctx, subagentLines(lines, "child")))

		files := unzipped(t, run(t, st, export.Zip, false, s.SessionID, `token=.*`).Path)
		for _, f := range []string{export.JSONL, export.Markdown, export.HTML} {
			res := run(t, st, f, false, s.SessionID, `token=.*`)
			files["alone."+f] = readFile(t, res.Path)
			if res.LinesWithoutOriginal != 0 {
				t.Errorf("%s: %d lines without an original", f, res.LinesWithoutOriginal)
			}
		}
		if len(files) != 6 {
			t.Fatalf("read %d files, want 6", len(files))
		}
		for name, text := range files {
			if strings.Contains(text, secret) || strings.Contains(text, "hunter2") {
				t.Errorf("%s holds a secret", name)
			}
		}
		for _, name := range []string{".jsonl", "alone.jsonl"} {
			if got := strings.Split(strings.TrimSuffix(files[name], "\n"), "\n"); !reflect.DeepEqual(got, want) {
				t.Errorf("%s = %q, want %q", name, got, want)
			}
		}

		var b export.Bundle
		must(t, json.Unmarshal([]byte(files["session.json"]), &b))
		if title := b.Session["title"]; title != `Use "[REDACTED:api-key]" and [REDACTED:pattern-1]` {
			t.Errorf("title = %q", title)
		}
		if got, want := b.Session["rollout_files"], []any{map[string]any{"thread_id": "t-[REDACTED:api-key]", "name": "rollout-[REDACTED:api-key].jsonl", "first_seq": 3.0, "head": "[PRIVATE]"}}; !reflect.DeepEqual(got, any(want)) {
			t.Errorf("rollout_files = %v, want %v", got, want)
		}
		for name, docs := range map[string][]session.Doc{"transcript": b.TranscriptLines, "subagent": b.SubagentLines} {
			if len(docs) != len(want) {
				t.Fatalf("%s: %d lines, want %d", name, len(docs), len(want))
			}
			for i, d := range docs {
				original, _ := d.String("original")
				if original != want[i] {
					t.Errorf("%s line %d: original = %q, want %q", name, i, original, want[i])
				}
				var line any
				if err := json.Unmarshal([]byte(original), &line); err != nil || !reflect.DeepEqual(line, d["line"]) {
					t.Errorf("%s line %d does not decode to its line: %v", name, i, err)
				}
				if d["original_bytes"] != float64(len(lines[i].Original)) {
					t.Errorf("%s line %d: original_bytes = %v, want the length before, %d", name, i, d["original_bytes"], len(lines[i].Original))
				}
			}
		}
		// The store keeps what it had.
		if got := originals(t, st, s.SessionID, "")[0]; got.Original != lines[0].Original || got.OriginalBytes != 0 {
			t.Errorf("the export changed the stored line")
		}
	})
}

// staleOriginals answers an original that is not its line's: the line was
// written again between the two reads of an export.
type staleOriginals struct {
	session.Store
	text string
}

func (s staleOriginals) OriginalLines(ctx context.Context, q session.OriginalQuery) ([]session.OriginalLine, error) {
	lines, err := s.Store.OriginalLines(ctx, q)
	for i := range lines {
		lines[i].Original, lines[i].OriginalBytes = s.text, 99
	}
	return lines, err
}

func TestExportWithoutAnOriginal(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		s := aCodexSession(t)
		must(t, st.UpsertSession(ctx, s))
		with := func(seq int, line map[string]any, original string) session.TranscriptLine {
			return session.TranscriptLine{SessionID: s.SessionID, Seq: seq, AccountID: account, Agent: session.AgentCodex, Cwd: s.Cwd, Line: line, Original: original}
		}
		lines := []session.TranscriptLine{
			with(0, map[string]any{"b": 1.0, "a": secret}, ""),
			with(1, map[string]any{"a": "[MASKED]"}, `{"a":"hunter2"}`),
			with(2, map[string]any{"b": 1.0, "a": "x"}, `{"b":1,"a":"x"}`),
		}
		must(t, st.UpsertTranscriptLines(ctx, lines))
		must(t, st.UpsertSubagentLines(ctx, subagentLines(lines[:2], "child")))
		rows := func(third string) string {
			return `{"a":"[REDACTED:api-key]","b":1}` + "\n" + `{"a":"[MASKED]"}` + "\n" + third + "\n"
		}
		for name, c := range map[string]struct {
			st          session.Store
			raw         bool
			jsonl       string
			without, in int // the lines of the transcript, and of the whole session
		}{
			"one of three has its own": {st, false, rows(`{"b":1,"a":"x"}`), 2, 4},
			"raw":                      {st, true, strings.Replace(rows(`{"b":1,"a":"x"}`), "[REDACTED:api-key]", secret, 1), 2, 4},
			"written again meanwhile":  {staleOriginals{st, `{"a":"hunter2","b":1}`}, false, rows(`{"a":"x","b":1}`), 3, 5},
			"not JSON":                 {staleOriginals{st, "hunter2"}, false, rows(`{"a":"x","b":1}`), 3, 5},
		} {
			t.Run(name, func(t *testing.T) {
				res := run(t, c.st, export.JSONL, c.raw, s.SessionID)
				if got := readFile(t, res.Path); got != c.jsonl || res.LinesWithoutOriginal != c.without {
					t.Errorf("JSONL = %q with %d lines without an original, want %q with %d", got, res.LinesWithoutOriginal, c.jsonl, c.without)
				}
				res = run(t, c.st, export.Zip, c.raw, s.SessionID)
				files := unzipped(t, res.Path)
				if files[".jsonl"] != c.jsonl || res.LinesWithoutOriginal != c.in {
					t.Errorf("the zip's JSONL = %q with %d lines without an original, want %q with %d", files[".jsonl"], res.LinesWithoutOriginal, c.jsonl, c.in)
				}
				if strings.Contains(files["session.json"], "hunter2") {
					t.Error("session.json holds the text of another line")
				}
				// A page shows no line as it was written, so none is missing.
				if res = run(t, c.st, export.Markdown, c.raw, s.SessionID); res.LinesWithoutOriginal != 0 {
					t.Errorf("Markdown counts %d lines", res.LinesWithoutOriginal)
				}
			})
		}
	})
	for n, want := range map[int]bool{2: true, 0: false} {
		raw, err := json.Marshal(export.Result{LinesWithoutOriginal: n})
		must(t, err)
		if strings.Contains(string(raw), `"lines_without_original":2`) != want || strings.Contains(string(raw), "without") != want {
			t.Errorf("%d lines = %s", n, raw)
		}
	}
}

// A text that is not UTF-8 decodes to its line, but JSON cannot carry it: the
// zip would hold another text without a word.
func TestExportOfATextThatIsNotUTF8(t *testing.T) {
	st, s := memsession.New(), aCodexSession(t)
	must(t, st.UpsertSession(ctx, s))
	must(t, st.UpsertTranscriptLines(ctx, linesOf(t, s, "{ \"a\":\"\xff\" }")))
	for _, f := range []string{export.JSONL, export.Zip} {
		if res := run(t, st, f, true, s.SessionID); res.LinesWithoutOriginal != 1 {
			t.Errorf("%s: %d lines without an original, want 1", f, res.LinesWithoutOriginal)
		}
	}
}

// noOriginals is a store that must not be asked for them, as a server from
// before them.
type noOriginals struct{ session.Store }

func (noOriginals) OriginalLines(context.Context, session.OriginalQuery) ([]session.OriginalLine, error) {
	return nil, errors.New("asked for originals")
}

func TestExportOfClaudeCodeAsksForNoOriginals(t *testing.T) {
	st := memsession.New()
	seed(t, st, "s1", "/repo")
	for _, f := range []string{export.Markdown, export.JSONL, export.Zip} {
		if res := run(t, noOriginals{st}, f, false, "s1"); res.LinesWithoutOriginal != 0 {
			t.Errorf("%s: %d lines without an original", f, res.LinesWithoutOriginal)
		}
	}
	st = memsession.New()
	s := aCodexSession(t)
	must(t, st.UpsertSession(ctx, s))
	must(t, st.UpsertTranscriptLines(ctx, linesOf(t, s, "{}")))
	if _, err := export.Load(ctx, noOriginals{st}, account, s.SessionID); err == nil {
		t.Error("the error of the originals of a Codex session is not reported")
	}
}

// replicas is a store of which each server knows only the writes it got: the
// session goes to one, the lines to the other.
type replicas struct {
	session.Store // the one that gets the lines
	first         session.Store
}

func (r replicas) UpsertSession(ctx context.Context, s session.Session) error {
	return r.first.UpsertSession(ctx, s)
}

// The lines of this session name other folders than the excluded one of the
// session itself, so only the folder sent with each line keeps it out.
func TestImportIntoAnExcludedFolder(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, base session.Store) {
		s := aCodexSession(t)
		s.Cwd, s.ProjectPath = "/private/shop", ""
		from := memsession.New()
		must(t, from.UpsertSession(ctx, s))
		lines := linesOf(t, s, "{\"type\":\"response_item\",\"payload\":{\"type\":\"message\"}}\n")
		must(t, from.UpsertTranscriptLines(ctx, lines))
		must(t, from.UpsertSubagentLines(ctx, subagentLines(lines, "child")))
		must(t, from.UpsertBlob(ctx, session.Blob{SessionID: s.SessionID, BlobType: "tool-result", Name: "r", Content: "x", Encoding: "utf8", AccountID: account}))
		out := run(t, from, export.Zip, true, s.SessionID).Path

		server := func() session.Store {
			st, err := redact.FromConfig(linestore.Wrap(base), session.Config{ExcludePaths: []string{"/private/*"}})
			must(t, err)
			return st
		}
		got, err := export.Import(ctx, server(), account, out)
		must(t, err)
		if len(got.Sessions) != 0 || got.Lines != 0 {
			t.Errorf("imported = %+v, want nothing", got)
		}
		if _, err := base.GetSession(ctx, account, s.SessionID); !errors.Is(err, session.ErrNotFound) {
			t.Errorf("the excluded session is stored: %v", err)
		}

		// A session from before the folder was excluded, and two servers.
		must(t, base.UpsertSession(ctx, s))
		_, err = export.Import(ctx, replicas{Store: server(), first: server()}, account, out)
		must(t, err)
		full, err := base.FullSession(ctx, account, s.SessionID)
		must(t, err)
		for _, k := range []string{"transcript_lines", "subagent_lines", "blobs", "hook_events"} {
			if n := reflect.ValueOf(full[k]).Len(); n != 0 {
				t.Errorf("%d %s are stored", n, k)
			}
		}
	})
}
