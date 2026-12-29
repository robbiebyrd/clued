package catchup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/agents/codex"
	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// markers is a hook of either agent as a process of its own has it: the marker of the
// session under the rules, and what judges an event from a folder.
func markers(t *testing.T) map[string]func(rules ...string) (exclusion.Marker, func(cwd string) error) {
	f := newFixture(t)
	write(t, f.transcript, inFolder("/work", 1))
	g, _, _ := secretFixture(t)
	return map[string]func(rules ...string) (exclusion.Marker, func(cwd string) error){
		"Claude Code": func(rules ...string) (exclusion.Marker, func(string) error) {
			e := f.hook(rules...)
			return e.marker(f.sid), func(cwd string) error { return e.MayStore(context.Background(), f.event(cwd)) }
		},
		"Codex": func(rules ...string) (exclusion.Marker, func(string) error) {
			c := g.c
			c.ExcludePaths = rules
			c.Excluded = byName(func(dir string) bool {
				return slices.ContainsFunc(rules, func(rule string) bool { return strings.HasPrefix(dir, rule) })
			})
			return c.run().marker(codexThread), func(cwd string) error {
				_, err := c.MayStore(context.Background(), session.Doc{"session_id": codexThread, "clued_agent": "codex", "cwd": cwd})
				return err
			}
		},
	}
}

type markerContent struct {
	Rules   string
	Folders []string
}

// content is what the marker's file says.
func content(m exclusion.Marker) (*markerContent, error) {
	raw, err := os.ReadFile(m.Path)
	st := &markerContent{}
	return st, errors.Join(err, json.Unmarshal(raw, st))
}

// Hooks that run at once each add their folder, also while others write the marker
// anew for other rules. An event whose hook had to wait too long comes again, as from
// the write-ahead log.
func TestAMarkerKeepsTheFoldersOfHooksThatRunAtOnce(t *testing.T) {
	const hooks = 16
	for name, hook := range markers(t) {
		t.Run(name, func(t *testing.T) {
			if _, judge := hook("/secret"); !errors.Is(judge("/secret/first"), codex.ErrExcluded) {
				t.Fatal("the first event is not excluded")
			}
			want := []string{"/secret/first"}
			start := make(chan struct{})
			var all sync.WaitGroup
			for i := range hooks {
				folder := fmt.Sprintf("/secret/%02d", i)
				want = append(want, folder)
				all.Go(func() {
					_, judge := hook("/secret", "/other")
					<-start
					err := judge(folder)
					for until := time.Now().Add(time.Minute); errors.Is(err, ErrUntold) && time.Now().Before(until); {
						err = judge(folder)
					}
					if !errors.Is(err, codex.ErrExcluded) {
						t.Errorf("%s: %v", folder, err)
					}
				})
				all.Go(func() {
					_, judge := hook("/secret", "/other")
					<-start
					if err := judge("/work"); !errors.Is(err, codex.ErrExcluded) {
						t.Errorf("/work: %v", err)
					}
				})
			}
			close(start)
			all.Wait()
			m, _ := hook("/secret", "/other")
			st, err := content(m)
			if err != nil || st == nil {
				t.Fatalf("marker = %+v, %v", st, err)
			}
			if slices.Sort(st.Folders); !slices.Equal(st.Folders, slices.Sorted(slices.Values(want))) {
				t.Errorf("%d folders are kept of %d: %q", len(st.Folders), len(want), st.Folders)
			}
		})
	}
}

// While another hook has the marker's lock, an event with a new folder waits, and not
// for long. One that has nothing to add takes no lock. A lock that a killed process
// left holds nothing up.
func TestAMarkerWhoseLockIsHeld(t *testing.T) {
	for name, hook := range markers(t) {
		t.Run(name, func(t *testing.T) {
			m, judge := hook("/secret")
			lock := strings.TrimSuffix(m.Path, ".json") + ".lock"
			if err := judge("/secret/a"); !errors.Is(err, codex.ErrExcluded) {
				t.Fatal(err)
			}
			release, held, err := statefile.WaitLock(t.Context(), lock, time.Now().Add(time.Second), nil)
			if held || err != nil {
				t.Fatalf("held %v, %v", held, err)
			}
			before := time.Now()
			if err := judge("/secret/b"); !errors.Is(err, ErrUntold) {
				t.Errorf("a new folder: %v", err)
			}
			if took := time.Since(before); took < exclusion.MarkerWait || took > 20*exclusion.MarkerWait {
				t.Errorf("waited %v", took)
			}
			if err := judge("/secret/a"); !errors.Is(err, codex.ErrExcluded) {
				t.Errorf("a folder that is kept: %v", err)
			}
			_, other := hook("/secret", "/other")
			if err := other("/work"); !errors.Is(err, codex.ErrExcluded) {
				t.Errorf("other rules: %v", err)
			}
			if st, _ := content(m); st.Rules != m.Rules || len(st.Folders) != 1 {
				t.Errorf("marker = %+v, want it as it was", st)
			}
			release()

			write(t, lock, "1 1") // as a process that is gone has it
			old := time.Now().Add(-2 * statefile.StaleAfter)
			if err := os.Chtimes(lock, old, old); err != nil {
				t.Fatal(err)
			}
			if err := judge("/secret/b"); !errors.Is(err, codex.ErrExcluded) {
				t.Errorf("after a killed process: %v", err)
			}
			if st, _ := content(m); !slices.Equal(st.Folders, []string{"/secret/a", "/secret/b"}) {
				t.Errorf("marker = %+v", st)
			}
		})
	}
}
