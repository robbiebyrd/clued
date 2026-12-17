package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

// lockedBuffer is a bytes.Buffer safe for a command writing while the test
// reads.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// clientConfigFiles writes a clued config in remote mode for the server at
// addr and a repository config naming the project.
func clientConfigFiles(t *testing.T, addr, token, project string) (sessionConfig, repoConfig string) {
	t.Helper()
	for _, name := range []string{"CLUED_SERVER_URL", "CLUED_SERVER_TOKEN", "CLUED_SERVER_KEY", "CLUED_SERVER_CA_FILE", "CLUED_SERVER_INSECURE"} {
		t.Setenv(name, "")
	}
	dir := t.TempDir()
	sessionConfig = filepath.Join(dir, "config.json")
	raw, _ := json.Marshal(map[string]any{"serverUrl": "http://" + addr, "serverToken": token})
	if err := os.WriteFile(sessionConfig, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	repoConfig = filepath.Join(dir, "mind-palace.config.yaml")
	if err := os.WriteFile(repoConfig, []byte("remote:\n  project: "+project+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return sessionConfig, repoConfig
}

// waitForStreams polls /health until the hub has n streams.
func waitForStreams(t *testing.T, r *running, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, body := r.call(t, "GET", "/health", "", nil)
		if ev, ok := body["events"].(map[string]any); ok && ev["streams"].(float64) >= float64(n) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the hub never had %d streams", n)
}

func storeStory(t *testing.T, r *running, token, project, title string) string {
	t.Helper()
	status, body := r.call(t, "POST", "/api/v1/stories?project="+project, token, storyInput(t, title))
	if status != 201 {
		t.Fatalf("create story: %d %v", status, body)
	}
	fm := body["result"].(map[string]any)["frontMatter"].(map[string]any)
	return fm["id"].(string)
}

// storyInput is testdata/create-story.json with the title replaced.
func storyInput(t *testing.T, title string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../testdata/create-story.json")
	if err != nil {
		t.Fatal(err)
	}
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	in["frontMatter"].(map[string]any)["title"] = title
	return in
}

func TestTailPrintsJSONLines(t *testing.T) {
	clearServerEnv(t)
	tokens, raw, _ := tokenFile(t, "laptop", "alpha")
	r := startServer(t, serverRunOptions{Addr: "127.0.0.1:0", Tokens: tokens, EventsHealthStats: true}, nil)
	sessionConfig, repoConfig := clientConfigFiles(t, r.addr, raw, "alpha")

	app := New()
	out := &lockedBuffer{}
	var errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = out, &errb, strings.NewReader("")
	root := app.Root()
	root.SetArgs([]string{"--config", repoConfig, "events", "tail", "--session-config", sessionConfig, "--topics", "story"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()

	waitForStreams(t, r, 1)
	id := storeStory(t, r, raw, "alpha", "Tail me")
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "\n") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("tail: %v\n%s", err, errb.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("tail did not stop")
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("lines = %q (stderr %s)", lines, errb.String())
	}
	if err := events.ValidateEvent([]byte(lines[0])); err != nil {
		t.Errorf("line does not validate: %v", err)
	}
	var e struct {
		Type    string `json:"type"`
		Subject string `json:"subject"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &e); err != nil || e.Type != "cloud.clued.story.created" || e.Subject != id {
		t.Errorf("line %s: %+v %v", lines[0], e, err)
	}
}

func TestTailNeedsRemoteMode(t *testing.T) {
	for _, name := range []string{"CLUED_SERVER_URL", "CLUED_SERVER_TOKEN", "CLUED_SERVER_KEY"} {
		t.Setenv(name, "")
	}
	cfg := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfg, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	app := New()
	var out, errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
	if code := app.Run([]string{"events", "tail", "--session-config", cfg}); code != 2 {
		t.Fatalf("exit %d, stderr %s", code, errb.String())
	}
	if !strings.Contains(errb.String(), "remote mode") {
		t.Errorf("stderr %s", errb.String())
	}
}

// tail reconnects when the stream ends and resumes with the id of the last
// event it printed (Last-Event-ID), so nothing is printed twice.
func TestTailReconnectsWithLastEventID(t *testing.T) {
	event := func(seq int) string {
		e, err := events.Build(events.Spec{Type: "cloud.clued.story.deleted", Route: events.Route{Project: "alpha"}, Subject: "0001-abc", Data: map[string]any{"operation": "delete"}})
		if err != nil {
			t.Fatal(err)
		}
		e.Seq, e.Epoch, e.ID = int64(seq), "ep", "ep-"+strconv.Itoa(seq)
		raw, _ := json.Marshal(e)
		return "event: " + e.Type + "\nid: ep:" + strconv.Itoa(seq) + "\ndata: " + string(raw) + "\n\n"
	}
	var mu sync.Mutex
	var seen []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Last-Event-ID")+"|"+r.URL.Query().Get("topics")+"|"+r.Header.Get("X-Clued-Project")+"|"+r.Header.Get("Authorization"))
		n := len(seen)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: ready\ndata: {}\n\n")
		if n == 1 {
			io.WriteString(w, event(1)) // then the stream ends
			return
		}
		io.WriteString(w, event(2))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer ts.Close()
	sessionConfig, repoConfig := clientConfigFiles(t, strings.TrimPrefix(ts.URL, "http://"), "tok", "alpha")

	app := New()
	out := &lockedBuffer{}
	var errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = out, &errb, strings.NewReader("")
	root := app.Root()
	root.SetArgs([]string{"--config", repoConfig, "events", "tail", "--session-config", sessionConfig})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for strings.Count(out.String(), "\n") < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("tail: %v\n%s", err, errb.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"cluedseq":1`) || !strings.Contains(lines[1], `"cluedseq":2`) {
		t.Fatalf("lines = %q", lines)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) < 2 || seen[0] != "|*|alpha|Bearer tok" || seen[1] != "ep:1|*|alpha|Bearer tok" {
		t.Errorf("requests = %q", seen)
	}
}

func TestEventsConformanceCommand(t *testing.T) {
	clearServerEnv(t)
	path := filepath.Join(t.TempDir(), "tokens.json")
	tf := auth.OpenTokenFile(path)
	one, err := tf.Create("one", "", []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	two, err := tf.Create("two", "", []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	r := startServer(t, serverRunOptions{Addr: "127.0.0.1:0", Tokens: path}, nil)

	app := New()
	var out, errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
	code := app.Run([]string{"events", "conformance", "--url", "http://" + r.addr, "--token", one, "--other-token", two, "--project", "github.com__acme__app"})
	if code != 0 {
		t.Fatalf("exit %d\nstdout %s\nstderr %s", code, out.String(), errb.String())
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Failures []map[string]string `json:"failures"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil || !env.OK || env.Result.Failures == nil || len(env.Result.Failures) != 0 {
		t.Fatalf("output %s: %v", out.String(), err)
	}
	if strings.Contains(out.String()+errb.String(), one) {
		t.Error("the token was printed")
	}

	// A server that is not there: failures, exit 1.
	out.Reset()
	errb.Reset()
	app = New()
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
	if code := app.Run([]string{"events", "conformance", "--url", "http://127.0.0.1:1", "--token", "t", "--project", "p"}); code != 1 {
		t.Fatalf("exit %d against a closed port\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), `"failures"`) || !strings.Contains(out.String(), `"ok": false`) {
		t.Errorf("output %s", out.String())
	}
}

func TestServerRunEventFlags(t *testing.T) {
	clearServerEnv(t)
	tokens, _, _ := tokenFile(t, "t")
	var got []events.HubOptions
	newEventsHub = func(o events.HubOptions) events.Hub {
		got = append(got, o)
		return events.NewHub(o)
	}
	defer func() { newEventsHub = events.NewHub }()

	seen := resolveServerRun(t, "--tokens", tokens)
	if seen.HubOptions.RingEvents != 10000 || seen.HubOptions.RingBytes != 33554432 || seen.HubOptions.QueueLen != 256 {
		t.Errorf("defaults = %+v", seen.HubOptions)
	}
	t.Setenv("CLUED_SERVER_EVENTS_RING", "500")
	t.Setenv("CLUED_SERVER_EVENTS_RING_BYTES", "1048576")
	t.Setenv("CLUED_SERVER_EVENTS_QUEUE", "64")
	seen = resolveServerRun(t, "--tokens", tokens)
	if seen.HubOptions.RingEvents != 500 || seen.HubOptions.RingBytes != 1048576 || seen.HubOptions.QueueLen != 64 {
		t.Errorf("env = %+v", seen.HubOptions)
	}
	seen = resolveServerRun(t, "--tokens", tokens, "--events-ring", "7", "--events-ring-bytes", "4096", "--events-queue", "8")
	if seen.HubOptions.RingEvents != 7 || seen.HubOptions.RingBytes != 4096 || seen.HubOptions.QueueLen != 8 {
		t.Errorf("flags = %+v", seen.HubOptions)
	}
	// What runCluedServer gave the hub it built: the last run's flags.
	if len(got) != 3 {
		t.Fatalf("hubs built: %d", len(got))
	}
	if o := got[2]; o.RingEvents != 7 || o.RingBytes != 4096 || o.QueueLen != 8 || o.SingleTenant {
		t.Errorf("hub options = %+v", o)
	}

	for _, bad := range [][]string{{"--events-ring", "0"}, {"--events-queue", "-1"}, {"--events-ring-bytes", "x"}} {
		app := New()
		var out, errb bytes.Buffer
		app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
		if code := app.Run(append([]string{"server", "run", "--store", "memory", "--tokens", tokens}, bad...)); code != 2 {
			t.Errorf("%v: exit %d %s", bad, code, errb.String())
		}
	}
	t.Setenv("CLUED_SERVER_EVENTS_QUEUE", "lots")
	app := New()
	var out, errb bytes.Buffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
	if code := app.Run([]string{"server", "run", "--store", "memory", "--tokens", tokens}); code != 2 || !strings.Contains(errb.String(), "CLUED_SERVER_EVENTS_QUEUE") {
		t.Errorf("bad env: exit %d %s", code, errb.String())
	}
}

// /health carries the hub's counters only with --events-health-stats
// (CLUED_SERVER_EVENTS_HEALTH_STATS); the flag wins over the variable.
func TestServerRunEventsHealthStats(t *testing.T) {
	clearServerEnv(t)
	tokens, _, _ := tokenFile(t, "t")
	if seen := resolveServerRun(t, "--tokens", tokens); seen.EventsHealthStats {
		t.Error("on by default")
	}
	t.Setenv("CLUED_SERVER_EVENTS_HEALTH_STATS", "true")
	if seen := resolveServerRun(t, "--tokens", tokens); !seen.EventsHealthStats {
		t.Error("the variable did not turn it on")
	}
	if seen := resolveServerRun(t, "--tokens", tokens, "--events-health-stats=false"); seen.EventsHealthStats {
		t.Error("the flag did not win over the variable")
	}
	t.Setenv("CLUED_SERVER_EVENTS_HEALTH_STATS", "")
	if seen := resolveServerRun(t, "--tokens", tokens, "--events-health-stats"); !seen.EventsHealthStats {
		t.Error("the flag did not turn it on")
	}

	for _, on := range []bool{false, true} {
		r := startServer(t, serverRunOptions{Addr: "127.0.0.1:0", Tokens: tokens, EventsHealthStats: on}, nil)
		_, body := r.call(t, "GET", "/health", "", nil)
		if _, has := body["events"]; has != on {
			t.Errorf("health stats %v: body %v", on, body)
		}
	}
}
