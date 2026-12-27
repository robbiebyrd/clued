package remotesession

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// A server from before the links refuses them as unknown metadata: the caller
// can tell that from a bad request of its own.
func TestAServerWithoutLinksIsNamed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"ok":false,"error":{"kind":"InvalidInput","message":"field \"links\" is not session metadata"}}`)
	}))
	defer srv.Close()
	client, err := remote.New(session.Config{ServerURL: srv.URL, ServerToken: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	st := New(client)
	link := session.Doc{"0123456789abcdef": session.Doc{"kind": "ticket", "id": "ACME-1"}}
	if err := st.SetSessionMeta(context.Background(), "acc", "s1", session.Doc{session.LinksField: link}); !errors.Is(err, session.ErrLinksUnsupported) {
		t.Errorf("links: %v", err)
	}
	if err := st.SetSessionMeta(context.Background(), "acc", "s1", session.Doc{"title": "x"}); err == nil || errors.Is(err, session.ErrLinksUnsupported) {
		t.Errorf("a title: %v", err)
	}
}
