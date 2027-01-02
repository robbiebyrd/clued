package repocall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/digest"
	"github.com/robbiebyrd/clued/mind-palace/session/memory"
	"github.com/robbiebyrd/clued/mind-palace/session/memsession"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// TestMain runs the tests without the CLUED_* variables of the machine, which the
// configuration is read from too, and with an empty home directory.
func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "CLUED_") {
			os.Unsetenv(name)
		}
	}
	home, err := os.MkdirTemp("", "repocall-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

const (
	shopOrigin = "git@github.com:acme/shop.git"
	shopSlug   = "github.com__acme__shop"
	blogOrigin = "git@github.com:acme/blog.git"
	blogSlug   = "github.com__acme__blog"
	account    = "acct-made-up"
)

// machine is a linked machine with a config folder of its own, and the server that it is
// linked to. Each call is a Process of its own (call), as it is for hooks.
type machine struct {
	t       *testing.T
	path    string // the config file
	backing *memsession.Store
	opened  int // how often a store was opened

	mu      sync.Mutex
	log     []string
	answers map[string]reposettings.Answer // by slug; a 404 without the route for the others
	asked   []string                       // the paths of the requests
	during  func()                         // called in a request, before the answer
	down    bool                           // the server gives no answer

	noCapture bool
	settings  string // of a run that started this one, "" for none
	dir       string // the working directory
}

func newMachine(t *testing.T, keys map[string]any) *machine {
	t.Helper()
	m := &machine{t: t, path: filepath.Join(t.TempDir(), "clued", "config.json"), backing: memsession.New(), answers: map[string]reposettings.Answer{}, dir: t.TempDir()}
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		t.Fatal(err)
	}
	all := map[string]any{"serverUrl": "https://clued.example", "serverToken": "a-token"}
	for k, v := range keys {
		all[k] = v
	}
	m.configure(all)
	return m
}

func (m *machine) configure(keys map[string]any) {
	m.t.Helper()
	raw, err := json.Marshal(keys)
	if err == nil {
		err = os.WriteFile(m.path, raw, 0o600)
	}
	if err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) folder() string      { return filepath.Dir(m.path) }
func (m *machine) own() session.Config { return session.LoadConfig(m.path) }

// Authenticate and Send make the machine's server of it.
func (m *machine) Authenticate(context.Context) error { return nil }

func (m *machine) Send(_ context.Context, _, path string, _ http.Header, _ string, _ []byte) (*remote.Response, error) {
	m.mu.Lock()
	m.asked = append(m.asked, path)
	during := m.during
	m.mu.Unlock()
	if during != nil {
		during()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.down {
		return nil, errors.New("connection refused")
	}
	for slug, answer := range m.answers {
		if path == reposettings.Path(slug) {
			raw, err := json.Marshal(answer)
			return &remote.Response{Status: http.StatusOK, Envelope: true, OK: true, Result: raw}, err
		}
	}
	return &remote.Response{Status: http.StatusNotFound}, nil
}

// call is the Process of a new call.
func (m *machine) call() *Process {
	var store, opened session.Store
	var p *Process
	capturing := func(store session.Store, cfg session.Config) session.Store {
		wrapped, err := redact.FromConfig(store, cfg)
		if err != nil {
			m.t.Error(err)
		}
		return wrapped
	}
	p = New(Host{
		ConfigPath: func() string { return m.path },
		Own:        m.own,
		Project: func(dir string) (string, error) {
			cfg, err := config.LoadIn(dir, "")
			if err != nil {
				return "", err
			}
			return cfg.Remote.Project, nil
		},
		NoCapture:   func() bool { return m.noCapture },
		RunSettings: func() (string, bool) { return m.settings, m.settings != "" },
		WorkingDir:  func() string { return m.dir },
		Folder:      func(ev *agenthook.Event) string { return ev.Session.CWD },
		Now:         time.Now,
		Sender:      func(session.Config) (Sender, bool) { return m, true },
		Log: func(problem string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.log = append(m.log, problem)
		},
		Refresh: func(string) error { return nil },
		Connect: func(context.Context, session.Config) (session.Store, error) { m.opened++; return m.backing, nil },
		Open: func(context.Context) (session.Store, error) {
			if store == nil {
				m.opened++
				opened, store = m.backing, capturing(m.backing, p.Config())
			}
			return store, nil
		},
		Opened:    func() session.Store { return opened },
		Capturing: capturing,
		Memory: func(store session.Store) *memory.Service {
			return &memory.Service{Store: store, AccountID: account, StateDir: m.t.TempDir()}
		},
		Digest: func(store session.Store) *digest.Service { return &digest.Service{Store: store, AccountID: account} },
	})
	return p
}

// hook is a new call for an event in the folder dir, after the step before its listeners.
func (m *machine) hook(dir string) *Process {
	m.t.Helper()
	p := m.call()
	p.LoadMachine()
	p.BeforeListeners(m.t.Context(), toolEvent(dir), true, (*Process).LookUp)
	return p
}

func toolEvent(dir string) *agenthook.Event {
	return &agenthook.Event{Agent: session.AgentClaudeCode, Kind: agenthook.KindToolPost, NativeName: "PostToolUse", Session: agenthook.Session{ID: "sid-1", CWD: dir}}
}

// said is what was logged since the last call, each line checked for what no log may hold.
func (m *machine) said() string {
	m.t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	all := strings.Join(m.log, "\n")
	if strings.Contains(all, "a-token") || strings.Contains(all, m.folder()) {
		m.t.Errorf("the log has the token or a path of the config folder: %q", all)
	}
	m.log = nil
	return all
}

// requests is how many there were since the last call.
func (m *machine) requests() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := len(m.asked)
	m.asked = nil
	return n
}

// keeps puts answer into the copy for slug, as an earlier call got it.
func (m *machine) keeps(slug string, answer reposettings.Answer) {
	m.t.Helper()
	store := reposettings.Store{Dir: m.folder()}
	id, _ := reposettings.IdentityOf(m.own())
	n, err := store.Begin(m.t.Context())
	if err != nil {
		m.t.Fatal(err)
	}
	_, written, err := store.Commit(m.t.Context(), slug, n, id,
		func() (reposettings.Identity, bool) { return id, true }, reposettings.Outcome{Kind: reposettings.Fresh, Answer: answer})
	if err != nil || !written {
		m.t.Fatalf("Commit = %v, %v", written, err)
	}
}

func (m *machine) damages(name string) {
	m.t.Helper()
	path := filepath.Join(m.folder(), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		m.t.Fatal(err)
	}
}

// locks holds the lock of the copies, as another process does.
func (m *machine) locks() (release func()) {
	m.t.Helper()
	release, held, err := statefile.TryLock(filepath.Join(m.folder(), "repositories.lock"))
	if err != nil || held {
		m.t.Fatal(held, err)
	}
	return sync.OnceFunc(release)
}

// nothing is an answer without settings, masks one that masks the word, and withoutContent
// one that leaves content out.
func nothing(slug string) reposettings.Answer {
	return reposettings.Answer{Project: slug, Settings: map[string]reposettings.Setting{}}.WithRevision()
}

func masks(slug, word string) reposettings.Answer {
	a := nothing(slug)
	a.Settings["redactAtCapture"] = reposettings.Setting{Value: json.RawMessage("true"), From: reposettings.FromProject}
	a.Settings["redactPatterns"] = reposettings.Setting{Entries: []reposettings.Entry{{Value: word, From: reposettings.FromProject}}}
	return a.WithRevision()
}

func withoutContent(slug string) reposettings.Answer {
	a := nothing(slug)
	a.Settings["captureContent"] = reposettings.Setting{Value: json.RawMessage("false"), From: reposettings.FromProject}
	return a.WithRevision()
}

// checkout is a new git repository, with an origin unless that is empty.
func checkout(t *testing.T, origin string) string {
	t.Helper()
	dir := t.TempDir()
	calls := [][]string{{"init", "-q"}}
	if origin != "" {
		calls = append(calls, []string{"remote", "add", "origin", origin})
	}
	for _, args := range calls {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

// gitThat puts a stand-in for git on the PATH, until back is called.
func gitThat(t *testing.T, script string) (back func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for git is a shell script")
	}
	bin, path := t.TempDir(), os.Getenv("PATH")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+path)
	return func() { t.Setenv("PATH", path) }
}

const gitIsEnded = "kill -KILL $$"

// patternsOf is the redactPatterns of cfg in one line.
func patternsOf(cfg session.Config) string { return strings.Join(cfg.RedactPatterns, " ") }

// swapLogin gives the machine another login.
func (m *machine) swapLogin() {
	raw, err := os.ReadFile(m.path)
	if err == nil {
		err = os.WriteFile(m.path, bytes.Replace(raw, []byte("a-token"), []byte("another"), 1), 0o600)
	}
	if err != nil {
		m.t.Error(err)
	}
}
