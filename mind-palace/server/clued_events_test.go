package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/code"
	"github.com/robbiebyrd/clued/mind-palace/code/memcode"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// TestTransportCommitPublishes drives a code-sync write over codeapi and
// reads the events from the hub: private to the owner's account, with the
// project slug (not the namespaced key) in cluedproject.
func TestTransportCommitPublishes(t *testing.T) {
	var mu sync.Mutex
	stores := map[string]code.Store{}
	c := NewClued(CluedOptions{
		Version: "test",
		Tokens: stubTokens{
			tokenAB:   {Name: "ab", AccountID: "acct-ab", Projects: []string{"a", "b"}},
			tokenStar: {Name: "star", AccountID: "acct-star", Projects: []string{"*"}},
		},
		Sessions: memsession.New(),
		Open:     func(_ context.Context, key string) (store.Store, error) { return memstore.New(key), nil },
		Code: func(_ context.Context, key string) (code.Store, error) {
			mu.Lock()
			defer mu.Unlock()
			if stores[key] == nil {
				stores[key] = memcode.New()
			}
			return stores[key], nil
		},
		Namespace: func(p auth.Principal, project string) string { return p.AccountID + "__" + project },
		Config:    config.Default(),
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	t.Cleanup(c.Close)
	ts := httptest.NewServer(c.Handler)
	t.Cleanup(ts.Close)

	hub := c.Hub()
	owner := hub.Subscribe(events.Viewer{Account: "acct-ab", Namespace: "acct-ab__a", Project: "a"})
	defer owner.Close()
	if _, err := owner.Add(events.Selector{Topics: []string{"code"}}, nil); err != nil {
		t.Fatal(err)
	}
	other := hub.Subscribe(events.Viewer{Account: "acct-star", Namespace: "acct-ab__a", Project: "a"})
	defer other.Close()
	if _, err := other.Add(events.Selector{Topics: []string{"code"}}, nil); err != nil {
		t.Fatal(err)
	}

	const wt = "wt_0123456789abcdef"
	const oid = "1111111111111111111111111111111111111111"
	put := func(method, path, body string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+"/api/v1/projects/a/code/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tokenAB)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("%s %s = %d %s", method, path, resp.StatusCode, raw)
		}
	}
	put("PUT", "worktrees/"+wt, `{"root":"/home/dev/repo","host":"devbox","default_branch":"main","ref":"main","head":"`+oid+`"}`)
	put("POST", "worktrees/"+wt+"/changes", `{"ref":"main","head":"`+oid+`","upstream":"`+oid+`","session_id":"sess-1","upserts":[{"path":"pkg/a.go","size":3,"mode":"100644","lang":"go","git_oid":"`+oid+`"}]}`)

	if e := nextHubEvent(t, owner); e.Type != "cloud.clued.code.worktree_updated" || e.Project != "a" {
		t.Fatalf("first event %+v", e)
	}
	e := nextHubEvent(t, owner)
	var d struct {
		Worktree string   `json:"worktree"`
		Seq      int64    `json:"seq"`
		Upserts  int      `json:"upserts"`
		Paths    []string `json:"paths"`
	}
	if err := json.Unmarshal(e.Data, &d); err != nil {
		t.Fatal(err)
	}
	if e.Type != "cloud.clued.code.committed" || e.Project != "a" || e.Subject != wt || e.Source != "/projects/a" ||
		d.Worktree != wt || d.Seq != 1 || d.Upserts != 1 || len(d.Paths) != 1 || d.Paths[0] != "pkg/a.go" {
		t.Fatalf("commit event %+v data %s", e, e.Data)
	}
	raw, _ := json.Marshal(e)
	if err := events.ValidateEvent(raw); err != nil {
		t.Errorf("does not validate: %v\n%s", err, raw)
	}
	noMoreHubEvents(t, owner)
	noMoreHubEvents(t, other) // a client worktree's events are private to its owner
}
