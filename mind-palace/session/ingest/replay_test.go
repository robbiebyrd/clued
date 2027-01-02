package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/links"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

// relayed leaves an event as hooks/event-relay does: as it came, in a file
// of its own whose time is the event's.
func relayed(t *testing.T, svc *Service, name, body string, at time.Time) {
	t.Helper()
	p := svc.WALPath + "." + name + ".event"
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) flush(t *testing.T) {
	t.Helper()
	if err := f.svc.FlushWAL(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func timeIn(d session.Doc, key string) time.Time {
	at, _ := d[key].(time.Time)
	return at
}

// An event of hooks/event-relay is stored as if it had come at its own time:
// with the account and the host, and with its session.
func TestAReplayedRelayEventHasItsAccountAndSession(t *testing.T) {
	f := newFixture(t)
	repo := filepath.Join(f.tmp, "repo")
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	relayed(t, f.svc, "1-1", `{"session_id":"s1","hook_event_name":"UserPromptSubmit","prompt":"hi","cwd":"`+filepath.ToSlash(repo)+`","transcript_path":"/t/s1.jsonl","clued_memory":"off"}`, at)
	f.flush(t)
	evs := hookEvents(t, f.store)
	if len(evs) != 2 || evs[0]["account_id"] != testAccount || hostname(evs[0]) != "test-host" || !timeIn(evs[0], "created_at").Equal(at) {
		t.Fatalf("events %v, want the event with the account, the host and the time %v, and its state change", evs, at)
	}
	d := sessionDoc(f.store, "s1")
	if d == nil {
		t.Fatal("the session has no record")
	}
	if d["transcript_path"] != "/t/s1.jsonl" || d["git_branch"] != "main" || hostname(d) != "test-host" || d["memory"] != "off" || d["live_state"] != "working" ||
		!timeIn(d, "last_seen").Equal(at) || !timeIn(d, "live_state_at").Equal(at) {
		t.Errorf("session = %v, want it as at the time of the event", d)
	}
}

// What Handle stamped before the event was buffered stays, and a session that
// the store did not take then is stored now.
func TestAReplayedEventKeepsItsStamps(t *testing.T) {
	f := newFixture(t)
	if err := f.svc.AppendWAL(session.Doc{"session_id": "s1", "hook_event_name": "Stop", "account_id": "earlier",
		"host": map[string]any{"hostname": "earlier-host"}, "created_at": "2026-01-02T03:04:05Z"}); err != nil {
		t.Fatal(err)
	}
	f.flush(t)
	ev := hookEvents(t, f.store)[0]
	if ev["account_id"] != "earlier" || hostname(ev) != "earlier-host" || !timeIn(ev, "created_at").Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("event = %v, want its own stamps", ev)
	}
	d, err := f.store.GetSession(context.Background(), "earlier", "s1")
	if err != nil || d["live_state"] != "waiting" || d["account_id"] != "earlier" {
		t.Errorf("session = %v, %v; want it waiting, of the event's account", d, err)
	}
	if d := sessionDoc(f.store, "s1"); d != nil {
		t.Errorf("session = %v of the present account, want none", d)
	}
}

// The events of an earlier account change its own sessions: state, model,
// memory flag and time.
func TestEventsOfTwoAccounts(t *testing.T) {
	f := newFixture(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	wait := func(name, account, id, body string, at time.Time) {
		relayed(t, f.svc, name, `{"account_id":"`+account+`","session_id":"`+id+`",`+body+`}`, at)
	}
	f.handle(t, session.Doc{"session_id": "mine", "hook_event_name": "SessionEnd"})
	wait("1", "earlier", "theirs", `"hook_event_name":"UserPromptSubmit","clued_memory":"off"`, at)
	wait("2", testAccount, "mine", `"hook_event_name":"Stop"`, at)
	wait("3", "earlier", "theirs", `"hook_event_name":"`+session.LimitsEventName+`","model":{"id":"m1"}`, at.Add(time.Second))
	wait("4", "earlier", "mine", `"hook_event_name":"UserPromptSubmit"`, at.Add(time.Minute))
	f.flush(t)
	d, err := f.store.GetSession(context.Background(), "earlier", "theirs")
	if err != nil || d["live_state"] != "working" || d["model"] != "m1" || d["memory"] != "off" || !timeIn(d, "last_seen").Equal(at.Add(time.Second)) {
		t.Errorf("the earlier account's session = %v, %v", d, err)
	}
	if d := sessionDoc(f.store, "mine"); d["live_state"] != "ended" {
		t.Errorf("the present account's session = %v, want it ended", d)
	}
	for _, ev := range hookEvents(t, f.store) {
		if ev["session_id"] == "theirs" && (ev["account_id"] != "earlier" || ev["hook_event_name"] == session.LimitsEventName && ev["live_state"] != "working") {
			t.Errorf("event %v, want the earlier account and its state", ev)
		}
	}
}

// writesOf is a store that notes each write with the folder that the store is for.
type writesOf struct {
	session.Store
	folder string
	note   func(folder, write, id string)
}

func (w writesOf) UpsertSession(ctx context.Context, in session.Session) error {
	w.note(w.folder, "record", in.SessionID)
	return w.Store.UpsertSession(ctx, in)
}

func (w writesOf) TouchSession(ctx context.Context, account, id string, at time.Time) error {
	w.note(w.folder, "touch", id)
	return w.Store.TouchSession(ctx, account, id, at)
}

func (w writesOf) SetModelIfNewest(ctx context.Context, account, id, model string, at time.Time) (string, bool, error) {
	w.note(w.folder, "model", id)
	return w.Store.SetModelIfNewest(ctx, account, id, model, at)
}

func (w writesOf) SetLiveState(ctx context.Context, account, id, state, reason string, at time.Time) (string, bool, error) {
	w.note(w.folder, "state", id)
	return w.Store.SetLiveState(ctx, account, id, state, reason, at)
}

func (w writesOf) SetSessionMeta(ctx context.Context, account, id string, fields session.Doc) error {
	for _, field := range []string{"memory", session.LinksField} {
		if fields[field] != nil {
			w.note(w.folder, field, id)
		}
	}
	return w.Store.SetSessionMeta(ctx, account, id, fields)
}

func (w writesOf) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	id, _ := ev.String("session_id")
	w.note(w.folder, "event", id)
	return w.Store.InsertHookEvent(ctx, ev)
}

// recordReads counts the reads of a session's record.
type recordReads struct {
	session.Store
	n int
}

func (r *recordReads) GetSession(ctx context.Context, account, id string) (session.Doc, error) {
	r.n++
	return r.Store.GetSession(ctx, account, id)
}

// stores gives the service a store for each folder, over the one that it has. written
// is what reached them of each session, as "<folder> <write>", each once, and asked the
// folders that a store was asked for. A folder in untold has none.
type stores struct {
	written map[string][]string
	asked   []string
	untold  map[string]error
}

func (f *fixture) storesFor() *stores {
	s := &stores{written: map[string][]string{}, untold: map[string]error{}}
	note := func(folder, write, id string) {
		if text := folder + " " + write; !slices.Contains(s.written[id], text) {
			s.written[id] = append(s.written[id], text)
		}
	}
	f.svc.Store = writesOf{f.store, "own", note}
	f.svc.StoreFor = func(_ context.Context, cwd string) (session.Store, error) {
		s.asked = append(s.asked, cwd)
		if err := s.untold[cwd]; err != nil {
			return nil, err
		}
		return writesOf{f.store, "[" + cwd + "]", note}, nil
	}
	return s
}

func (f *fixture) wait(t *testing.T, doc session.Doc, at time.Time) {
	t.Helper()
	doc["created_at"] = at.UTC().Format(time.RFC3339Nano)
	if err := f.svc.AppendWAL(doc); err != nil {
		t.Fatal(err)
	}
}

// What a waiting event says of its session goes the same way as the event.
func TestAReplayedEventGoesThroughTheStoreOfItsFolder(t *testing.T) {
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	prompt := func(id, cwd string) session.Doc {
		d := session.Doc{"session_id": id, "hook_event_name": "UserPromptSubmit", "clued_agent": "claude-code", "prompt": "ACME-1", "clued_memory": "off"}
		if cwd != "" {
			d["cwd"] = cwd
		}
		return d
	}
	waiting := func(t *testing.T, f *fixture) {
		f.svc.Links = &links.Scanner{}
		if err := f.store.UpsertSession(context.Background(), session.Session{SessionID: "recorded", AccountID: testAccount, Cwd: "/c", LastSeen: at.Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
		f.wait(t, prompt("s1", "/b"), at)
		f.wait(t, session.Doc{"session_id": "s1", "hook_event_name": session.LimitsEventName, "cwd": "/b", "model": map[string]any{"id": "m1"}}, at.Add(time.Second))
		f.wait(t, prompt("recorded", ""), at)
		f.wait(t, prompt("unknown", ""), at)
	}
	all := func(folder string, more ...string) []string {
		writes := append([]string{"event", "links", "memory", "state"}, more...)
		for i := range writes {
			writes[i] = folder + " " + writes[i]
		}
		slices.Sort(writes)
		return writes
	}
	check := func(t *testing.T, s *stores, want map[string][]string) {
		t.Helper()
		for id, writes := range want {
			slices.Sort(writes)
			slices.Sort(s.written[id])
			if !slices.Equal(s.written[id], writes) {
				t.Errorf("%s: written %q, want %q", id, s.written[id], writes)
			}
		}
	}

	t.Run("each folder has its store", func(t *testing.T) {
		f := newFixture(t)
		s := f.storesFor()
		waiting(t, f)
		f.flush(t)
		check(t, s, map[string][]string{
			"s1": all("[/b]", "record", "model", "touch"), "recorded": all("[/c]", "touch"), "unknown": all("[]", "record"),
		})
		if events, _ := f.waiting(t); len(events) != 0 {
			t.Errorf("still waiting: %q", events)
		}
	})
	t.Run("without StoreFor", func(t *testing.T) {
		f := newFixture(t)
		s := f.storesFor()
		f.svc.StoreFor = nil
		waiting(t, f)
		f.flush(t)
		check(t, s, map[string][]string{
			"s1": all("own", "record", "model", "touch"), "recorded": all("own", "touch"), "unknown": all("own", "record"),
		})
	})
	t.Run("the record of a session that names no folder is read once", func(t *testing.T) {
		f := newFixture(t)
		f.storesFor()
		reads := &recordReads{Store: f.store}
		f.svc.Store = reads
		for i := range 5 {
			f.wait(t, prompt("nowhere", ""), at.Add(time.Duration(i)*time.Second))
		}
		f.flush(t)
		if reads.n != 1 {
			t.Errorf("%d reads of the record for its folder, want one", reads.n)
		}
	})
	t.Run("one session in two folders", func(t *testing.T) {
		f := newFixture(t)
		s := f.storesFor()
		f.wait(t, session.Doc{"session_id": "s1", "hook_event_name": "Notification", "cwd": "/a"}, at)
		f.wait(t, session.Doc{"session_id": "s1", "hook_event_name": "Notification", "cwd": "/b"}, at.Add(time.Second))
		f.flush(t)
		check(t, s, map[string][]string{"s1": {"[/a] record", "[/a] event", "[/b] event", "[/b] touch"}})
	})
	t.Run("nothing more once the call is over", func(t *testing.T) {
		f := newFixture(t)
		s, over := f.storesFor(), error(nil)
		f.svc.Session = "mine"
		f.svc.Over = func() error { return over }
		each := f.svc.StoreFor
		f.svc.StoreFor = func(ctx context.Context, cwd string) (session.Store, error) {
			if cwd == "/c" {
				over = errors.New("over")
				return nil, over
			}
			return each(ctx, cwd)
		}
		for i, doc := range []session.Doc{prompt("s1", "/b"), prompt("s2", "/c"), prompt("mine", ""), prompt("s3", "/b")} {
			f.wait(t, doc, at.Add(time.Duration(i)*time.Second))
		}
		f.flush(t)
		if events, _ := f.waiting(t); len(events) != 3 || len(s.written["s1"]) == 0 || len(s.written["mine"])+len(s.written["s3"]) != 0 {
			t.Errorf("waiting = %q, written = %q; want all from the second on to wait", events, s.written)
		}
		if n := strings.Count(f.logs.String(), "goes on waiting"); n != 1 {
			t.Errorf("log = %s, want one line", f.logs)
		}
		f.logs.Reset()
		f.svc.StoreFor, over = each, nil
		f.flush(t)
		if events, _ := f.waiting(t); len(events) != 0 || !slices.Contains(s.written["mine"], "own event") {
			t.Errorf("waiting = %q, written = %q; want all of it sent", events, s.written)
		}
	})
	t.Run("the links are those of its folder", func(t *testing.T) {
		f := newFixture(t)
		s := f.storesFor()
		f.svc.Links = &links.Scanner{}
		f.svc.LinksFor = func(_ context.Context, cwd string) *links.Scanner {
			if cwd == "/b" {
				return nil
			}
			return f.svc.Links
		}
		f.wait(t, prompt("s1", "/b"), at)
		f.wait(t, prompt("s2", "/a"), at)
		f.flush(t)
		if slices.Contains(s.written["s1"], "[/b] links") || !slices.Contains(s.written["s2"], "[/a] links") {
			t.Errorf("written = %q, want links of s2 alone", s.written)
		}
	})
}

// waiting is the lines of the log that are not done with, and the log as it is.
func (f *fixture) waiting(t *testing.T) (events []string, raw string) {
	t.Helper()
	data, err := os.ReadFile(f.svc.WALPath)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if !strings.HasPrefix(line, "#") {
			events = append(events, strings.TrimSuffix(line, "\n"))
		}
	}
	return events, string(data)
}

func TestAnEventWhoseStoreIsNotToldIsKept(t *testing.T) {
	f := newFixture(t)
	s := f.storesFor()
	s.untold["/b"] = errors.New("not told")
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	for i, cwd := range []string{"/b", "/a", "/b", "/a"} {
		f.wait(t, session.Doc{"session_id": "in" + cwd[1:], "hook_event_name": "Notification", "cwd": cwd, "message": fmt.Sprint(i)}, at.Add(time.Duration(i)*time.Second))
	}
	before, _ := f.waiting(t)
	f.flush(t)
	if after, _ := f.waiting(t); !slices.Equal(after, []string{before[0], before[2]}) {
		t.Errorf("waiting = %q, want the events of /b as they were: %q", after, before)
	}
	messages := func() (got string) {
		for _, ev := range hookEvents(t, f.store) {
			text, _ := ev.String("message")
			got += text
		}
		return got
	}
	if got := messages(); got != "13" || sessionDoc(f.store, "inb") != nil {
		t.Errorf("stored = %q, want those of /a, and nothing of the session in /b", got)
	}
	if out := f.logs.String(); strings.Count(out, "\n") != 1 || !strings.Contains(out, "not told") {
		t.Errorf("log = %q, want one line", out)
	}
	f.logs.Reset()

	delete(s.untold, "/b")
	f.flush(t)
	if after, _ := f.waiting(t); len(after) != 0 || messages() != "1302" || !slices.Contains(s.written["inb"], "[/b] event") {
		t.Errorf("waiting = %q, stored = %q, written = %q", after, messages(), s.written)
	}
}

// An event of a call in which nothing may go out is in the log as one that came while
// the server was away.
func TestAnEventThatIsHeldHasItsStamps(t *testing.T) {
	f := newFixture(t)
	s := f.storesFor()
	before := time.Now()
	if err := f.svc.Hold(session.Doc{"session_id": "s1", "hook_event_name": "Notification", "cwd": "/b"}); err != nil {
		t.Fatal(err)
	}
	if len(s.written) != 0 || len(s.asked) != 0 {
		t.Errorf("written = %q, asked %q", s.written, s.asked)
	}
	f.svc.Host = session.HostInfo{Hostname: "another"}
	f.flush(t)
	ev := hookEvents(t, f.store)[0]
	if ev["account_id"] != testAccount || hostname(ev) != "test-host" || timeIn(ev, "created_at").Before(before) || timeIn(ev, "created_at").After(time.Now()) {
		t.Errorf("event = %v, want it with the stamps of when it came", ev)
	}
}

// A clued server gives each event the account of the token, whatever the event
// says, so the replay asks for no other.
func TestTheServerDecidesTheAccount(t *testing.T) {
	f := newFixture(t)
	f.svc.Remote = true
	relayed(t, f.svc, "1", `{"account_id":"earlier","session_id":"s1","hook_event_name":"Stop"}`, time.Now())
	f.flush(t)
	if d := sessionDoc(f.store, "s1"); d == nil || d["live_state"] != "waiting" {
		t.Errorf("session = %v, want it waiting, of the present account", d)
	}
}

// A server refuses an event of a session id that is no path element, every
// time: the replay drops it as the relay does. A memory record of no session
// goes through.
func TestARemoteReplayDropsAnUnsafeSessionID(t *testing.T) {
	f := newFixture(t)
	f.svc.Remote = true
	sent := 0
	f.svc.Store = duringInsert{f.store, func(session.Doc) { sent++ }}
	relayed(t, f.svc, "1", `{"session_id":"../s2","hook_event_name":"Stop"}`, time.Now())
	relayed(t, f.svc, "2", `{"hook_event_name":"Stop"}`, time.Now())
	relayed(t, f.svc, "3", `{"hook_event_name":"`+session.MemoryEventName+`"}`, time.Now())
	relayed(t, f.svc, "4", `{"session_id":".","hook_event_name":"Stop"}`, time.Now())
	relayed(t, f.svc, "5", `{"session_id":"a\\b","hook_event_name":"Stop"}`, time.Now())
	f.flush(t)
	f.flush(t)
	if evs := hookEvents(t, f.store); len(evs) != 1 || sent != 1 || evs[0]["hook_event_name"] != session.MemoryEventName {
		t.Errorf("sent %d, stored %v; want the memory record only", sent, evs)
	}
	out := f.logs.String()
	f.logs.Reset()
	for _, id := range []string{"../s2", "", ".", `a\\\\b`} {
		if n := strings.Count(out, `Stop: session_id \"`+id+`\" is not a single safe path element; event not stored`); n != 1 {
			t.Errorf("%d log lines for %q, want 1: %s", n, id, out)
		}
	}
}

// A replay that runs out of its time still writes what the last stored event
// said of its session: the event does not come again.
func TestAReplayCutOffKeepsTheLastState(t *testing.T) {
	f := newFixture(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "SessionStart"})
	if err := f.store.UpsertSession(context.Background(), session.Session{SessionID: "s2", AccountID: testAccount, LastSeen: at.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	relayed(t, f.svc, "1", `{"session_id":"s2","hook_event_name":"UserPromptSubmit","model":"m1","clued_agent":"codex","clued_memory":"off"}`, at)
	relayed(t, f.svc, "2", `{"session_id":"s2","hook_event_name":"Stop"}`, at.Add(time.Second))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.svc.Store = strict{duringInsert{f.store, func(session.Doc) { cancel() }}}
	if err := f.svc.FlushWAL(ctx); err != nil {
		t.Fatal(err)
	}
	for _, ev := range hookEvents(t, f.store) {
		if ev["session_id"] == "s2" && ev["hook_event_name"] == "Stop" {
			t.Fatal("the second event is stored, though the time was over")
		}
	}
	if d := sessionDoc(f.store, "s2"); d["live_state"] != "working" || d["model"] != "m1" || d["memory"] != "off" || !timeIn(d, "last_seen").Equal(at) {
		t.Errorf("session = %v, want all that the stored event said", d)
	}
}

// strict is a store that does nothing for a context that has ended, as one
// behind a network.
type strict struct{ duringInsert }

func (s strict) GetSession(ctx context.Context, account, id string) (session.Doc, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.duringInsert.GetSession(ctx, account, id)
}

func (s strict) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	return errors.Join(ctx.Err(), s.unless(ctx, func() error { return s.duringInsert.InsertHookEvent(ctx, ev) }))
}

func (s strict) TouchSession(ctx context.Context, account, id string, at time.Time) error {
	return errors.Join(ctx.Err(), s.unless(ctx, func() error { return s.duringInsert.TouchSession(ctx, account, id, at) }))
}

func (s strict) SetSessionMeta(ctx context.Context, account, id string, fields session.Doc) error {
	return errors.Join(ctx.Err(), s.unless(ctx, func() error { return s.duringInsert.SetSessionMeta(ctx, account, id, fields) }))
}

func (s strict) SetLiveState(ctx context.Context, account, id, state, reason string, at time.Time) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	return s.duringInsert.SetLiveState(ctx, account, id, state, reason, at)
}

func (s strict) SetModelIfNewest(ctx context.Context, account, id, model string, at time.Time) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	return s.duringInsert.SetModelIfNewest(ctx, account, id, model, at)
}

func (strict) unless(ctx context.Context, do func() error) error {
	if ctx.Err() != nil {
		return nil
	}
	return do()
}

// A hook that stores the session while the replay looks up its git origin has
// the newer record.
func TestASessionStoredDuringTheGitLookup(t *testing.T) {
	f := newFixture(t)
	hook := otherProcess(f.svc, f.store)
	f.svc.Git = func(context.Context, string) (string, string) {
		if _, err := hook.Handle(context.Background(), session.Doc{"session_id": "s1", "hook_event_name": "Stop", "cwd": "/new"}); err != nil {
			t.Error(err)
		}
		return "", ""
	}
	relayed(t, f.svc, "1", `{"session_id":"s1","hook_event_name":"UserPromptSubmit","cwd":"/old"}`, time.Now().Add(-time.Hour))
	f.flush(t)
	if d := sessionDoc(f.store, "s1"); d["cwd"] != "/new" || d["live_state"] != "waiting" || time.Since(timeIn(d, "last_seen")) > time.Minute {
		t.Errorf("session = %v, want what the hook said", d)
	}
}

// duringUpsert is a store in which something happens right before a session is
// stored. old is a server from before Session.IfMissing.
type duringUpsert struct {
	session.Store
	do  func()
	old bool
}

func (d duringUpsert) UpsertSession(ctx context.Context, s session.Session) error {
	d.do()
	if d.old {
		s.IfMissing = false
	}
	return d.Store.UpsertSession(ctx, s)
}

// A hook that stores the session right before the replay does has the newer
// record. An older server overwrites it, but its time comes back.
func TestASessionStoredRightBeforeTheReplayStoresIt(t *testing.T) {
	for _, old := range []bool{false, true} {
		f := newFixture(t)
		hook := otherProcess(f.svc, f.store)
		f.svc.Store = duringUpsert{f.store, func() {
			if _, err := hook.Handle(context.Background(), session.Doc{"session_id": "s1", "hook_event_name": "SessionEnd", "cwd": "/new"}); err != nil {
				t.Error(err)
			}
		}, old}
		relayed(t, f.svc, "1", `{"session_id":"s1","hook_event_name":"UserPromptSubmit","cwd":"/old"}`, time.Now().Add(-time.Hour))
		f.flush(t)
		d := sessionDoc(f.store, "s1")
		if time.Since(timeIn(d, "last_seen")) > time.Minute || d["live_state"] != "ended" {
			t.Errorf("older server %v: session = %v, want the time and state of the hook", old, d)
		}
		if !old && d["cwd"] != "/new" {
			t.Errorf("cwd = %v, want the hook's", d["cwd"])
		}
	}
}

// A session that was recorded before the login becomes the account's with the
// first waiting event, as with one that comes live, and gets what the event
// says. An event of an earlier account does not move it back.
func TestAReplayTakesOverASessionFromBeforeTheLogin(t *testing.T) {
	f := newFixture(t)
	f.store = memsession.New(memsession.WithRestamp())
	f.svc.Store = f.store
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	if err := f.store.UpsertSession(context.Background(), session.Session{SessionID: "s1", AccountID: "unknown", Cwd: "/first", LastSeen: at}); err != nil {
		t.Fatal(err)
	}
	relayed(t, f.svc, "1", `{"session_id":"s1","hook_event_name":"`+session.LimitsEventName+`","model":{"id":"m1"},"cwd":"/late"}`, at.Add(time.Second))
	relayed(t, f.svc, "2", `{"session_id":"s1","hook_event_name":"SessionEnd","cwd":"/late","clued_memory":"off"}`, at.Add(time.Minute))
	relayed(t, f.svc, "3", `{"account_id":"unknown","session_id":"s1","hook_event_name":"UserPromptSubmit"}`, at.Add(2*time.Minute))
	f.flush(t)
	d := sessionDoc(f.store, "s1")
	if d["live_state"] != "ended" || d["model"] != "m1" || d["memory"] != "off" || d["cwd"] != "/first" || !timeIn(d, "last_seen").Equal(at.Add(time.Minute)) {
		t.Errorf("session = %v, want it of the present account, with what its events said", d)
	}
}

// Of two waiting models of a session that has none, the newer one wins, also
// when the session was seen after both.
func TestTheNewestWaitingModelWins(t *testing.T) {
	f := newFixture(t)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "Stop"})
	old := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	sample := func(name, model string, at time.Time) {
		relayed(t, f.svc, name, `{"session_id":"s1","hook_event_name":"`+session.LimitsEventName+`","model":{"id":"`+model+`"}}`, at)
	}
	sample("1", "model-a", old)
	sample("2", "model-b", old.Add(time.Minute))
	f.flush(t)
	if d := sessionDoc(f.store, "s1"); d["model"] != "model-b" || !timeIn(d, "model_changed_at").Equal(old.Add(time.Minute)) {
		t.Errorf("model %v since %v, want model-b since %v", d["model"], d["model_changed_at"], old.Add(time.Minute))
	}
	sample("3", "model-c", old.Add(2*time.Minute)) // of the next replay, as after a hook's 5 seconds
	f.flush(t)
	if d := sessionDoc(f.store, "s1"); d["model"] != "model-c" {
		t.Errorf("model %v after a second replay, want model-c", d["model"])
	}
	changes := 0
	for _, ev := range hookEvents(t, f.store) {
		if ev["hook_event_name"] == session.ModelChangedEventName {
			changes++
		}
	}
	if changes != 3 {
		t.Errorf("%d changes of the model are recorded, want 3", changes)
	}
}

// touches is a store that counts the touches.
type touches struct {
	duringInsert
	n    *int
	wait time.Duration
}

func (s touches) TouchSession(ctx context.Context, account, id string, at time.Time) error {
	*s.n++
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.wait):
	}
	return s.duringInsert.TouchSession(ctx, account, id, at)
}

// The replay writes last_seen when it goes on to another session, so that a
// process that is killed, or a hook whose time ends, costs that of the last
// session at most. Sessions that alternate cost no request per event.
func TestLastSeenDoesNotWaitForTheEndOfTheReplay(t *testing.T) {
	f := newFixture(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	add := func(id string, i int) {
		if err := f.svc.AppendWAL(session.Doc{"session_id": id, "hook_event_name": "PreToolUse", "created_at": at.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
	}
	const sessions = 40
	for i := range sessions {
		add(fmt.Sprintf("s%d", i), 0)
		add(fmt.Sprintf("s%d", i), 1)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	f.svc.Store = touches{duringInsert{f.store, func(ev session.Doc) {
		if ev["session_id"] == fmt.Sprintf("s%d", sessions-1) && ev["hook_event_name"] == "PreToolUse" && timeIn(ev, "created_at").After(at) {
			for i := range sessions - 1 { // what a kill would leave now
				if d := sessionDoc(f.store, fmt.Sprintf("s%d", i)); !timeIn(d, "last_seen").Equal(at.Add(time.Second)) {
					t.Errorf("s%d: last_seen = %v during the replay, want %v", i, d["last_seen"], at.Add(time.Second))
				}
			}
			cancel()
		}
	}}, &n, 30 * time.Millisecond}
	if err := f.svc.FlushWAL(ctx); err != nil {
		t.Fatal(err)
	}
	if d := sessionDoc(f.store, fmt.Sprintf("s%d", sessions-1)); !timeIn(d, "last_seen").Equal(at.Add(time.Second)) {
		t.Errorf("the last session: last_seen = %v", d["last_seen"])
	}

	n = 0
	f.svc.Store = touches{duringInsert{f.store, func(session.Doc) {}}, &n, 0}
	for i := range 200 {
		add([]string{"a", "b"}[i%2], i)
	}
	f.flush(t)
	if n > 20 {
		t.Errorf("%d touches for 200 events of two sessions that alternate", n)
	}
	for id, last := range map[string]int{"a": 198, "b": 199} {
		if d := sessionDoc(f.store, id); !timeIn(d, "last_seen").Equal(at.Add(time.Duration(last) * time.Second)) {
			t.Errorf("%s: last_seen = %v", id, d["last_seen"])
		}
	}
}

// slowInserts is a store behind a network: it has an event at once, and its
// answer comes later, or never to a context that has ended.
type slowInserts struct {
	session.Store
	begun func()
}

func (s slowInserts) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	if err := errors.Join(ctx.Err(), s.Store.InsertHookEvent(context.WithoutCancel(ctx), ev)); err != nil {
		return err
	}
	s.begun()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(50 * time.Millisecond):
		return nil
	}
}

// An insert that is under way when the time of a hook ends may finish: else
// its event would be stored twice.
func TestAnInsertUnderWayFinishes(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"s1", "s2"} {
		if err := f.svc.AppendWAL(session.Doc{"session_id": id, "hook_event_name": "PreToolUse"}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.svc.Store = slowInserts{f.store, cancel}
	if err := f.svc.FlushWAL(ctx); err != nil {
		t.Fatal(err)
	}
	if got := stored(t, f.store); got["s1"] != 1 || got["s2"] != 0 {
		t.Errorf("stored %v, want only the event that was under way", got)
	}
	f.svc.Store = f.store
	f.flush(t)
	if got := stored(t, f.store); got["s1"] != 1 || got["s2"] != 1 {
		t.Errorf("stored %v, want each once", got)
	}
}

// An old event changes nothing that a newer one said of the session.
func TestAnOldEventLeavesTheNewerState(t *testing.T) {
	f := newFixture(t)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "SessionEnd", "cwd": "/new"})
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": session.LimitsEventName, "model": map[string]any{"id": "new-model"}})
	before := sessionDoc(f.store, "s1")
	old := time.Now().Add(-time.Hour)
	relayed(t, f.svc, "1-1", `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"/old"}`, old)
	relayed(t, f.svc, "2-2", `{"session_id":"s1","hook_event_name":"`+session.LimitsEventName+`","model":{"id":"old-model"}}`, old.Add(time.Second))
	f.flush(t)
	after := sessionDoc(f.store, "s1")
	for _, key := range []string{"live_state", "cwd", "model"} {
		if after[key] != before[key] || after[key] == nil {
			t.Errorf("%s = %v, want %v", key, after[key], before[key])
		}
	}
	if !timeIn(after, "last_seen").Equal(timeIn(before, "last_seen")) {
		t.Errorf("last_seen = %v, want %v", after["last_seen"], before["last_seen"])
	}
	if n := stored(t, f.store)["s1"]; n < 4 {
		t.Errorf("%d events are stored, want the old ones too", n)
	}
}

// Events that waited together drive the session as they did one by one.
func TestReplayedEventsDriveTheSession(t *testing.T) {
	f := newFixture(t)
	at := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	relayed(t, f.svc, "9-1", `{"session_id":"s1","hook_event_name":"UserPromptSubmit"}`, at)
	relayed(t, f.svc, "8-2", `{"session_id":"s1","hook_event_name":"`+session.LimitsEventName+`","model":{"id":"m1"}}`, at.Add(time.Second))
	relayed(t, f.svc, "7-3", `{"session_id":"s1","hook_event_name":"Stop"}`, at.Add(2*time.Second))
	relayed(t, f.svc, "6-4", `{"session_id":"../s2","hook_event_name":"Stop"}`, at)
	relayed(t, f.svc, "5-5", `{"hook_event_name":"Stop"}`, at)
	f.flush(t)
	if got := stateChanges(t, f.store); len(got) != 2 || got[0] != ">working:UserPromptSubmit" || got[1] != "working>waiting:Stop" {
		t.Errorf("state changes %v", got)
	}
	if d := sessionDoc(f.store, "s1"); d["model"] != "m1" || !timeIn(d, "last_seen").Equal(at.Add(2*time.Second)) {
		t.Errorf("session = %v, want the model m1, last seen with the Stop", d)
	}
	for _, ev := range hookEvents(t, f.store) {
		if ev["hook_event_name"] == session.LimitsEventName && ev["live_state"] != "working" {
			t.Errorf("the sample has the state %v, want working", ev["live_state"])
		}
	}
	if n := stored(t, f.store); n["../s2"] != 1 || n[""] != 1 || sessionDoc(f.store, "../s2") != nil {
		t.Errorf("stored %v; want the events without a usable session id too, and no session for them", n)
	}
}

// The time of an event is that at which it came, also when it takes a while until it
// is known that it has to wait.
func TestAnEventHasTheTimeAtWhichItCame(t *testing.T) {
	f := newFixture(t)
	asked := make(chan bool)
	slow := &Service{Store: f.store, AccountID: f.svc.AccountID, WALPath: f.svc.WALPath, MayStore: func(context.Context, session.Doc) error {
		close(asked)
		time.Sleep(200 * time.Millisecond)
		return errors.New("not known")
	}}
	done := make(chan error)
	go func() {
		_, err := slow.Handle(context.Background(), session.Doc{"session_id": "s1", "hook_event_name": "PostToolUse", "tool_name": "Bash"})
		done <- err
	}()
	<-asked
	time.Sleep(50 * time.Millisecond)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "PermissionRequest", "tool_name": "Bash"})
	if err := <-done; !errors.Is(err, ErrBuffered) {
		t.Fatalf("err = %v", err)
	}
	f.flush(t)
	if d := sessionDoc(f.store, "s1"); stored(t, f.store)["s1"] < 2 || d["live_state"] != "waiting" {
		t.Errorf("live_state = %v, want that of the event that came last", d["live_state"])
	}
}

// An event that is not stored gives the caller what it says of its session, but not
// when that is excluded.
func TestWhatAnEventThatWaitsSays(t *testing.T) {
	f := newFixture(t)
	event := session.Doc{"session_id": "s1", "hook_event_name": "SessionEnd", "cwd": "/w", "transcript_path": "/t.jsonl"}
	f.svc.MayStore = func(context.Context, session.Doc) error { return errors.New("not known") }
	tr, err := f.svc.Handle(context.Background(), event)
	if !errors.Is(err, ErrBuffered) || tr.SessionID != "s1" || tr.Cwd != "/w" || tr.TranscriptPath != "/t.jsonl" || tr.Event == nil || tr.FirstSeen {
		t.Errorf("tracked = %+v, %v", tr, err)
	}
	if d := sessionDoc(f.store, "s1"); d != nil {
		t.Errorf("the session is stored: %v", d)
	}
	f.svc.MayStore = func(context.Context, session.Doc) error { return codex.ErrExcluded }
	if tr, err := f.svc.Handle(context.Background(), event); !errors.Is(err, codex.ErrExcluded) || tr != (Tracked{}) {
		t.Errorf("tracked = %+v, %v", tr, err)
	}
}

// failingSessions is a store that answers no session, or takes none.
type failingSessions struct {
	session.Store
	get, put error
	asked    *int
}

func (l failingSessions) GetSession(ctx context.Context, account, id string) (session.Doc, error) {
	*l.asked++
	if l.get != nil {
		return nil, l.get
	}
	return l.Store.GetSession(ctx, account, id)
}

func (l failingSessions) UpsertSession(ctx context.Context, s session.Session) error {
	if l.put != nil {
		return l.put
	}
	return l.Store.UpsertSession(ctx, s)
}

// A session that cannot be read or stored now keeps its events, and each asks
// again; only a session that can never be stored costs no more than a log line.
func TestAReplayWhoseSessionFails(t *testing.T) {
	invalid := &remote.Error{Status: 400, Kind: "invalid", Message: "session"}
	for _, c := range []struct {
		name     string
		get, put error
		stored   int
		asked    int
	}{
		{"a timeout", context.DeadlineExceeded, nil, 0, 1},
		{"a refused connection", errors.New("connection refused"), nil, 0, 2},
		{"a bad gateway", &remote.Error{Status: 502, Kind: "store"}, nil, 0, 2},
		{"an upsert that fails", nil, errors.New("connection reset"), 0, 0},
		{"a proxy's 400", nil, &remote.Error{Status: 400}, 0, 0},
		{"a session too large", nil, session.ErrTooLarge, 2, 0},
		{"a session the server refuses", nil, invalid, 2, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			logs, asked := &syncBuffer{}, 0
			mem := memsession.New()
			svc, _ := newService(t, failingSessions{mem, c.get, c.put, &asked}, logs)
			relayed(t, svc, "1-1", `{"session_id":"s1","hook_event_name":"Stop"}`, time.Now())
			relayed(t, svc, "2-2", `{"session_id":"s1","hook_event_name":"Stop"}`, time.Now())
			if err := svc.FlushWAL(context.Background()); err != nil || stored(t, mem)["s1"] != c.stored {
				t.Fatalf("stored %v, %v; want %d", stored(t, mem), err, c.stored)
			}
			if c.asked > 0 && asked != c.asked {
				t.Errorf("asked for the session %d times, want %d", asked, c.asked)
			}
			if n := strings.Count(logs.String(), "\n"); n != 1 && c.name != "a timeout" {
				t.Errorf("%d log lines, want 1: %s", n, logs)
			}
			svc.Store = mem
			if err := svc.FlushWAL(context.Background()); err != nil || stored(t, mem)["s1"] != 2 {
				t.Errorf("stored %v later, %v; want 2", stored(t, mem), err)
			}
			if sessionDoc(mem, "s1") == nil && c.stored == 0 {
				t.Error("the session has no record")
			}
		})
	}
}

// duringInsert is a store in which something happens while an event is stored.
type duringInsert struct {
	session.Store
	do func(ev session.Doc)
}

func (d duringInsert) InsertHookEvent(ctx context.Context, ev session.Doc) error {
	d.do(ev)
	return d.Store.InsertHookEvent(ctx, ev)
}

// A hook that runs during the replay is newer than what waited: neither its
// model nor its time goes back.
func TestAHookDuringTheReplayKeepsItsState(t *testing.T) {
	f := newFixture(t)
	old := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	f.handle(t, session.Doc{"session_id": "s1", "hook_event_name": "SessionStart"})
	if err := f.store.UpsertSession(context.Background(), session.Session{SessionID: "s1", AccountID: testAccount, LastSeen: old.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	relayed(t, f.svc, "1-1", `{"session_id":"s1","hook_event_name":"`+session.LimitsEventName+`","model":{"id":"old-model"}}`, old)
	hook := otherProcess(f.svc, f.store)
	f.svc.Store = duringInsert{f.store, func(ev session.Doc) {
		if modelOf(nil, ev) != "old-model" {
			return
		}
		if _, err := hook.Handle(context.Background(), session.Doc{"session_id": "s1", "hook_event_name": session.LimitsEventName, "model": map[string]any{"id": "new-model"}}); err != nil {
			t.Error(err)
		}
	}}
	f.flush(t)
	d := sessionDoc(f.store, "s1")
	if d["model"] != "new-model" || time.Since(timeIn(d, "last_seen")) > time.Minute {
		t.Errorf("model %v, last seen %v; want what the hook said", d["model"], d["last_seen"])
	}
	if n := stored(t, f.store)["s1"]; n < 3 {
		t.Errorf("%d events are stored, want the old one too", n)
	}
}

// The last_seen of another session, written first, can take the time that was
// left: no insert begins after that.
func TestNoInsertBeginsAfterTheEnd(t *testing.T) {
	f := newFixture(t)
	for i, id := range []string{"s1", "s2"} {
		if err := f.svc.AppendWAL(session.Doc{"session_id": id, "hook_event_name": "PreToolUse", "created_at": time.Now().Add(time.Duration(i-10) * time.Minute).Format(time.RFC3339Nano)}); err != nil {
			t.Fatal(err)
		}
		if err := f.store.UpsertSession(context.Background(), session.Session{SessionID: id, AccountID: testAccount, LastSeen: time.Now().Add(-time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.svc.Store = endingTouch{f.store, cancel}
	if err := f.svc.FlushWAL(ctx); err != nil {
		t.Fatal(err)
	}
	if got := stored(t, f.store); got["s1"] != 1 || got["s2"] != 0 {
		t.Errorf("stored %v, want only the event before the end", got)
	}
	f.svc.Store = f.store
	f.flush(t)
	if got := stored(t, f.store); got["s1"] != 1 || got["s2"] != 1 {
		t.Errorf("stored %v after the next replay, want each once", got)
	}
}

// endingTouch is a store whose first touch lasts until the time is over.
type endingTouch struct {
	session.Store
	end func()
}

func (s endingTouch) TouchSession(ctx context.Context, account, id string, at time.Time) error {
	s.end()
	return s.Store.TouchSession(ctx, account, id, at)
}

// Without a folder in the event it is that of the hook, which the log has, and without that
// what belongs to the session of the present event goes the way of this one.
func TestAWaitingEventWithoutAFolder(t *testing.T) {
	event := func(id string) session.Doc { return session.Doc{"session_id": id, "hook_event_name": "Notification"} }
	f := newFixture(t)
	s := f.storesFor()
	f.svc.Folder, f.svc.Session = "/call", "held"
	if err := f.svc.Hold(event("held")); err != nil {
		t.Fatal(err)
	}
	own := f.svc.Store
	f.svc.Store, f.svc.Session = failingInserts{f.store}, "buffered"
	f.svc.Logger = slog.New(slog.DiscardHandler)
	if _, err := f.svc.Handle(context.Background(), event("buffered")); !errors.Is(err, ErrBuffered) {
		t.Fatal(err)
	}
	f.svc.Store, f.svc.Session = own, "named"
	named := event("named")
	named["cwd"] = "/a"
	if err := f.svc.Hold(named); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Hold(event("another")); err != nil { // as a limits sample of another session
		t.Fatal(err)
	}
	lines, _ := f.waiting(t)
	if len(lines) != 4 || strings.Contains(lines[3], wal.FolderField) || !strings.Contains(lines[0], `"`+wal.FolderField+`":"/call"`) || !strings.Contains(lines[1], wal.FolderField) || strings.Contains(lines[2], wal.FolderField) {
		t.Fatalf("waiting = %q, want the folder with those of the call's session that name none", lines)
	}
	f.wait(t, event("present"), time.Now().Add(-time.Minute)) // as an older version wrote it
	s.written = map[string][]string{}
	f.svc.Session = "present"
	judged := map[any]any{}
	f.svc.MayStore = func(_ context.Context, ev session.Doc) error {
		if _, has := ev[wal.FolderField]; has {
			t.Errorf("the field of the log is taken for one of the event: %v", ev)
		}
		judged[ev["session_id"]] = ev["cwd"]
		return nil
	}
	f.flush(t)
	if want := (map[any]any{"held": "/call", "buffered": "/call", "named": "/a", "another": nil, "present": nil}); !maps.Equal(judged, want) {
		t.Errorf("judged by %v, want %v", judged, want)
	}
	if _, err := f.svc.Handle(context.Background(), event("present")); err != nil || judged["present"] != "/call" {
		t.Errorf("the event of the call is judged by %v, %v; want its folder", judged["present"], err)
	}
	for id, want := range map[string]string{"held": "[/call] event", "buffered": "[/call] event", "named": "[/a] event", "present": "own event", "another": "[] event"} {
		if !slices.Contains(s.written[id], want) {
			t.Errorf("%s: written = %q, want %q", id, s.written[id], want)
		}
	}
	for _, ev := range hookEvents(t, f.store) {
		if _, has := ev[wal.FolderField]; has || ev["cwd"] != nil && ev["cwd"] != "/a" {
			t.Errorf("stored = %v, want the event as it came", ev)
		}
	}
}
