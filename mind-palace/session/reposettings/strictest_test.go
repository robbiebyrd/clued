package reposettings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

func TestTheStrictestOfTheCopies(t *testing.T) {
	id, other := Identity{Server: "https://a.example", Credential: "one"}, Identity{Server: "https://a.example", Credential: "two"}
	now := time.Now()
	sets := func(values map[string]string, patterns ...string) Answer {
		a := Answer{Settings: map[string]Setting{}}
		for key, value := range values {
			a.Settings[key] = Setting{Value: json.RawMessage(value), From: FromProject}
		}
		if len(patterns) > 0 {
			s := Setting{}
			for _, p := range patterns {
				s.Entries = append(s.Entries, Entry{Value: p, From: FromProject})
			}
			a.Settings["redactPatterns"] = s
		}
		return a
	}
	answered := func(a Answer) Copy { return Copy{Answer: a, Identity: id, Fetch: 1, LastAnswered: now} }
	strict := sets(map[string]string{"redactAtCapture": "true", "captureContent": "false", "captureLinks": "false"}, "B-[0-9]+")
	for name, tc := range map[string]struct {
		own                      string
		copies                   map[string]Copy
		redacts, captures, links bool
		patterns                 []string
	}{
		"no copy": {`{}`, nil, false, true, true, nil},
		"each asks for a part": {`{"redactPatterns":["own"]}`, map[string]Copy{
			"a": answered(sets(map[string]string{"redactAtCapture": "true"}, "A", "own")),
			"b": answered(sets(map[string]string{"captureContent": "false"}, "B", "A")),
			"c": answered(sets(map[string]string{"captureLinks": "false"})),
		}, true, false, false, []string{"own", "A", "B"}},
		"one that loosens": {`{"redactAtCapture":true,"captureContent":false,"captureLinks":false}`, map[string]Copy{
			"a": answered(sets(map[string]string{"redactAtCapture": "false", "captureContent": "true", "captureLinks": "true"})),
		}, true, false, false, nil},
		"one that is expired":          {`{}`, map[string]Copy{"a": {Answer: strict, Identity: id, Fetch: 1, LastAnswered: now.Add(-9 * Lifetime)}}, true, false, false, []string{"B-[0-9]+"}},
		"another login, and no answer": {`{}`, map[string]Copy{"a": {Answer: strict, Identity: other, Fetch: 1, LastAnswered: now}, "b": {Identity: id, Checked: now}}, false, true, true, nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := Store{Dir: t.TempDir()}
			path := filepath.Join(s.Dir, "config.json")
			if err := os.WriteFile(path, []byte(tc.own), 0o600); err != nil {
				t.Fatal(err)
			}
			for slug, c := range tc.copies {
				if err := s.write(slug, c); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := s.Strictest(path, id)
			if err != nil {
				t.Fatal(err)
			}
			cfg.CaptureLinks = cmpLinks(cfg)
			if cfg.RedactsAtCapture() != tc.redacts || cfg.CapturesContent() != tc.captures || *cfg.CaptureLinks != tc.links || !slices.Equal(cfg.RedactPatterns, tc.patterns) {
				t.Errorf("redacts %v, captures %v, links %v, patterns %q; want %+v", cfg.RedactsAtCapture(), cfg.CapturesContent(), *cfg.CaptureLinks, cfg.RedactPatterns, tc)
			}
		})
	}
}

// cmpLinks is captureLinks by itself: without content nothing of it applies.
func cmpLinks(cfg session.Config) *bool {
	cfg.CaptureContent = nil
	on := cfg.CapturesLinks()
	return &on
}

// Code leaves the machine as the lines of a session do.
func TestTheStrictestCodeSync(t *testing.T) {
	id := Identity{Server: "https://a.example", Credential: "one"}
	s := Store{Dir: t.TempDir()}
	path := filepath.Join(s.Dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"serverUrl":"https://a.example","codeSync":true,"codeSyncExclude":["own"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		settings map[string]Setting
		syncs    bool
		exclude  []string
	}{
		{nil, true, []string{"own"}},
		{map[string]Setting{"codeSyncExclude": {Entries: []Entry{{Value: "own", From: FromProject}, {Value: "*.key", From: FromProject}}}}, true, []string{"own", "*.key"}},
		{map[string]Setting{"codeSync": {Value: json.RawMessage("false"), From: FromProject}}, false, []string{"own"}},
	} {
		if err := s.write("a", Copy{Answer: Answer{Settings: tc.settings}, Identity: id, Fetch: 1, LastAnswered: time.Now()}); err != nil {
			t.Fatal(err)
		}
		cfg, err := s.Strictest(path, id)
		if err != nil || cfg.CodeSyncEnabled() != tc.syncs || !slices.Equal(cfg.CodeSyncExclude, tc.exclude) {
			t.Errorf("%d: %v, syncs %v, excludes %q; want %v, %q", i, err, cfg.CodeSyncEnabled(), cfg.CodeSyncExclude, tc.syncs, tc.exclude)
		}
	}
}

func TestTheStrictestWaitsForACopyThatCannotBeRead(t *testing.T) {
	id := Identity{Server: "https://a.example", Credential: "one"}
	for name, spoil := range map[string]func(s Store) error{
		"damaged":                   func(s Store) error { return os.WriteFile(s.Path("b"), []byte("{"), 0o600) },
		"without an identity":       func(s Store) error { return os.WriteFile(s.Path("b"), []byte("{}"), 0o600) },
		"the excluded folders":      func(s Store) error { return os.WriteFile(filepath.Join(s.Dir, FoldersFile), []byte("{"), 0o600) },
		"no file":                   func(s Store) error { return os.Mkdir(s.Path("b"), 0o700) },
		"the folder cannot be read": func(s Store) error { return os.WriteFile(filepath.Dir(s.Path("b")), nil, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			s := Store{Dir: t.TempDir()}
			if name != "the folder cannot be read" {
				if err := s.write("a", Copy{Identity: id, LastAnswered: time.Now()}); err != nil {
					t.Fatal(err)
				}
				// What another process is writing is no copy.
				if err := os.WriteFile(s.Path("a")+".1.tmp", []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Strictest(filepath.Join(s.Dir, "config.json"), id); err != nil {
					t.Fatalf("before: %v", err)
				}
			}
			if err := spoil(s); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Strictest(filepath.Join(s.Dir, "config.json"), id); err == nil {
				t.Error("no error")
			}
		})
	}
	if _, err := (Store{Dir: "relative"}).Strictest("relative/config.json", id); err == nil {
		t.Error("a relative folder: no error")
	}
}

// A key that says what may be captured or sent can not be added without a word here.
func TestTheStrictestHasEachKeyWithADirection(t *testing.T) {
	leftOut := map[string]string{"excludePaths": "the folders of each checkout are in Folders"}
	strict := map[string]Setting{
		"redactAtCapture":      {Value: json.RawMessage("true"), From: FromProject},
		"redactPatterns":       {Entries: []Entry{{Value: "ACME-[0-9]+", From: FromProject}}},
		"captureContent":       {Value: json.RawMessage("false"), From: FromProject},
		"captureLinks":         {Value: json.RawMessage("false"), From: FromProject},
		"codeSync":             {Value: json.RawMessage("false"), From: FromProject},
		"codeSyncMaxFileBytes": {Value: json.RawMessage("1000"), From: FromProject},
		"codeSyncExclude":      {Entries: []Entry{{Value: "*.key", From: FromProject}}},
	}
	id := Identity{Server: "https://a.example", Credential: "one"}
	for _, key := range Keys {
		if key.Looser == NoDirection && !key.Joined || leftOut[key.Name] != "" {
			continue
		}
		set, ok := strict[key.Name]
		if !ok {
			t.Errorf("%s: say here whether Strictest has it", key.Name)
			continue
		}
		s := Store{Dir: t.TempDir()}
		path := filepath.Join(s.Dir, "config.json")
		if err := os.WriteFile(path, []byte(`{"serverUrl":"https://a.example","redactAtCapture":false,"codeSync":true}`), 0o600); err != nil {
			t.Fatal(err)
		}
		before, err := s.Strictest(path, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.write("a", Copy{Answer: Answer{Settings: map[string]Setting{key.Name: set}}, Identity: id, Fetch: 1, LastAnswered: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if after, err := s.Strictest(path, id); err != nil || reflect.DeepEqual(before, after) {
			t.Errorf("%s: %v, the strictest settings are without it", key.Name, err)
		}
	}
}

func TestTheStrictestHasTheSmallestFileSize(t *testing.T) {
	id := Identity{Server: "https://a.example", Credential: "one"}
	for name, tc := range map[string]struct {
		own  string
		of   []string
		want int64
	}{
		"the smallest of two":          {"", []string{"3000", "2000"}, 2000},
		"the machine's own is smaller": {`,"codeSyncMaxFileBytes":1000`, []string{"2000"}, 1000},
		"larger than the default":      {"", []string{"1073741824"}, session.DefaultCodeSyncMaxFileBytes},
	} {
		s := Store{Dir: t.TempDir()}
		path := filepath.Join(s.Dir, "config.json")
		if err := os.WriteFile(path, []byte(`{"serverUrl":"https://a.example"`+tc.own+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		for i, v := range tc.of {
			settings := map[string]Setting{"codeSyncMaxFileBytes": {Value: json.RawMessage(v), From: FromProject}}
			if err := s.write(string(rune('a'+i)), Copy{Answer: Answer{Settings: settings}, Identity: id, Fetch: 1, LastAnswered: time.Now()}); err != nil {
				t.Fatal(err)
			}
		}
		if cfg, err := s.Strictest(path, id); err != nil || cfg.CodeSyncMaxFileBytes != tc.want {
			t.Errorf("%s: %d, %v, want %d", name, cfg.CodeSyncMaxFileBytes, err, tc.want)
		}
	}
}
