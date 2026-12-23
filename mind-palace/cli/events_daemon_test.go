package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemon"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// connTracker is a listener that can drop every connection it accepted,
// hijacked WebSockets included (httptest forgets those).
type connTracker struct {
	net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func (l *connTracker) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.mu.Lock()
		l.conns = append(l.conns, c)
		l.mu.Unlock()
	}
	return c, err
}

func (l *connTracker) dropAll() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, c := range l.conns {
		c.Close()
	}
	l.conns = nil
}

func TestTailDaemon(t *testing.T) {
	const account = "acct-tail"
	tmp := t.TempDir()
	cfg := session.Config{TokenCache: filepath.Join(tmp, "server-token.json")}
	hub := events.NewHub(events.HubOptions{})
	d := daemon.New(daemon.Options{
		Config:          session.Config{WalPath: filepath.Join(tmp, "events.wal")},
		Store:           memsession.New(),
		AccountID:       account,
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		Events:          hub,
		EventsTokenPath: eventsTokenPath(cfg),
	})
	// The stream is read over the daemon's socket; the token never goes
	// to whatever holds the TCP port.
	cfg.SocketPath = filepath.Join(socktest.Dir(t), daemonsock.FileName)
	ln, err := net.Listen("unix", cfg.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	tracker := &connTracker{Listener: ln}
	srv := httptest.NewUnstartedServer(d.SocketHandler())
	srv.Listener = tracker
	srv.Start()
	t.Cleanup(srv.Close)
	sq := newSquatter(t)
	cfg.Port = sq.port
	t.Cleanup(func() {
		if got := sq.hits(); len(got) != 0 {
			t.Errorf("the process on the daemon's TCP port received %v", got)
		}
	})

	publish := func(n int) {
		e, err := events.Build(events.Spec{Type: "cloud.clued.session.updated", Subject: "s1", At: time.Now(),
			Route: events.Route{Account: account, Project: "github.com__a__b", Session: "s1"},
			Data:  map[string]any{"fields": map[string]any{"n": n}}})
		if err != nil {
			t.Fatal(err)
		}
		hub.Publish(e)
	}

	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- tailDaemon(ctx, cfg, daemonTailOptions{Topics: []string{"session"}}, pw)
		pw.Close()
	}()
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	next := func() events.CloudEvent {
		t.Helper()
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("tail ended")
			}
			var e events.CloudEvent
			if err := json.Unmarshal([]byte(l), &e); err != nil || strings.Contains(l, "\n") {
				t.Fatalf("not one CloudEvent per line: %q (%v)", l, err)
			}
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("no line from the tail")
		}
		return events.CloudEvent{}
	}

	eventually := func(cond func() bool) {
		deadline := time.Now().Add(5 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatal("timed out")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	var seqs []int64
	readTo := func(last uint64) {
		t.Helper()
		for len(seqs) == 0 || seqs[len(seqs)-1] < int64(last) {
			e := next()
			if e.Type == events.TypeStreamResumed || e.Type == events.TypeStreamGap {
				continue
			}
			if e.Type != "cloud.clued.session.updated" || e.SpecVersion != "1.0" {
				t.Errorf("line: %+v", e)
			}
			seqs = append(seqs, e.Seq)
		}
	}
	// A stream is counted before its subscription is attached, and what is
	// published in between is not for it: publish until one is delivered.
	eventually(func() bool { publish(0); return hub.Stats().Delivered > 0 })
	publish(1)
	readTo(hub.Stats().Published)

	// The connection drops; what is published meanwhile is replayed once.
	tracker.dropAll()
	eventually(func() bool { return hub.Stats().Streams == 0 })
	publish(2)
	publish(3)
	readTo(hub.Stats().Published)
	for i, n := range seqs {
		if n != seqs[0]+int64(i) {
			t.Fatalf("seqs %v: want consecutive, each once", seqs)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("tail: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tail did not end with its context")
	}
}

func TestTailDaemonErrors(t *testing.T) {
	tmp := t.TempDir()
	missing := filepath.Join(socktest.Dir(t), daemonsock.FileName)
	cfg := session.Config{TokenCache: filepath.Join(tmp, "server-token.json"), Port: 1, SocketPath: missing}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// No token file: the daemon never served events here.
	err := tailDaemon(ctx, cfg, daemonTailOptions{Topics: []string{"session"}}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "events.token") {
		t.Errorf("without a token file: %v", err)
	}

	// A wrong token is refused, and the token never reaches the message.
	hub := events.NewHub(events.HubOptions{})
	d := daemon.New(daemon.Options{
		Config: session.Config{WalPath: filepath.Join(tmp, "events.wal")}, Store: memsession.New(), AccountID: "a",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Events: hub, EventsTokenPath: filepath.Join(tmp, "daemon.token"),
	})
	sock := socktest.Serve(t, d.SocketHandler())
	cfg.SocketPath = sock
	const wrong = "feedfacefeedfacefeedfacefeedfacefeedfacefeedfacefeedfacefeedface"
	if err := os.WriteFile(eventsTokenPath(cfg), []byte(wrong+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = tailDaemon(ctx, cfg, daemonTailOptions{Topics: []string{"session"}}, io.Discard)
	if err == nil || strings.Contains(err.Error(), wrong) || !strings.Contains(err.Error(), "401") {
		t.Errorf("with a wrong token: %v", err)
	}
	// A daemon that is not running (no socket) is reported, not waited for.
	cfg.SocketPath = missing
	if err := os.WriteFile(eventsTokenPath(cfg), []byte(wrong), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tailDaemon(ctx, cfg, daemonTailOptions{Topics: []string{"session"}}, io.Discard); err == nil {
		t.Error("no daemon: no error")
	}
	// A refused subscription ends the tail with the server's message.
	cfg.SocketPath = sock
	tok, err := os.ReadFile(filepath.Join(tmp, "daemon.token"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eventsTokenPath(cfg), tok, 0o600); err != nil {
		t.Fatal(err)
	}
	err = tailDaemon(ctx, cfg, daemonTailOptions{Topics: []string{"nope"}}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("unknown topic: %v", err)
	}
}

// daemonForCommand serves a daemon with a hub on loopback and writes a
// clued config naming its port, with the daemon's token file next to it,
// as `session daemon` would. It returns the hub and the config path.
func daemonForCommand(t *testing.T, account string) (events.Hub, string) {
	t.Helper()
	for _, name := range []string{"CLUED_PORT", "CLUED_SOCKET_PATH", "CLUED_SERVER_URL", "CLUED_SERVER_TOKEN", "CLUED_SERVER_KEY"} {
		t.Setenv(name, "")
	}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	hub := events.NewHub(events.HubOptions{})
	d := daemon.New(daemon.Options{
		Config: session.Config{WalPath: filepath.Join(dir, "events.wal")}, Store: memsession.New(), AccountID: account,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Events: hub,
		EventsTokenPath: eventsTokenPath(session.LoadConfig(cfgPath)),
	})
	sock := socktest.Serve(t, d.SocketHandler())
	if err := os.WriteFile(cfgPath, []byte(`{"port": 1, "socketPath": `+strconv.Quote(sock)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return hub, cfgPath
}

// TestEventsTailDaemonCommand runs `events tail --daemon` through the
// command: local mode (no serverUrl), the port from the config, the token
// file next to it; without --topics it follows "*" (no hook events), with
// --topics hook it follows them.
func TestEventsTailDaemonCommand(t *testing.T) {
	const account = "acct-cmd"
	for _, tc := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"default topics", nil, "cloud.clued.session.updated"},
		{"--topics hook", []string{"--topics", "hook"}, "cloud.clued.hook.stop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub, cfgPath := daemonForCommand(t, account)
			app := New()
			out := &lockedBuffer{}
			var errb lockedBuffer
			app.Stdout, app.Stderr, app.Stdin = out, &errb, strings.NewReader("")
			root := app.Root()
			root.SetArgs(append([]string{"events", "tail", "--daemon", "--session-config", cfgPath}, tc.flags...))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- root.ExecuteContext(ctx) }()

			// The subscription is attached some time after the command starts:
			// publish both events until a line arrives.
			deadline := time.Now().Add(5 * time.Second)
			for !strings.Contains(out.String(), "\n") {
				if time.Now().After(deadline) {
					t.Fatalf("no line from the tail; stderr %s", errb.String())
				}
				for _, typ := range []string{"cloud.clued.hook.stop", "cloud.clued.session.updated"} {
					e, err := events.Build(events.Spec{Type: typ, Subject: "s1", At: time.Now(),
						Route: events.Route{Account: account, Project: "github.com__a__b", Session: "s1"},
						Data:  map[string]any{"fields": map[string]any{}}})
					if err != nil {
						t.Fatal(err)
					}
					hub.Publish(e)
				}
				time.Sleep(10 * time.Millisecond)
			}
			// A line of the other type would be there by now if the selector
			// let it in.
			time.Sleep(100 * time.Millisecond)
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("tail: %v\n%s", err, errb.String())
				}
			case <-time.After(5 * time.Second):
				t.Fatal("tail did not stop")
			}
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			for _, l := range lines {
				var e events.CloudEvent
				if err := json.Unmarshal([]byte(l), &e); err != nil || e.Type != tc.want {
					t.Errorf("line %s: type %q, want %s (%v)", l, e.Type, tc.want, err)
				}
			}
		})
	}
}

// The command's failures exit as their kind: a bad --since is BadRequest
// (2), no daemon token file is ConnectError (1).
func TestEventsTailDaemonCommandErrors(t *testing.T) {
	_, cfgPath := daemonForCommand(t, "a")
	app := New()
	var out, errb lockedBuffer
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
	if code := app.Run([]string{"events", "tail", "--daemon", "--session-config", cfgPath, "--since", "nope"}); code != 2 {
		t.Errorf("bad --since: exit %d, stderr %s", code, errb.String())
	}
	empty := filepath.Join(t.TempDir(), "config.json")
	app = New()
	errb = lockedBuffer{}
	app.Stdout, app.Stderr, app.Stdin = &out, &errb, strings.NewReader("")
	if code := app.Run([]string{"events", "tail", "--daemon", "--session-config", empty}); code != 1 || !strings.Contains(errb.String(), "ConnectError") {
		t.Errorf("no token file: exit %d, stderr %s", code, errb.String())
	}
}
