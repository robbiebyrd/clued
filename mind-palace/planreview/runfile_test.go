package planreview

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// runDir is a folder for the files of runs that does not exist yet.
func runDir(t *testing.T) string { return filepath.Join(t.TempDir(), "data", "plan-reviews") }

// files are the names of the files in dir but for the lock.
func files(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != runLockName {
			names = append(names, e.Name())
		}
	}
	return names
}

// oneFile is the content of the only run in dir.
func oneFile(t *testing.T, dir string) (path, content string) {
	t.Helper()
	names := files(t, dir)
	if len(names) != 1 {
		t.Fatalf("the folder has %q, want one file", names)
	}
	path = filepath.Join(dir, names[0])
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, string(raw)
}

// age moves the start of the only run in dir back.
func age(t *testing.T, dir string, by time.Duration) {
	t.Helper()
	path, content := oneFile(t, dir)
	var state runState
	if err := json.Unmarshal([]byte(content), &state); err != nil {
		t.Fatal(err)
	}
	state.Started = state.Started.Add(-by)
	raw, _ := json.Marshal(state)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustRead(t *testing.T, dir, plan, digest string) Results {
	t.Helper()
	got, err := ReadRun(dir, plan, digest)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// goingRun starts a run of a reviewer that finishes and one that waits, and
// returns once the file has the first review. end ends the run from outside.
func goingRun(t *testing.T, dir string, in Input, answer func(context.Context, int) (Answer, error)) (digest string, end func() Result) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	reviewers := []Reviewer{withModel{&fake{name: NameGemini, review: waiting}, "slow"}, &fake{name: NameCodex, review: answer}}
	opts := confirmed(t, reviewers, in, Options{RunDir: dir, Unconfined: true, Cost: func(string, Usage) (float64, bool) { return 0.5, true }})
	if len(files(t, dir)) != 0 {
		t.Error("the dry run wrote a file")
	}
	done := make(chan Result, 1)
	go func() {
		res, err := Run(ctx, reviewers, in, opts)
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	for range 500 {
		if got, err := ReadRun(dir, in.Plan, opts.Expect); err == nil && len(got.Reviews) == 1 {
			return opts.Expect, func() Result { cancel(); return <-done }
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	t.Fatal("the finished review did not reach the file")
	return "", nil
}

func TestEndedRunLeavesTheFinishedReviews(t *testing.T) {
	dir := runDir(t)
	in := input
	in.Content = "# A plan\n\nTHE-PLANS-TEXT <private>the private words</private>\n"
	in.Focus = "THE-FOCUS"
	in.Dir = t.TempDir()
	folder := resolvedFolder(in.Dir)
	digest, end := goingRun(t, dir, in, func(ctx context.Context, _ int) (Answer, error) {
		a, _ := good(ctx, 1)
		a.Summary = "It holds " + secretKey + " and the private words, says " + filepath.Join(folder, "main.go") + "."
		return a, nil
	})

	// While it goes on: what is in, masked and priced, and who still runs.
	got := mustRead(t, dir, in.Plan, digest)
	if got.Ended || got.Plan != in.Plan || got.Updated != in.Updated || got.Digest != digest || !got.Repository || !got.Unconfined || len(got.Masked) == 0 {
		t.Errorf("%+v", got)
	}
	if r := got.Reviews[0]; r.Reviewer != NameCodex || r.Status != StatusOK || r.CostUSD != 0.5 || r.Findings == nil ||
		strings.Contains(r.Summary, secretKey) || strings.Contains(r.Summary, "private words") || !strings.Contains(r.Summary, repositoryMark) {
		t.Errorf("%+v", r)
	}
	if len(got.Unfinished) != 1 || got.Unfinished[0] != (Unfinished{Reviewer: NameGemini, Model: "slow", Status: UnfinishedRunning}) {
		t.Errorf("unfinished = %+v", got.Unfinished)
	}
	path, content := oneFile(t, dir)
	for _, never := range []string{"THE-PLANS-TEXT", "THE-FOCUS", secretKey, "private words", "You review the design", folder, in.Dir, "repository_path", "provider", "gateway"} {
		if strings.Contains(content, never) {
			t.Errorf("the file holds %q:\n%s", never, content)
		}
	}
	if runtime.GOOS != "windows" {
		for p, want := range map[string]fs.FileMode{path: 0o600, dir: 0o700} {
			if info, err := os.Stat(p); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s has mode %v, want %v (%v)", filepath.Base(p), info.Mode().Perm(), want, err)
			}
		}
	}

	// Killed: the limit of the other one passes, and nothing more comes.
	killed := runDir(t)
	if err := os.MkdirAll(killed, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(killed, filepath.Base(path)), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	age(t, killed, geminiTimeout+runMargin/2)
	if got := mustRead(t, killed, in.Plan, digest); got.Ended {
		t.Errorf("given up within the margin: %+v", got)
	}
	age(t, killed, runMargin)
	got = mustRead(t, killed, in.Plan, digest)
	if !got.Ended || len(got.Reviews) != 1 || len(got.Unfinished) != 1 || got.Unfinished[0].Status != UnfinishedStopped {
		t.Errorf("after the limit: %+v", got)
	}
	if got.Discard(); len(files(t, killed)) != 0 {
		t.Errorf("left after the read: %q", files(t, killed))
	}

	// Ended by a signal: the last state says that the other one was cancelled.
	end()
	got = mustRead(t, dir, in.Plan, digest)
	if !got.Ended || len(got.Unfinished) != 0 || len(got.Reviews) != 2 || !got.Succeeded() ||
		got.Reviews[0].Reviewer != NameGemini || !strings.Contains(got.Reviews[0].Reason, "cancelled") {
		t.Errorf("after a cancel: %+v", got)
	}
}

func TestResultsHaveTheShapeOfARun(t *testing.T) {
	dir := runDir(t)
	res := mustRun(t, []Reviewer{
		&fake{name: "a", review: good},
		&fake{name: "b", review: failing(errors.New("no"))},
		&fake{name: "c", review: failing(&InvalidAnswerError{Text: "Hm.", Problem: "not JSON"})},
	}, input, Options{RunDir: dir})
	want, _ := json.Marshal(res)
	got := mustRead(t, dir, input.Plan, res.Digest)
	raw, _ := json.Marshal(got)
	if string(raw) != strings.TrimSuffix(string(want), "}")+`,"ended":true,"unfinished":[]}` {
		t.Errorf("got  %s\nwant %s and what is new", raw, want)
	}
	// The one who printed the result removes the file.
	if res.Discard(); len(files(t, dir)) != 0 {
		t.Errorf("left: %q", files(t, dir))
	}
	if _, err := ReadRun(dir, input.Plan, res.Digest); !errors.Is(err, ErrNoResults) {
		t.Errorf("a second read: %v", err)
	}
	mustRun(t, []Reviewer{&fake{name: "a", review: good}}, input, Options{}).Discard() // without a folder
}

func TestNewRunStartsTheFileAfresh(t *testing.T) {
	dir := runDir(t)
	run := func(summary string) Result {
		return mustRun(t, []Reviewer{&fake{name: "a", review: func(ctx context.Context, _ int) (Answer, error) {
			a, err := good(ctx, 1)
			a.Summary = summary
			return a, err
		}}}, input, Options{RunDir: dir})
	}
	first := run("first")
	second := run("second")
	if got := mustRead(t, dir, input.Plan, second.Digest); len(got.Reviews) != 1 || got.Reviews[0].Summary != "second" {
		t.Errorf("%+v", got)
	}
	// The older run touches the file of the newer one no more.
	first.file.set(0, Review{Reviewer: "a", Summary: "first"})
	first.Discard()
	if got := mustRead(t, dir, input.Plan, second.Digest); got.Reviews[0].Summary != "second" {
		t.Errorf("%+v", got)
	}
}

func TestReadRunRefuses(t *testing.T) {
	dir := runDir(t)
	digest := "sha256:" + strings.Repeat("a", 64)
	if _, err := ReadRun(dir, input.Plan, digest); !errors.Is(err, ErrNoResults) {
		t.Errorf("no folder: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a read made the folder (%v)", err)
	}

	res := mustRun(t, []Reviewer{&fake{name: "a", review: good}}, input, Options{RunDir: dir})
	if _, err := ReadRun(dir, "0002-abc", res.Digest); !errors.Is(err, ErrNoResults) || !strings.Contains(err.Error(), "another plan") {
		t.Errorf("another plan: %v", err)
	}
	if _, err := ReadRun(dir, input.Plan, digest); !errors.Is(err, ErrNoResults) {
		t.Errorf("another digest: %v", err)
	}

	// A file that a bad digest would name must be neither read nor removed.
	_, content := oneFile(t, dir)
	outside := filepath.Join(filepath.Dir(dir), "outside.json")
	if err := os.WriteFile(outside, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"", "../outside", "sha256:../outside", "sha256:" + strings.Repeat("A", 64), "sha256:" + strings.Repeat("a", 63),
		digest + "\n", " " + digest, digest + "/../../outside", strings.Repeat("a", 64),
	} {
		_, err := ReadRun(dir, input.Plan, bad)
		if err == nil || errors.Is(err, ErrNoResults) || strings.TrimSpace(bad) != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("%q: %v", bad, err)
		}
	}

	path, _ := oneFile(t, dir)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRun(dir, input.Plan, res.Digest); err == nil || errors.Is(err, ErrNoResults) || strings.Contains(err.Error(), dir) {
		t.Errorf("a damaged file: %v", err)
	}
}

func TestOldRunFilesAreSwept(t *testing.T) {
	dir := runDir(t)
	put := func(name string, old time.Duration) {
		path := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(path, []byte("{}"), 0o600)); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-old)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	sweep := map[string]func(){
		"a run":  func() { mustRun(t, []Reviewer{&fake{name: "a", review: good}}, input, Options{RunDir: dir}).Discard() },
		"a read": func() { _, _ = ReadRun(dir, input.Plan, "sha256:"+strings.Repeat("a", 64)) },
	}
	for name, do := range sweep {
		put("old.json", 25*time.Hour)
		put(".run-1.tmp", 25*time.Hour)
		put("young.json", 23*time.Hour)
		if do(); len(files(t, dir)) != 1 || files(t, dir)[0] != "young.json" {
			t.Errorf("%s left %q", name, files(t, dir))
		}
	}
	// The run of a day ago can not be read any more.
	digest := "sha256:" + strings.Repeat("b", 64)
	put(strings.Repeat("b", 64)+".json", 25*time.Hour)
	if _, err := ReadRun(dir, input.Plan, digest); !errors.Is(err, ErrNoResults) {
		t.Errorf("an old run: %v", err)
	}
}

func TestRunWithoutAFileGoesOn(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	res := mustRun(t, []Reviewer{&fake{name: "a", review: good}}, input, Options{RunDir: filepath.Join(blocked, "plan-reviews")})
	if !res.Succeeded() || res.Warning == "" || strings.Contains(res.Warning, "/") {
		t.Errorf("%+v", res)
	}
	res.Discard()
	if res := mustRun(t, []Reviewer{&fake{name: "a", review: good}}, input, Options{RunDir: runDir(t)}); res.Warning != "" {
		t.Errorf("a warning without a cause: %q", res.Warning)
	}
}

// Reviewers that finish at once and a reader meet at one file.
func TestRunFileIsAlwaysWhole(t *testing.T) {
	dir := runDir(t)
	var reviewers []Reviewer
	for range 20 {
		reviewers = append(reviewers, &fake{name: "a", review: good})
	}
	opts := confirmed(t, reviewers, input, Options{RunDir: dir})
	done := make(chan Result)
	go func() {
		res, _ := Run(t.Context(), reviewers, input, opts)
		done <- res
	}()
	for {
		select {
		case res := <-done:
			if got := mustRead(t, dir, input.Plan, res.Digest); len(got.Reviews) != 20 || res.Warning != "" {
				t.Errorf("%d reviews, warning %q", len(got.Reviews), res.Warning)
			}
			return
		default:
			if _, err := ReadRun(dir, input.Plan, opts.Expect); err != nil && !errors.Is(err, ErrNoResults) {
				t.Fatal(err)
			}
		}
	}
}

// What a CLI says of its login while the run is being ended is no reason.
func TestCancelDuringTheCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	r := &fake{name: "a", review: good, check: func() Availability {
		cancel()
		return Availability{State: StateNoLogin, Reason: "not signed in"}
	}}
	res, err := Run(ctx, []Reviewer{r}, input, confirmed(t, []Reviewer{r}, input, Options{}))
	if err != nil || !strings.Contains(res.Reviews[0].Reason, "cancelled") || len(r.calls()) != 0 {
		t.Errorf("%+v, %v", res.Reviews, err)
	}
}
