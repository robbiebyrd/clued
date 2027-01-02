package repocall

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// Where the data of a hook would wait a command refuses, before it has opened a store, and says
// why without a path of the config folder.
func TestWhatACommandRefuses(t *testing.T) {
	shop := checkout(t, shopOrigin)
	settle := func(p *Process, ctx context.Context) error { return p.Settle(ctx, shop) }
	for name, tc := range map[string]struct {
		breaks func(t *testing.T, m *machine)
		settle func(p *Process, ctx context.Context) error
		why    string
	}{
		"git was ended": {func(t *testing.T, _ *machine) { gitThat(t, gitIsEnded) }, settle, ErrUntold.Error() + ": git was ended before it answered"},
		"another process has the lock of the copies": {func(t *testing.T, m *machine) { t.Cleanup(m.locks()) }, settle, reposettings.ErrAskLater.Error()},
		"the excluded folders cannot be read":        {func(_ *testing.T, m *machine) { m.damages(reposettings.FoldersFile) }, settle, reposettings.FoldersFile},
		"the login changes meanwhile":                {func(_ *testing.T, m *machine) { m.during = m.swapLogin }, settle, ErrLoginChanged.Error()},
		"no working directory": {func(_ *testing.T, m *machine) { m.dir = "." },
			func(p *Process, ctx context.Context) error { return p.SettleHere(ctx) }, errNoWorkingDir.Error()},
		"the strictest settings, and a copy that cannot be read": {func(_ *testing.T, m *machine) { m.damages("repositories/" + blogSlug + ".json") },
			func(p *Process, _ context.Context) error { return p.SettleStrictest() }, blogSlug + ".json"},
		"the settings of the run that started this one": {func(_ *testing.T, m *machine) { m.noCapture, m.settings = true, `{"captureContent":true}` },
			func(p *Process, ctx context.Context) error { return p.SettleToRemember(ctx, shop) }, session.RunSettingsEnv},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t, nil)
			m.answers[shopSlug] = masks(shopSlug, "WORD")
			tc.breaks(t, m)
			p := m.call()
			err := tc.settle(p, t.Context())
			if err == nil || !strings.HasPrefix(err.Error(), "nothing was stored or sent: ") || !strings.Contains(err.Error(), tc.why) || strings.Contains(err.Error(), m.folder()) {
				t.Errorf("err = %v, want a refusal with %q", err, tc.why)
			}
			if p.Cfg != nil || p.Repo != nil || m.opened != 0 {
				t.Errorf("it goes on: %+v, %+v, %d stores", p.Cfg, p.Repo, m.opened)
			}
		})
	}
}

// What lasts is no reason to refuse: the command goes by the strictest settings, as a hook does.
func TestACommandGoesByTheStrictestSettingsForAReasonThatLasts(t *testing.T) {
	m, shop := newMachine(t, nil), checkout(t, shopOrigin)
	m.keeps(blogSlug, masks(blogSlug, "OTHER"))
	t.Setenv("PATH", t.TempDir())
	p := m.call()
	if err := p.Settle(t.Context(), shop); err != nil || patternsOf(p.Config()) != "OTHER" {
		t.Errorf("%v, patterns %q", err, patternsOf(p.Config()))
	}
}

// A repository without an answer is asked for first, and the command has the answer.
func TestACommandHasTheSettingsOfItsRepository(t *testing.T) {
	m, shop := newMachine(t, nil), checkout(t, shopOrigin)
	m.answers[shopSlug] = masks(shopSlug, "WORD")
	p := m.call()
	if err := p.Settle(t.Context(), shop); err != nil || patternsOf(p.Config()) != "WORD" || m.requests() != 1 {
		t.Errorf("%v, patterns %q", err, patternsOf(p.Config()))
	}
}

// The engine's agent masks with the patterns of the run that started it and its own machine's,
// and asks nothing.
func TestAnEnginesRunRemembersByTheSettingsOfItsParent(t *testing.T) {
	m, shop := newMachine(t, map[string]any{"redactPatterns": []string{"OWN"}}), checkout(t, shopOrigin)
	m.keeps(shopSlug, masks(shopSlug, "WORD"))
	parent := m.call()
	if err := parent.Settle(t.Context(), shop); err != nil {
		t.Fatal(err)
	}
	env := parent.EngineEnv()
	if len(env) != 1 || strings.Contains(env[0], "a-token") {
		t.Fatalf("the environment is %q", env)
	}
	_, m.settings, _ = strings.Cut(env[0], "=")
	m.noCapture = true
	m.requests()
	p := m.call()
	if err := p.SettleToRemember(t.Context(), t.TempDir()); err != nil || patternsOf(p.Config()) != "OWN WORD" || !p.Config().RedactsAtCapture() || m.requests() != 0 {
		t.Errorf("%v, patterns %q", err, patternsOf(p.Config()))
	}
}

// Each call of an MCP server is for the login that the server began with.
func TestACallOfAnMCPServerRefusesAnotherLogin(t *testing.T) {
	m, shop := newMachine(t, nil), checkout(t, shopOrigin)
	m.keeps(shopSlug, masks(shopSlug, "WORD"))
	began, _ := reposettings.IdentityOf(m.own())
	opened := func() session.Store { return m.backing }
	if store, cfg, err := m.call().SettleCall(t.Context(), shop, false, began, opened); err != nil || store == nil || patternsOf(cfg) != "WORD" {
		t.Errorf("%v, patterns %q", err, patternsOf(cfg))
	}
	if store, _, err := m.call().SettleCall(t.Context(), shop, false, began, func() session.Store { return nil }); store != nil || err == nil {
		t.Errorf("without a store: %v", err)
	}
	m.swapLogin()
	if store, _, err := m.call().SettleCall(t.Context(), shop, false, began, opened); store != nil || err == nil || !strings.Contains(err.Error(), "the login changed since this MCP server started") {
		t.Errorf("with another login: %v", err)
	}
}

// Where the strictest settings leave content out, a text keeps its own when its project says so
// in each of its folders here, and is refused when that cannot be told.
func TestWhoseContentATextKeeps(t *testing.T) {
	shop, clone, blog := checkout(t, shopOrigin), checkout(t, shopOrigin), checkout(t, blogOrigin)
	stored := func(m *machine, id, origin, folder string) {
		if err := m.backing.UpsertSession(t.Context(), session.Session{SessionID: id, AccountID: session.AccountIDFor(m.own()), GitOrigin: origin, Cwd: folder, LastSeen: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	run := func(m *machine, id string) (*Process, error) {
		p := m.call()
		_, err := p.SettleRun(t.Context(), MemoryProject{Folder: func() string { return m.dir }, Key: func(context.Context) (string, error) { return "", nil }}, id)
		return p, err
	}
	m := newMachine(t, nil)
	m.keeps(shopSlug, nothing(shopSlug))
	m.keeps(blogSlug, withoutContent(blogSlug))
	stored(m, "s-shop", shopOrigin, shop)
	stored(m, "s-clone", shopOrigin, clone)
	stored(m, "s-blog", blogOrigin, blog)
	for id, keeps := range map[string]bool{"s-shop": true, "s-blog": false} {
		if p, err := run(m, id); err != nil || p.Config().CapturesContent() != keeps {
			t.Errorf("%s: %v, want content %v", id, err, keeps)
		}
	}
	for name, settle := range map[string]func(p *Process) error{
		"a session that is not stored": func(p *Process) error {
			_, err := p.SettleRun(t.Context(), MemoryProject{}, "s-none")
			return err
		},
		"an import": func(p *Process) error { return p.SettleMemoryImport(t.Context()) },
	} {
		if err := settle(m.call()); err == nil || !strings.Contains(err.Error(), name+" does not tell which folder") {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
}

// The command says what came of a request, or why there was none, and asks only with refresh.
func TestTheReportSaysWhyNothingWasAsked(t *testing.T) {
	shop := checkout(t, shopOrigin)
	for name, tc := range map[string]struct {
		keys     map[string]any
		dir      string
		state    string
		refresh  string
		requests int
	}{
		"asked":                     {nil, shop, reposettings.StateFresh, "the server answered, and the copy is renewed", 1},
		"a folder that is excluded": {map[string]any{"excludePaths": []string{shop}}, shop, reposettings.StateNone, "the machine's own excludePaths cover this folder", 0},
		"no repository":             {nil, t.TempDir(), reposettings.StateNone, "the folder is in no git repository", 0},
		"local mode":                {map[string]any{"serverUrl": "", "serverToken": ""}, shop, stateLocal, "this machine is in local mode", 0},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t, tc.keys)
			m.answers[shopSlug] = nothing(shopSlug)
			if got, _, err := m.call().Report(t.Context(), tc.dir, Ask{}); err != nil || got.Refresh != "" || got.State != cmp.Or(map[string]string{stateLocal: stateLocal}[tc.state], reposettings.StateNone) || m.requests() != 0 {
				t.Errorf("without refresh: %+v", got)
			}
			if got, _, err := m.call().Report(t.Context(), tc.dir, Ask{Refresh: true}); err != nil || !strings.HasPrefix(got.Refresh, tc.refresh) || got.State != tc.state || got.Problem != "" || m.requests() != tc.requests {
				t.Errorf("with refresh: %+v", got)
			}
		})
	}
}

// A process that is no hook starts the refresh of a missing copy once, and the calls of an MCP
// server do so together.
func TestAMissingCopyIsRefreshedOnce(t *testing.T) {
	m := newMachine(t, nil)
	m.dir = checkout(t, shopOrigin)
	var started []string
	serve := m.call()
	serve.host.Refresh = func(dir string) error { started = append(started, dir); return nil }
	for range 3 {
		serve.Config()
	}
	call := m.call()
	call.host.Refresh = serve.host.Refresh
	call.RefreshesWith(serve)
	call.Config()
	if !slices.Equal(started, []string{m.dir}) {
		t.Errorf("started for %q, want once for %s", started, filepath.Base(m.dir))
	}
	quiet := m.call()
	quiet.host.Refresh, quiet.NoRefresh = serve.host.Refresh, true
	if quiet.Config(); len(started) != 1 {
		t.Error("a process that contacts nobody starts a refresh")
	}
}
