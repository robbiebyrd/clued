package sessionapi

import (
	"net/http"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestLinksOnTheMetaRoute(t *testing.T) {
	h, _ := newHandler(t, Options{})
	putSession(t, h, "acc-1", session.Session{SessionID: "s1"})
	meta := func(v any) map[string]any { return map[string]any{"fields": map[string]any{session.LinksField: v}} }
	const key = "0123456789abcdef"
	mustOK(t, h, "acc-1", "POST", "/sessions/s1/meta", meta(map[string]any{key: map[string]any{"kind": "ticket", "id": "ACME-1"}}), nil)
	for name, bad := range map[string]any{
		"not an object":     "ACME-1",
		"a key with a dot":  map[string]any{"a.b": map[string]any{"kind": "ticket"}},
		"a key like an op":  map[string]any{"$set": map[string]any{"kind": "ticket"}},
		"unknown attribute": map[string]any{key: map[string]any{"kind": "ticket", "x": "y"}},
		"not a string":      map[string]any{key: map[string]any{"kind": map[string]any{"$gt": ""}}},
	} {
		t.Run(name, func(t *testing.T) {
			mustFail(t, h, "acc-1", "POST", "/sessions/s1/meta", meta(bad), http.StatusBadRequest, "invalid")
		})
	}
}
