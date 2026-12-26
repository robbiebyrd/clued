package mongosession_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/linestore"
	"github.com/robbiebyrd/clued/mind-palace/session/agentline/record"
	"github.com/robbiebyrd/clued/mind-palace/session/mongosession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessiontest"
)

const uriEnv = "MIND_PALACE_TEST_MONGODB_URI"

var dbCounter atomic.Int64

// testDB skips the test unless a MongoDB is configured, and returns a client
// and the name of a per-run database that is dropped on cleanup.
func testDB(t *testing.T) (uri, dbName string, client *mongo.Client) {
	t.Helper()
	uri = os.Getenv(uriEnv)
	if uri == "" {
		t.Skipf("%s not set", uriEnv)
	}
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	dbName = fmt.Sprintf("clued_sessions_test_%d_%d", time.Now().UnixNano(), dbCounter.Add(1))
	t.Cleanup(func() {
		ctx := context.Background()
		if err := client.Database(dbName).Drop(ctx); err != nil {
			t.Errorf("drop %s: %v", dbName, err)
		}
		_ = client.Disconnect(ctx)
	})
	return uri, dbName, client
}

func TestConformance(t *testing.T) {
	sessiontest.Run(t, func(t *testing.T) session.Store { return connected(t, &bytes.Buffer{}) })
}

func TestRestampConformance(t *testing.T) {
	sessiontest.RunRestamp(t, func(t *testing.T) session.Store {
		return connected(t, &bytes.Buffer{}, mongosession.WithRestamp())
	})
}

// connected is a store on a database of its own, logging to logs.
func connected(t *testing.T, logs io.Writer, opts ...mongosession.Option) *mongosession.Store {
	t.Helper()
	uri, dbName, _ := testDB(t)
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName}, opts...)
	s.Logger = slog.New(slog.NewTextHandler(logs, nil))
	if err := s.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s
}

// What is left out is logged once per write, with neither its content nor
// the account that holds it; what else fails in the same write still does.
func TestAWriteLeftOutIsLogged(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	s := connected(t, &logs)
	line := func(acc, sid string, seq int, content any) session.TranscriptLine {
		return session.TranscriptLine{SessionID: sid, Seq: seq, AccountID: acc, Line: map[string]any{"text": content}}
	}
	if err := s.UpsertTranscriptLines(ctx, []session.TranscriptLine{line("holder", "s1", 0, "x"), line("holder", "s1", 1, "x")}); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if err := s.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		line("writer", "s1", 0, "some words"), line("writer", "s1", 1, "some words"), line("writer", "s2", 0, "some words"),
	}); err != nil {
		t.Fatalf("a line left out failed the write: %v", err)
	}
	out := logs.String()
	for _, want := range []string{"level=WARN", "collection=transcript_lines", "account_id=writer", "session_id=s1", "documents=2", "sessions=1"} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %s: %q", want, out)
		}
	}
	if strings.Count(out, "\n") != 1 || strings.Contains(out, "holder") || strings.Contains(out, "some words") {
		t.Errorf("log = %q, want one line without the holder or the content", out)
	}

	// Lines left out for their session's record and lines left out for the
	// key itself are one line of the log.
	if err := s.UpsertSession(ctx, session.Session{SessionID: "s4", AccountID: "holder", LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if err := s.UpsertTranscriptLines(ctx, []session.TranscriptLine{line("writer", "s1", 0, "x"), line("writer", "s4", 0, "x"), line("writer", "s4", 1, "x")}); err != nil {
		t.Fatal(err)
	}
	if out := logs.String(); strings.Count(out, "\n") != 1 || !strings.Contains(out, "documents=3") || !strings.Contains(out, "sessions=2") {
		t.Errorf("log = %q, want one line for the 3 documents of 2 sessions", out)
	}

	// A document over MongoDB's 16 MiB is an error beside the one left out.
	err := s.UpsertTranscriptLines(ctx, []session.TranscriptLine{line("writer", "s1", 0, "x"), line("writer", "s3", 0, strings.Repeat("x", 17<<20))})
	if err == nil {
		t.Error("a line that could not be stored was reported as stored")
	}
}

// A line above MongoDB's 16 MiB for a document is session.ErrTooLarge, whoever
// holds its session: the answer tells an account nothing of another one's.
func TestMongoRefusesALargeLine(t *testing.T) {
	ctx := context.Background()
	s := connected(t, &bytes.Buffer{})
	for sid, account := range map[string]string{"own": "acc", "theirs": "other"} {
		if err := s.UpsertSession(ctx, session.Session{SessionID: sid, AccountID: account, LastSeen: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	writes := map[string]func(l session.SubagentLine) error{
		"UpsertTranscriptLines": func(l session.SubagentLine) error {
			return s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: l.SessionID, Seq: l.Seq, AccountID: l.AccountID, Line: l.Line, Original: l.Original}})
		},
		"UpsertSubagentLine":  func(l session.SubagentLine) error { return s.UpsertSubagentLine(ctx, l) },
		"UpsertSubagentLines": func(l session.SubagentLine) error { return s.UpsertSubagentLines(ctx, []session.SubagentLine{l}) },
	}
	half := strings.Repeat("x", 9<<20)
	for name, write := range writes {
		for _, sid := range []string{"free", "own", "theirs"} {
			l := session.SubagentLine{SessionID: sid, SubagentID: name, AccountID: "acc", Line: map[string]any{"text": half}}
			whole := l
			whole.Original = half
			err := write(whole)
			if err == nil || err.Error() != session.ErrTooLarge.Error() || !errors.Is(err, session.ErrTooLarge) {
				t.Errorf("%s, session %s: err = %.300v, want ErrTooLarge", name, sid, err)
			}
			if err := write(l); err != nil {
				t.Errorf("%s, session %s, without the original: %.300v", name, sid, err)
			}
		}
	}

	// A line that no document can hold is refused in the same way: one with a
	// NUL in a key, and one with more than the 180 levels of a document.
	deep := func(n int) (v any) {
		for range n {
			v = []any{v}
		}
		return v
	}
	for name, write := range writes {
		for _, sid := range []string{"free", "own", "theirs"} {
			for what, line := range map[string]any{"a key with a NUL": map[string]any{"x": []any{map[string]any{"a\x00b": 1}}}, "180 levels": deep(180), "9000 levels": deep(9000)} {
				l := session.SubagentLine{SessionID: sid, SubagentID: name, AccountID: "acc", Seq: 2, Line: line}
				if err := write(l); !errors.Is(err, session.ErrTooLarge) {
					t.Errorf("%s, session %s, %s: err = %.300v, want ErrTooLarge", name, sid, what, err)
				}
			}
			if err := write(session.SubagentLine{SessionID: sid, SubagentID: name, AccountID: "acc", Seq: 2, Line: deep(179)}); err != nil {
				t.Errorf("%s, session %s, 179 levels: %.300v", name, sid, err)
			}
		}
	}

	// What an enricher added to the document counts as well. Only the account
	// of the document can meet that.
	for name, col := range map[string]string{"UpsertTranscriptLines": "transcript_lines", "UpsertSubagentLines": "subagent_lines"} {
		l := session.SubagentLine{SessionID: "own", SubagentID: "grown", AccountID: "acc", Seq: 1, Line: map[string]any{"text": "small"}}
		if err := writes[name](l); err != nil {
			t.Fatal(err)
		}
		docs, err := s.Unenriched(ctx, col, "none", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			if fmt.Sprint(d["seq"]) == "1" {
				if err := s.SetEnrichment(ctx, col, d["_id"], "none", half); err != nil {
					t.Fatal(err)
				}
			}
		}
		// MongoDB has another code for a document just above the limit.
		for _, size := range []int{7<<20 + 8<<10, 9 << 20} {
			l.Line = map[string]any{"text": half[:size]}
			if err := writes[name](l); !errors.Is(err, session.ErrTooLarge) {
				t.Errorf("%s of %d bytes over a document that has grown: err = %.300v, want ErrTooLarge", name, size, err)
			}
		}
		other := l
		other.AccountID = "other"
		if err := writes[name](other); err != nil {
			t.Errorf("%s of another account over it: %.300v", name, err)
		}
	}
}

// Behind the line records a line that fits only without its original text is
// stored so, and the batch around it whole.
func TestMongoKeepsALargeLineWithoutItsOriginal(t *testing.T) {
	ctx := context.Background()
	st := linestore.Wrap(connected(t, &bytes.Buffer{}))
	line := func(seq, size int) session.TranscriptLine {
		text := strings.Repeat("x", size)
		return session.TranscriptLine{SessionID: "s1", Seq: seq, AccountID: "acc", Agent: session.AgentCodex, Cwd: "/work",
			Line: map[string]any{"text": text}, Original: fmt.Sprintf(`{ "text": %q}`, text)}
	}
	err := st.UpsertTranscriptLines(ctx, []session.TranscriptLine{line(0, 1), line(1, 9<<20), line(2, 17<<20), line(3, 1)})
	var refused session.LinesTooLarge
	if !errors.As(err, &refused) || !reflect.DeepEqual(refused.Seqs, []int{2}) {
		t.Fatalf("err = %.300v, want line 2 named", err)
	}
	got, err := st.OriginalLines(ctx, session.OriginalQuery{AccountID: "acc", SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	const small = `{ "text": "x"}`
	if want := []session.OriginalLine{{Seq: 0, Original: small}, {Seq: 1}, {Seq: 3, Original: small}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the originals = %.300v, want %v", got, want)
	}
}

func TestConnectTwiceLeavesOneViewWithPipeline(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	t.Cleanup(func() { _ = s.Close(ctx) })
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("first Connect: %v", err)
	}
	// A view left behind with a stale pipeline must be replaced, not kept.
	stale := bson.D{{Key: "collMod", Value: "session_full"}, {Key: "viewOn", Value: "sessions"}, {Key: "pipeline", Value: bson.A{}}}
	if err := client.Database(dbName).RunCommand(ctx, stale).Err(); err != nil {
		t.Fatalf("make view stale: %v", err)
	}
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("second Connect: %v", err)
	}

	specs, err := client.Database(dbName).ListCollectionSpecifications(ctx, bson.D{{Key: "name", Value: "session_full"}})
	if err != nil {
		t.Fatalf("list collections: %v", err)
	}
	if len(specs) != 1 {
		t.Fatalf("session_full listed %d times, want 1", len(specs))
	}
	if specs[0].Type != "view" {
		t.Errorf("session_full type = %q, want view", specs[0].Type)
	}
	var opts struct {
		ViewOn   string
		Pipeline []struct {
			Lookup struct{ From string } `bson:"$lookup"`
		}
	}
	if err := bson.Unmarshal(specs[0].Options, &opts); err != nil {
		t.Fatalf("decode options: %v", err)
	}
	if opts.ViewOn != "sessions" {
		t.Errorf("viewOn = %q, want sessions", opts.ViewOn)
	}
	if len(opts.Pipeline) != 4 {
		t.Fatalf("pipeline has %d stages, want 4", len(opts.Pipeline))
	}
	var froms []string
	for _, stage := range opts.Pipeline {
		froms = append(froms, stage.Lookup.From)
	}
	if got := strings.Join(froms, ","); got != "transcript_lines,subagent_lines,blobs,hook_events" {
		t.Errorf("lookup order = %s", got)
	}
}

func TestExistingNonUniqueIndexIsAWarningNotAnError(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	_, err := client.Database(dbName).Collection("transcript_lines").Indexes().CreateOne(ctx,
		mongo.IndexModel{Keys: bson.D{{Key: "session_id", Value: 1}, {Key: "seq", Value: 1}}})
	if err != nil {
		t.Fatalf("seed index: %v", err)
	}

	var logs bytes.Buffer
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	t.Cleanup(func() { _ = s.Close(ctx) })
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect returned an error: %v", err)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "transcript_lines") {
		t.Errorf("expected a logged index warning for transcript_lines, got %q", out)
	}
	if n := strings.Count(out, "level=WARN"); n != 1 {
		t.Errorf("got %d warnings, want exactly 1: %s", n, out)
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	uri, dbName, _ := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	for i := 1; i <= 2; i++ {
		if err := s.Close(ctx); err != nil {
			t.Fatalf("Close #%d: %v", i, err)
		}
	}
}

func TestHookEventIDsWithNonObjectIDAndUTCDates(t *testing.T) {
	uri, dbName, _ := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	t.Cleanup(func() { _ = s.Close(ctx) })
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := s.InsertHookEvent(ctx, session.Doc{"_id": "custom-id", "session_id": "s1", "account_id": "acc", "created_at": at,
		"agent_event": map[string]any{"v": 1, "agent": "claude-code", "kind": "tool.pre", "tool": map[string]any{"name": "Read", "call_id": "tu1"}}}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	ids, err := s.HookEventIDsByToolUse(ctx, "acc", "s1", []string{"tu1"})
	if err != nil || len(ids) != 1 || ids[0] != "custom-id" {
		t.Errorf("ids = %v, err = %v, want [custom-id]", ids, err)
	}
	docs, err := s.Unenriched(ctx, "hook_events", "probe", 1)
	if err != nil || len(docs) != 1 {
		t.Fatalf("Unenriched = %v, %v", docs, err)
	}
	if got := docs[0]["created_at"].(time.Time); got.Location() != time.UTC || !got.Equal(at) {
		t.Errorf("created_at = %v (%v), want %v in UTC", got, got.Location(), at)
	}
}

func TestFullSessionDoesNotDependOnTheView(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	t.Cleanup(func() { _ = s.Close(ctx) })
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	host := &session.HostInfo{Hostname: "h"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: time.Now()}))
	must(s.UpsertTranscriptLines(ctx, []session.TranscriptLine{
		{SessionID: "s1", Seq: 1, Line: map[string]any{"type": "b"}, AccountID: "acc", Host: host},
		{SessionID: "s1", Seq: 0, Line: map[string]any{"type": "a"}, AccountID: "acc", Host: host},
	}))
	must(s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "z", Seq: 0, Line: map[string]any{}, AccountID: "acc", Host: host}))
	must(s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "a", Seq: 0, Line: map[string]any{}, AccountID: "acc", Host: host}))
	must(s.UpsertBlob(ctx, session.Blob{SessionID: "s1", BlobType: "t", Name: "n", Content: "big", AccountID: "acc"}))
	must(s.InsertHookEvent(ctx, session.Doc{"session_id": "s1", "account_id": "acc", "type": "x", "created_at": time.Now()}))
	if err := client.Database(dbName).Collection("session_full").Drop(ctx); err != nil {
		t.Fatalf("drop view: %v", err)
	}

	full, err := s.FullSession(ctx, "acc", "s1")
	if err != nil {
		t.Fatalf("FullSession without the view: %v", err)
	}

	lines, _ := full["transcript_lines"].([]any)
	if len(lines) != 2 || lines[0].(map[string]any)["seq"] != int64(0) && lines[0].(map[string]any)["seq"] != int32(0) {
		t.Fatalf("transcript_lines = %#v", full["transcript_lines"])
	}
	subs, _ := full["subagent_lines"].([]any)
	if len(subs) != 2 || subs[0].(map[string]any)["subagent_id"] != "a" {
		t.Fatalf("subagent_lines = %#v", full["subagent_lines"])
	}
	blobs, _ := full["blobs"].([]any)
	events, _ := full["hook_events"].([]any)
	if len(blobs) != 1 || len(events) != 1 {
		t.Fatalf("blobs = %#v, hook_events = %#v", full["blobs"], full["hook_events"])
	}
	for name, list := range map[string][]any{"transcript_lines": lines, "subagent_lines": subs, "blobs": blobs, "hook_events": events} {
		for _, e := range list {
			d := e.(map[string]any)
			for _, stripped := range []string{"_id", "session_id", "account_id"} {
				if _, ok := d[stripped]; ok {
					t.Errorf("%s keeps %s: %#v", name, stripped, d)
				}
			}
		}
	}
	if _, ok := lines[0].(map[string]any)["host"]; ok {
		t.Errorf("transcript line keeps host")
	}
	if _, ok := blobs[0].(map[string]any)["content"]; ok {
		t.Errorf("blob keeps content")
	}
	if _, ok := full["_id"]; ok {
		t.Errorf("session keeps _id")
	}
}

func TestRetentionDaysCreateChangeAndDropTheTTLIndexes(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	expiry := func(collection string) (int64, bool) {
		cur, err := client.Database(dbName).Collection(collection).Indexes().List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var specs []bson.M
		if err := cur.All(ctx, &specs); err != nil {
			t.Fatal(err)
		}
		for _, spec := range specs {
			if spec["name"] == "retention_ttl" {
				switch v := spec["expireAfterSeconds"].(type) {
				case int32:
					return int64(v), true
				case int64:
					return v, true
				case float64:
					return int64(v), true
				}
			}
		}
		return 0, false
	}
	connect := func(days int) {
		s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName, RetentionDays: days})
		s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
		if err := s.Connect(ctx); err != nil {
			t.Fatalf("Connect: %v", err)
		}
		_ = s.Close(ctx)
	}
	connect(30)
	for _, c := range []string{"sessions", "hook_events", "transcript_lines", "subagent_lines", "blobs"} {
		if got, ok := expiry(c); !ok || got != 30*86400 {
			t.Errorf("%s: expiry = %d, %v; want 30 days", c, got, ok)
		}
	}
	connect(7)
	if got, ok := expiry("transcript_lines"); !ok || got != 7*86400 {
		t.Errorf("after a change: expiry = %d, %v; want 7 days", got, ok)
	}
	connect(0)
	if _, ok := expiry("transcript_lines"); ok {
		t.Error("retention off left the TTL index")
	}
}

// A session written before live_state_seen_at existed orders live-state
// writes by its live_state_at; a reason that looks like a field path is
// stored as text; a write in the stored millisecond is a tie, not later.
func TestLiveStateOrderOnARecordWithoutSeenAt(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	t.Cleanup(func() { _ = s.Close(ctx) })
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if _, err := client.Database(dbName).Collection("sessions").InsertOne(ctx, bson.D{
		{Key: "session_id", Value: "old"}, {Key: "account_id", Value: "acc"},
		{Key: "live_state", Value: "waiting"}, {Key: "live_state_at", Value: at}, {Key: "live_state_reason", Value: "Stop"},
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	set := func(state, reason string, when time.Time) (string, bool) {
		t.Helper()
		previous, changed, err := s.SetLiveState(ctx, "acc", "old", state, reason, when)
		if err != nil {
			t.Fatalf("SetLiveState: %v", err)
		}
		return previous, changed
	}
	if previous, changed := set("working", "PreToolUse", at.Add(-time.Minute)); previous != "waiting" || changed {
		t.Errorf("older write = %q, %v; want waiting, false", previous, changed)
	}
	if previous, changed := set("working", "$account_id", at.Add(time.Minute+500*time.Microsecond)); previous != "waiting" || !changed {
		t.Errorf("newer write = %q, %v; want waiting, true", previous, changed)
	}
	if previous, changed := set("working", "PostToolUse", at.Add(time.Minute+900*time.Microsecond)); previous != "working" || changed {
		t.Errorf("same state in the same millisecond = %q, %v; want working, false", previous, changed)
	}
	doc, err := s.GetSession(ctx, "acc", "old")
	if err != nil {
		t.Fatal(err)
	}
	if doc["live_state"] != "working" || doc["live_state_reason"] != "$account_id" {
		t.Errorf("session = %v", doc)
	}
	if got, _ := doc["live_state_at"].(time.Time); !got.Equal(at.Add(time.Minute)) {
		t.Errorf("live_state_at = %v, want %v", doc["live_state_at"], at.Add(time.Minute))
	}
}

// TestBlobsOfTypeIsServedByAnIndex checks that the BlobsOfType query (the
// same filter, projection and sort) is an index scan of
// {session_id, blob_type, name} with no sort stage.
func TestBlobsOfTypeIsServedByAnIndex(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if err := s.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })
	for i := range 20 {
		for _, typ := range []string{"subagent-meta", "file-history", "tool-result"} {
			b := session.Blob{SessionID: "s1", BlobType: typ, Name: fmt.Sprintf("n%02d", i), Content: "x", Encoding: "utf8", AccountID: "acc"}
			if err := s.UpsertBlob(ctx, b); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got, err := s.BlobsOfType(ctx, "acc", "s1", "subagent-meta"); err != nil || len(got) != 20 {
		t.Fatalf("BlobsOfType: %d, %v", len(got), err)
	}
	var out bson.M
	err := client.Database(dbName).RunCommand(ctx, bson.D{
		{Key: "explain", Value: bson.D{
			{Key: "find", Value: "blobs"},
			{Key: "filter", Value: bson.D{{Key: "session_id", Value: "s1"}, {Key: "blob_type", Value: "subagent-meta"}, {Key: "account_id", Value: "acc"}}},
			{Key: "projection", Value: bson.D{{Key: "_id", Value: 0}}},
			{Key: "sort", Value: bson.D{{Key: "name", Value: 1}}},
		}},
		{Key: "verbosity", Value: "queryPlanner"},
	}).Decode(&out)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := bson.MarshalExtJSON(bson.M{"plan": out["queryPlanner"]}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	plan := string(raw)
	plan = plan[strings.Index(plan, `"winningPlan"`):]
	if i := strings.Index(plan, `"rejectedPlans"`); i >= 0 {
		plan = plan[:i]
	}
	if !strings.Contains(plan, `"IXSCAN"`) || !strings.Contains(plan, `"session_id_1_blob_type_1_name_1"`) || strings.Contains(plan, `"SORT"`) {
		t.Errorf("winning plan does not use the blob index without sorting: %s", plan)
	}
}

// TestBashEventsIsSortedByItsIndex checks that the BashEvents query without
// a session filter (search_commands over the whole account: the same
// filter and sort) is an index scan of {account_id, agent_event.tool.kind,
// created_at desc, _id} with no sort stage.
func TestBashEventsIsSortedByItsIndex(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if err := s.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })
	var out bson.M
	err := client.Database(dbName).RunCommand(ctx, bson.D{
		{Key: "explain", Value: bson.D{
			{Key: "find", Value: "hook_events"},
			{Key: "filter", Value: bson.D{{Key: "account_id", Value: "acc"}, {Key: "agent_event.tool.kind", Value: "shell"},
				{Key: "agent_event.tool.command", Value: bson.D{{Key: "$regex", Value: "git"}, {Key: "$options", Value: "i"}}}}},
			{Key: "sort", Value: bson.D{{Key: "created_at", Value: -1}, {Key: "_id", Value: 1}}},
		}},
		{Key: "verbosity", Value: "queryPlanner"},
	}).Decode(&out)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := bson.MarshalExtJSON(bson.M{"plan": out["queryPlanner"]}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	plan := string(raw)
	plan = plan[strings.Index(plan, `"winningPlan"`):]
	if i := strings.Index(plan, `"rejectedPlans"`); i >= 0 {
		plan = plan[:i]
	}
	if !strings.Contains(plan, `"account_id_1_agent_event.tool.kind_1_created_at_-1__id_1"`) || strings.Contains(plan, `"SORT"`) {
		t.Errorf("winning plan does not sort by the tool.kind index: %s", plan)
	}
}

// TestHookEventIDsByToolUseIsServedByAnIndex checks that the lookup's query
// within a session (the same filter and projection) reads only the account's
// events of that session through {account_id, session_id, created_at desc},
// also for the events stored without an account.
func TestHookEventIDsByToolUseIsServedByAnIndex(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if err := s.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })
	// Three accounts share the session id, so {session_id} alone reads three
	// times what the account's index does.
	for i := range 60 {
		ev := session.Doc{"session_id": fmt.Sprintf("s%d", i%2), "created_at": time.Now(),
			"agent_event": map[string]any{"v": 1, "agent": "codex", "kind": "tool.pre", "tool": map[string]any{"name": "t", "call_id": fmt.Sprintf("c%d", i)}}}
		if account := []string{"acc", "other", ""}[i%3]; account != "" {
			ev["account_id"] = account
		}
		if err := s.InsertHookEvent(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	for name, account := range map[string]any{"an account": "acc", "no account": bson.D{{Key: "$in", Value: bson.A{nil, ""}}}} {
		var out struct {
			QueryPlanner   struct{ WinningPlan bson.M }
			ExecutionStats struct{ TotalDocsExamined, TotalKeysExamined int }
		}
		err := client.Database(dbName).RunCommand(ctx, bson.D{
			{Key: "explain", Value: bson.D{
				{Key: "find", Value: "hook_events"},
				{Key: "filter", Value: bson.D{{Key: "account_id", Value: account}, {Key: "agent_event.tool.call_id", Value: bson.D{{Key: "$in", Value: bson.A{"c0", "c2"}}}}, {Key: "session_id", Value: "s0"}}},
				{Key: "projection", Value: bson.D{{Key: "_id", Value: 1}}},
			}},
			{Key: "verbosity", Value: "executionStats"},
		}).Decode(&out)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := bson.MarshalExtJSON(out.QueryPlanner.WinningPlan, false, false)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"account_id_1_session_id_1_created_at_-1"`) {
			t.Errorf("%s: winning plan does not use the account and session index: %s", name, raw)
		}
		if out.ExecutionStats.TotalDocsExamined != 10 {
			t.Errorf("%s: %d documents examined, want the session's 10 of the account", name, out.ExecutionStats.TotalDocsExamined)
		}
	}
}

// TestLastModelBeforeIsServedByAnIndex checks that the lookup's query (the
// same filter, projection, sort and limit) walks an index in seq order, with
// no blocking sort, and stops at the newest line that names a model, for an account
// and for the lines stored without one or with an empty one.
func TestLastModelBeforeIsServedByAnIndex(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if err := s.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })
	coll := client.Database(dbName).Collection("transcript_lines")
	at := time.Now()
	var docs []any
	for i := range 400 {
		d := bson.M{"session_id": fmt.Sprintf("s%d", i%2), "seq": i, "created_at": at, "line": bson.M{"type": "assistant", "message": bson.M{"model": fmt.Sprintf("m%d", i)}}}
		if i%3 == 0 { // the others are from before there were records
			d["agent_line"] = bson.M{"model": fmt.Sprintf("m%d", i)}
		}
		switch i / 2 % 4 {
		case 0:
			d["account_id"] = "acc"
		case 1:
			d["account_id"] = "other"
		case 2:
			d["account_id"] = "" // stored as is; a store write leaves it out
		}
		docs = append(docs, d)
	}
	if _, err := coll.InsertMany(ctx, docs); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, account string
		filter        any
		want          string
	}{
		{"an account", "acc", "acc", "m392"},
		{"no account or an empty one", "", bson.D{{Key: "$in", Value: bson.A{nil, ""}}}, "m398"},
	} {
		if got, err := s.LastModelBefore(ctx, c.account, "s0", -1, time.Time{}); err != nil || got != c.want {
			t.Errorf("%s: model = %q, %v, want %q", c.name, got, err, c.want)
		}
		for _, bound := range []bson.D{{}, {{Key: "seq", Value: bson.D{{Key: "$lt", Value: 350}}}}, {{Key: "created_at", Value: bson.D{{Key: "$lte", Value: at}}}}} {
			filter := append(bson.D{{Key: "account_id", Value: c.filter}, {Key: "session_id", Value: "s0"}, {Key: "$or", Value: bson.A{
				bson.D{{Key: "agent_line.model", Value: bson.D{{Key: "$gt", Value: ""}}}, {Key: "line.payload.thread_id", Value: bson.D{{Key: "$in", Value: bson.A{nil, "", "s0"}}}}},
				bson.D{{Key: "agent_line", Value: bson.D{{Key: "$exists", Value: false}}}, {Key: "agent", Value: bson.D{{Key: "$exists", Value: false}}}, {Key: "line.type", Value: "assistant"},
					{Key: "line.message.model", Value: bson.D{{Key: "$exists", Value: true}, {Key: "$nin", Value: bson.A{"", session.SyntheticModel}}}}},
			}}}, bound...)
			var out struct {
				QueryPlanner   struct{ WinningPlan bson.M }
				ExecutionStats struct{ TotalDocsExamined int }
			}
			err := client.Database(dbName).RunCommand(ctx, bson.D{
				{Key: "explain", Value: bson.D{
					{Key: "find", Value: "transcript_lines"},
					{Key: "filter", Value: filter},
					{Key: "projection", Value: bson.D{{Key: "_id", Value: 0}, {Key: "agent_line.model", Value: 1}, {Key: "line.message.model", Value: 1}}},
					{Key: "sort", Value: bson.D{{Key: "seq", Value: -1}}},
					{Key: "limit", Value: 1},
				}},
				{Key: "verbosity", Value: "executionStats"},
			}).Decode(&out)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := bson.MarshalExtJSON(out.QueryPlanner.WinningPlan, false, false)
			if err != nil {
				t.Fatal(err)
			}
			plan := string(raw)
			if strings.Contains(plan, `"COLLSCAN"`) || strings.Contains(plan, `"stage":"SORT"`) || !strings.Contains(plan, `session_id_1_seq_1"`) {
				t.Errorf("%s, %v: not walked in seq order through an index: %s", c.name, bound, plan)
			}
			// At most the session's few newest lines, not its 200.
			if out.ExecutionStats.TotalDocsExamined > 8 {
				t.Errorf("%s, %v: %d documents examined", c.name, bound, out.ExecutionStats.TotalDocsExamined)
			}
		}
	}
}

func TestAgentEventIndexesAndNullScan(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if err := s.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = s.Close(ctx) }()
	cur, err := client.Database(dbName).Collection("hook_events").Indexes().List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var specs []bson.M
	if err := cur.All(ctx, &specs); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, spec := range specs {
		have[fmt.Sprint(spec["name"])] = true
	}
	for _, name := range []string{
		"agent_event.v_1__id_1",
		"account_id_1_agent_event.kind_1_created_at_1",
		"account_id_1_agent_event.tool.files.path_1",
		"account_id_1_agent_event.tool.kind_1_created_at_-1__id_1",
	} {
		if !have[name] {
			t.Errorf("hook_events index %s missing; have %v", name, have)
		}
	}
}

func TestSessionFullHidesTheRecord(t *testing.T) {
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	t.Cleanup(func() { _ = s.Close(ctx) })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Connect(ctx))
	rec := &record.Record{V: 1, Agent: "codex", Native: "compacted"}
	must(s.UpsertSession(ctx, session.Session{SessionID: "s1", AccountID: "acc", LastSeen: time.Now()}))
	must(s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", Line: map[string]any{"type": "compacted"}, AccountID: "acc", Agent: "codex", AgentLine: rec, Original: "{}", OriginalBytes: 9}}))
	must(s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "a", Line: map[string]any{"type": "compacted"}, AccountID: "acc", Agent: "codex", AgentLine: rec, Original: "{}", OriginalBytes: 9}))

	db := client.Database(dbName)
	var full bson.M
	must(db.Collection("session_full").FindOne(ctx, bson.D{{Key: "session_id", Value: "s1"}}).Decode(&full))
	for _, collection := range []string{"transcript_lines", "subagent_lines"} {
		if n, err := db.Collection(collection).CountDocuments(ctx, bson.D{{Key: "agent_line.native", Value: "compacted"}, {Key: "original", Value: "{}"}, {Key: "original_bytes", Value: 9}}); err != nil || n != 1 {
			t.Fatalf("%s: %d lines have the record and the original, %v; want 1", collection, n, err)
		}
		list, _ := full[collection].(bson.A)
		if len(list) != 1 {
			t.Fatalf("%s = %#v, want one line", collection, full[collection])
		}
		raw, err := bson.MarshalExtJSON(list[0], false, false)
		must(err)
		if text := string(raw); strings.Contains(text, "agent_line") || strings.Contains(text, "original") || !strings.Contains(text, `"agent":"codex"`) {
			t.Errorf("%s through the view = %s, want the agent, no agent_line and no original", collection, text)
		}
	}
}

// Earlier versions stored the address as git gave it.
// originStore is a store on a database of its own whose sessions, one for each
// document, have a session_id of "1", "2" and so on. Connect left them alone.
func originStore(t *testing.T, docs ...bson.D) (*mongosession.Store, *mongo.Collection, *bytes.Buffer) {
	t.Helper()
	uri, dbName, client := testDB(t)
	ctx := context.Background()
	sessions := client.Database(dbName).Collection("sessions")
	for i, d := range docs {
		if _, err := sessions.InsertOne(ctx, append(bson.D{{Key: "session_id", Value: strconv.Itoa(i + 1)}}, d...)); err != nil {
			t.Fatal(err)
		}
	}
	logs := &bytes.Buffer{}
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	s.Logger = slog.New(slog.NewTextHandler(logs, nil))
	t.Cleanup(func() { _ = s.Close(ctx) })
	if err := s.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	for i, d := range docs {
		got := originOf(t, sessions, strconv.Itoa(i+1))
		for _, e := range d {
			if !reflect.DeepEqual(got[e.Key], e.Value) {
				t.Errorf("Connect changed session %d: %s is %v, was %v", i+1, e.Key, got[e.Key], e.Value)
			}
		}
	}
	return s, sessions, logs
}

func originOf(t *testing.T, sessions *mongo.Collection, id string) bson.M {
	t.Helper()
	var d bson.M
	if err := sessions.FindOne(context.Background(), bson.D{{Key: "session_id", Value: id}}).Decode(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

func origin(address any, more ...bson.E) bson.D {
	return append(bson.D{{Key: "git_origin", Value: address}}, more...)
}

func slug(s any) bson.E { return bson.E{Key: "project_slug", Value: s} }

func TestCleanOriginsTakesLoginsOutOfStoredOrigins(t *testing.T) {
	cases := []struct {
		stored       bson.D
		origin, slug any
	}{
		{origin("https://me:secret@example.com/a/b.git", slug("example.com__a__b")), "https://example.com/a/b.git", "example.com__a__b"},
		{origin("https://me:secret@example.com/a/b.git", slug("own__name")), "https://example.com/a/b.git", "own__name"},
		{origin("https://me:secret@example.com/a/b.git"), "https://example.com/a/b.git", nil},
		// What an earlier version made of an address that url.Parse refuses,
		// and of one behind another.
		{origin("https://me:se%cret@example.com/a/b.git", slug("me-se-cret-example.com__a__b")), "https://example.com/a/b.git", "example.com__a__b"},
		{origin("https://me:se%cret@example.com/a/b.git", slug("own__name")), "https://example.com/a/b.git", "own__name"},
		{origin("https://proxy.example/https://me:secret@example.com/a", slug("proxy.example__https-__me-secret-example.com__a")),
			"https://proxy.example/https://example.com/a", "proxy.example__https-__example.com__a"},
		{origin("https://example.com/a/b.git?token=secret", slug("example.com__a__b")), "https://example.com/a/b.git", "example.com__a__b"},
		{origin("ssh://me:secret@example.com/a"), "ssh://me@example.com/a", nil},
		{origin("ssh://git@example.com/a/b.git", slug("s")), "ssh://git@example.com/a/b.git", "s"},
		{origin("git@example.com:a/b.git"), "git@example.com:a/b.git", nil},
		{origin("https://example.com/a@b.git"), "https://example.com/a@b.git", nil},
		// Not a string: nothing clued wrote.
		{origin(int32(7)), int32(7), nil},
		{origin(bson.A{"https://me:secret@example.com/a/b.git"}), bson.A{"https://me:secret@example.com/a/b.git"}, nil},
		{origin("https://$me:secret@example.com/$a"), "https://example.com/$a", nil},
		{bson.D{}, nil, nil},
	}
	var docs []bson.D
	for _, c := range cases {
		docs = append(docs, c.stored)
	}
	s, sessions, logs := originStore(t, docs...)
	for range 2 { // the second time there is nothing left to do
		if err := s.CleanOrigins(context.Background()); err != nil {
			t.Fatal(err)
		}
		for i, c := range cases {
			d := originOf(t, sessions, strconv.Itoa(i+1))
			if !reflect.DeepEqual(d["git_origin"], c.origin) || d["project_slug"] != c.slug {
				t.Errorf("%v became %v, %v, want %v, %v", c.stored, d["git_origin"], d["project_slug"], c.origin, c.slug)
			}
			if _, has := d["project_slug"]; has != (c.slug != nil) {
				t.Errorf("%v: project_slug present: %v", c.stored, has)
			}
		}
	}
	if logs.Len() > 0 {
		t.Errorf("it logged: %s", logs)
	}
}

// More addresses than one batch of the cursor holds.
func TestCleanOriginsReadsEveryAddress(t *testing.T) {
	var docs []bson.D
	for i := range 250 {
		docs = append(docs, origin(fmt.Sprintf("https://me:secret%d@example.com/a/%d", i, i%200)))
	}
	s, sessions, _ := originStore(t, docs...)
	if err := s.CleanOrigins(context.Background()); err != nil {
		t.Fatal(err)
	}
	n, err := sessions.CountDocuments(context.Background(), bson.D{{Key: "git_origin", Value: bson.D{{Key: "$regex", Value: "@"}}}})
	if err != nil || n != 0 {
		t.Errorf("%d addresses still have a login (%v)", n, err)
	}
}

// The collection refuses a write to one record. The others are cleaned, also
// the ones with the same address, and the error does not name the login.
func TestCleanOriginsGoesOnAfterARecordThatFails(t *testing.T) {
	const address = "https://me:secret@example.com/a"
	s, sessions, logs := originStore(t, origin(address), origin(address), origin(address), origin("https://me:secret@example.com/z"))
	ctx := context.Background()
	if err := sessions.Database().RunCommand(ctx, bson.D{{Key: "collMod", Value: "sessions"},
		{Key: "validator", Value: bson.D{{Key: "session_id", Value: bson.D{{Key: "$ne", Value: "2"}}}}}}).Err(); err != nil {
		t.Fatal(err)
	}
	err := s.CleanOrigins(ctx)
	if err == nil || !strings.Contains(err.Error(), "1 ") || !strings.Contains(err.Error(), "121") {
		t.Errorf("the error is %v, want one that counts the record and has MongoDB's code 121", err)
	}
	if text := fmt.Sprint(err, logs); strings.Contains(text, "secret") {
		t.Errorf("it names the login: %s", text)
	}
	for id, want := range map[string]string{"1": "https://example.com/a", "2": address, "3": "https://example.com/a", "4": "https://example.com/z"} {
		if got := originOf(t, sessions, id)["git_origin"]; got != want {
			t.Errorf("session %s: %v, want %s", id, got, want)
		}
	}
}

func TestCleanOriginsStopsWithItsContext(t *testing.T) {
	s, sessions, _ := originStore(t, origin("https://me:secret@example.com/a"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.CleanOrigins(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("the error is %v", err)
	}
	if got := originOf(t, sessions, "1")["git_origin"]; got != "https://me:secret@example.com/a" {
		t.Errorf("it wrote %v", got)
	}
}

// Lines without an account have no account_id, or an empty one that an
// earlier version stored. Both are the empty account's, and nobody else's.
func TestOriginalsOfAnEmptyAccount(t *testing.T) {
	ctx := context.Background()
	uri, dbName, client := testDB(t)
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	if err := s.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close(ctx) }()
	line := func(of string) bson.D { return bson.D{{Key: "of", Value: of}} }
	text := func(of string) string { return `{ "of":"` + of + `" }` }
	for _, collection := range []string{"transcript_lines", "subagent_lines"} {
		docs := []any{
			bson.D{{Key: "session_id", Value: "s1"}, {Key: "subagent_id", Value: "a"}, {Key: "seq", Value: 0}, {Key: "line", Value: line("none")}, {Key: "original", Value: text("none")}},
			bson.D{{Key: "session_id", Value: "s1"}, {Key: "subagent_id", Value: "a"}, {Key: "seq", Value: 1}, {Key: "line", Value: line("empty")}, {Key: "original", Value: text("empty")}, {Key: "account_id", Value: ""}},
			bson.D{{Key: "session_id", Value: "s1"}, {Key: "subagent_id", Value: "a"}, {Key: "seq", Value: 2}, {Key: "line", Value: line("acc")}, {Key: "original", Value: text("acc")}, {Key: "account_id", Value: "acc"}},
		}
		if _, err := client.Database(dbName).Collection(collection).InsertMany(ctx, docs); err != nil {
			t.Fatal(err)
		}
	}
	for _, subagent := range []string{"", "a"} {
		for account, want := range map[string][]session.OriginalLine{
			"":      {{Original: text("none")}, {Seq: 1, Original: text("empty")}},
			"acc":   {{Seq: 2, Original: text("acc")}},
			"other": {},
		} {
			got, err := s.OriginalLines(ctx, session.OriginalQuery{AccountID: account, SessionID: "s1", SubagentID: subagent})
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("originals of account %q, subagent %q = %+v, %v; want %+v", account, subagent, got, err, want)
			}
		}
	}
}

// A server from before the original text writes a line again without touching
// it, so after a rollback the text of the earlier line is still there. It is
// not read as the line's, and the same line sent again through this version
// replaces or removes it, as PROTOCOL.md says (section 11.1, "Line
// documents").
func TestALineSentAgainAfterARollback(t *testing.T) {
	ctx := context.Background()
	uri, dbName, client := testDB(t)
	s := mongosession.New(session.Config{MongoURL: uri, DBName: dbName})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Connect(ctx))
	defer func() { _ = s.Close(ctx) }()
	masked := map[string]any{"a": "[MASKED]"}
	for collection, write := range map[string]func(line any, original string, originalBytes int) error{
		"transcript_lines": func(line any, original string, originalBytes int) error {
			return s.UpsertTranscriptLines(ctx, []session.TranscriptLine{{SessionID: "s1", AccountID: "acc", Agent: "codex", Line: line, Original: original, OriginalBytes: originalBytes}})
		},
		"subagent_lines": func(line any, original string, originalBytes int) error {
			return s.UpsertSubagentLine(ctx, session.SubagentLine{SessionID: "s1", SubagentID: "a", AccountID: "acc", Agent: "codex", Line: line, Original: original, OriginalBytes: originalBytes})
		},
	} {
		q := session.OriginalQuery{AccountID: "acc", SessionID: "s1"}
		if collection == "subagent_lines" {
			q.SubagentID = "a"
		}
		for _, again := range []session.OriginalLine{{Original: `{ "a":"[MASKED]" }`, OriginalBytes: 16}, {}} {
			must(write(map[string]any{"a": "secret"}, `{ "a":"secret" }`, 0))
			// What the older version's update does to the line.
			res, err := client.Database(dbName).Collection(collection).UpdateOne(ctx, bson.D{{Key: "session_id", Value: "s1"}}, bson.D{{Key: "$set", Value: bson.D{{Key: "line", Value: masked}, {Key: "agent", Value: "codex"}}}, {Key: "$unset", Value: bson.D{{Key: "agent_line", Value: ""}}}})
			must(err)
			if res.ModifiedCount != 1 {
				t.Fatalf("%s: the older version changed %d lines, want 1", collection, res.ModifiedCount)
			}
			got, err := s.OriginalLines(ctx, q)
			if want := []session.OriginalLine{{}}; err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: the original after the rollback = %+v, %v; want %+v", collection, got, err, want)
			}
			must(write(masked, again.Original, again.OriginalBytes))
			got, err = s.OriginalLines(ctx, q)
			if want := []session.OriginalLine{again}; err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: the original of the line sent again = %+v, %v; want %+v", collection, got, err, want)
			}
		}
	}
}
