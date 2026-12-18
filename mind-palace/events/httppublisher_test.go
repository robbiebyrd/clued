package events

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// blockingTransport never answers until release is closed.
type blockingTransport struct{ release chan struct{} }

func (b blockingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	<-b.release
	return nil, context.Canceled
}

func forwardEvent(t *testing.T, subject string) CloudEvent {
	t.Helper()
	e, err := Build(Spec{
		Type: TypePrefix + "memory.saved", Subject: subject, At: time.Now(),
		Route: Route{Account: "acc", Project: "github.com__o__r"},
		Data:  map[string]any{"id": subject, "kind": "memory-note", "text": "hello"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// A daemon that never answers costs a writer nothing: every publish returns,
// the overflow of the queue is counted, and Close gives up after its bound.
func TestHTTPPublisherNeverBlocks(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	p := NewHTTPPublisher("http://127.0.0.1:1/publish", HTTPPublisherOptions{Client: &http.Client{Transport: blockingTransport{release}}})
	e := forwardEvent(t, "n1")

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 10000 {
			p.Publish(e)
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Publish blocked")
	}
	// At most the queue and the one batch in flight are kept.
	if st := p.Stats(); st.Dropped < 10000-2*DefaultQueueLen {
		t.Errorf("dropped %d of 10000 with a 256-entry queue: %+v", st.Dropped, st)
	}

	start := time.Now()
	if err := p.Close(context.Background()); err == nil {
		t.Error("Close reported a flush that cannot have happened")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Close took %v, want at most about 500 ms", d)
	}
	before := p.Stats().Dropped
	p.Publish(e)
	if p.Stats().Dropped != before+1 {
		t.Error("a publish after Close was not counted as dropped")
	}
}

// Close posts what is queued before it returns, as JSON arrays under
// "events" with no Origin.
func TestHTTPPublisherFlushOnClose(t *testing.T) {
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/publish" || r.Header.Get("Origin") != "" ||
			r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var body struct {
			Events []CloudEvent `json:"events"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		for _, e := range body.Events {
			got = append(got, e.Subject)
		}
		mu.Unlock()
	}))
	defer srv.Close()

	p := NewHTTPPublisher(srv.URL+"/publish", HTTPPublisherOptions{})
	for _, s := range []string{"a", "b", "c"} {
		p.Publish(forwardEvent(t, s))
	}
	if err := p.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Errorf("the daemon received %v, want [a b c] in order", got)
	}
	if st := p.Stats(); st.Sent != 3 || st.Dropped != 0 || st.Failed != 0 {
		t.Errorf("stats %+v, want 3 sent", st)
	}
}

// A refusal or an unreachable daemon is counted, never returned.
func TestHTTPPublisherCountsFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusBadRequest)
	}))
	defer srv.Close()
	p := NewHTTPPublisher(srv.URL+"/publish", HTTPPublisherOptions{})
	p.Publish(forwardEvent(t, "a"))
	p.Publish(forwardEvent(t, "b"))
	if err := p.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if st := p.Stats(); st.Failed != 2 || st.Sent != 0 {
		t.Errorf("stats %+v, want 2 failed", st)
	}
}

// Batches stay under the daemon's body cap.
func TestHTTPPublisherSplitsLargeBatches(t *testing.T) {
	var mu sync.Mutex
	var bodies []int
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, MaxPublishBytes)
		var body struct {
			Events []json.RawMessage `json:"events"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		mu.Lock()
		bodies = append(bodies, len(body.Events))
		n += len(body.Events)
		mu.Unlock()
	}))
	defer srv.Close()
	big := make([]byte, MaxFullBytes-200)
	for i := range big {
		big[i] = 'x'
	}
	e, err := Build(Spec{Type: TypePrefix + "memory.saved", Subject: "big", At: time.Now(),
		Route: Route{Account: "acc"}, Data: map[string]any{"text": string(big)}})
	if err != nil || e.Payload != TierFull {
		t.Fatalf("build: %v %s", err, e.Payload)
	}
	p := NewHTTPPublisher(srv.URL+"/publish", HTTPPublisherOptions{})
	defer p.Close(context.Background())
	// 100 events of 16 KiB queue up faster than they are posted: a batch
	// over the cap would be refused (413) and counted as failed.
	const total = 100
	for range total {
		p.Publish(e)
	}
	deadline := time.Now().Add(10 * time.Second)
	for st := p.Stats(); st.Sent+st.Failed+st.Dropped < total && time.Now().Before(deadline); st = p.Stats() {
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if st := p.Stats(); st.Failed != 0 || st.Dropped != 0 || st.Sent != total || n != total || len(bodies) < 2 {
		t.Errorf("stats %+v, server saw %d in bodies %v", st, n, bodies)
	}
}

// With a token source the publisher sends the bearer on every post; with
// no token it fails closed: no request reaches the server and the events
// count as failed.
func TestHTTPPublisherSendsBearer(t *testing.T) {
	var mu sync.Mutex
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer srv.Close()
	token, ok := "", false
	var tokMu sync.Mutex
	source := func() (string, bool) {
		tokMu.Lock()
		defer tokMu.Unlock()
		return token, ok
	}
	p := NewHTTPPublisher(srv.URL+"/publish", HTTPPublisherOptions{Token: source})
	p.Publish(forwardEvent(t, "none-1"))
	p.Publish(forwardEvent(t, "none-2"))
	deadline := time.Now().Add(5 * time.Second)
	for p.Stats().Failed < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	if len(auths) != 0 {
		t.Errorf("%d requests reached the server with no token", len(auths))
	}
	mu.Unlock()
	tokMu.Lock()
	token, ok = "s3cret", true
	tokMu.Unlock()
	p.Publish(forwardEvent(t, "with"))
	if err := p.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(auths) != 1 || auths[0] != "Bearer s3cret" {
		t.Errorf("the daemon saw %q, want one post with the bearer", auths)
	}
	if st := p.Stats(); st.Sent != 1 || st.Failed != 2 {
		t.Errorf("stats %+v, want 1 sent and 2 failed", st)
	}
}

// SendWithoutToken, the explicit opt-in, posts with no bearer.
func TestHTTPPublisherSendWithoutTokenOptIn(t *testing.T) {
	var mu sync.Mutex
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		mu.Unlock()
	}))
	defer srv.Close()
	p := NewHTTPPublisher(srv.URL+"/publish", HTTPPublisherOptions{
		Token: func() (string, bool) { return "", false }, SendWithoutToken: true,
	})
	p.Publish(forwardEvent(t, "bare"))
	if err := p.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(auths) != 1 || auths[0] != "" {
		t.Errorf("the server saw %q, want one post without a bearer", auths)
	}
}
