package remote

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestStream(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("Accept") != "text/event-stream" || r.Header.Get("X-Clued-Project") != "p":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Query().Get("topics") == "nope":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"ok":false,"error":{"kind":"BadRequest","message":"unknown topic"}}`)
		case r.URL.Query().Get("topics") == "secret":
			w.WriteHeader(http.StatusForbidden)
		default:
			io.WriteString(w, "event: ready\ndata: {}\n\n")
		}
	}))
	defer ts.Close()
	c, err := New(session.Config{ServerURL: ts.URL, ServerToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	h := http.Header{"X-Clued-Project": {"p"}}
	resp, err := c.Stream(context.Background(), "/api/v1/events?topics=story", h)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(raw) != "event: ready\ndata: {}\n\n" {
		t.Errorf("body %q", raw)
	}
	var re *Error
	if _, err := c.Stream(context.Background(), "/api/v1/events?topics=nope", h); !errors.As(err, &re) || re.Status != 400 || re.Kind != "BadRequest" {
		t.Errorf("400: %v", err)
	}
	if _, err := c.Stream(context.Background(), "/api/v1/events?topics=secret", h); !errors.Is(err, ErrForbidden) {
		t.Errorf("403: %v", err)
	}
	if _, err := c.Stream(context.Background(), "/api/v1/events", nil); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("401: %v", err)
	}
}
