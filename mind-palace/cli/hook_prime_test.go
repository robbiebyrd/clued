package cli

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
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
	if n := strings.Count(report.body.Text, "store unavailable (timeout)"); n != 2 {
		t.Errorf("%d sections say the store is unavailable, want SESSION and MEMORY:\n%s", n, report.body.Text)
	}
	if took > 20*time.Second {
		t.Errorf("took %v: the lookups waited for their deadline", took)
	}
}
