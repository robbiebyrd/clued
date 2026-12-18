package eventstest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/sessionevents"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// cluedServer starts the clued server over in-memory stores, with session
// events on the server's hub as `server run` wires them, and two tokens of
// two accounts allowed every project.
func cluedServer(t *testing.T) (url, token, other string) {
	t.Helper()
	return cluedServerWrapped(t, nil)
}

// cluedServerWrapped is cluedServer with wrap (when not nil) around its
// handler, given the other token.
func cluedServerWrapped(t *testing.T, wrap func(h http.Handler, other string) http.Handler) (url, token, other string) {
	t.Helper()
	tf := auth.OpenTokenFile(filepath.Join(t.TempDir(), "tokens.json"))
	token, err := tf.Create("one", "", []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	other, err = tf.Create("two", "", []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	hub := events.NewHub(events.HubOptions{})
	sessions := sessionevents.Wrap(memsession.New(), hub, sessionevents.Options{})
	c := server.NewClued(server.CluedOptions{
		Version:  "test",
		Tokens:   tf,
		Sessions: sessions,
		Open:     func(_ context.Context, key string) (store.Store, error) { return memstore.New(key), nil },
		Config:   config.Default(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Events:   hub,
	})
	t.Cleanup(c.Close)
	h := c.Handler
	if wrap != nil {
		h = wrap(h, other)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts.URL, token, other
}

// A-M4: the isolation check cannot pass on a socket that delivers nothing:
// the other account's own session must reach it (the positive control).
func TestCheckIsolationNeedsItsOwnEvents(t *testing.T) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }, Subprotocols: []string{"clued.events.v1"}}
	silent := func(h http.Handler, other string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/ws" || r.Header.Get("Authorization") != "Bearer "+other {
				h.ServeHTTP(w, r)
				return
			}
			c, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer c.Close()
			for {
				var req struct {
					ID json.RawMessage `json:"id"`
				}
				if err := c.ReadJSON(&req); err != nil {
					return
				}
				_ = c.WriteJSON(map[string]any{"id": req.ID, "op": "subscribe", "ok": true, "result": map[string]any{"subscription": "s1", "epoch": "e", "seq": 0}})
			}
		})
	}
	url, token, other := cluedServerWrapped(t, silent)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	fs := Check(ctx, Target{BaseURL: url, Token: token, Project: "github.com__acme__app", OtherToken: other})
	found := false
	for _, f := range fs {
		if f.Check == "isolation" {
			found = true
		} else {
			t.Errorf("%s: %s", f.Check, f.Detail)
		}
	}
	if !found {
		t.Error("a silent isolation socket passed the isolation check")
	}
}

func TestCheckPassesAgainstServer(t *testing.T) {
	url, token, other := cluedServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tg := Target{BaseURL: url, Token: token, Project: "github.com__acme__app", OtherToken: other}
	if fs := Check(ctx, tg); len(fs) != 0 {
		for _, f := range fs {
			t.Errorf("%s: %s", f.Check, f.Detail)
		}
	}
	// Run is the testing wrapper of the same check.
	Run(t, tg)
}

func TestCheckReportsAnUnreachableServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fs := Check(ctx, Target{BaseURL: "http://127.0.0.1:1", Token: "t", Project: "p"})
	if len(fs) == 0 {
		t.Fatal("no failure against a closed port")
	}
}

// fakeServer answers every route Check uses, but its streams send one event
// without cluedseq.
func fakeServer(t *testing.T) string {
	t.Helper()
	return fakeServerWith(t, "t")
}

// fakeServerWith is fakeServer minting ticket; /ws refuses a ticketed
// upgrade.
func fakeServerWith(t *testing.T, ticket string) string {
	t.Helper()
	bad := map[string]any{
		"specversion": "1.0", "id": "e-1", "source": "/projects/p", "type": "cloud.clued.story.created",
		"subject": "0001-abc", "time": "2026-12-17T15:43:04.120Z", "datacontenttype": "application/json",
		"dataschema": events.SchemaBase + "story.created.json", "cluedepoch": "e", "cluedtopic": "story",
		"cluedpayload": "full", "data": map[string]any{"operation": "create", "id": "0001-abc"},
	}
	raw, _ := json.Marshal(bad)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }, Subprotocols: []string{"clued.events.v1"}}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("ticket") {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			var req struct {
				ID json.RawMessage `json:"id"`
			}
			if err := c.ReadJSON(&req); err != nil {
				return
			}
			_ = c.WriteJSON(map[string]any{"id": req.ID, "op": "subscribe", "ok": true, "result": map[string]any{"subscription": "s1", "epoch": "e", "seq": 0}})
			_ = c.WriteMessage(websocket.TextMessage, raw)
		}
	})
	mux.HandleFunc("GET /api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		io.WriteString(w, "event: ready\ndata: {\"epoch\":\"e\",\"seq\":0}\n\n")
		io.WriteString(w, "event: cloud.clued.story.created\nid: e:1\ndata: "+string(raw)+"\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		io.WriteString(w, `{"ok":true,"result":{"ticket":"`+ticket+`","frontMatter":{"id":"0001-abc"}}}`)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestCheckCatchesInvalidFrame(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	fs := Check(ctx, Target{BaseURL: fakeServer(t), Token: "t", Project: "p"})
	var schema bool
	for _, f := range fs {
		if f.Check == "schema" && strings.Contains(f.Detail, "cluedseq") {
			schema = true
		}
	}
	if !schema {
		t.Fatalf("no schema failure naming cluedseq in %+v", fs)
	}
}

// failTicketed fails every request whose URL carries a ticket, as a
// transport error (which net/http wraps in a *url.Error quoting the URL).
type failTicketed struct{}

func (failTicketed) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Query().Has("ticket") {
		return nil, errors.New("connection reset")
	}
	return http.DefaultTransport.RoundTrip(r)
}

// No failure detail carries the ticket or a token: events conformance
// prints the failures.
func TestCheckFailuresNeverCarrySecrets(t *testing.T) {
	const ticket, token, other = "SECRET-TICKET-123", "SECRET-TOKEN-456", "SECRET-OTHER-789"
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	fs := Check(ctx, Target{BaseURL: fakeServerWith(t, ticket), Token: token, OtherToken: other, Project: "p",
		HTTPClient: &http.Client{Transport: failTicketed{}}})
	var sseFailed bool
	for _, f := range fs {
		for _, secret := range []string{ticket, token, other} {
			if strings.Contains(f.Detail, secret) {
				t.Errorf("%s: %s", f.Check, f.Detail)
			}
		}
		if f.Check == "ticket-sse" {
			sseFailed = true
		}
	}
	if !sseFailed {
		t.Fatalf("the ticketed SSE request did not fail: %+v", fs)
	}
}
