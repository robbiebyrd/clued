package export_test

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/export"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

// held is everything a store holds for a session, exact texts included.
func held(t *testing.T, st session.Store, id string, subagents ...string) any {
	t.Helper()
	full, err := st.FullSession(ctx, account, id)
	must(t, err)
	texts := map[string]any{}
	for _, subagent := range append(subagents, "") {
		texts[subagent] = originals(t, st, id, subagent)
	}
	return asJSON(t, map[string]any{"full": full, "originals": texts})
}

// The JSONL of a Codex session is its rollout, which a JSONL import would
// store as lines of Claude Code, over the ones with an exact text.
func TestImportRefusesTheJSONLOfACodexSession(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, inner session.Store) {
		st := linestore.Wrap(inner)
		for _, recording := range []string{"b-shell", "d-subagent"} {
			for id, s := range readRollouts(t, recording) {
				s.store(t, st)
				var subagents []string
				for subagent := range s.subagents {
					subagents = append(subagents, subagent)
				}
				before := held(t, st, id, subagents...)
				rows := strings.SplitAfter(readFile(t, run(t, st, export.JSONL, true, id).Path), "\n")
				for name, text := range map[string]string{
					"the export":               strings.Join(rows, ""),
					"its first line is absent": strings.Join(rows[1:], ""), // one too large to store
				} {
					path := filepath.Join(t.TempDir(), id+".jsonl")
					must(t, os.WriteFile(path, []byte(text), 0o600))
					got, err := export.Import(ctx, st, account, path)
					if err == nil || !strings.Contains(err.Error(), "zip") || len(got.Sessions) != 0 || got.Lines != 0 {
						t.Errorf("%s, %s: imported = %+v, %v; want an error that names the zip", id, name, got, err)
					}
					if !reflect.DeepEqual(held(t, st, id, subagents...), before) {
						t.Errorf("%s, %s: the import changed the stored session", id, name)
					}
				}
			}
		}

		// A rollout that is not stored, under a name of its own.
		path := filepath.Join(t.TempDir(), "rollout.jsonl")
		const meta = `{"timestamp":"2026-12-23T09:00:00Z","type":"session_meta","payload":{"id":"t1"}}` + "\n"
		for _, text := range []string{meta, `{"type":"event_msg","payload":{}}` + "\n" + meta} {
			must(t, os.WriteFile(path, []byte(text), 0o600))
			if _, err := export.Import(ctx, st, account, path); err == nil || !strings.Contains(err.Error(), "Codex rollout") {
				t.Errorf("%s: err = %v", text, err)
			}
		}
		if _, err := st.GetSession(ctx, account, "rollout"); !errors.Is(err, session.ErrNotFound) {
			t.Errorf("the refused rollout is stored: %v", err)
		}
	})
}

func TestImportTakesAJSONLOverItsClaudeCodeSession(t *testing.T) {
	for _, agent := range []string{"", session.AgentClaudeCode} {
		st := memsession.New()
		seed(t, st, "s1", "/repo")
		must(t, st.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: account, Agent: agent}))
		got, err := export.Import(ctx, st, account, run(t, st, export.JSONL, true, "s1").Path)
		if err != nil || got.Lines != 2 {
			t.Errorf("agent %q: imported = %+v, %v", agent, got, err)
		}
	}
}

// aZip is a zip with one session.json. declared is the length its header
// tells, which is not checked before the content is read.
func aZip(t *testing.T, content string, declared uint64) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in.zip")
	f, err := os.Create(path)
	must(t, err)
	defer f.Close()
	zw := zip.NewWriter(f)
	w, err := zw.CreateRaw(&zip.FileHeader{Name: "s1/session.json", Method: zip.Store, CompressedSize64: uint64(len(content)), UncompressedSize64: declared})
	must(t, err)
	_, err = w.Write([]byte(content))
	must(t, err)
	must(t, zw.Close())
	return path
}

func aBundle(lines string) string {
	return `{"format":"clued-session/1","session":{"session_id":"s1","agent":"codex"},` + lines + `}`
}

func TestImportNamesTheLimitOfASession(t *testing.T) {
	const most = 4 << 30
	content := aBundle(`"transcript_lines":[]`)
	for declared, limited := range map[uint64]bool{most: false, most + 1: true} {
		_, err := export.Import(ctx, memsession.New(), account, aZip(t, content, declared))
		if got := err != nil && strings.Contains(err.Error(), fmt.Sprint(most)); got != limited {
			t.Errorf("%d bytes: err = %v, want one that names the limit: %v", declared, err, limited)
		}
	}
}

// A zip that import would refuse is no backup, so export does not write it.
func TestExportWritesNoZipThatImportRefuses(t *testing.T) {
	st, s := memsession.New(), aCodexSession(t)
	must(t, st.UpsertSession(ctx, s))
	must(t, st.UpsertTranscriptLines(ctx, linesOf(t, s, "{ \"a\":1 }")))
	path := run(t, st, export.Zip, true, s.SessionID).Path
	size := uint64(len(unzipped(t, path)["session.json"]))

	export.SetMaxBundle(t, size)
	if _, err := export.Import(ctx, memsession.New(), account, run(t, st, export.Zip, true, s.SessionID).Path); err != nil {
		t.Errorf("exactly the limit: %v", err)
	}
	export.SetMaxBundle(t, size-1)
	out := filepath.Join(t.TempDir(), "out.zip")
	_, err := export.Run(ctx, st, account, export.Options{SessionIDs: []string{s.SessionID}, Format: export.Zip, Raw: true, Out: out})
	if err == nil || !strings.Contains(err.Error(), s.SessionID) || !strings.Contains(err.Error(), fmt.Sprint(size-1)) {
		t.Errorf("above the limit: err = %v, want one that names the session and the limit", err)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file is written: %v", err)
	}
}

// fewReads is a store that ends an export which asks for originals for ever.
type fewReads struct {
	session.Store
	left       int
	ignoreFrom bool
}

func (s *fewReads) OriginalLines(ctx context.Context, q session.OriginalQuery) ([]session.OriginalLine, error) {
	if s.left--; s.left < 0 {
		return nil, errors.New("asked for the originals again and again")
	}
	if s.ignoreFrom {
		q.FromSeq = 0
	}
	return s.Store.OriginalLines(ctx, q)
}

func TestExportEndsWhenAPageDoesNotMoveOn(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, st session.Store) {
		s := aCodexSession(t)
		for name, c := range map[string]struct {
			last       int
			ignoreFrom bool
		}{
			"the largest seq":               {math.MaxInt, false},
			"a server that ignores fromSeq": {1, true},
		} {
			s.SessionID = name
			must(t, st.UpsertSession(ctx, s))
			lines := linesOf(t, s, "{ \"a\":1 }\n{ \"a\":2 }")
			lines[1].Seq = c.last
			must(t, st.UpsertTranscriptLines(ctx, lines))
			b, err := export.Load(ctx, &fewReads{Store: st, left: 5, ignoreFrom: c.ignoreFrom}, account, name)
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			for i, l := range b.TranscriptLines {
				if l["original"] != lines[i].Original {
					t.Errorf("%s: line %d: original = %v", name, i, l["original"])
				}
			}
		}
	})
}

func TestImportRefusesABadSeq(t *testing.T) {
	const line = `{"seq":%s,"subagent_id":"a","agent":"codex","line":{"a":1},"original":"{\"a\":1}"}`
	for seq, ok := range map[string]bool{
		"0": true, "2147483647": true,
		"2147483648": false, "9223372036854775807": false, "1e300": false, "-1": false, "1.5": false, `"1"`: false, "null": false,
	} {
		for _, list := range []string{"transcript_lines", "subagent_lines"} {
			content := aBundle(fmt.Sprintf(`"%s":[%s,%s]`, list, fmt.Sprintf(line, "1"), fmt.Sprintf(line, seq)))
			st := memsession.New()
			_, err := export.Import(ctx, st, account, aZip(t, content, uint64(len(content))))
			if ok != (err == nil) || !ok && !strings.Contains(err.Error(), "seq") {
				t.Errorf("%s, seq %s: err = %v, want it taken: %v", list, seq, err, ok)
			}
			if _, err := st.GetSession(ctx, account, "s1"); !ok && !errors.Is(err, session.ErrNotFound) {
				t.Errorf("%s, seq %s: something is stored: %v", list, seq, err)
			}
		}
	}
}

// zipOf is a zip with one session.json for each name and content.
func zipOf(t *testing.T, sessions ...[2]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "in.zip")
	f, err := os.Create(path)
	must(t, err)
	zw := zip.NewWriter(f)
	for _, s := range sessions {
		w, err := zw.Create(s[0] + "/session.json")
		must(t, err)
		_, err = w.Write([]byte(s[1]))
		must(t, err)
	}
	must(t, errors.Join(zw.Close(), f.Close()))
	return path
}

// oneOf is a session with one line, one subagent line, one blob and one hook event.
func oneOf(id string) [2]string {
	return [2]string{id, `{"format":"clued-session/1","session":{"session_id":"` + id + `","project_path":"/repo","cwd":"/repo"},` +
		`"transcript_lines":[{"seq":0,"line":{"type":"user"}}],"subagent_lines":[{"seq":0,"subagent_id":"a","line":{"type":"user"}}],` +
		`"blobs":[{"blob_type":"tool-result","name":"r","content":"x","encoding":"utf8"}],"hook_events":[{"hook_event_name":"Stop"},{"hook_event_name":"Stop"}]}`}
}

// failing is a store of which fail gives the error of a call for a session. It
// notes the sessions it was asked to write.
type failing struct {
	session.Store
	fail    func(call, id string) error
	written []string
}

func (s *failing) GetSession(ctx context.Context, accountID, id string) (session.Doc, error) {
	if err := s.fail("get", id); err != nil {
		return nil, err
	}
	return s.Store.GetSession(ctx, accountID, id)
}

func (s *failing) UpsertSession(ctx context.Context, in session.Session) error {
	s.written = append(s.written, in.SessionID)
	if err := s.fail("session", in.SessionID); err != nil {
		return err
	}
	return s.Store.UpsertSession(ctx, in)
}

func (s *failing) UpsertTranscriptLines(ctx context.Context, lines []session.TranscriptLine) error {
	if err := s.fail("lines", lines[0].SessionID); err != nil {
		return err
	}
	return s.Store.UpsertTranscriptLines(ctx, lines)
}

func (s *failing) InsertHookEvent(ctx context.Context, doc session.Doc) error {
	id, _ := doc.String("session_id")
	if err := s.fail("event", id); err != nil {
		return err
	}
	return s.Store.InsertHookEvent(ctx, doc)
}

func TestImportGoesOnAfterASessionItCannotTake(t *testing.T) {
	sessiontest.EachStore(t, func(t *testing.T, inner session.Store) {
		events := 0
		st := &failing{Store: inner, fail: func(call, id string) error {
			if call == "event" && id == "f" {
				events++
			}
			if call == "lines" && id == "e" || call == "event" && id == "f" && events == 2 {
				return errors.New("the store refuses it")
			}
			return nil
		}}
		path := zipOf(t, oneOf("a"), [2]string{"b", "{not json"}, [2]string{"c", `{"format":"other/1","session":{"session_id":"c"}}`},
			[2]string{"d", `{"format":"clued-session/1","session":{"session_id":"d"},"transcript_lines":[{"seq":-1}]}`}, oneOf("e"), oneOf("f"), oneOf("g"))
		got, err := export.Import(ctx, st, account, path)
		if err == nil || !strings.Contains(err.Error(), "5 of 7 sessions") || !strings.Contains(err.Error(), "b/session.json") {
			t.Errorf("err = %v, want one that counts the sessions and names the first", err)
		}
		// Only what was taken whole is counted.
		if !reflect.DeepEqual(got.Sessions, []string{"a", "g"}) || got.Lines != 2 || got.Subagents != 2 || got.Blobs != 2 || got.HookEvents != 4 || got.NotTried != 0 {
			t.Errorf("imported = %+v", got)
		}
		want := [][3]string{{"b", "", "invalid character"}, {"c", "", "other/1"}, {"d", "d", "seq"}, {"e", "e", "refuses it"}, {"f", "f", "refuses it"}}
		if len(got.Failed) != len(want) {
			t.Fatalf("failed = %+v", got.Failed)
		}
		for i, w := range want {
			if f := got.Failed[i]; f.File != w[0]+"/session.json" || f.SessionID != w[1] || !strings.Contains(f.Reason, w[2]) {
				t.Errorf("failed[%d] = %+v, want %v", i, f, w)
			}
		}
		for _, id := range []string{"a", "g"} {
			if n := len(lines(t, inner, id)); n != 1 {
				t.Errorf("%s: %d lines are stored", id, n)
			}
		}
	})
}

// notAuthorized is what the MongoDB driver returns for a user without the
// right to write.
type notAuthorized struct{}

func (notAuthorized) Error() string           { return "not authorized on clued" }
func (notAuthorized) HasErrorCode(c int) bool { return c == 13 }

func TestImportStopsAtAFailureEverySessionMeets(t *testing.T) {
	lost := errors.New("no reachable servers")
	cancelled, cancel := context.WithCancel(ctx)
	always := func(string, string) error { return lost }
	for name, c := range map[string]struct {
		ctx   context.Context
		fail  func(call, id string) error
		taken []string
		at    int // the sessions tried, the failed one with them
		err   error
	}{
		"the store cannot be reached": {ctx, always, nil, 1, lost},
		"the store is lost": {ctx, func() func(string, string) error {
			down := false
			return func(call, id string) error {
				if down = down || call == "lines" && id == "b"; down {
					return lost
				}
				return nil
			}
		}(), []string{"a"}, 2, lost},
		"the command is cancelled": {cancelled, func(call, id string) error {
			if call == "lines" && id == "b" {
				cancel()
				return cancelled.Err()
			}
			return nil
		}, []string{"a"}, 2, context.Canceled},
		// The store answers a read, so only the error says it.
		"the token is refused":      {ctx, onWrite(fmt.Errorf("%w: PUT", remote.ErrUnauthorized)), nil, 1, remote.ErrUnauthorized},
		"the token may not write":   {ctx, onWrite(fmt.Errorf("%w: PUT", remote.ErrForbidden)), nil, 1, remote.ErrForbidden},
		"the db user may not write": {ctx, onWrite(fmt.Errorf("upsert: %w", notAuthorized{})), nil, 1, notAuthorized{}},
	} {
		t.Run(name, func(t *testing.T) {
			st := &failing{Store: memsession.New(), fail: c.fail}
			got, err := export.Import(c.ctx, st, account, zipOf(t, oneOf("a"), oneOf("b"), oneOf("c"), oneOf("d")))
			if !errors.Is(err, c.err) || !strings.Contains(err.Error(), "stopped") {
				t.Errorf("err = %v, want %v", err, c.err)
			}
			if len(got.Sessions) != len(c.taken) || got.NotTried != 4-c.at || len(got.Failed) != 1 || got.Failed[0].Reason == "" {
				t.Errorf("imported = %+v, want %v taken and %d not tried", got, c.taken, 4-c.at)
			}
			for _, id := range st.written {
				if id > string(rune('a'+c.at-1)) {
					t.Errorf("%s is tried after the import stopped", id)
				}
			}
		})
	}
}

func onWrite(err error) func(call, id string) error {
	return func(call, _ string) error {
		if call == "session" {
			return err
		}
		return nil
	}
}

// A cancelled import reads no more sessions, also when none of them reaches
// the store.
func TestImportThatIsCancelledReadsNothing(t *testing.T) {
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	got, err := export.Import(cancelled, memsession.New(), account, zipOf(t, [2]string{"a", "{"}, oneOf("b")))
	if !errors.Is(err, context.Canceled) || got.NotTried != 2 || len(got.Failed) != 0 {
		t.Errorf("imported = %+v, %v", got, err)
	}
}
