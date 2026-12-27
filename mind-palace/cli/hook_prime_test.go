package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/store"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// A MongoDB that is not running costs a session's start a refused connection,
// not the time a lookup may take, and the report still says what it did.
func TestPrimeGivesUpAtOnceOnAMongoDBThatRefuses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a refused connection is not recognised on Windows")
	}
	sessionEnv(t, nil)
	openSessionStore = openSessionStoreReal // put back by sessionEnv's cleanup
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLUED_SERVER_URL", "")
	t.Setenv("CLUED_PORT", "1") // no daemon
	t.Setenv("CLUED_MONGO_URL", "mongodb://"+freeAddr(t))
	prev := primeBudget
	primeBudget = 90 * time.Second // 30 s a lookup: far above a slow machine
	t.Cleanup(func() { primeBudget = prev })

	app := New()
	app.sess.configPath = filepath.Join(t.TempDir(), "config.json")
	ev := &agenthook.Event{Kind: agenthook.KindSessionStart}
	ev.Session.CWD = t.TempDir()
	began := time.Now()
	v, err := app.preparePrime(t.Context(), ev)
	took := time.Since(began)
	report, _ := v.(*primeReport)
	if err != nil || report == nil {
		t.Fatalf("preparePrime = %v, %v", v, err)
	}
	if n := strings.Count(report.body.Text, "store unavailable (timeout)"); n != 3 {
		t.Errorf("%d sections say the store is unavailable, want SESSION, LINKS and MEMORY:\n%s", n, report.body.Text)
	}
	if took > 20*time.Second {
		t.Errorf("took %v: the lookups waited for their deadline", took)
	}
}

// A session that starts with an environment key and no cached token (a fresh
// cloud container) waits for the exchange before its lookups' own deadlines
// run: a server whose exchange outlasts them is still healthy, and SESSION
// and MEMORY are read.
func TestPrimeWaitsForTheTokenExchange(t *testing.T) {
	sessionEnv(t, nil)
	openSessionStore = openSessionStoreReal // put back by sessionEnv's cleanup
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_SESSION_ID", "")

	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:o/keyed.git"}} {
		if out, err := osexec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	st := memsession.New()
	for _, err := range []error{
		st.UpsertSession(t.Context(), session.Session{SessionID: "keyed-1", AccountID: "acct", ProjectPath: filepath.ToSlash(root), Cwd: root, LastSeen: time.Now()}),
		st.InsertHookEvent(t.Context(), session.Doc{
			"account_id": "acct", "hook_event_name": session.MemoryEventName, "cwd": root, "created_at": time.Now(),
			"memory": map[string]any{"id": "memory-pinned/github.com/o/keyed", "kind": "memory-pinned", "project": "github.com/o/keyed", "text": "Always run the checks.", "hash": "h"},
		}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	tokens := auth.OpenTokenFile(filepath.Join(t.TempDir(), "tokens.json"))
	key, err := tokens.CreateEnvironmentKey("cloud-env", "acct", []string{"*"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	c := server.NewClued(server.CluedOptions{
		Version: "test", Tokens: tokens, Exchange: tokens, Sessions: st,
		Open:   func(_ context.Context, p string) (store.Store, error) { return memstore.New(p), nil },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	t.Cleanup(c.Close)
	var exchanges atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == remote.PathTokenExchange {
			exchanges.Add(1)
			// Past the whoami probe's second and a lookup's half of primeBudget.
			time.Sleep(primeBudget/2 + 100*time.Millisecond)
		}
		c.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	t.Setenv("CLUED_SERVER_URL", ts.URL)
	t.Setenv("CLUED_SERVER_KEY", key)

	in, _ := json.Marshal(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "cwd": root, "session_id": "now"})
	out := hookRun(t, string(in)).stdout
	for _, want := range []string{"server: healthy (" + ts.URL + ")", "keyed-1", "Always run the checks."} {
		if !strings.Contains(out, want) {
			t.Errorf("the report lacks %q", want)
		}
	}
	if strings.Contains(out, "unavailable") || t.Failed() {
		t.Errorf("a lookup did not wait for the token:\n%s", strings.ReplaceAll(out, `\n`, "\n"))
	}
	if n := exchanges.Load(); n != 1 {
		t.Errorf("%d exchanges, want the one the report and the status review share", n)
	}
}
