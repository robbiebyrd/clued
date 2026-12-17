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
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tracker := &connTracker{Listener: ln}
	srv := httptest.NewUnstartedServer(d.Handler())
	srv.Listener = tracker
	srv.Start()
	t.Cleanup(srv.Close)
	cfg.Port = ln.Addr().(*net.TCPAddr).Port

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

	// The tail subscribes before the first event is published.
	eventually := func(cond func() bool) {
		deadline := time.Now().Add(5 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatal("timed out")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	eventually(func() bool { return hub.Stats().Streams > 0 })
	publish(1)
	publish(2)
	var seqs []int64
	for range 2 {
		e := next()
		if e.Type != "cloud.clued.session.updated" || e.SpecVersion != "1.0" {
			t.Errorf("line: %+v", e)
		}
		seqs = append(seqs, e.Seq)
	}

	// The connection drops; what is published meanwhile is replayed once.
	tracker.dropAll()
	eventually(func() bool { return hub.Stats().Streams == 0 })
	publish(3)
	publish(4)
	for len(seqs) < 4 {
		e := next()
		if e.Type == events.TypeStreamResumed || e.Type == events.TypeStreamGap {
			continue
		}
		seqs = append(seqs, e.Seq)
	}
	for i, s := range seqs {
		if s != int64(i+1) {
			t.Fatalf("seqs %v: want 1..4, each once", seqs)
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
	cfg := session.Config{TokenCache: filepath.Join(tmp, "server-token.json"), Port: 1}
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
	srv := httptest.NewServer(d.Handler())
	defer srv.Close()
	port, _ := strconv.Atoi(srv.URL[strings.LastIndexByte(srv.URL, ':')+1:])
	cfg.Port = port
	const wrong = "feedfacefeedfacefeedfacefeedfacefeedfacefeedfacefeedfacefeedface"
	if err := os.WriteFile(eventsTokenPath(cfg), []byte(wrong+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = tailDaemon(ctx, cfg, daemonTailOptions{Topics: []string{"session"}}, io.Discard)
	if err == nil || strings.Contains(err.Error(), wrong) || !strings.Contains(err.Error(), "401") {
		t.Errorf("with a wrong token: %v", err)
	}
	// A daemon that is not running is reported, not waited for.
	cfg.Port = 1
	if err := os.WriteFile(eventsTokenPath(cfg), []byte(wrong), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tailDaemon(ctx, cfg, daemonTailOptions{Topics: []string{"session"}}, io.Discard); err == nil {
		t.Error("no daemon: no error")
	}
	// A refused subscription ends the tail with the server's message.
	cfg.Port = port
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
