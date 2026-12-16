//go:build unix

package ctxtmpl

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNonRegularFileIsRefusedWithoutHanging(t *testing.T) {
	u, r := t.TempDir(), t.TempDir()
	for _, dir := range []string{u, r} {
		if err := syscall.Mkfifo(filepath.Join(dir, "pipe.tmpl"), 0o600); err != nil {
			t.Skip(err)
		}
		if err := os.Symlink("pipe.tmpl", filepath.Join(dir, "link.tmpl")); err != nil {
			t.Skip(err)
		}
	}
	done := make(chan []Info, 1)
	errs := make(chan error, 4)
	go func() {
		l := Loader{UserDir: u, RepoDir: r}
		for _, n := range []string{"pipe", "link"} {
			_, err := l.Load(n)
			errs <- err
		}
		done <- l.List()
	}()
	select {
	case list := <-done:
		for i := 0; i < 2; i++ {
			if err := <-errs; err == nil || !strings.Contains(err.Error(), ".tmpl") {
				t.Errorf("load: %v", err)
			}
		}
		for _, in := range list {
			if (in.Name == "pipe" || in.Name == "link") && in.Ignored == "" {
				t.Errorf("%s/%s listed as usable", in.Layer, in.Name)
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Load or List blocked on a FIFO")
	}
}
