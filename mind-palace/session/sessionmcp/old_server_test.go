package sessionmcp_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
)

// TestNewClientAgainstOldServerErrors: a server that answers
// {"agent": true} without agentEvents predates the typed rows; file_history
// reports that as the tool error, not as an empty list.
func TestNewClientAgainstOldServerErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/session/capabilities" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"agent":true}}`))
	}))
	t.Cleanup(srv.Close)
	c, err := remote.New(session.Config{ServerURL: srv.URL, ServerToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	st := remotesession.New(c)
	tools := newTools(st, session.Config{})
	cs := connectClient(t, tools.Server(), nil)
	res := call(t, cs, "file_history", obj{"path": `auth\.go$`})
	if !res.IsError {
		t.Fatalf("file_history on an old server = %s, want a tool error", text(t, res))
	}
	got := text(t, res)
	for _, want := range []string{srv.URL, "upgrade the server", "file history and peers"} {
		if !strings.Contains(got, want) {
			t.Errorf("error %q lacks %q", got, want)
		}
	}
}
