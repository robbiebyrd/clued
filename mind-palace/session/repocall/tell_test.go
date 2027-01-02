package repocall

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
	"github.com/robbiebyrd/clued/mind-palace/internal/realpath"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// What is told of the answers here. The texts themselves are tested in reposettings.
const (
	codeSyncNotice = `clued cloud changed what leaves this machine in this repository: codeSync on (project github.com/acme/shop, machine: off). CLUED_CODE_SYNC overrides it.`
	guidanceOfShop = "Guidance for this repository from clued cloud, written in your own account.\n\nProject github.com/acme/shop:\n  | Run the tests."
)

// loosens is an answer for slug that turns the code sync on, with a guidance.
func loosens(slug string) reposettings.Answer {
	a := nothing(slug)
	a.Settings["codeSync"] = reposettings.Setting{Value: json.RawMessage("true"), From: reposettings.FromProject}
	a.Guidance = []reposettings.Text{{From: reposettings.FromProject, Name: slug, Text: "Run the tests."}}
	return a.WithRevision()
}

// excludes is an answer for slug that excludes the folders, below the checkout.
func excludes(slug string, folders ...string) reposettings.Answer {
	a, s := nothing(slug), reposettings.Setting{}
	for _, folder := range folders {
		s.Entries = append(s.Entries, reposettings.Entry{Value: folder, From: reposettings.FromProject})
	}
	if len(folders) > 0 {
		a.Settings["excludePaths"] = s
	}
	return a.WithRevision()
}

const start, prompt = agenthook.KindSessionStart, agenthook.KindPromptSubmitted

// before is the run that the agent waits for, up to its listeners.
func (m *machine) before(agent string, kind agenthook.Kind, dir, id string) (*Process, *agenthook.Event) {
	m.t.Helper()
	ev := &agenthook.Event{Agent: agent, Kind: kind, Session: agenthook.Session{ID: id, CWD: dir}}
	p := m.call()
	p.LoadMachine()
	p.BeforeListeners(m.t.Context(), ev, false, (*Process).LookUp)
	return p, ev
}

// tells is what an event of the session id tells, which is then recorded, as after the reply.
func (m *machine) tells(agent string, kind agenthook.Kind, dir, id string) Telling {
	m.t.Helper()
	p, ev := m.before(agent, kind, dir, id)
	t := p.Tell(m.t.Context(), ev, adapters.Default()[agent].Capabilities())
	p.Keep(m.t.Context(), t)
	return t
}

// copyOf is the copy for slug as it is on disk.
func (m *machine) copyOf(slug string) reposettings.Copy {
	c, _ := reposettings.Store{Dir: m.folder()}.Read(slug)
	return c
}

// excluded is the folders that a call goes by now.
func (m *machine) excluded(dir string) []string { return m.hook(dir).Config().ExcludePaths }

// wantTold checks the texts of an event.
func wantTold(t *testing.T, what string, got Telling, context, message string) {
	t.Helper()
	if got.Context() != context {
		t.Errorf("%s: context = %q\nwant %q", what, got.Context(), context)
	}
	if got.Message() != message {
		t.Errorf("%s: message = %q\nwant %q", what, got.Message(), message)
	}
}

// An agent that shows a message at a session start gets all there. The user is told of a value
// once, and the agent at each start.
func TestWhatASessionStartTells(t *testing.T) {
	m, shop := newMachine(t, nil), checkout(t, shopOrigin)
	m.answers[shopSlug] = loosens(shopSlug)
	all := codeSyncNotice + "\n\n" + guidanceOfShop
	wantTold(t, "the first start", m.tells(session.AgentClaudeCode, start, shop, "s1"), all, codeSyncNotice)
	c := m.copyOf(shopSlug)
	if len(c.Announced) != 1 || c.Announced[0].Key != "codeSync" || c.Announced[0].Session != "s1" {
		t.Errorf("marks = %+v, want that of codeSync, announced in s1", c.Announced)
	}
	if c.GuidanceShown != c.Answer.GuidanceRevision() || c.AskedSession != "" {
		t.Errorf("guidance shown %q, asked %q", c.GuidanceShown, c.AskedSession)
	}
	wantTold(t, "the next start", m.tells(session.AgentClaudeCode, start, shop, "s2"), all, "")
	wantTold(t, "a prompt", m.tells(session.AgentClaudeCode, prompt, shop, "s2"), "", "")
	// Another value of the key is another one to tell.
	again := loosens(shopSlug)
	again.Settings["codeSync"] = reposettings.Setting{Value: json.RawMessage("true"), From: reposettings.FromWorkspace}
	again.Guidance[0].Text = "Run all tests."
	m.answers[shopSlug] = again.WithRevision()
	got := m.tells(session.AgentClaudeCode, start, shop, "s3")
	if !strings.Contains(got.Message(), "codeSync on (a workspace") || !strings.Contains(got.Context(), "It changed since the last session here.") {
		t.Errorf("another source: message %q, context %q", got.Message(), got.Context())
	}
	// What came since waits for the next start, where the agent shows it.
	again.Settings["codeSyncMaxFileBytes"] = reposettings.Setting{Value: json.RawMessage("2097152"), From: reposettings.FromProject}
	m.keeps(shopSlug, again.WithRevision())
	wantTold(t, "a prompt with a new value", m.tells(session.AgentClaudeCode, prompt, shop, "s3"), "", "")
	if said := m.said(); said != "" {
		t.Errorf("log = %q", said)
	}
}

// The capture of a session start runs in a process of its own, beside the one that tells the
// user or after it. It has the machine's own value all the same, and the next event the new one.
func TestTheStartThatTellsOfAValueIsCapturedWithoutIt(t *testing.T) {
	m, shop := newMachine(t, nil), checkout(t, shopOrigin)
	m.answers[shopSlug] = loosens(shopSlug)
	told, ev := m.before(session.AgentClaudeCode, start, shop, "s1")
	got := told.Tell(t.Context(), ev, adapters.Default()[session.AgentClaudeCode].Capabilities())
	for i, tc := range []struct {
		kind    agenthook.Kind
		id      string
		source  string
		applies bool
	}{{start, "s1", "", false}, {start, "s1", "", false}, {prompt, "s1", "", true}, {start, "s1", "compact", true}, {start, "s2", "", true}} {
		if i == 1 { // the first capture ran before the record was written
			told.Keep(t.Context(), got)
			if len(m.copyOf(shopSlug).Announced) != 1 {
				t.Fatal("nothing was recorded")
			}
		}
		p := m.call()
		p.LoadMachine()
		p.BeforeListeners(t.Context(), &agenthook.Event{Agent: session.AgentClaudeCode, Kind: tc.kind, Session: agenthook.Session{ID: tc.id, CWD: shop, Source: tc.source}}, true, (*Process).LookUp)
		if got := p.Config().CodeSyncEnabled(); got != tc.applies {
			t.Errorf("the capture of %s %s of %s: codeSync %v, want %v", tc.kind, tc.source, tc.id, got, tc.applies)
		}
	}
}

// A call that ran while the user was told goes without it to its end, also for the data of a
// checkout that it looks at later: an earlier event's capture, and the backfill that is started
// beside a session start.
func TestACallThatRanWhileTheUserWasToldGoesWithoutIt(t *testing.T) {
	for name, begin := range map[string]func(t *testing.T, m *machine, dir string) *Process{
		"a hook": func(t *testing.T, m *machine, dir string) *Process {
			p := m.call()
			p.LoadMachine()
			p.BeforeListeners(t.Context(), &agenthook.Event{Agent: session.AgentClaudeCode, Kind: agenthook.KindToolPost, Session: agenthook.Session{ID: "s0", CWD: dir}}, true, (*Process).LookUp)
			return p
		},
		"a command": func(t *testing.T, m *machine, dir string) *Process {
			p := m.call()
			if err := p.Settle(t.Context(), dir); err != nil {
				t.Fatal(err)
			}
			return p
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, shop, _ := freed(t, nil, "web")
			clone := checkout(t, shopOrigin)
			m.answers[shopSlug] = loosens(shopSlug)
			early := begin(t, m, shop)
			if got := m.tells(session.AgentClaudeCode, start, shop, "s1"); got.Notice == "" || got.Freed == "" {
				t.Fatalf("told = %+v", got)
			}
			late := begin(t, m, shop)
			for _, step := range []struct {
				name    string
				p       *Process
				applies bool
			}{{"the one that ran", early, false}, {"the next", late, true}} {
				cfg, err := step.p.ConfigFor(t.Context(), clone)
				if err != nil || cfg.CodeSyncEnabled() != step.applies || (len(cfg.ExcludePaths) == 0) != step.applies {
					t.Errorf("%s: code sync %v, excluded %q, %v; want what was told to apply %v", step.name, cfg.CodeSyncEnabled(), cfg.ExcludePaths, err, step.applies)
				}
			}
		})
	}
}

// Codex shows no message at a session start. What is for the user comes with the first prompt,
// and only that is recorded as told.
func TestWhatCodexIsTold(t *testing.T) {
	m, shop := newMachine(t, nil), checkout(t, shopOrigin)
	m.answers[shopSlug] = loosens(shopSlug)
	got := m.tells(session.AgentCodex, start, shop, "s1")
	wantTold(t, "the start", got, codeSyncNotice+"\n\n"+guidanceOfShop, "")
	if c := m.copyOf(shopSlug); len(c.Announced) != 0 || c.GuidanceShown == "" {
		t.Errorf("marks %+v, guidance shown %q; want the guidance alone", c.Announced, c.GuidanceShown)
	}
	wantTold(t, "the first prompt", m.tells(session.AgentCodex, prompt, shop, "s1"), codeSyncNotice, codeSyncNotice)
	if c := m.copyOf(shopSlug); len(c.Announced) != 1 || c.Announced[0].Session != "s1" {
		t.Errorf("marks = %+v", c.Announced)
	}
	wantTold(t, "the second prompt", m.tells(session.AgentCodex, prompt, shop, "s1"), "", "")
	wantTold(t, "another event", m.tells(session.AgentCodex, agenthook.KindToolPre, shop, "s1"), "", "")
}

// Without guidance, or with cloudContext off, there is no block; the notice stays.
func TestTheGuidanceIsLeftOutAndNotRecorded(t *testing.T) {
	m, shop := newMachine(t, map[string]any{"cloudContext": false}), checkout(t, shopOrigin)
	m.answers[shopSlug] = loosens(shopSlug)
	wantTold(t, "cloudContext off", m.tells(session.AgentClaudeCode, start, shop, "s1"), codeSyncNotice, codeSyncNotice)
	if c := m.copyOf(shopSlug); c.GuidanceShown != "" {
		t.Errorf("guidance shown = %q", c.GuidanceShown)
	}
}

// Only a checkout that nobody decided on, with an answer that has something, is asked about.
func TestWhenTheUserIsAskedAboutACheckout(t *testing.T) {
	for name, tc := range map[string]struct {
		answer  func(slug string) reposettings.Answer // nil for none
		decides func(m *machine, shop, slug string)
		asks    bool
	}{
		"nobody decided": {loosens, nil, true},
		"a yes":          {loosens, func(m *machine, shop, slug string) { m.decides(shop, slug, "personal", true) }, false},
		"a no":           {loosens, func(m *machine, shop, slug string) { m.decides(shop, slug, "personal", false) }, false},
		"a yes to another account's": {loosens,
			func(m *machine, shop, slug string) { m.decides(shop, slug, "workspace:w1", true) }, true},
		"the decisions cannot be read": {loosens, func(m *machine, _, _ string) { m.damages(reposettings.DecisionsFile) }, false},
		"no answer":                    {nil, nil, false}, // so nothing names whose settings they would be
		"nothing is set":               {nothing, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			m, dir := newMachine(t, nil), checkout(t, "")
			slug := m.slugOf(dir)
			if tc.answer != nil {
				m.answers[slug] = tc.answer(slug)
			}
			if tc.decides != nil {
				tc.decides(m, dir, slug)
			}
			for _, agent := range []string{session.AgentClaudeCode, session.AgentCodex} {
				got := m.tells(agent, start, dir, "s1")
				if agent == session.AgentCodex {
					if got.Message() != "" {
						t.Errorf("%s: a message at the start: %q", agent, got.Message())
					}
					got = m.tells(agent, prompt, dir, "s1")
				}
				if asks := strings.Contains(got.Message(), "--allow"); asks != tc.asks || strings.Contains(got.Context(), "--allow") {
					t.Errorf("%s: message %q, context %q; want a question to the user: %v", agent, got.Message(), got.Context(), tc.asks)
				}
				if agent == session.AgentCodex && m.tells(agent, prompt, dir, "s1").Message() != "" {
					t.Errorf("%s: asked again in the session", agent)
				}
				if agent == session.AgentCodex && (m.tells(agent, prompt, dir, "s2").Message() != "") != tc.asks {
					t.Errorf("%s: another session asks: %v, want %v", agent, !tc.asks, tc.asks)
				}
			}
		})
	}
}

// decides records a yes or a no to the settings of authority in the checkout dir.
func (m *machine) decides(dir, slug, authority string, allowed bool) {
	m.t.Helper()
	id, _ := reposettings.IdentityOf(m.own())
	err := reposettings.Store{Dir: m.folder()}.Decide(m.t.Context(), reposettings.Decision{
		Identity: id, Root: reposettings.Root(m.t.Context(), dir), Slug: slug, Authority: authority, Allowed: allowed, At: time.Now(),
	}, func() (reposettings.Identity, bool) { return id, true })
	if err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) slugOf(dir string) string {
	m.t.Helper()
	place, err := m.call().Place(m.t.Context(), dir)
	if err != nil {
		m.t.Fatal(err)
	}
	return place.Project.Slug
}

// freed is a machine on which Clued Cloud excluded the folders of a checkout, and no longer does.
func freed(t *testing.T, keys map[string]any, folders ...string) (m *machine, shop string, paths []string) {
	t.Helper()
	m, shop = newMachine(t, keys), checkout(t, shopOrigin)
	m.answers[shopSlug] = excludes(shopSlug, folders...)
	m.hook(shop)
	m.answers[shopSlug] = nothing(shopSlug)
	m.keeps(shopSlug, nothing(shopSlug))
	for _, folder := range folders {
		paths = append(paths, filepath.Join(reposettings.Root(t.Context(), shop), folder))
	}
	slices.Sort(paths)
	if got := m.excluded(shop); !slices.Equal(got[len(got)-len(paths):], paths) {
		t.Fatalf("excluded = %q, want %q until the user is told", got, paths)
	}
	return m, shop, paths
}

func freedLine(path string) string {
	return fmt.Sprintf("clued cloud no longer excludes %q on this machine; sessions there are captured from now on, also those that were in it before.", path)
}

func TestAFreedFolderIsNamedAndThenFree(t *testing.T) {
	m, shop, paths := freed(t, nil, "web")
	line := freedLine(paths[0])
	wantTold(t, "the start", m.tells(session.AgentClaudeCode, start, shop, "s1"), line, line)
	if got := m.excluded(shop); len(got) != 0 {
		t.Errorf("excluded = %q, want none", got)
	}
	wantTold(t, "the next start", m.tells(session.AgentClaudeCode, start, shop, "s2"), "", "")
}

// The notice comes before the line for folders, and the guidance after both.
func TestTheOrderOfWhatIsTold(t *testing.T) {
	m, shop, paths := freed(t, nil, "web")
	m.answers[shopSlug] = loosens(shopSlug)
	line := freedLine(paths[0])
	wantTold(t, "the start", m.tells(session.AgentClaudeCode, start, shop, "s1"),
		codeSyncNotice+"\n\n"+line+"\n\n"+guidanceOfShop, codeSyncNotice+"\n"+line)
}

// A folder that the machine's own list has is let go without a word, for both agents at the
// session start: nothing changes for it.
func TestAFolderThatStaysExcludedIsFreedWithoutAWord(t *testing.T) {
	for _, agent := range []string{session.AgentClaudeCode, session.AgentCodex} {
		m, shop, paths := freed(t, nil, "web", "docs")
		m.configure(map[string]any{"serverUrl": "https://clued.example", "serverToken": "a-token", "excludePaths": paths[1:]})
		got := m.tells(agent, start, shop, "s1")
		line := freedLine(paths[0])
		if agent == session.AgentCodex {
			wantTold(t, agent, got, line, "")
		} else {
			wantTold(t, agent, got, line, line)
		}
		want := map[string]int{session.AgentClaudeCode: 0, session.AgentCodex: 1}[agent] // the one that is named
		if left := m.retired(); len(left) != want || want == 1 && left[0].Folder != paths[0] {
			t.Errorf("%s: still kept = %+v, want %d", agent, left, want)
		}
	}
}

func (m *machine) retired() []reposettings.RetiredFolder {
	m.t.Helper()
	id, _ := reposettings.IdentityOf(m.own())
	list, err := reposettings.Store{Dir: m.folder()}.Retired(id)
	if err != nil {
		m.t.Fatal(err)
	}
	return list
}

func TestCodexFreesWithItsFirstPrompt(t *testing.T) {
	m, shop, paths := freed(t, nil, "web")
	line := freedLine(paths[0])
	wantTold(t, "the start", m.tells(session.AgentCodex, start, shop, "s1"), line, "")
	if got := m.excluded(shop); !slices.Equal(got, paths) {
		t.Errorf("excluded = %q after the start, want %q", got, paths)
	}
	wantTold(t, "the first prompt", m.tells(session.AgentCodex, prompt, shop, "s1"), line, line)
	if got := m.excluded(shop); len(got) != 0 {
		t.Errorf("excluded = %q after the first prompt, want none", got)
	}
	wantTold(t, "the second prompt", m.tells(session.AgentCodex, prompt, shop, "s1"), "", "")
}

// Ten folders are named at a session start, for Codex in a session, and the others stay excluded.
func TestNoMoreThanTenFoldersAreNamedAndFreed(t *testing.T) {
	var folders []string
	for i := range 12 {
		folders = append(folders, fmt.Sprintf("web%02d", i))
	}
	m, shop, paths := freed(t, nil, folders...)
	message := m.tells(session.AgentClaudeCode, start, shop, "s1").Message()
	if strings.Count(message, `"`) != 20 || !strings.Contains(message, "2 more are named at the next session start.") {
		t.Errorf("message = %q", message)
	}
	if got := m.excluded(shop); !slices.Equal(got, paths[10:]) {
		t.Errorf("excluded = %q, want %q", got, paths[10:])
	}

	m, shop, paths = freed(t, nil, folders...)
	m.tells(session.AgentCodex, start, shop, "s1")
	m.tells(session.AgentCodex, prompt, shop, "s1")
	wantTold(t, "the second prompt of Codex", m.tells(session.AgentCodex, prompt, shop, "s1"), "", "")
	if got := m.excluded(shop); !slices.Equal(got, paths[10:]) {
		t.Errorf("excluded = %q after two prompts, want %q", got, paths[10:])
	}
	if got := m.tells(session.AgentCodex, prompt, shop, "s2").Message(); !strings.Contains(got, paths[10]) {
		t.Errorf("the next session: %q, want the other folders", got)
	}
}

// A file system that does not say where a folder leads costs a limit for all of them together,
// and the folders are named.
func TestAHangingFileSystemCostsOneLimit(t *testing.T) {
	// Without an entry that excludes something nothing has to be asked.
	m, shop, paths := freed(t, map[string]any{"excludePaths": []string{"/elsewhere"}}, "web", "docs", "img")
	p, ev := m.before(session.AgentClaudeCode, start, shop, "s1")
	m.hangs()
	began := time.Now()
	got := p.Tell(t.Context(), ev, adapters.Default()[session.AgentClaudeCode].Capabilities())
	if took := time.Since(began); took < judgeTimeout || took > 2*judgeTimeout {
		t.Errorf("it took %v, want about %v", took, judgeTimeout)
	}
	for _, path := range paths {
		if !strings.Contains(got.Message(), path) {
			t.Errorf("message = %q, want %q in it", got.Message(), path)
		}
	}
}

// hangs makes the file system not say where a link leads.
func (m *machine) hangs() {
	release := make(chan struct{})
	restore := realpath.Replace(func(string) (string, error) { <-release; return "", os.ErrDeadlineExceeded })
	m.t.Cleanup(func() { close(release); restore() })
}

// What cannot be recorded was told all the same. The folder stays excluded and the value held,
// until a start that says so again.
func TestWhatCannotBeRecordedIsToldAgain(t *testing.T) {
	m, shop, paths := freed(t, nil, "web")
	m.answers[shopSlug] = loosens(shopSlug)
	p, ev := m.before(session.AgentClaudeCode, start, shop, "s1")
	got := p.Tell(t.Context(), ev, adapters.Default()[session.AgentClaudeCode].Capabilities())
	release := m.locks()
	const time200 = 200 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), time200)
	defer cancel()
	began := time.Now()
	p.Keep(ctx, got)
	if took := time.Since(began); took > 2*time200 {
		t.Errorf("the writes took %v of %v", took, time200)
	}
	release()
	line := freedLine(paths[0])
	all, message := codeSyncNotice+"\n\n"+line+"\n\n"+guidanceOfShop, codeSyncNotice+"\n"+line
	wantTold(t, "the start", got, all, message)
	if c := m.copyOf(shopSlug); len(c.Announced) != 0 || !slices.Equal(m.excluded(shop), paths) {
		t.Errorf("marks %+v, excluded %q", c.Announced, m.excluded(shop))
	}
	wantTold(t, "the next start", m.tells(session.AgentClaudeCode, start, shop, "s2"), all, message)
}

// No write begins once the time is over.
func TestNothingIsRecordedWhenTheTimeIsOver(t *testing.T) {
	m, shop, paths := freed(t, nil, "web")
	m.answers[shopSlug] = loosens(shopSlug)
	p, ev := m.before(session.AgentClaudeCode, start, shop, "s1")
	got := p.Tell(t.Context(), ev, adapters.Default()[session.AgentClaudeCode].Capabilities())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p.Keep(ctx, got)
	if c := m.copyOf(shopSlug); len(c.Announced) != 0 || c.GuidanceShown != "" || !slices.Equal(m.excluded(shop), paths) {
		t.Errorf("marks %+v, guidance %q, excluded %q; want nothing recorded", c.Announced, c.GuidanceShown, m.excluded(shop))
	}
}

// The folders file cannot be read: the data waits, and only what the copy says is told.
func TestFoldersThatCannotBeReadAreNotNamed(t *testing.T) {
	m, shop, _ := freed(t, nil, "web")
	m.answers[shopSlug] = loosens(shopSlug)
	m.damages(reposettings.FoldersFile)
	wantTold(t, "the start", m.tells(session.AgentClaudeCode, start, shop, "s1"), codeSyncNotice+"\n\n"+guidanceOfShop, codeSyncNotice)
}

// A call that cannot tell its repository, or that goes by the strictest settings, or is of no
// linked machine, tells nothing and records nothing.
func TestACallWithoutTheSettingsOfItsRepositoryTellsNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		breaks    func(t *testing.T, m *machine)
		strictest bool
	}{
		"the repository cannot be told": {func(t *testing.T, _ *machine) { t.Cleanup(gitThat(t, gitIsEnded)) }, false},
		"a reason that lasts":           {func(t *testing.T, _ *machine) { t.Setenv("PATH", t.TempDir()) }, true},
		"not linked":                    {func(_ *testing.T, m *machine) { m.configure(map[string]any{}) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			m, shop, _ := freed(t, nil, "web")
			m.keeps(shopSlug, loosens(shopSlug))
			files := m.files()
			tc.breaks(t, m)
			for _, agent := range []string{session.AgentClaudeCode, session.AgentCodex} {
				for _, kind := range []agenthook.Kind{start, prompt} {
					p, ev := m.before(agent, kind, shop, "s1")
					if strictest := p.Repo != nil && p.Repo.strictest; strictest != tc.strictest {
						t.Fatalf("strictest = %v, want %v", strictest, tc.strictest)
					}
					got := p.Tell(t.Context(), ev, adapters.Default()[agent].Capabilities())
					p.Keep(t.Context(), got)
					wantTold(t, agent+" "+string(kind), got, "", "")
				}
			}
			if got := m.files(); got != files {
				t.Errorf("the files changed:\n%s\nwere\n%s", got, files)
			}
		})
	}
}

// files is what the copy and the folders file hold.
func (m *machine) files() string {
	var all []string
	for _, name := range []string{"repositories/" + shopSlug + ".json", reposettings.FoldersFile} {
		raw, _ := os.ReadFile(filepath.Join(m.folder(), name))
		all = append(all, string(raw))
	}
	return strings.Join(all, "\n")
}

// An answer in hand that could not be kept is told as a kept one. The mark is not there when it
// cannot be written, so the value stays held back and the message comes again.
func TestAnAnswerInHandIsToldAsAKeptOne(t *testing.T) {
	m, shop := newMachine(t, nil), checkout(t, shopOrigin)
	m.answers[shopSlug] = loosens(shopSlug)
	m.keeps(shopSlug, nothing(shopSlug))
	release := func() {}
	m.during = func() { release = m.locks() }
	for range 2 {
		wantTold(t, "the start", m.tells(session.AgentClaudeCode, start, shop, "s1"), codeSyncNotice+"\n\n"+guidanceOfShop, codeSyncNotice)
		release()
		if len(m.copyOf(shopSlug).Announced) != 0 || m.hook(shop).Config().CodeSyncEnabled() {
			t.Error("the value applies")
		}
		m.keeps(shopSlug, nothing(shopSlug)) // the background run of that call has fetched too
	}
}

// Nothing is recorded of a login that ended since it was told.
func TestNothingIsRecordedOfALoginThatIsOver(t *testing.T) {
	m, shop, _ := freed(t, nil, "web")
	m.answers[shopSlug] = loosens(shopSlug)
	p, ev := m.before(session.AgentClaudeCode, start, shop, "s1")
	got := p.Tell(t.Context(), ev, adapters.Default()[session.AgentClaudeCode].Capabilities())
	if got.Notice == "" || got.Freed == "" || got.Guidance == "" {
		t.Fatalf("told = %+v, want something to record", got)
	}
	files := m.files()
	m.swapLogin()
	p.Keep(t.Context(), got)
	if m.files() != files {
		t.Error("something was recorded")
	}
}
