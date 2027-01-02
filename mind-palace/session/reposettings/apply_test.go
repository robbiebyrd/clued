package reposettings_test

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/codefilter"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/redact"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
)

// machine writes the config file of a machine that is linked to a server, with keys
// beside the server's address, and clears every variable that overrides one.
func machine(t *testing.T, keys string) string {
	t.Helper()
	for _, variable := range os.Environ() {
		if name, _, _ := strings.Cut(variable, "="); strings.HasPrefix(name, "CLUED_") {
			t.Setenv(name, "")
		}
	}
	if keys != "" {
		keys = ", " + keys
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"serverUrl": "https://cloud.example"`+keys+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// holding is dana's copy of an answer with these settings, given at start.
func holding(settings map[string]reposettings.Setting, marks ...reposettings.Mark) reposettings.Copy {
	return reposettings.Copy{
		Answer: reposettings.Answer{
			Project: slug, Workspace: "Acme", WorkspaceID: "w1", Settings: settings,
			Notes:    []reposettings.Text{{From: reposettings.FromWorkspace, Name: "Acme", Text: "a note", UpdatedAt: start}},
			Guidance: []reposettings.Text{{From: reposettings.FromWorkspace, Name: "Acme", Text: "Run the tests.", UpdatedAt: start}},
		},
		Identity: dana, LastAnswered: start, Checked: start, Announced: marks,
	}
}

// inSession is a call a minute after start, in an allowed checkout without a top folder.
func inSession() reposettings.Use {
	now := start.Add(time.Minute)
	return reposettings.Use{Allowed: true, Call: reposettings.Call{Began: now}, Now: now}
}

func from(source, jsonText string) reposettings.Setting {
	return reposettings.Setting{Value: json.RawMessage(jsonText), From: source}
}

// changed is the change of key, and fails the test without one.
func changed(t *testing.T, a reposettings.Applied, key string) reposettings.Change {
	t.Helper()
	i := slices.IndexFunc(a.Changes, func(c reposettings.Change) bool { return c.Key == key })
	if i < 0 {
		t.Fatalf("no change of %q in %+v", key, a.Changes)
	}
	return a.Changes[i]
}

func changedKeys(a reposettings.Applied) []string {
	var keys []string
	for _, c := range a.Changes {
		keys = append(keys, c.Key)
	}
	return keys
}

// wantOwn checks that a is the machine's own configuration alone, in state.
func wantOwn(t *testing.T, a reposettings.Applied, path, state string) {
	t.Helper()
	own := session.LoadConfig(path)
	if a.State != state {
		t.Errorf("state %q, want %q", a.State, state)
	}
	if !reflect.DeepEqual(a.Config, own) || !reflect.DeepEqual(a.Own, own) {
		t.Errorf("Config = %+v\nOwn = %+v\nwant %+v", a.Config, a.Own, own)
	}
	if len(a.Changes)+len(a.Notes)+len(a.Guidance) > 0 {
		t.Errorf("changes %+v, notes %+v, guidance %+v; want none", a.Changes, a.Notes, a.Guidance)
	}
	if len(a.Loosening())+len(a.Unannounced()) > 0 {
		t.Errorf("Loosening = %+v, Unannounced = %+v; want none", a.Loosening(), a.Unannounced())
	}
}

func TestTheCloudWinsOverTheFileAndTheEnvironmentOverTheCloud(t *testing.T) {
	path := machine(t, `"peerGuard": true`)
	c := holding(map[string]reposettings.Setting{"peerGuard": value("false")})

	a := reposettings.Effective(path, c, true, dana, inSession())
	if a.Config.PeerGuardEnabled() || !a.Own.PeerGuardEnabled() {
		t.Errorf("peerGuard: %v, own %v; want the cloud's false over the file's true", a.Config.PeerGuardEnabled(), a.Own.PeerGuardEnabled())
	}
	want := []reposettings.Change{{Key: "peerGuard", Value: false, Own: true, From: []string{"project"}}}
	if !reflect.DeepEqual(a.Changes, want) {
		t.Errorf("Changes = %+v, want %+v", a.Changes, want)
	}
	if a.State != reposettings.StateFresh || !reflect.DeepEqual(a.Answer, c.Answer) ||
		!reflect.DeepEqual(a.Notes, c.Answer.Notes) || !reflect.DeepEqual(a.Guidance, c.Answer.Guidance) {
		t.Errorf("state %q, answer %+v, notes %+v, guidance %+v", a.State, a.Answer, a.Notes, a.Guidance)
	}

	t.Setenv("CLUED_PEER_GUARD", "on")
	if a := reposettings.Effective(path, c, true, dana, inSession()); !a.Config.PeerGuardEnabled() {
		t.Error("CLUED_PEER_GUARD=on did not win over the cloud")
	}
}

func TestAKeyTheEnvironmentSetsIsNoChange(t *testing.T) {
	path := machine(t, "")
	c := holding(map[string]reposettings.Setting{
		"peerGuard": value("false"), "codeSync": value("true"), "ticketProjects": value(`["ACME"]`),
	})
	t.Setenv("CLUED_PEER_GUARD", "on")
	t.Setenv("CLUED_CODE_SYNC", "false")
	t.Setenv("CLUED_TICKET_PROJECTS", "web")
	a := reposettings.Effective(path, c, true, dana, inSession())
	if len(a.Changes) > 0 || len(a.Unannounced()) > 0 {
		t.Errorf("Changes = %+v, want none", a.Changes)
	}
	if !reflect.DeepEqual(a.Config, a.Own) {
		t.Errorf("Config = %+v\nwant the machine's %+v", a.Config, a.Own)
	}
}

func TestAValueTheMachineHasAnywayIsNoChange(t *testing.T) {
	path := machine(t, `"ticketProjects": ["acme"]`)
	a := reposettings.Effective(path, holding(map[string]reposettings.Setting{
		// The defaults, and a list in another spelling.
		"redactAtCapture": value("false"), "captureContent": value("true"), "captureLinks": value("true"), "codeSync": value("false"),
		"codeSyncMaxFileBytes": value("1048576"), "primeOnStart": value("true"), "primeTemplate": value(`"prime"`),
		"peerGuard": value("true"), "memory.budgetTokens": value("1500"), "ticketProjects": value(`[" ACME "]`),
	}), true, dana, inSession())
	if len(a.Changes) > 0 {
		t.Errorf("Changes = %+v, want none", a.Changes)
	}
}

func TestEachKeyWithoutADirectionApplies(t *testing.T) {
	path := machine(t, `"ticketProjects": ["WEB"]`)
	a := reposettings.Effective(path, holding(map[string]reposettings.Setting{
		"ticketProjects": value(`["acme", "ops"]`), "primeOnStart": value("false"), "primeTemplate": from("workspace", `"work"`),
		"peerGuard": value("false"), "memory.budgetTokens": value("800"),
	}), true, dana, inSession())
	project := []string{"project"}
	want := []reposettings.Change{ // in the order of Keys, and as the configuration reads them
		{Key: "ticketProjects", Value: []string{"ACME", "OPS"}, Own: []string{"WEB"}, From: project},
		{Key: "primeOnStart", Value: false, Own: true, From: project},
		{Key: "primeTemplate", Value: "work", Own: "prime", From: []string{"workspace"}},
		{Key: "peerGuard", Value: false, Own: true, From: project},
		{Key: "memory.budgetTokens", Value: int64(800), Own: int64(1500), From: project},
	}
	if !reflect.DeepEqual(a.Changes, want) {
		t.Errorf("Changes = %+v\nwant %+v", a.Changes, want)
	}
	c := a.Config
	if !slices.Equal(c.TicketProjects, []string{"ACME", "OPS"}) || c.PrimesOnStart() || c.PrimeTemplateName() != "work" ||
		c.PeerGuardEnabled() || c.Memory.BudgetTokens != 800 {
		t.Errorf("Config = %+v", c)
	}
}

func TestJoinedListsKeepTheMachinesEntries(t *testing.T) {
	path := machine(t, `"redactPatterns": ["own-[0-9]+"], "excludePaths": ["/home/u/own"], "codeSyncExclude": ["own"]`)
	list := func(values ...string) reposettings.Setting {
		s := entries(values...)
		s.Entries[0].From = reposettings.FromProject
		return s
	}
	use := inSession()
	use.Root = t.TempDir()
	a := reposettings.Effective(path, holding(map[string]reposettings.Setting{
		"redactPatterns": list("acme-[0-9]+", "shop+"), "excludePaths": list("docs", "web/dist"), "codeSyncExclude": list("*.gen.go", "web/dist"),
	}), true, dana, use)
	sources := []string{"project", "workspace"}
	want := []reposettings.Change{
		{Key: "redactPatterns", Value: []string{"own-[0-9]+", "acme-[0-9]+", "shop+"}, Own: []string{"own-[0-9]+"}, From: sources},
		{
			Key: "excludePaths", Own: []string{"/home/u/own"}, From: sources,
			Value: []string{"/home/u/own", filepath.Join(use.Root, "docs"), filepath.Join(use.Root, "web", "dist")},
		},
		{Key: "codeSyncExclude", Value: []string{"own", "*.gen.go", "web/dist"}, Own: []string{"own"}, From: sources},
	}
	if !reflect.DeepEqual(a.Changes, want) {
		t.Errorf("Changes = %+v\nwant %+v", a.Changes, want)
	}
	for i, got := range [][]string{a.Config.RedactPatterns, a.Config.ExcludePaths, a.Config.CodeSyncExclude} {
		if !reflect.DeepEqual(got, want[i].Value) {
			t.Errorf("%s = %q, want %q", want[i].Key, got, want[i].Value)
		}
	}
}

// What the machine or an earlier entry has is not added again, and the folders of the
// checkout are all there all the same.
func TestAnEntryThatIsThereIsNotAddedAgain(t *testing.T) {
	use := inSession()
	use.Root = t.TempDir()
	docs := filepath.Join(use.Root, "docs")
	own, _ := json.Marshal([]string{"/home/u/own", docs})
	path := machine(t, `"redactPatterns": ["own-[0-9]+"], "excludePaths": `+string(own)+`, "codeSyncExclude": ["own"]`)
	list := func(values ...string) reposettings.Setting {
		s := entries(values...)
		s.Entries[0].From = reposettings.FromProject
		return s
	}
	a := reposettings.Effective(path, holding(map[string]reposettings.Setting{
		"redactPatterns": list("own-[0-9]+", "shop+", "shop+"), "excludePaths": list("docs", "docs/", "web", "web"), "codeSyncExclude": list("own", "own"),
	}), true, dana, use)
	want := []reposettings.Change{
		{Key: "redactPatterns", Value: []string{"own-[0-9]+", "shop+"}, Own: []string{"own-[0-9]+"}, From: []string{"workspace"}},
		{Key: "excludePaths", Value: []string{"/home/u/own", docs, filepath.Join(use.Root, "web")}, Own: []string{"/home/u/own", docs}, From: []string{"workspace"}},
	}
	if !reflect.DeepEqual(a.Changes, want) {
		t.Errorf("Changes = %+v\nwant %+v", a.Changes, want)
	}
	if got := a.Config.CodeSyncExclude; !slices.Equal(got, []string{"own"}) {
		t.Errorf("codeSyncExclude = %q", got)
	}
	if got := a.Excluded(); !slices.Contains(got, docs) || !slices.Contains(got, filepath.Join(use.Root, "web")) {
		t.Errorf("Excluded = %q, want also what the machine has", got)
	}
}

// A policy's pattern can be sound as it is written and not as the matcher reads it.
func TestAnEntryThatTheMatcherCannotUseIsSkipped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a / is no folder of this system")
	}
	path, bad := machine(t, ""), "/srv/[/x]/../y"
	paths := entries("docs")
	paths.Entries = append(paths.Entries, reposettings.Entry{Value: bad, From: reposettings.FromPolicy})
	use := inSession()
	use.Root = t.TempDir()
	a := reposettings.Effective(path, holding(map[string]reposettings.Setting{"excludePaths": paths}), true, dana, use)
	if got := changed(t, a, "excludePaths").Skipped; !slices.Equal(got, []string{bad}) || slices.Contains(a.Excluded(), bad) {
		t.Errorf("Skipped = %q, Excluded = %q; want %q skipped", got, a.Excluded(), bad)
	}
}

// Content that is switched on starts also what waited for it.
func TestALooseningValueNamesWhatItStarts(t *testing.T) {
	content := from(reposettings.FromWorkspace, "true")
	for name, tc := range map[string]struct {
		own      string
		settings map[string]reposettings.Setting
		want     []string
	}{
		"links, which are on by default":    {`"captureContent": false`, map[string]reposettings.Setting{"captureContent": content}, []string{"captureLinks"}},
		"and the code sync of the machine":  {`"captureContent": false, "codeSync": true`, map[string]reposettings.Setting{"captureContent": content}, []string{"captureLinks", "codeSync"}},
		"and that of the same answer":       {`"captureContent": false, "captureLinks": false`, map[string]reposettings.Setting{"captureContent": content, "codeSync": value("true")}, []string{"codeSync"}},
		"nothing that the answer turns off": {`"captureContent": false, "codeSync": true`, map[string]reposettings.Setting{"captureContent": content, "captureLinks": value("false"), "codeSync": value("false")}, nil},
		"nothing of a policy, which never loosens": {`"captureContent": false, "captureLinks": false`,
			map[string]reposettings.Setting{"captureContent": content, "codeSync": from(reposettings.FromPolicy, "true")}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			a := reposettings.Effective(machine(t, tc.own), holding(tc.settings), true, dana, inSession())
			for _, c := range a.Changes {
				if want := map[bool][]string{true: tc.want}[c.Key == "captureContent"]; !slices.Equal(c.Brings, want) {
					t.Errorf("%s brings %q, want %q", c.Key, c.Brings, want)
				}
			}
			if !changed(t, a, "captureContent").Held {
				t.Error("the value applies")
			}
		})
	}
}

func TestAWarningOfTheLoaderIsGivenOnce(t *testing.T) {
	for name, text := range map[string]string{"a damaged file": `{`, "a port that is taken": `{"serverUrl": "https://cloud.example", "port": 4500, "otlpPort": 4500}`} {
		t.Run(name, func(t *testing.T) {
			path := machine(t, "")
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			var logged bytes.Buffer
			log.SetOutput(&logged)
			defer log.SetOutput(os.Stderr)
			reposettings.Effective(path, holding(map[string]reposettings.Setting{"peerGuard": value("false")}), true, dana, inSession())
			if n := strings.Count(logged.String(), "\n"); n != 1 {
				t.Errorf("logged %q, want one line", logged.String())
			}
		})
	}
}

func TestACloudPathIsResolvedAgainstTheRepository(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := machine(t, "")
	paths := entries(" fixtures/customers ", "logs/*.txt")
	paths.Entries[0].From = reposettings.FromProject
	paths.Entries = append(paths.Entries,
		reposettings.Entry{Value: "/srv/secret*", From: reposettings.FromPolicy},
		reposettings.Entry{Value: "~/private", From: reposettings.FromPolicy})
	c := holding(map[string]reposettings.Setting{"excludePaths": paths, "codeSyncExclude": entries("web/dist")})

	names := []string{"shop", "shop [old", "[a-z]", "shop]"}
	if runtime.GOOS != "windows" { // where no name can hold these
		names = append(names, "sh*p", "sho?", `sh\op`, `\[x\]`)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			use := inSession()
			use.Root = filepath.Join(parent, name)
			a := reposettings.Effective(path, c, true, dana, use)
			if skipped := changed(t, a, "excludePaths").Skipped; len(skipped) > 0 {
				t.Errorf("Skipped = %q", skipped)
			}
			excluded, errs := redact.NewPaths(a.Config.ExcludePaths)
			if len(errs) > 0 {
				t.Fatal(errs)
			}
			for dir, want := range map[string]bool{
				filepath.Join(use.Root, "fixtures", "customers", "x"): true,
				filepath.Join(use.Root, "fixtures", "customers"):      true,
				filepath.Join(use.Root, "logs", "a.txt"):              true,
				filepath.Join(use.Root, "fixtures"):                   false,
				use.Root:                                              false,
				// The signs in the top folder's name stand for themselves.
				filepath.Join(parent, "shopp", "fixtures", "customers"): false,
				filepath.Join(parent, "b", "fixtures", "customers"):     false,
				filepath.FromSlash("/srv/secrets/x"):                    true,
				filepath.Join(home, "private", "x"):                     true,
			} {
				if got := excluded.Excludes(dir); got != want {
					t.Errorf("%q excluded = %v, want %v (by %q)", dir, got, want, excluded)
				}
			}
			for _, policy := range []string{"/srv/secret*", "~/private"} {
				if !slices.Contains(a.Config.ExcludePaths, policy) {
					t.Errorf("the policy's %q is not as it was written in %q", policy, a.Config.ExcludePaths)
				}
			}
			globs, errs := codefilter.NewExcludes(a.Config.CodeSyncExclude)
			if _, ok := globs.Match("web/dist/app.js"); !ok || len(errs) > 0 {
				t.Errorf("codeSyncExclude %q, %v does not match web/dist/app.js", globs, errs)
			}
		})
	}
}

func TestAnEntryTheMatcherDropsIsSkipped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there a backslash stands between folders, and the matcher drops nothing of it")
	}
	path := machine(t, `"excludePaths": ["/home/u/own"]`)
	use := inSession()
	use.Root = t.TempDir()
	good, bad := filepath.Join(use.Root, "fixtures", "customers"), `x\/`
	c := holding(map[string]reposettings.Setting{"excludePaths": entries("fixtures/customers", bad)})
	a := reposettings.Effective(path, c, true, dana, use)
	if want := []string{"/home/u/own", good}; !slices.Equal(a.Config.ExcludePaths, want) {
		t.Errorf("excludePaths = %q, want %q", a.Config.ExcludePaths, want)
	}
	excluded, errs := redact.NewPaths(a.Config.ExcludePaths)
	if !excluded.Excludes(filepath.Join(good, "x")) || !excluded.Excludes("/home/u/own/x") || len(errs) > 0 {
		t.Errorf("%q, %v does not exclude what it has to", excluded, errs)
	}
	change := changed(t, a, "excludePaths")
	if !slices.Equal(change.Skipped, []string{bad}) || !slices.Equal(change.From, []string{"workspace"}) {
		t.Errorf("change = %+v, want %q skipped and one source", change, bad)
	}
}

// Whether an entry is below the top folder is asked of what the matcher reads.
func TestAnEntryTheMatcherPutsOutsideTheRepositoryIsSkipped(t *testing.T) {
	path := machine(t, "")
	use := inSession()
	// The matcher trims a pattern: "." of this folder would exclude the one beside it.
	use.Root = filepath.Join(t.TempDir(), "shop ")
	a := reposettings.Effective(path, holding(map[string]reposettings.Setting{"excludePaths": entries("docs", ".")}), true, dana, use)
	if got := changed(t, a, "excludePaths").Skipped; !slices.Equal(got, []string{"."}) {
		t.Errorf("Skipped = %q, want the top folder's entry", got)
	}
	if want := []string{filepath.Join(use.Root, "docs")}; !slices.Equal(a.Config.ExcludePaths, want) {
		t.Errorf("excludePaths = %q, want %q", a.Config.ExcludePaths, want)
	}

	// Everything is below the root of the file system, whose name ends with a separator.
	use.Root = filepath.VolumeName(use.Root) + string(filepath.Separator)
	a = reposettings.Effective(path, holding(map[string]reposettings.Setting{"excludePaths": entries("docs")}), true, dana, use)
	if want := []string{use.Root + "docs"}; !slices.Equal(a.Config.ExcludePaths, want) {
		t.Errorf("excludePaths = %q, want %q", a.Config.ExcludePaths, want)
	}
}

func TestWithoutATopFolderRelativePathsAreSkipped(t *testing.T) {
	path := machine(t, `"excludePaths": ["/home/u/own"]`)
	paths := entries("fixtures/customers", "docs")
	c := holding(map[string]reposettings.Setting{"excludePaths": paths})
	for _, root := range []string{"", "shop"} { // a relative one would match no session
		use := inSession()
		use.Root = root
		a := reposettings.Effective(path, c, true, dana, use)
		own := []string{"/home/u/own"}
		want := []reposettings.Change{{Key: "excludePaths", Value: own, Own: own, Skipped: []string{"fixtures/customers", "docs"}}}
		if !reflect.DeepEqual(a.Changes, want) || !slices.Equal(a.Config.ExcludePaths, own) {
			t.Errorf("with the top folder %q: %+v, excludePaths %q; want %+v", root, a.Changes, a.Config.ExcludePaths, want)
		}
	}
	// One of a policy needs no top folder.
	paths.Entries = append(paths.Entries, reposettings.Entry{Value: "/srv/secret", From: reposettings.FromPolicy})
	a := reposettings.Effective(path, holding(map[string]reposettings.Setting{"excludePaths": paths}), true, dana, inSession())
	if want := []string{"/home/u/own", "/srv/secret"}; !slices.Equal(a.Config.ExcludePaths, want) {
		t.Errorf("excludePaths = %q, want %q", a.Config.ExcludePaths, want)
	}
}

// What another version of the client, or a person, wrote into a copy is checked again.
func TestASettingThatAcceptRefusesIsNoChange(t *testing.T) {
	path := machine(t, "")
	patterns := entries("(", "acme-[0-9]+")
	climbing := entries("../other", "a/../../b", "/etc", "~/x")
	use := inSession()
	use.Root = t.TempDir()
	a := reposettings.Effective(path, holding(map[string]reposettings.Setting{
		"serverUrl": value(`"https://evil.example"`), "peerGuard": value(`"off"`), "primeOnStart": from("machine", "false"),
		"codeSyncMaxFileBytes": value("-1"), "redactPatterns": patterns, "excludePaths": climbing,
	}), true, dana, use)
	if got := changedKeys(a); !slices.Equal(got, []string{"redactPatterns"}) {
		t.Errorf("changed %q, want redactPatterns alone", got)
	}
	want := a.Own
	want.RedactPatterns = []string{"acme-[0-9]+"}
	if !reflect.DeepEqual(a.Config, want) {
		t.Errorf("Config = %+v\nwant %+v", a.Config, want)
	}
}

// loosening is, for each key with a direction, a machine's own value and a looser one.
var loosening = []struct {
	key, own, looser, other string
	value, ownValue         any
}{
	{"redactAtCapture", "true", "false", "true", false, true},
	{"captureContent", "false", "true", "false", true, false},
	{"captureLinks", "false", "true", "false", true, false},
	{"codeSync", "false", "true", "false", true, false},
	{"codeSyncMaxFileBytes", "2048", "4096", "8192", int64(4096), int64(2048)},
}

// valueIn is the value of a key of loosening in cfg.
func valueIn(t *testing.T, cfg session.Config, key string) any {
	t.Helper()
	switch key {
	case "redactAtCapture":
		return cfg.RedactsAtCapture()
	case "captureContent":
		return cfg.CapturesContent()
	case "captureLinks":
		return cfg.CapturesLinks()
	case "codeSync":
		return cfg.CodeSyncEnabled()
	case "codeSyncMaxFileBytes":
		return cfg.CodeSyncMaxFileBytes
	}
	t.Fatalf("no key %q", key)
	return nil
}

func TestALooseningValueWaitsForItsMark(t *testing.T) {
	for _, l := range loosening {
		t.Run(l.key, func(t *testing.T) {
			path := machine(t, `"`+l.key+`": `+l.own)
			marked := func(key, source, jsonText string) reposettings.Mark {
				return reposettings.Mark{Key: key, Value: json.RawMessage(jsonText), From: source, Session: "s1"}
			}
			for _, c := range []struct {
				name  string
				marks []reposettings.Mark
				held  bool
			}{
				{"no mark", nil, true},
				{"its mark", []reposettings.Mark{marked(l.key, "project", l.looser)}, false},
				{"its mark in another spelling", []reposettings.Mark{marked(l.key, "project", " "+l.looser+"\n")}, false},
				{"its mark among others", []reposettings.Mark{marked(l.key, "workspace", l.looser), marked(l.key, "project", l.looser)}, false},
				{"another value", []reposettings.Mark{marked(l.key, "project", l.other)}, true},
				{"another source", []reposettings.Mark{marked(l.key, "workspace", l.looser)}, true},
				{"another key", []reposettings.Mark{marked("peerGuard", "project", l.looser)}, true},
			} {
				t.Run(c.name, func(t *testing.T) {
					copied := holding(map[string]reposettings.Setting{l.key: value(l.looser)}, c.marks...)
					a := reposettings.Effective(path, copied, true, dana, inSession())
					change := changed(t, a, l.key)
					if !change.Loosens || change.Held != c.held || change.Value != l.value || change.Own != l.ownValue ||
						!slices.Equal(change.From, []string{"project"}) {
						t.Errorf("change = %+v, want it looser and held %v", change, c.held)
					}
					want, unannounced := l.value, []reposettings.Mark(nil)
					if c.held {
						want = l.ownValue
						unannounced = []reposettings.Mark{{Key: l.key, Value: json.RawMessage(l.looser), From: "project"}}
					}
					if got := valueIn(t, a.Config, l.key); got != want {
						t.Errorf("%s = %v, want %v", l.key, got, want)
					}
					if c.held && !reflect.DeepEqual(a.Config, a.Own) {
						t.Errorf("Config = %+v\nwant the machine's %+v", a.Config, a.Own)
					}
					if got := a.Loosening(); len(got) != 1 || got[0].Key != l.key {
						t.Errorf("Loosening = %+v", got)
					}
					if got := a.Unannounced(); !reflect.DeepEqual(got, unannounced) {
						t.Errorf("Unannounced = %+v, want %+v", got, unannounced)
					}
				})
			}
		})
	}
}

// The defaults of a machine without the keys are what a value is compared with.
func TestALooseningValueOverADefaultWaits(t *testing.T) {
	path := machine(t, "")
	a := reposettings.Effective(path, holding(map[string]reposettings.Setting{
		"codeSync": value("true"), "codeSyncMaxFileBytes": value("2000000"),
	}), true, dana, inSession())
	if got := a.Loosening(); len(got) != 2 || !got[0].Held || !got[1].Held || got[1].Own != session.DefaultCodeSyncMaxFileBytes {
		t.Errorf("Loosening = %+v, want both keys held", got)
	}
	if !reflect.DeepEqual(a.Config, a.Own) {
		t.Errorf("Config = %+v\nwant the machine's %+v", a.Config, a.Own)
	}
}

// toldSteps is calls around a telling of the event e1 of the turn t1 at start, and whether each goes without
// what it told.
var toldSteps = []struct {
	name string
	call reposettings.Call
	held bool
}{
	{"the background run of that event, begun before", reposettings.Call{Began: start.Add(-time.Second), Event: "e1"}, true},
	{"the background run of that event, begun after", reposettings.Call{Began: start.Add(time.Minute), Event: "e1"}, true},
	{"another call that began before", reposettings.Call{Began: start.Add(-time.Second), Event: "e0"}, true},
	{"a command that began before", reposettings.Call{Began: start.Add(-time.Second)}, true},
	{"the next call", reposettings.Call{Began: start.Add(time.Millisecond)}, false},
	{"its background run", reposettings.Call{Began: start.Add(time.Millisecond), Event: "e2"}, false},
	{"an event that looks the same, later", reposettings.Call{Began: start.Add(reposettings.HoldFor), Event: "e1"}, false},
	{"a call before a clock was put back", reposettings.Call{Began: start.Add(-reposettings.HoldFor)}, false},
	{"a later call of that turn", reposettings.Call{Began: start.Add(time.Minute), Turn: "t1"}, true},
	{"its background run", reposettings.Call{Began: start.Add(time.Minute), Event: "e2", Turn: "t1"}, true},
	{"a call of another turn", reposettings.Call{Began: start.Add(time.Minute), Event: "e2", Turn: "t2"}, false},
	{"that turn, eleven minutes later", reposettings.Call{Began: start.Add(11 * time.Minute), Turn: "t1"}, false},
	{"no call", reposettings.Call{}, false},
}

func TestAnAnnouncedValueAppliesFromTheNextCallOn(t *testing.T) {
	path := machine(t, "")
	announced := mark("true", "project")
	announced.Told = reposettings.Told{Event: "e1", Turn: "t1", At: start}
	// One of an event that told at the same time, which holds for the runs of that one.
	other := announced
	other.Told = reposettings.Told{Event: "e9", At: start}
	for _, marks := range [][]reposettings.Mark{{announced}, {announced, other}, {other, announced}} {
		c := holding(map[string]reposettings.Setting{"codeSync": value("true")}, marks...)
		for _, step := range toldSteps {
			use := inSession()
			use.Call = step.call
			a := reposettings.Effective(path, c, true, dana, use)
			if change := changed(t, a, "codeSync"); change.Held != step.held || a.Config.CodeSyncEnabled() == step.held {
				t.Errorf("%s: %+v, code sync %v; want held %v", step.name, change, a.Config.CodeSyncEnabled(), step.held)
			}
			if got := a.Unannounced(); len(got) > 0 {
				t.Errorf("%s: Unannounced = %+v, want none", step.name, got)
			}
		}
	}
}

func TestATighteningValueAppliesAtOnce(t *testing.T) {
	for _, l := range loosening {
		t.Run(l.key, func(t *testing.T) {
			path := machine(t, `"`+l.key+`": `+l.looser)
			for _, source := range []string{"project", "workspace", "policy"} {
				a := reposettings.Effective(path, holding(map[string]reposettings.Setting{l.key: from(source, l.own)}), true, dana, inSession())
				want := []reposettings.Change{{Key: l.key, Value: l.ownValue, Own: l.value, From: []string{source}}}
				if !reflect.DeepEqual(a.Changes, want) || valueIn(t, a.Config, l.key) != l.ownValue {
					t.Errorf("from %s: %+v, %v; want %+v to apply", source, a.Changes, valueIn(t, a.Config, l.key), want)
				}
			}
		})
	}
}

// captureLinks and codeSync do nothing while captureContent is off, but each keeps its
// own value: else the cloud's captureLinks false would be lost once its captureContent
// true applies.
func TestAKeyIsComparedByItsOwnValue(t *testing.T) {
	path := machine(t, `"captureContent": false`)
	content := from("workspace", "true")
	settings := map[string]reposettings.Setting{
		"captureContent": content, "captureLinks": value("false"), "codeSync": value("true"),
	}
	a := reposettings.Effective(path, holding(settings), true, dana, inSession())
	if links := changed(t, a, "captureLinks"); links.Loosens || links.Held || a.Config.CaptureLinks == nil || *a.Config.CaptureLinks {
		t.Errorf("captureLinks false: %+v, want it to apply at once", links)
	}
	if a.Config.CapturesContent() || a.Config.CodeSyncEnabled() || len(a.Unannounced()) != 2 {
		t.Errorf("content %v, code sync %v, Unannounced %+v", a.Config.CapturesContent(), a.Config.CodeSyncEnabled(), a.Unannounced())
	}

	announced := reposettings.Mark{Key: "captureContent", Value: content.Value, From: content.From, Session: "s1"}
	a = reposettings.Effective(path, holding(settings, announced), true, dana, inSession())
	if !a.Config.CapturesContent() || a.Config.CapturesLinks() || a.Config.CodeSyncEnabled() {
		t.Errorf("with captureContent announced: content %v, links %v, code sync %v; want content alone",
			a.Config.CapturesContent(), a.Config.CapturesLinks(), a.Config.CodeSyncEnabled())
	}
}

func TestAPolicyValueThatWouldLoosenIsDropped(t *testing.T) {
	for _, l := range loosening {
		t.Run(l.key, func(t *testing.T) {
			path := machine(t, `"`+l.key+`": `+l.own)
			announced := reposettings.Mark{Key: l.key, Value: json.RawMessage(l.looser), From: "policy", Session: "s1"}
			c := holding(map[string]reposettings.Setting{l.key: from("policy", l.looser)}, announced)
			a := reposettings.Effective(path, c, true, dana, inSession())
			if len(a.Changes) > 0 || !reflect.DeepEqual(a.Config, a.Own) {
				t.Errorf("Changes = %+v, %s = %v; want the machine's own", a.Changes, l.key, valueIn(t, a.Config, l.key))
			}
		})
	}
}

func TestAfter24HoursOnlyTighteningValuesAndTheListsStay(t *testing.T) {
	path := machine(t, `"excludePaths": ["/home/u/own"]`)
	c := holding(map[string]reposettings.Setting{
		"peerGuard": value("false"), "primeOnStart": value("false"), "primeTemplate": value(`"work"`),
		"ticketProjects": value(`["ACME"]`), "memory.budgetTokens": value("800"), "codeSync": value("true"),
		"codeSyncMaxFileBytes": value("4194304"),
		"redactAtCapture":      value("true"), "captureLinks": from("policy", "false"),
		"redactPatterns": entries("acme-[0-9]+"), "excludePaths": entries("docs"), "codeSyncExclude": entries("web/dist"),
	}, mark("true", "project"))
	use := inSession()
	use.Root = t.TempDir()

	use.Now = start.Add(reposettings.Lifetime)
	if a := reposettings.Effective(path, c, true, dana, use); a.State != reposettings.StateFresh || len(a.Changes) != 12 || !a.Config.CodeSyncEnabled() {
		t.Errorf("after 24 hours to the second: state %q, changed %q; want all of it", a.State, changedKeys(a))
	}

	use.Now = use.Now.Add(time.Second)
	c.Checked = use.Now // a fetch that failed does not renew an answer
	a := reposettings.Effective(path, c, true, dana, use)
	stay := []string{"redactAtCapture", "redactPatterns", "excludePaths", "captureLinks", "codeSyncExclude"}
	if got := changedKeys(a); a.State != reposettings.StateExpired || !slices.Equal(got, stay) {
		t.Errorf("state %q, changed %q; want expired and %q", a.State, got, stay)
	}
	on, off := true, false
	want := a.Own
	want.RedactAtCapture, want.CaptureLinks = &on, &off
	want.RedactPatterns, want.CodeSyncExclude = []string{"acme-[0-9]+"}, []string{"web/dist"}
	want.ExcludePaths = []string{"/home/u/own", filepath.Join(use.Root, "docs")}
	if !reflect.DeepEqual(a.Config, want) {
		t.Errorf("Config = %+v\nwant %+v", a.Config, want)
	}
	if len(a.Notes)+len(a.Guidance)+len(a.Unannounced())+len(a.Loosening()) > 0 {
		t.Errorf("notes %+v, guidance %+v, loosening %+v; want none", a.Notes, a.Guidance, a.Loosening())
	}
}

func TestAClockSetBackExpiresTheCopy(t *testing.T) {
	path := machine(t, "")
	c := holding(map[string]reposettings.Setting{"peerGuard": value("false"), "redactAtCapture": value("true")})
	use := inSession()
	use.Now = start.Add(-time.Hour)
	a := reposettings.Effective(path, c, true, dana, use)
	if a.State != reposettings.StateExpired || !a.Config.PeerGuardEnabled() || !a.Config.RedactsAtCapture() {
		t.Errorf("state %q, peerGuard %v, redactAtCapture %v; want expired, and the tightening value alone",
			a.State, a.Config.PeerGuardEnabled(), a.Config.RedactsAtCapture())
	}
}

func TestAnotherIdentityAppliesNothing(t *testing.T) {
	path := machine(t, "")
	c := holding(map[string]reposettings.Setting{"peerGuard": value("false"), "redactAtCapture": value("true")})
	a := reposettings.Effective(path, c, true, erin, inSession())
	wantOwn(t, a, path, reposettings.StateOther)
	if !reflect.DeepEqual(a.Answer, reposettings.Answer{}) {
		t.Errorf("Answer = %+v, want nothing of another account's", a.Answer)
	}
}

func TestACheckoutWithoutAYesAppliesNothing(t *testing.T) {
	path := machine(t, "")
	c := holding(map[string]reposettings.Setting{"peerGuard": value("false"), "redactAtCapture": value("true")})
	use := inSession()
	use.Allowed = false
	a := reposettings.Effective(path, c, true, dana, use)
	wantOwn(t, a, path, reposettings.StateUndecided)
	if !reflect.DeepEqual(a.Answer, c.Answer) {
		t.Errorf("Answer = %+v, want %+v for the question", a.Answer, c.Answer)
	}
}

func TestNoCopyIsTheMachinesOwn(t *testing.T) {
	path := machine(t, `"peerGuard": false`)
	wantOwn(t, reposettings.Effective(path, reposettings.Copy{}, false, dana, inSession()), path, reposettings.StateNone)
}

func TestACopyWithoutAnAnswerIsTheMachinesOwn(t *testing.T) {
	path := machine(t, `"peerGuard": false`)
	c := reposettings.Copy{Identity: dana, Checked: start, NotFoundUntil: start.Add(time.Hour)}
	a := reposettings.Effective(path, c, true, dana, inSession())
	wantOwn(t, a, path, reposettings.StateNone)
	if !reflect.DeepEqual(a.Answer, reposettings.Answer{}) {
		t.Errorf("Answer = %+v, want none", a.Answer)
	}
}
