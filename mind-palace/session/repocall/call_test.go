package repocall

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// A reason that a later call can find gone makes the data wait. The next call judges it anew,
// and has the settings of the repository once it is gone.
func TestDataWaitsForAReasonThatCanPass(t *testing.T) {
	shop := checkout(t, shopOrigin)
	for name, tc := range map[string]struct {
		breaks func(t *testing.T, m *machine) (mends func())
		says   string
	}{
		"git was ended": {func(t *testing.T, _ *machine) func() { return gitThat(t, gitIsEnded) }, "git was ended before it answered"},
		"another process has the lock of the copies": {func(_ *testing.T, m *machine) func() { return m.locks() }, reposettings.ErrAskLater.Error()},
		"the copy cannot be read, nor renewed": {func(_ *testing.T, m *machine) func() {
			m.damages("repositories/" + shopSlug + ".json")
			m.down = true
			return func() { // and a minute later
				m.down = false
				remove(t, filepath.Join(m.folder(), "repositories", shopSlug+".failed"))
			}
		}, shopSlug + ".json"},
		"the excluded folders cannot be read": {func(t *testing.T, m *machine) func() {
			m.damages(reposettings.FoldersFile)
			return func() { remove(t, filepath.Join(m.folder(), reposettings.FoldersFile)) }
		}, reposettings.FoldersFile},
		"the repository's configuration does not load": {func(t *testing.T, _ *machine) func() {
			path := filepath.Join(shop, "mind-palace.config.json")
			if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			return func() { remove(t, path) }
		}, ErrConfig.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t, nil)
			m.answers[shopSlug] = masks(shopSlug, "WORD")
			mends := tc.breaks(t, m)
			p := m.hook(shop)
			if said := m.said(); !p.HoldsBack() || !strings.Contains(said, tc.says) || !strings.Contains(said, "the capture waits until") {
				t.Errorf("holds back: %v, log = %q; want it to wait for %q", p.HoldsBack(), said, tc.says)
			}
			mends()
			if p := m.hook(shop); p.HoldsBack() || patternsOf(p.Config()) != "WORD" {
				t.Errorf("the next call: holds back %v, patterns %q, log %q", p.HoldsBack(), patternsOf(p.Config()), m.said())
			}
		})
	}
}

// A reason that no later call ends lets the data out under the strictest settings of all copies
// here. Each call judges the reason anew, and has the copies of then.
func TestDataGoesOutUnderTheStrictestSettingsForAReasonThatLasts(t *testing.T) {
	shop := checkout(t, shopOrigin)
	for name, tc := range map[string]struct {
		breaks func(t *testing.T, m *machine) (mends func())
		says   string
	}{
		"git is not there": {func(t *testing.T, _ *machine) func() {
			path := os.Getenv("PATH")
			t.Setenv("PATH", t.TempDir())
			return func() { t.Setenv("PATH", path) }
		}, "git cannot be started"},
		"git refuses the folder": {func(t *testing.T, _ *machine) func() {
			return gitThat(t, `echo "fatal: detected dubious ownership in repository at '$PWD'" >&2; exit 128`)
		}, "git refuses the owner of the folder"},
		"git names no repository": {func(t *testing.T, _ *machine) func() {
			return gitThat(t, `echo "fatal: not a git repository" >&2; exit 128`)
		}, "git does not"},
		"git does not say whether there is an origin": {func(t *testing.T, _ *machine) func() {
			return gitThat(t, `case "$3" in remote) echo "usage: git remote" >&2; exit 129;; esac; PATH=${PATH#*:} exec git "$@"`)
		}, "git does not say whether the repository has an origin"},
		"nothing can be fetched, since its file cannot be written": {func(t *testing.T, m *machine) func() {
			path := filepath.Join(m.folder(), "repositories.seq")
			remove(t, path)
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			return func() { remove(t, path) }
		}, "repositories.seq cannot be written"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t, map[string]any{"redactPatterns": []string{"OWN"}})
			m.answers[shopSlug] = masks(shopSlug, "WORD")
			m.keeps(blogSlug, masks(blogSlug, "OTHER"))
			mends := tc.breaks(t, m)
			p := m.hook(shop)
			if got := patternsOf(p.Config()); p.HoldsBack() || got != "OWN OTHER" {
				t.Errorf("holds back: %v, patterns %q; want those of the machine and of the other copy", p.HoldsBack(), got)
			}
			if said := m.said(); !strings.Contains(said, tc.says) || strings.Contains(said, "waits") || !strings.Contains(said, "under the strictest settings") {
				t.Errorf("log = %q, want %q and what follows", said, tc.says)
			}
			mends()
			if p := m.hook(shop); p.HoldsBack() || patternsOf(p.Config()) != "OWN WORD" {
				t.Errorf("the next call: holds back %v, patterns %q, log %q", p.HoldsBack(), patternsOf(p.Config()), m.said())
			}
		})
	}
	t.Run("the folder is gone", func(t *testing.T) {
		m, gone := newMachine(t, nil), filepath.Join(t.TempDir(), "gone")
		for _, want := range []string{"", "OTHER"} {
			if p := m.hook(gone); p.HoldsBack() || patternsOf(p.Config()) != want || m.said() != "" {
				t.Errorf("holds back %v, patterns %q, want %q and no word", p.HoldsBack(), patternsOf(p.Config()), want)
			}
			m.keeps(blogSlug, masks(blogSlug, "OTHER"))
		}
	})
	t.Run("and a copy that cannot be read", func(t *testing.T) { // that can pass, and there could be more to ask for
		m := newMachine(t, nil)
		m.damages("repositories/" + blogSlug + ".json")
		t.Setenv("PATH", t.TempDir())
		if p := m.hook(shop); !p.HoldsBack() || !strings.Contains(m.said(), blogSlug+".json") {
			t.Error("the data does not wait for the copy")
		}
	})
}

// The server has answered, and the call goes by that, also when no later one will have it.
func TestAnAnswerInHandThatCannotBeKeptApplies(t *testing.T) {
	shop, blog := checkout(t, shopOrigin), checkout(t, blogOrigin)
	m := newMachine(t, nil)
	m.answers[shopSlug], m.answers[blogSlug] = masks(shopSlug, "WORD"), masks(blogSlug, "OTHER")
	m.keeps(shopSlug, nothing(shopSlug))
	release := func() {}
	m.during = func() { release = m.locks() } // it comes between the request and the writing
	p := m.hook(shop)
	if _, err := p.StoreFor(t.Context(), blog); err != nil {
		t.Fatal(err)
	}
	release()
	cfg, err := p.ConfigFor(t.Context(), blog)
	if err != nil || patternsOf(cfg) != "OTHER" || p.HoldsBack() {
		t.Errorf("patterns %q, %v, holds back %v; want those of the answer", patternsOf(cfg), err, p.HoldsBack())
	}
	if said := m.said(); !strings.Contains(said, reposettings.ErrNotKept.Error()) || strings.Contains(said, "waits") {
		t.Errorf("log = %q, want that it could not be kept", said)
	}
	if c, has := m.call().Copies().Read(blogSlug); has {
		t.Errorf("a copy was written: %+v", c)
	}
	// What the whole process learned counts for the strictest settings too.
	if cfg, err := p.ConfigFor(t.Context(), ""); err != nil || patternsOf(cfg) != "OTHER" {
		t.Errorf("the strictest settings: %q, %v", patternsOf(cfg), err)
	}
}

// With no place to wait the data goes out for any reason of the file system, also one that can
// pass, and under the strictest settings. Else it is lost, and the error says why.
func TestACallWithNowhereToWait(t *testing.T) {
	shop := checkout(t, shopOrigin)
	full := fmt.Errorf("the event is lost: %w", &os.PathError{Op: "write", Path: "events.wal", Err: syscall.ENOSPC})
	back := gitThat(t, gitIsEnded)
	defer back()
	waits := func(t *testing.T, m *machine) *Process {
		t.Helper()
		p := m.hook(shop)
		if !p.HoldsBack() {
			t.Fatal("the call does not hold back")
		}
		m.said()
		return p
	}
	t.Run("the disk is full", func(t *testing.T) {
		m := newMachine(t, nil)
		m.keeps(blogSlug, masks(blogSlug, "OTHER"))
		p := waits(t, m)
		if err := p.NowhereToWait(toolEvent(shop), full); err != nil || p.HoldsBack() || patternsOf(p.Config()) != "OTHER" {
			t.Errorf("%v, holds back %v, patterns %q; want the strictest settings", err, p.HoldsBack(), patternsOf(p.Config()))
		}
		if said := m.said(); !strings.Contains(said, "no space left on device") {
			t.Errorf("log = %q", said)
		}
		waits(t, m) // it says nothing of the next call
	})
	t.Run("the event is refused", func(t *testing.T) {
		p, refused := waits(t, newMachine(t, nil)), errors.New("no safe session id")
		if err := p.NowhereToWait(toolEvent(shop), refused); err != refused || !p.HoldsBack() {
			t.Errorf("%v, holds back %v", err, p.HoldsBack())
		}
	})
	t.Run("the strictest settings cannot be told", func(t *testing.T) {
		m := newMachine(t, nil)
		p := waits(t, m)
		m.damages("repositories/" + blogSlug + ".json")
		if err := p.NowhereToWait(toolEvent(shop), full); err == nil || !p.HoldsBack() || !strings.Contains(err.Error(), blogSlug+".json") {
			t.Errorf("%v, holds back %v; want the event lost", err, p.HoldsBack())
		}
	})
	t.Run("the login changed", func(t *testing.T) {
		m := newMachine(t, nil)
		p := waits(t, m)
		m.swapLogin()
		if err := p.NowhereToWait(toolEvent(shop), full); err == nil || !p.HoldsBack() || !strings.Contains(err.Error(), ErrLoginChanged.Error()) {
			t.Errorf("%v, holds back %v; want the event lost", err, p.HoldsBack())
		}
	})
}

// On a machine that is not linked nothing of this applies: nothing is asked, kept or said.
func TestAMachineThatIsNotLinkedHasItsOwnConfigurationAlone(t *testing.T) {
	shop := checkout(t, shopOrigin)
	m := newMachine(t, nil)
	m.keeps(shopSlug, masks(shopSlug, "WORD"))
	m.configure(map[string]any{"redactPatterns": []string{"OWN"}})
	m.damages(reposettings.FoldersFile)
	t.Setenv("PATH", t.TempDir())
	p := m.hook(shop)
	if p.HoldsBack() || p.Repo != nil || patternsOf(p.Config()) != "OWN" {
		t.Errorf("holds back %v, repo %+v, patterns %q", p.HoldsBack(), p.Repo, patternsOf(p.Config()))
	}
	for name, settle := range map[string]func(context.Context) error{
		"Settle":             func(ctx context.Context) error { return p.Settle(ctx, shop) },
		"SettleStrictest":    func(context.Context) error { return p.SettleStrictest() },
		"SettleMemoryImport": p.SettleMemoryImport,
	} {
		if err := settle(t.Context()); err != nil || p.Repo != nil {
			t.Errorf("%s = %v, %+v", name, err, p.Repo)
		}
	}
	if stores, refused := p.StoresByFolder(); stores != nil || refused() != nil || p.EngineEnv() != nil {
		t.Error("a load or an engine's run goes by settings")
	}
	if n, said := m.requests(), m.said(); n != 0 || said != "" {
		t.Errorf("%d requests, log %q", n, said)
	}
}

// The agent waits for the step at a session start, which asks the server, and at a tool call,
// which asks nothing. Neither says that the capture waits: it is of the background run.
func TestTheRunThatTheAgentWaitsForAsksAtASessionStartAlone(t *testing.T) {
	shop := checkout(t, shopOrigin)
	for kind, requests := range map[agenthook.Kind]int{agenthook.KindSessionStart: 1, agenthook.KindToolPre: 0} {
		m := newMachine(t, nil)
		m.answers[shopSlug] = masks(shopSlug, "WORD")
		ev := toolEvent(shop)
		ev.Kind = kind
		p := m.call()
		p.LoadMachine()
		p.BeforeListeners(t.Context(), ev, false, (*Process).LookUp)
		if n := m.requests(); n != requests || patternsOf(p.Config()) != map[int]string{0: "", 1: "WORD"}[requests] {
			t.Errorf("%s: %d requests, patterns %q", kind, n, patternsOf(p.Config()))
		}
		back := gitThat(t, gitIsEnded)
		p = m.call()
		p.LoadMachine()
		p.BeforeListeners(t.Context(), ev, false, (*Process).LookUp)
		if said := m.said(); !p.HoldsBack() || !strings.Contains(said, "git was ended") || strings.Contains(said, "waits") {
			t.Errorf("%s: holds back %v, log = %q; want the reason alone", kind, p.HoldsBack(), said)
		}
		back()
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}
