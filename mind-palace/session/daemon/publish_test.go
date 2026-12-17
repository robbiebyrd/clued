package daemon

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
)

// postPublish posts body to /publish with hdr and returns the status and body.
func (f *eventsFixture) postPublish(t *testing.T, body string, hdr http.Header) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, f.srv.URL+PathPublish, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+f.publishToken(t))
	for k, v := range hdr {
		req.Header[k] = v
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// forwarded is the body a local writer posts: one memory.saved event of the
// repo project.
func forwarded(t *testing.T, typ string) string {
	t.Helper()
	e, err := events.Build(events.Spec{
		Type: typ, Subject: "memory-note/x", At: time.Now(),
		Route: events.Route{Account: "someone-else", Project: repoProject, Session: "s-fw"},
		Data:  map[string]any{"id": "memory-note/x", "kind": "memory-note", "text": "hello"},
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(map[string]any{"events": []events.CloudEvent{e}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// both is one body with the events of a and b.
func both(t *testing.T, a, b string) string {
	t.Helper()
	var x, y struct {
		Events []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(map[string]any{"events": append(x.Events, y.Events...)})
	return string(out)
}

// published is the hub's count of published events.
func (f *eventsFixture) published() uint64 { return f.hub.Stats().Published }

func TestPublishRouteRejectsOrigin(t *testing.T) {
	f := newEventsFixture(t)
	body := forwarded(t, "cloud.clued.memory.saved")
	for _, origin := range []string{"http://localhost:3000", "vscode-webview://0a1b2c", "null"} {
		if code, out := f.postPublish(t, body, http.Header{"Origin": {origin}}); code != http.StatusForbidden {
			t.Errorf("POST /publish from %s: %d %s, want 403", origin, code, out)
		}
	}
	// Loopback clients only.
	h := f.d.Handler()
	for _, remote := range []string{"10.0.0.2:5555", "[2001:db8::1]:443", "[::ffff:10.0.0.2]:1", "garbage"} {
		req := httptest.NewRequest(http.MethodPost, PathPublish, strings.NewReader(body))
		req.RemoteAddr = remote
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("POST /publish from %s: %d %s, want 403", remote, rec.Code, rec.Body.String())
		}
	}
	if n := f.published(); n != 0 {
		t.Errorf("%d events published by refused requests", n)
	}
	// GET is not a publish.
	if code, _, _ := f.do(t, http.MethodGet, PathPublish, nil); code != http.StatusMethodNotAllowed {
		t.Errorf("GET /publish: %d, want 405", code)
	}
}

func TestPublishRouteRejectsUnknownType(t *testing.T) {
	f := newEventsFixture(t)
	known := forwarded(t, "cloud.clued.memory.saved")
	for name, body := range map[string]string{
		"unknown type":       strings.Replace(known, "cloud.clued.memory.saved", "cloud.clued.memory.invented", 1),
		"no prefix":          strings.Replace(known, "cloud.clued.memory.saved", "memory.saved", 1),
		"not session topic":  strings.Replace(known, "cloud.clued.memory.saved", "cloud.clued.plan.created", 1),
		"stream control":     strings.Replace(known, "cloud.clued.memory.saved", "cloud.clued.stream.gap", 1),
		"bad tier":           strings.Replace(known, `"cluedpayload":"full"`, `"cluedpayload":"huge"`, 1),
		"bad project":        strings.ReplaceAll(known, repoProject, "../etc"),
		"bad session":        strings.Replace(known, `"cluedsession":"s-fw"`, `"cluedsession":"../s"`, 1),
		"no data":            strings.Replace(known, `"data":{`, `"nodata":{`, 1),
		"not json":           `{"events": [`,
		"no events":          `{}`,
		"events not a list":  `{"events": {}}`,
		"one bad of two":     both(t, known, strings.Replace(known, "memory.saved", "plan.created", 1)),
		"data over the full": strings.Replace(known, `"text":"hello"`, `"text":"`+strings.Repeat("x", events.MaxFullBytes)+`"`, 1),
	} {
		code, out := f.postPublish(t, body, nil)
		if code != http.StatusBadRequest || !strings.Contains(out, `"kind": "BadRequest"`) {
			t.Errorf("%s: %d %s, want 400 BadRequest", name, code, out)
		}
	}
	if n := f.published(); n != 0 {
		t.Errorf("%d events published by refused requests", n)
	}
	// Past the body cap: 413.
	huge := `{"events":[` + strings.Repeat(" ", events.MaxPublishBytes) + `]}`
	if code, out := f.postPublish(t, huge, nil); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversize body: %d %s, want 413", code, out)
	}
}

// A posted event goes to the daemon's own account, whatever the writer
// claimed, with the hub's own id and sequence.
func TestPublishRouteStampsDaemonAccount(t *testing.T) {
	f := newEventsFixture(t)
	mine := f.hub.Subscribe(events.Viewer{Account: testAccount})
	defer mine.Close()
	if _, err := mine.Add(events.Selector{Topics: []string{"memory"}, Scope: events.ScopeAccount}, nil); err != nil {
		t.Fatal(err)
	}
	other := f.hub.Subscribe(events.Viewer{Account: "someone-else"})
	defer other.Close()
	if _, err := other.Add(events.Selector{Topics: []string{"memory"}, Scope: events.ScopeAccount}, nil); err != nil {
		t.Fatal(err)
	}

	var claimed map[string]any
	if err := json.Unmarshal([]byte(forwarded(t, "cloud.clued.memory.saved")), &claimed); err != nil {
		t.Fatal(err)
	}
	ev := claimed["events"].([]any)[0].(map[string]any)
	ev["id"], ev["cluedseq"], ev["cluedepoch"] = "evil-999", 999, "evil"
	ev["source"], ev["cluedtopic"], ev["dataschema"] = "/accounts/someone-else", "plan", "https://example.com/x.json"
	ev["cluedaccount"], ev["account"] = "someone-else", "someone-else"
	body, _ := json.Marshal(claimed)

	code, out := f.postPublish(t, string(body), nil)
	if code != http.StatusOK || !strings.Contains(out, `"published": 1`) {
		t.Fatalf("POST /publish: %d %s", code, out)
	}
	select {
	case got := <-mine.C:
		if got.Route.Account != testAccount || got.Route.Project != repoProject || got.Route.Session != "s-fw" {
			t.Errorf("route %+v", got.Route)
		}
		if got.Epoch != f.hub.Epoch() || got.Seq != 1 || got.ID != f.hub.Epoch()+"-1" {
			t.Errorf("stamps id %q seq %d epoch %q, want the hub's", got.ID, got.Seq, got.Epoch)
		}
		if got.Source != "/projects/"+repoProject || got.Topic != "memory" ||
			got.DataSchema != events.SchemaBase+"memory.saved.json" || got.Subject != "memory-note/x" {
			t.Errorf("envelope %+v", got)
		}
		if !strings.Contains(string(got.Data), `"text":"hello"`) {
			t.Errorf("data %s", got.Data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the daemon's account never received the event")
	}
	select {
	case got := <-other.C:
		t.Errorf("the claimed account received %s", got.Type)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestPublishRouteNeedsHub(t *testing.T) {
	logs := &syncBuffer{}
	opts, _ := newOptions(t, memsession.New(), logs)
	h := New(opts).Handler()
	req := httptest.NewRequest(http.MethodPost, PathPublish, strings.NewReader(`{"events":[]}`))
	req.RemoteAddr = "127.0.0.1:1"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST /publish without a hub: %d, want 404", rec.Code)
	}
}

// The publish route takes the publish-only token: none, a wrong one or the
// stream token publishes nothing.
func TestPublishRouteNeedsToken(t *testing.T) {
	f := newEventsFixture(t)
	body := forwarded(t, "cloud.clued.memory.saved")
	for name, auth := range map[string][]string{
		"no bearer":    nil,
		"wrong bearer": {"Bearer " + strings.Repeat("0", 64)},
		"not bearer":   {"Basic " + f.publishToken(t)},
		// The stream token reads the account's events: it never publishes.
		"stream token": {"Bearer " + f.token(t)},
	} {
		// A nil value removes the fixture's bearer.
		code, out := f.postPublish(t, body, http.Header{"Authorization": auth})
		if code != http.StatusUnauthorized {
			t.Errorf("%s: %d %s, want 401", name, code, out)
		}
	}
	if n := f.published(); n != 0 {
		t.Errorf("%d events published without the token", n)
	}
	if code, out := f.postPublish(t, body, nil); code != http.StatusOK {
		t.Fatalf("with the token: %d %s", code, out)
	}
}

func (f *eventsFixture) publishToken(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(PublishTokenPath(f.tokenPath))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// The publish token opens nothing but POST /publish: not the socket, not
// SSE, not the ticket mint.
func TestPublishTokenOpensNoStream(t *testing.T) {
	f := newEventsFixture(t)
	pub := f.publishToken(t)
	if pub == f.token(t) || len(pub) != 64 {
		t.Fatalf("the publish token is not a token of its own")
	}
	info, err := os.Stat(PublishTokenPath(f.tokenPath))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("publish token file: %v mode %v", err, info.Mode())
	}
	for _, path := range []string{PathWS, PathEvents + "?topics=memory"} {
		if code, _, out := f.do(t, http.MethodGet, path, bearer(pub)); code != http.StatusUnauthorized {
			t.Errorf("GET %s with the publish token: %d %s, want 401", path, code, out)
		}
	}
	req, _ := http.NewRequest(http.MethodPost, f.srv.URL+PathTicket+"?project="+repoProject, nil)
	req.Header.Set("Authorization", "Bearer "+pub)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("ticket mint with the publish token: %d, want 401", res.StatusCode)
	}
}
