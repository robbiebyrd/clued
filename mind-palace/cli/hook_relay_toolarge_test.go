package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// limitingProxy stands in front of srv, takes delay for each request and
// answers one with a body above limit as nginx does: 413 and a page of HTML.
// refused counts those.
func limitingProxy(t *testing.T, srv *relayServer, limit int64, delay time.Duration) (address string, refused *atomic.Int64) {
	t.Helper()
	target, err := url.Parse(srv.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	refused = &atomic.Int64{}
	forward := httputil.NewSingleHostReverseProxy(target)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		if r.ContentLength > limit {
			refused.Add(1)
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = io.WriteString(w, "<html><h1>413 Request Entity Too Large</h1></html>")
			return
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	return proxy.URL, refused
}

func userLine(n, size int) string {
	return fmt.Sprintf(`{"type":"user","n":%d,"text":%q}`, n, strings.Repeat("x", size))
}

// catchupState is where the session's next catch-up starts.
func catchupState(t *testing.T, configPath, sid string) (offset int64, seq int) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(configPath), catchupDirName, sid+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Offset int64 `json:"offset"`
		Seq    int   `json:"seq"`
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	return st.Offset, st.Seq
}

// A proxy that takes less than a batch does not stop a session: one hook
// stores all of its lines and still has the time to flush the buffered events.
func TestHookRelayPassesAProxyWithASmallLimit(t *testing.T) {
	const count = 500
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	address, refused := limitingProxy(t, srv, 1<<20, 20*time.Millisecond)
	configPath, projectsDir := relayConfig(t, address, relayToken)
	lines := make([]string, count)
	for i := range lines {
		lines[i] = userLine(i, 3000)
	}
	tp := transcript(t, projectsDir, "sid-1", lines...)
	walPath := filepath.Join(filepath.Dir(configPath), "events.wal")
	buffered := `{"hook_event_name":"PreToolUse","session_id":"sid-1","account_id":"` + testAccount + `","created_at":"2026-01-02T03:04:05Z"}` + "\n"
	if err := os.WriteFile(walPath, []byte(buffered), 0o600); err != nil {
		t.Fatal(err)
	}

	runRelay(t, configPath, hookEvent("PostToolUse", "sid-1", tp))

	if n, err := backing.CountTranscriptLines(context.Background(), testAccount, "sid-1"); err != nil || n != count {
		t.Errorf("%d lines are stored, %v; want %d", n, err, count)
	}
	if n := refused.Load() + int64(srv.count("PUT", "/api/v1/session/transcript-lines")); n != 3 {
		t.Errorf("the lines took %d requests, want the batch and its two halves", n)
	}
	if offset, seq := catchupState(t, configPath, "sid-1"); offset != int64(len(strings.Join(lines, "\n"))+1) || seq != count {
		t.Errorf("the state is at offset %d and line %d, want the end", offset, seq)
	}
	if left := fileLines(t, walPath); len(left) != 0 {
		t.Errorf("events.wal still holds %d events", len(left))
	}
	if log := fileLines(t, filepath.Join(filepath.Dir(configPath), "hook.log")); len(log) != 0 {
		t.Errorf("hook.log = %q, want nothing", log)
	}
}

// A line that is skipped is content that nobody finds again, so hook.log says
// so, once, and never what was in it.
func TestHookRelayLogsALineTooLargeToStore(t *testing.T) {
	backing := memsession.New()
	srv := newRelayServer(t, backing)
	address, refused := limitingProxy(t, srv, 1<<20, 0)
	configPath, projectsDir := relayConfig(t, address, relayToken)
	big := userLine(1, 2<<20)
	tp := transcript(t, projectsDir, "sid-1", userLine(0, 1), big, userLine(2, 1))
	logPath := filepath.Join(filepath.Dir(configPath), "hook.log")
	entry := func(n int, want string) {
		t.Helper()
		log := fileLines(t, logPath)
		if len(log) != n {
			t.Fatalf("hook.log has %d lines, want %d: %.500q", len(log), n, log)
		}
		if n > 0 && (!strings.HasSuffix(log[n-1], want) || !strings.Contains(log[n-1], "session=sid-1") || strings.Contains(log[n-1], "xxx")) {
			t.Errorf("hook.log says %.500q, want the session and %q", log[n-1], want)
		}
	}

	runRelay(t, configPath, hookEvent("PostToolUse", "sid-1", tp))
	entry(1, "catch-up: 1 line too large to store, skipped")
	if n, err := backing.CountTranscriptLines(context.Background(), testAccount, "sid-1"); err != nil || n != 2 {
		t.Errorf("%d lines are stored, %v; want the two small ones", n, err)
	}
	if n := refused.Load(); n != 3 {
		t.Errorf("%d requests were refused, want 3: the batch, its half with the line and the line alone", n)
	}

	runRelay(t, configPath, hookEvent("Stop", "sid-1", tp))
	entry(1, "skipped") // passed: not sent and not logged again

	// Those of the subagents count too.
	subagents := filepath.Join(filepath.Dir(tp), "sid-1", "subagents")
	if err := os.MkdirAll(subagents, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subagents, "agent-a.jsonl"), []byte(big+"\n"+userLine(1, 1)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appendLine(t, tp, big)
	runRelay(t, configPath, hookEvent("SubagentStop", "sid-1", tp))
	entry(2, "catch-up: 2 lines too large to store, skipped")
}
