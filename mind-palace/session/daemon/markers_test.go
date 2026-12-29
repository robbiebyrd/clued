package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
)

// cleans runs the clean-up as Run does, until it has gone through once.
func (f *gateFixture) cleans(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := exclusion.NewCleaner(f.d.opts.Config, f.d.opts.Config.Dir())
	waiting, read := c.Waiting, make(chan struct{}, 1)
	c.Waiting = func(visit func([]byte)) error {
		defer func() { read <- struct{}{} }()
		return waiting(visit)
	}
	done := make(chan struct{})
	go func() { defer close(done); f.d.cleanMarkers(ctx, c) }()
	select {
	case <-read: // it removes what is left now
	case <-time.After(10 * time.Second):
		t.Fatal("no marker was old")
	}
	eventually(t, "the removal, and its line in the log", func() bool {
		_, err := os.Lstat(f.marker())
		return os.IsNotExist(err) && strings.Contains(f.logs.String(), "files that marked sessions of excluded folders were removed")
	})
	cancel()
	<-done
}

// What a session does that comes back after its marker went. The daemon that saw it
// excluded keeps that; the next one goes by what it is given.
func TestASessionThatComesBackAfterItsMarkerWent(t *testing.T) {
	f, path := eventOnly(t)
	other := f.workIn(t, "s2", "/work")
	if filepath.Dir(filepath.Dir(other)) != filepath.Clean(f.d.opts.Config.ProjectsDir) {
		t.Fatalf("the transcript %s is in no project", other)
	}
	c := exclusion.NewCleaner(f.d.opts.Config, f.d.opts.Config.Dir())
	if n, err := c.Run(t.Context()); n != 0 || err != nil { // sees the transcript
		t.Fatal(n, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(f.marker(), at, at); err != nil {
		t.Fatal(err)
	}
	f.cleans(t)
	if log := f.logs.String(); strings.Contains(log, "/secret") {
		t.Errorf("the log names the folder: %q", log)
	}

	f.sendDoc(t, prompt("/work", "", "the same daemon"))
	f.stores(t, "before")
	f.forgetLog()

	f = f.restarted(t, nil)
	f.sendDoc(t, prompt("/work", "", "the next daemon"))
	f.stores(t, "before", "the next daemon")
	f.sendDoc(t, prompt("/secret/x", "", "in the folder"))
	f.sendDoc(t, prompt("/work", "", "and out of it"))
	f.stores(t, "before", "the next daemon")
	if _, err := os.Lstat(f.marker()); err != nil {
		t.Errorf("the folder is not marked again: %v", err)
	}
	f.forgetLog()
}

// A transcript that is put back, and names the folder in a line, excludes the session
// without a marker.
func TestATranscriptThatComesBackAfterTheMarkerWent(t *testing.T) {
	f, path := eventOnly(t)
	if err := os.Remove(f.marker()); err != nil {
		t.Fatal(err)
	}
	f = f.restarted(t, nil)
	appendLines(t, path, in("/secret"))
	f.sendDoc(t, prompt("/work", path, "after"))
	f.stores(t, "before")
	f.forgetLog()
}
