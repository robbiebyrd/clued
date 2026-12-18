package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemon"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
)

// publishRecorder is a stand-in daemon that records what local writers
// post to its /publish on its socket (CLUED_SOCKET_PATH); port is a
// squatter's on the daemon's TCP port, which must receive nothing.
type publishRecorder struct {
	mu    sync.Mutex
	got   []events.CloudEvent
	auths []string
	port  string
}

func newPublishRecorder(t *testing.T) *publishRecorder {
	t.Helper()
	r := &publishRecorder{}
	fakeSocket(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != daemon.PathPublish {
			http.NotFound(w, req)
			return
		}
		var body struct {
			Events []events.CloudEvent `json:"events"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.mu.Lock()
		r.got = append(r.got, body.Events...)
		r.auths = append(r.auths, req.Header.Get("Authorization"))
		r.mu.Unlock()
	}))
	sq := newSquatter(t)
	t.Cleanup(func() {
		if got := sq.hits(); len(got) != 0 {
			t.Errorf("the process on the daemon's TCP port received %v", got)
		}
	})
	r.port = sq.portString()
	return r
}

func (r *publishRecorder) types() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.got {
		out = append(out, events.Short(e.Type))
	}
	return out
}

// `server run` publishes to its own hub and never to a daemon, even with a
// session config in local mode that names the daemon's port.
func TestServerRunDoesNotForward(t *testing.T) {
	clearServerEnv(t)
	rec := newPublishRecorder(t)
	t.Setenv("CLUED_PORT", rec.port)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port": `+rec.port+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tokens, raw, account := tokenFile(t, "laptop", "alpha")
	hub := events.NewHub(events.HubOptions{})
	mine := hub.Subscribe(events.Viewer{Account: account})
	defer mine.Close()
	if _, err := mine.Add(events.Selector{Topics: []string{"memory"}, Scope: events.ScopeAccount}, nil); err != nil {
		t.Fatal(err)
	}
	r := startServer(t, serverRunOptions{Addr: "127.0.0.1:0", Tokens: tokens, Events: hub, SessionConfig: cfgPath}, nil)

	status, body := r.call(t, "POST", "/api/v1/session/hook-events", raw, []session.Doc{{
		"hook_event_name": session.MemoryEventName, "created_at": time.Now(),
		"memory": map[string]any{"kind": "memory-note", "hash": "h1", "text": "kept on the server"},
	}})
	if status != http.StatusOK {
		t.Fatalf("memory write = %d %v", status, body)
	}
	select {
	case ev := <-mine.C:
		if events.Short(ev.Type) != "memory.saved" {
			t.Fatalf("server hub got %s", ev.Type)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server's hub never saw the memory")
	}
	if err := r.wait(t); err != nil {
		t.Fatalf("server run: %v", err)
	}
	if got := rec.types(); len(got) != 0 {
		t.Errorf("server run forwarded %v to the daemon", got)
	}
}

// testDaemon runs a daemon with an event hub on a loopback port and a
// socket, as `session daemon` does, and points CLUED_PORT and
// CLUED_SOCKET_PATH at them.
func testDaemon(t *testing.T, account string) (port int, tokenPath string) {
	t.Helper()
	tmp := t.TempDir()
	sock := filepath.Join(socktest.Dir(t), daemonsock.FileName)
	hub := events.NewHub(events.HubOptions{})
	store := sessionevents.Wrap(memsession.New(), hub, sessionevents.Options{})
	tokenPath = filepath.Join(tmp, daemon.EventsTokenFile)
	d := daemon.New(daemon.Options{
		Config:          session.Config{WalPath: filepath.Join(tmp, "events.wal")},
		Store:           store,
		AccountID:       account,
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Events:          hub,
		EventsTokenPath: tokenPath,
		Socket:          sock,
	})
	if err := daemon.EnsureEventsToken(tokenPath); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(d.Handler())
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	sockSrv := &http.Server{Handler: d.SocketHandler()}
	go func() { _ = sockSrv.Serve(ln) }()
	t.Cleanup(func() {
		srv.Close()
		_ = sockSrv.Close()
		_ = store.Close(context.Background())
	})
	port = srv.Listener.Addr().(*net.TCPAddr).Port
	t.Setenv("CLUED_PORT", strconv.Itoa(port))
	t.Setenv("CLUED_SOCKET_PATH", sock)
	return port, tokenPath
}

// The stdio session tools write to MongoDB directly in local mode; what
// they write reaches the daemon's event socket through /publish, under the
// daemon's own account.
func TestRememberReachesDaemonSocket(t *testing.T) {
	sessionEnv(t, memsession.New())
	port, tokenPath := testDaemon(t, "acct-daemon")
	tok, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	c, _, err := websocket.DefaultDialer.Dial("ws://127.0.0.1:"+strconv.Itoa(port)+daemon.PathWS,
		http.Header{"Authorization": {"Bearer " + strings.TrimSpace(string(tok))}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.WriteMessage(websocket.TextMessage, []byte(`{"id":"1","op":"subscribe","params":{"topics":["memory"],"scope":"account"}}`)); err != nil {
		t.Fatal(err)
	}
	next := func() map[string]any {
		t.Helper()
		c.SetReadDeadline(time.Now().Add(10 * time.Second))
		_, data, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var f map[string]any
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatalf("frame %s: %v", data, err)
		}
		return f
	}
	if f := next(); f["ok"] != true {
		t.Fatalf("subscribe: %v", f)
	}

	// The command's config sits next to the daemon's token file, which the
	// forwarder sends as its bearer.
	rc, cs, ctx := startStdioCommand(t, "session", "--config", filepath.Join(filepath.Dir(tokenPath), "none.json"), "mcp")
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "remember", Arguments: map[string]any{"text": "Forwarded to the daemon.", "project": "github.com/o/r"}})
	if err != nil || res.IsError {
		t.Fatalf("remember: %v %+v", err, res)
	}
	for {
		f := next()
		if f["type"] != "cloud.clued.memory.saved" {
			continue
		}
		data, _ := f["data"].(map[string]any)
		if data["text"] != "Forwarded to the daemon." {
			t.Errorf("memory.saved data %v", data)
		}
		if seq, _ := f["cluedseq"].(float64); seq < 1 {
			t.Errorf("cluedseq %v, want the daemon's own", f["cluedseq"])
		}
		break
	}
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
}

// With no daemon listening, the tool succeeds all the same and the command
// exits promptly.
func TestNoDaemonNoError(t *testing.T) {
	sessionEnv(t, memsession.New())
	// No socket: the daemon is down; another process holds its port and
	// must receive nothing.
	sq := newSquatter(t)
	t.Setenv("CLUED_PORT", sq.portString())
	t.Setenv("CLUED_SOCKET_PATH", filepath.Join(t.TempDir(), "daemon.sock"))
	defer func() {
		if got := sq.hits(); len(got) != 0 {
			t.Errorf("the process on the daemon's TCP port received %v", got)
		}
	}()

	rc, cs, ctx := startStdioCommand(t, "session", "--config", filepath.Join(t.TempDir(), "none.json"), "mcp")
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "remember", Arguments: map[string]any{"text": "No daemon here.", "project": "github.com/o/r"}})
	if err != nil || res.IsError {
		t.Fatalf("remember: %v %+v", err, res)
	}
	start := time.Now()
	if code := rc.stop(t); code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("the command took %v to exit", d)
	}
	// The CLI commands too.
	r := runSession(t, "memory", "remember", "--project", "github.com/o/r", "Still no daemon.")
	if r.code != 0 {
		t.Errorf("session memory remember = %+v", r)
	}
}

// A session command in local mode forwards what it wrote and flushes it
// before it exits; in remote mode nothing is forwarded.
func TestSessionCommandForwardsOnlyInLocalMode(t *testing.T) {
	sessionEnv(t, memsession.New())
	rec := newPublishRecorder(t)
	t.Setenv("CLUED_PORT", rec.port)
	// No publish token next to the config: the forwarder fails closed and
	// posts nothing.
	if r := runSession(t, "memory", "remember", "--project", "github.com/o/r", "No token."); r.code != 0 {
		t.Fatalf("remember = %+v", r)
	}
	rec.mu.Lock()
	if len(rec.auths) != 0 {
		t.Errorf("with no publish token the forwarder sent %d posts", len(rec.auths))
	}
	rec.mu.Unlock()
	dir := t.TempDir()
	streamPath := filepath.Join(dir, daemon.EventsTokenFile)
	for _, p := range []string{streamPath, daemon.PublishTokenPath(streamPath)} {
		if err := daemon.EnsureEventsToken(p); err != nil {
			t.Fatal(err)
		}
	}
	stream, err := os.ReadFile(streamPath)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := os.ReadFile(daemon.PublishTokenPath(streamPath))
	if err != nil {
		t.Fatal(err)
	}
	if r := runSessionConfig(t, filepath.Join(dir, "none.json"), "memory", "remember", "--project", "github.com/o/r", "Forwarded."); r.code != 0 {
		t.Fatalf("remember = %+v", r)
	}
	if got := rec.types(); len(got) != 1 || got[0] != "memory.saved" {
		t.Errorf("forwarded %v, want [memory.saved]", got)
	}
	rec.mu.Lock()
	if len(rec.auths) != 1 || rec.auths[0] != "Bearer "+strings.TrimSpace(string(pub)) {
		t.Errorf("the forwarder did not send the publish token (%d posts)", len(rec.auths))
	}
	for _, a := range rec.auths {
		if strings.Contains(a, strings.TrimSpace(string(stream))) {
			t.Error("the forwarder sent the stream token")
		}
	}
	rec.mu.Unlock()

	rec2 := newPublishRecorder(t)
	remoteEnv(t, memsession.New())
	t.Setenv("CLUED_PORT", rec2.port)
	if r := runSession(t, "memory", "remember", "--project", "github.com/o/r", "--kind", "handoff", "Remote."); r.code != 0 {
		t.Fatalf("remote remember = %+v", r)
	}
	if got := rec2.types(); len(got) != 0 {
		t.Errorf("remote mode forwarded %v", got)
	}
}
