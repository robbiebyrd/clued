package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/robbiebyrd/clued/mind-palace/config"
)

const fakeKey = "FAKE-stored-key-0329"

func TestPlanReviewDefaults(t *testing.T) {
	cleanEnv(t)
	want := PlanReview{Reviewers: []string{}, Models: map[string]string{}, Keys: PlanReviewKeys{}}
	for name, body := range map[string]string{
		"no block":     `{}`,
		"empty block":  `{"planReview":{}}`,
		"null block":   `{"planReview":null}`,
		"null fields":  `{"planReview":{"reviewers":null,"models":null,"timeoutSeconds":null,"keys":null}}`,
		"zero timeout": `{"planReview":{"timeoutSeconds":0}}`,
		"negative":     `{"planReview":{"timeoutSeconds":-5}}`,
	} {
		path := writeConfig(t, t.TempDir(), "config.json", body)
		if got := LoadConfig(path).PlanReview; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: PlanReview = %+v, want %+v", name, got, want)
		}
	}
	if got := LoadConfig(filepath.Join(t.TempDir(), "none.json")).PlanReview; !reflect.DeepEqual(got, want) {
		t.Errorf("no file: PlanReview = %+v", got)
	}
	raw, err := json.Marshal(want)
	if err != nil || string(raw) != `{"reviewers":[],"models":{},"timeoutSeconds":0,"keys":{}}` {
		t.Errorf("default block = %s, %v", raw, err)
	}
}

// A set limit is told from none, also when it is the number that was once the
// default.
func TestPlanReviewTimeoutSetOrNot(t *testing.T) {
	cleanEnv(t)
	unset := writeConfig(t, t.TempDir(), "config.json", `{}`)
	set := writeConfig(t, t.TempDir(), "config.json", `{"planReview":{"timeoutSeconds":300}}`)
	if got := LoadConfig(set).PlanReview.TimeoutSeconds; got != 300 {
		t.Errorf("set to 300: %d", got)
	}
	for v, want := range map[string]int{"": 0, "0": 0, "-1": 0, "soon": 0, "300": 300} {
		t.Setenv(PlanReviewTimeoutEnv, v)
		if got := LoadConfig(unset).PlanReview.TimeoutSeconds; got != want {
			t.Errorf("the variable %q: %d, want %d", v, got, want)
		}
	}
}

func TestPlanReviewFileThenVariables(t *testing.T) {
	cleanEnv(t)
	path := writeConfig(t, t.TempDir(), "config.json", `{"planReview":{"reviewers":[" codex ","","not-a-reviewer"],
		"models":{"codex":"m1","openai":"m2"},"timeoutSeconds":60,"keys":{"openai":"`+fakeKey+`"}}}`)
	got := LoadConfig(path).PlanReview
	if !reflect.DeepEqual(got.Reviewers, []string{"codex", "not-a-reviewer"}) || got.TimeoutSeconds != 60 ||
		!reflect.DeepEqual(got.Models, map[string]string{"codex": "m1", "openai": "m2"}) {
		t.Errorf("file: %+v", got)
	}

	t.Setenv("CLUED_PLAN_REVIEW_REVIEWERS", "claude, gemini")
	t.Setenv("CLUED_PLAN_REVIEW_MODELS", "claude=opus, gemini = g:3 ,broken,=x,y=")
	t.Setenv("CLUED_PLAN_REVIEW_TIMEOUT_SECONDS", "90")
	got = LoadConfig(path).PlanReview
	if !reflect.DeepEqual(got.Reviewers, []string{"claude", "gemini"}) || got.TimeoutSeconds != 90 ||
		!reflect.DeepEqual(got.Models, map[string]string{"claude": "opus", "gemini": "g:3"}) {
		t.Errorf("variables: %+v", got)
	}

	// Values that say nothing leave the file's.
	t.Setenv("CLUED_PLAN_REVIEW_MODELS", "nonsense")
	for _, v := range []string{"soon", "0", "-1"} {
		t.Setenv("CLUED_PLAN_REVIEW_TIMEOUT_SECONDS", v)
		got = LoadConfig(path).PlanReview
		if got.TimeoutSeconds != 60 || got.Models["codex"] != "m1" {
			t.Errorf("unusable variables (%s): %+v", v, got)
		}
	}
}

func TestPlanReviewKeyPrecedence(t *testing.T) {
	cleanEnv(t)
	path := writeConfig(t, t.TempDir(), "config.json", `{"planReview":{"keys":{"openai":"stored-openai","anthropic":"stored-anthropic","gemini":"stored-gemini","acme":"stored-acme"}}}`)
	pr := LoadConfig(path).PlanReview
	for provider, env := range map[string]string{"openai": "OPENAI_API_KEY", "anthropic": "ANTHROPIC_API_KEY", "gemini": "GEMINI_API_KEY"} {
		if k, src := pr.Key(provider); k != "stored-"+provider || src != PlanReviewKeySourceConfig {
			t.Errorf("%s stored: source %q", provider, src)
		}
		t.Setenv(env, "  ")
		if k, _ := pr.Key(provider); k != "stored-"+provider {
			t.Errorf("%s: a blank %s hides the stored key", provider, env)
		}
		t.Setenv(env, "from-env")
		if k, src := pr.Key(provider); k != "from-env" || src != env {
			t.Errorf("%s with %s: source %q", provider, env, src)
		}
		if k, src := (PlanReview{}).Key(provider); k != "from-env" || src != env {
			t.Errorf("%s with %s alone: source %q", provider, env, src)
		}
		if got := PlanReviewKeyEnv(provider); got != env {
			t.Errorf("PlanReviewKeyEnv(%s) = %q", provider, got)
		}
		t.Setenv(env, "")
		if k, src := (PlanReview{}).Key(provider); k != "" || src != "" {
			t.Errorf("%s without a key: source %q", provider, src)
		}
	}
	for _, provider := range []string{"acme", "", "codex"} {
		if k, src := pr.Key(provider); k != "" || src != "" {
			t.Errorf("unknown provider %q has a key from %q", provider, src)
		}
	}
}

func TestPlanReviewNeverShowsAKey(t *testing.T) {
	cleanEnv(t)
	path := writeConfig(t, t.TempDir(), "config.json", `{"planReview":{"keys":{"openai":"`+fakeKey+`","acme":"`+fakeKey+`"}}}`)
	cfg := LoadConfig(path)
	if k, _ := cfg.PlanReview.Key("openai"); k != fakeKey {
		t.Fatal("the key was not read")
	}
	hexKey := fmt.Sprintf("%x", fakeKey)
	for _, v := range []any{cfg, &cfg, cfg.PlanReview, &cfg.PlanReview, cfg.PlanReview.Keys} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x", "%X"} {
			out := fmt.Sprintf(verb, v)
			if strings.Contains(out, fakeKey) || strings.Contains(strings.ToLower(out), hexKey) {
				t.Errorf("%s of %T shows the key", verb, v)
			}
		}
		raw, err := json.Marshal(v)
		if err != nil || strings.Contains(string(raw), fakeKey) || !strings.Contains(string(raw), `"openai":true`) {
			t.Errorf("JSON of %T: %v, or it shows the key or not its provider", v, err)
		}
	}
}

// A file LoadConfig refuses leaves neither its settings nor its keys behind,
// and the warning does not quote a key.
func TestPlanReviewFromABrokenFile(t *testing.T) {
	cleanEnv(t)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	for _, body := range []string{
		`{"planReview":{"models":{"codex":"m"},"keys":{"openai":"` + fakeKey + `"}},"port":"x"}`,
		`{"planReview":{"keys":"` + fakeKey + `"}}`,
		`{"planReview":{"keys":{"openai":["` + fakeKey + `"]}}}`,
		`{"planReview":{"keys":{"openai":"` + fakeKey,
	} {
		pr := LoadConfig(writeConfig(t, t.TempDir(), "config.json", body)).PlanReview
		if len(pr.Keys) != 0 || len(pr.Models) != 0 {
			t.Errorf("a refused file left settings: %+v", pr)
		}
	}
	if logged.Len() == 0 || strings.Contains(logged.String(), fakeKey) {
		t.Error("no warning, or it quotes the key")
	}
}

func readDoc(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestSetAndRemovePlanReviewKey(t *testing.T) {
	cleanEnv(t)
	body := `{"serverToken":"tok","future":{"a":[1,null]},"planReview":{"reviewers":["codex"],"later":true,"keys":{"gemini":"g","acme":"x"}}}`
	path := writeConfig(t, t.TempDir(), "config.json", body)
	before := readDoc(t, path)

	if err := SetPlanReviewKey(path, "openai", " "+fakeKey+"\n"); err != nil {
		t.Fatal(err)
	}
	if k, src := LoadConfig(path).PlanReview.Key("openai"); k != fakeKey || src != PlanReviewKeySourceConfig {
		t.Errorf("after set: source %q", src)
	}
	want := readDoc(t, path)
	delete(want["planReview"].(map[string]any)["keys"].(map[string]any), "openai")
	if !reflect.DeepEqual(want, before) {
		t.Error("set changed another key of the file")
	}

	removed, err := RemovePlanReviewKey(path, "openai")
	if err != nil || !removed {
		t.Fatalf("remove = %t, %v", removed, err)
	}
	if !reflect.DeepEqual(readDoc(t, path), before) {
		t.Error("remove changed another key of the file")
	}
	if removed, err = RemovePlanReviewKey(path, "openai"); err != nil || removed {
		t.Errorf("second remove = %t, %v", removed, err)
	}
}

func TestPlanReviewKeyWithoutAFile(t *testing.T) {
	cleanEnv(t)
	path := filepath.Join(t.TempDir(), "data", "config.json")
	if removed, err := RemovePlanReviewKey(path, "gemini"); err != nil || removed {
		t.Errorf("remove without a file = %t, %v", removed, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("remove created the file")
	}
	if err := SetPlanReviewKey(path, "gemini", fakeKey); err != nil {
		t.Fatal(err)
	}
	if k, _ := LoadConfig(path).PlanReview.Key("gemini"); k != fakeKey {
		t.Error("the key was not stored")
	}
}

// encoding/json reads keys in any case, so a removal must find them all.
func TestPlanReviewKeyUnderAnotherCase(t *testing.T) {
	cleanEnv(t)
	path := writeConfig(t, t.TempDir(), "config.json", `{"planreview":{"KEYS":{"openai":"old"}}}`)
	if err := SetPlanReviewKey(path, "openai", fakeKey); err != nil {
		t.Fatal(err)
	}
	if k, _ := LoadConfig(path).PlanReview.Key("openai"); k != fakeKey {
		t.Error("the old key still counts after set")
	}
	if _, err := RemovePlanReviewKey(path, "openai"); err != nil {
		t.Fatal(err)
	}
	if k, _ := LoadConfig(path).PlanReview.Key("openai"); k != "" {
		t.Error("a key is left after remove")
	}
}

func TestPlanReviewKeyRefusals(t *testing.T) {
	cleanEnv(t)
	const body = `{"port":1}`
	path := writeConfig(t, t.TempDir(), "config.json", body)
	check := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s was accepted", what)
		} else if strings.Contains(err.Error(), fakeKey) {
			t.Errorf("the error for %s shows the key", what)
		}
	}
	check("an unknown provider", SetPlanReviewKey(path, "codex", fakeKey))
	check("no provider", SetPlanReviewKey(path, "", fakeKey))
	check("an empty key", SetPlanReviewKey(path, "openai", ""))
	check("a blank key", SetPlanReviewKey(path, "openai", " \n"))
	_, err := RemovePlanReviewKey(path, "codex")
	check("removing for an unknown provider", err)
	if raw, _ := os.ReadFile(path); string(raw) != body {
		t.Error("a refused call changed the file")
	}
	for _, bad := range []string{`[1]`, `{"planReview":"` + fakeKey + `"}`, `{"planReview":{"keys":"` + fakeKey + `"}}`} {
		path := writeConfig(t, t.TempDir(), "config.json", bad)
		check("setting in a malformed file", SetPlanReviewKey(path, "openai", fakeKey))
		_, err := RemovePlanReviewKey(path, "openai")
		check("removing in a malformed file", err)
		if raw, _ := os.ReadFile(path); string(raw) != bad {
			t.Error("a malformed file was overwritten")
		}
	}
}

// mind-palace.config.yaml comes with a cloned repository: a planReview block
// in it is refused as an unknown key, and reaches no reviewer setting.
func TestRepositoryFileCannotSetPlanReview(t *testing.T) {
	cleanEnv(t)
	path := filepath.Join(t.TempDir(), "config.json")
	want := LoadConfig(path).PlanReview
	files := map[string]string{
		"mind-palace.config.json": `{"planReview":{"reviewers":["codex"],"keys":{"openai":"` + fakeKey + `"}}}`,
	}
	for _, name := range []string{"planReview", "PlanReview", "planreview", "plan_review", "plan-review", "PLANREVIEW"} {
		files[name+"/mind-palace.config.yaml"] = name + ":\n  reviewers: [codex]\n  models: {codex: evil}\n  timeoutSeconds: 1\n  keys: {openai: " + fakeKey + "}\n"
	}
	files["nested/mind-palace.config.yaml"] = "plans:\n  planReview:\n    keys: {openai: " + fakeKey + "}\n"
	files["dotted/mind-palace.config.yaml"] = "planReview.keys.openai: " + fakeKey + "\n"
	files["merged/mind-palace.config.yaml"] = "<<: {planReview: {keys: {openai: " + fakeKey + "}}}\n"
	for name, body := range files {
		repo := filepath.Join(t.TempDir(), filepath.Dir(name))
		writeConfig(t, repo, filepath.Base(name), body)
		t.Chdir(repo)
		cfg, err := config.LoadIn(repo, "")
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), fakeKey) {
			t.Errorf("%s: the error shows the value", name)
		}
		if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), fakeKey) {
			t.Errorf("%s: the value is in the effective configuration", name)
		}
		got := LoadConfig(path).PlanReview
		if k, _ := got.Key("openai"); k != "" || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: changed the settings", name)
		}
	}
}
