package ctxsource

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxdata"
	"github.com/robbiebyrd/clued/mind-palace/collect/gitprobe"
)

// fakeTouches is a TouchSource that records what it was asked.
type fakeTouches struct {
	items []ctxdata.Touch
	err   error
	calls int
	cwd   string
	paths []string
	since time.Time
}

func (f *fakeTouches) Touches(_ context.Context, cwd string, paths []string, since time.Time) ([]ctxdata.Touch, error) {
	f.calls++
	f.cwd, f.paths, f.since = cwd, paths, since
	return f.items, f.err
}

func collectTouches(t *testing.T, d Deps, o Options) *ctxdata.Touches {
	t.Helper()
	return collectOne(t, New(d, o), "touches").(*ctxdata.Touches)
}

func TestTouchesSource(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		root := newRepo(t)
		probe := &gitprobe.Probe{Root: root}
		for name, c := range map[string]struct {
			deps Deps
			opts Options
		}{
			"no touch source": {Deps{Root: root, Git: probe}, Options{}},
			"NoStore":         {Deps{Root: root, Git: probe, Touches: &fakeTouches{}}, Options{NoStore: true}},
		} {
			v := collectTouches(t, c.deps, c.opts)
			if v.State != ctxdata.Disabled || v.Sentinel != collect.StoreDisabled || len(v.Items) != 0 {
				t.Errorf("%s: %+v, want disabled %q", name, v, collect.StoreDisabled)
			}
			if f, ok := c.deps.Touches.(*fakeTouches); ok && f.calls != 0 {
				t.Errorf("%s: the store was asked", name)
			}
		}
	})

	t.Run("no base or no changes", func(t *testing.T) {
		notRepo := t.TempDir()
		detached := newRepo(t)
		git(t, detached, "checkout", "-q", "--detach")
		atBase := newRepo(t)
		git(t, atBase, "checkout", "-q", "main")
		for name, d := range map[string]Deps{
			"nil git":          {Root: notRepo},
			"not a repository": {Root: notRepo, Git: &gitprobe.Probe{Root: notRepo}},
			"detached HEAD":    {Root: detached, Git: &gitprobe.Probe{Root: detached}},
			"HEAD at the base": {Root: atBase, Git: &gitprobe.Probe{Root: atBase}},
		} {
			f := &fakeTouches{}
			d.Touches = f
			v := collectTouches(t, d, Options{})
			if v.State != ctxdata.Fresh || len(v.Items) != 0 || f.calls != 0 {
				t.Errorf("%s: %+v after %d calls, want fresh, empty and no store call", name, v, f.calls)
			}
		}
	})

	t.Run("the sessions that edited the branch", func(t *testing.T) {
		root := newRepo(t) // main: a.txt, b.txt; feat: c.txt
		git(t, root, "mv", "a.txt", "renamed.txt")
		git(t, root, "commit", "-q", "-m", "rename a.txt")
		_, _, _, at, ok, err := branchBase(context.Background(), &gitprobe.Probe{Root: root})
		if err != nil || !ok {
			t.Fatalf("branchBase: ok %v err %v", ok, err)
		}
		want := []ctxdata.Touch{{SessionID: "s1", LastTouch: at.Add(time.Hour), Files: []string{"c.txt"}, LinesAdded: 1}}
		f := &fakeTouches{items: want}
		v := collectTouches(t, Deps{Root: root, Git: &gitprobe.Probe{Root: root}, Touches: f}, Options{})
		if v.State != ctxdata.Fresh || len(v.Items) != 1 || v.Items[0].SessionID != "s1" {
			t.Fatalf("touches = %+v", v)
		}
		// A rename is asked about by both its paths: a session may have
		// edited the file before the branch moved it.
		sort.Strings(f.paths)
		if got := strings.Join(f.paths, ","); got != "a.txt,c.txt,renamed.txt" {
			t.Errorf("paths = %s, want a.txt,c.txt,renamed.txt", got)
		}
		if !f.since.Equal(at) {
			t.Errorf("since = %v, want the merge base's time %v", f.since, at)
		}
		if abs, _ := filepath.Abs(root); f.cwd != filepath.ToSlash(abs) {
			t.Errorf("cwd = %q, want %q", f.cwd, filepath.ToSlash(abs))
		}
	})

	t.Run("a store failure is unavailable", func(t *testing.T) {
		root := newRepo(t)
		f := &fakeTouches{err: errors.New("connection refused")}
		e := &Engine{Sources: New(Deps{Root: root, Git: &gitprobe.Probe{Root: root}, Touches: f}, Options{}), Budget: 5 * time.Second}
		v := e.Resolve(context.Background(), []string{"touches"})["Touches"].(*ctxdata.Touches)
		if v.State != ctxdata.Unavailable || v.Sentinel != collect.StoreUnavailable || len(v.Items) != 0 {
			t.Fatalf("touches = %+v, want unavailable %q", v, collect.StoreUnavailable)
		}
		f.err = context.DeadlineExceeded
		v = e.Resolve(context.Background(), []string{"touches"})["Touches"].(*ctxdata.Touches)
		if v.State != ctxdata.Unavailable || v.Sentinel != collect.StoreUnavailable+" (timeout)" {
			t.Fatalf("touches = %+v, want unavailable with the timeout", v)
		}
	})
}

func TestTouchesFingerprintFollowsHEAD(t *testing.T) {
	root := newRepo(t)
	d := Deps{Root: root, Git: &gitprobe.Probe{Root: root}, Touches: &fakeTouches{}, ConfigDir: t.TempDir()}
	sum := func() string {
		t.Helper()
		s, _ := New(d, Options{}).ByName("touches")
		v, ok := s.Rule.Fingerprint(context.Background())
		if !ok {
			t.Fatal("fingerprint not ok")
		}
		return v
	}
	before := sum()
	git(t, root, "commit", "-q", "--allow-empty", "-m", "one more")
	if sum() == before {
		t.Fatal("the fingerprint ignores a new commit")
	}
}
