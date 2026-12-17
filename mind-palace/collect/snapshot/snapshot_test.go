package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock/socktest"
)

var report = collect.Report{Sections: []collect.Section{
	{Name: "ENV", Body: "cwd: /work/x"},
	{Name: "BUILD", Body: "no build tool detected"},
}}

func TestJSONCarriesTheHookShape(t *testing.T) {
	at := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	raw, err := Event{SessionID: "s-1", Cwd: "/work/x", Report: report, At: at}.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["hook_event_name"] != EventName || got["session_id"] != "s-1" || got["cwd"] != "/work/x" {
		t.Errorf("payload = %s", raw)
	}
	if got["collected_at"] != "2026-05-06T07:08:09Z" {
		t.Errorf("collected_at = %v", got["collected_at"])
	}
	if got["report"] != report.String() {
		t.Errorf("report = %q", got["report"])
	}
	sections := got["sections"].(map[string]any)
	if sections["ENV"] != "cwd: /work/x" || sections["BUILD"] != "no build tool detected" {
		t.Errorf("sections = %v", sections)
	}
}

func TestJSONOmitsAnEmptySessionAndStampsNow(t *testing.T) {
	before := time.Now().UTC().Add(-time.Second)
	raw, err := Event{Cwd: "/w", Report: report}.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "session_id") {
		t.Errorf("empty session id must be omitted: %s", raw)
	}
	var got struct {
		CollectedAt string `json:"collected_at"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, got.CollectedAt)
	if err != nil || at.Before(before) {
		t.Errorf("collected_at = %q (%v)", got.CollectedAt, err)
	}
}

// daemon is a fake clued daemon on a Unix socket that records the last
// event body.
func daemon(t *testing.T, status int) (ep daemonsock.Endpoint, last func() string) {
	t.Helper()
	var body string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/event" || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(status)
	})
	return daemonsock.Endpoint{Socket: socktest.Serve(t, h)}, func() string { return body }
}

func TestPostDeliversTheEvent(t *testing.T) {
	ep, last := daemon(t, http.StatusOK)
	if err := Post(context.Background(), ep, Event{SessionID: "s-2", Cwd: "/w", Report: report}); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if !strings.Contains(last(), `"hook_event_name":"ContextCollected"`) || !strings.Contains(last(), `"session_id":"s-2"`) {
		t.Errorf("daemon received %s", last())
	}
}

func TestPostReportsFailures(t *testing.T) {
	ep, _ := daemon(t, http.StatusBadRequest)
	if err := Post(context.Background(), ep, Event{Cwd: "/w", Report: report}); err == nil || !strings.Contains(err.Error(), "400") {
		t.Errorf("non-2xx should fail, got %v", err)
	}
	missing := daemonsock.Endpoint{Socket: filepath.Join(socktest.Dir(t), daemonsock.FileName)}
	if err := Post(context.Background(), missing, Event{Cwd: "/w", Report: report}); !errors.Is(err, daemonsock.ErrDown) {
		t.Errorf("a missing socket should be ErrDown, got %v", err)
	}
	if err := Post(context.Background(), daemonsock.Endpoint{}, Event{Cwd: "/w", Report: report}); err == nil {
		t.Error("no socket should fail")
	}
}

// With the daemon down, a process listening on the daemon's TCP port never
// receives the snapshot: Post goes to the socket only.
func TestPostNeverUsesTheTCPPort(t *testing.T) {
	var hits atomic.Int32
	squatter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer squatter.Close()
	port := squatter.Listener.Addr().(*net.TCPAddr).Port
	ep := daemonsock.Endpoint{Socket: filepath.Join(socktest.Dir(t), daemonsock.FileName), Port: port}
	if err := Post(context.Background(), ep, Event{Cwd: "/w", Report: report}); err == nil {
		t.Error("Post succeeded with the daemon down")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the process on the daemon's port received %d requests", n)
	}
}
