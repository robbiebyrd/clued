package wal_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/session/wal"
)

// Waiting has the events of the log and of the event files, without those that are
// done with and what is no event.
func TestWaiting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.wal")
	list := func() (got []string) {
		wal.Waiting(path, func(id, cwd string) { got = append(got, id+" "+cwd) })
		return got
	}
	if got := list(); got != nil {
		t.Errorf("without a log: %q", got)
	}
	for name, text := range map[string]string{
		path:              `{"session_id":"a","cwd":"/x"}` + "\n#\"session_id\":\"done\"}\nno event\n\n" + `{"session_id":"b"}`,
		path + ".1.event": `{"session_id":"c","cwd":"/y","clued_folder":"/no"}`,
		path + ".2.event": `{"session_id":"d","clued_folder":"/z"}`,
	} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := list(); !slices.Equal(got, []string{"a /x", "b ", "c /y", "d /z"}) {
		t.Errorf("waiting = %q", got)
	}
}
