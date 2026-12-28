package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/planreview"
)

// reviewFiles are the paths of the files that runs left in the data folder.
func (e *reviewEnv) reviewFiles(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(filepath.Dir(e.config), "plan-reviews", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestPlanReviewRemovesItsFile(t *testing.T) {
	e := newReviewEnv(t)
	codex := &fakeReviewer{name: planreview.NameCodex}
	all := []*fakeReviewer{codex}
	folder := filepath.Join(filepath.Dir(e.config), "plan-reviews")
	seen := digestOf(t, e.run(t, "", all, "review", e.plan, "--reviewer", "codex", "--dry-run"))
	if _, err := os.Stat(folder); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the dry run made the folder (%v)", err)
	}
	r := e.run(t, "", all, "review", e.plan, "--reviewer", "codex", "--expect", seen)
	if r.code != 0 || result(t, r)["warning"] != nil || len(e.reviewFiles(t)) != 0 {
		t.Errorf("%+v, files %q", r, e.reviewFiles(t))
	}
	if _, err := os.Stat(folder); err != nil {
		t.Errorf("the run kept nothing: %v", err)
	}
	r = e.run(t, "", nil, "review", e.plan, "--results", seen)
	if r.code != 4 || r.stdout != "" || !strings.Contains(r.stderr, `"NotFound"`) {
		t.Errorf("results of a run that was printed: %+v", r)
	}
}

func TestPlanReviewResultsRefusals(t *testing.T) {
	e := newReviewEnv(t)
	digest := "sha256:" + strings.Repeat("a", 64)
	for flag, args := range map[string][]string{
		"--reviewer":   {"--reviewer", "codex"},
		"--focus":      {"--focus", "f"},
		"--timeout":    {"--timeout", "1m"},
		"--repository": {"--repository"},
		"--unconfined": {"--unconfined"},
		"--dry-run":    {"--dry-run"},
		"--expect":     {"--expect", digest},
	} {
		r := e.run(t, "", nil, append([]string{"review", e.plan, "--results", digest}, args...)...)
		if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "--results") || !strings.Contains(r.stderr, flag) {
			t.Errorf("%s: %+v", flag, r)
		}
	}
	for _, bad := range []string{"", "../../config", "sha256:../../config", strings.ToUpper(digest), digest + "/x"} {
		r := e.run(t, "", nil, "review", e.plan, "--results", bad)
		if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "sha256: and 64") || bad != "" && strings.Contains(r.stderr, bad) {
			t.Errorf("%q: %+v", bad, r)
		}
	}
	if r := e.run(t, "", nil, "review", e.plan, "--results", digest); r.code != 4 || !strings.Contains(r.stderr, `"NotFound"`) {
		t.Errorf("no run: %+v", r)
	}
}

// stuckReviewer answers never, and ends with its context.
type stuckReviewer struct{ *fakeReviewer }

func (stuckReviewer) Review(ctx context.Context, _ planreview.Request) (planreview.Answer, error) {
	<-ctx.Done()
	return planreview.Answer{}, ctx.Err()
}

// The plan, the digest and the home of TestPlanReviewChild, whose TestMain sets a home of
// its own.
const (
	reviewChildEnv    = "TEST_PLAN_REVIEW_CHILD"
	reviewChildDigest = "TEST_PLAN_REVIEW_DIGEST"
	reviewChildHome   = "TEST_PLAN_REVIEW_HOME"
)

// TestPlanReviewChild is no test of its own: the test below runs it as the
// command that is ended from outside. No reviewer of it contacts anyone.
func TestPlanReviewChild(t *testing.T) {
	plan := os.Getenv(reviewChildEnv)
	if plan == "" {
		t.Skip("run by TestPlanReviewEndedFromOutside")
	}
	t.Setenv("HOME", os.Getenv(reviewChildHome))
	app := New()
	app.reviewers = func(planreview.Settings) []planreview.Reviewer {
		return []planreview.Reviewer{&fakeReviewer{name: planreview.NameCodex}, stuckReviewer{&fakeReviewer{name: planreview.NameGemini}}}
	}
	args := []string{"plan", "review", plan, "--reviewer", "gemini", "--reviewer", "codex", "--timeout", "1m", "--expect", os.Getenv(reviewChildDigest)}
	os.Exit(app.Run(args))
}

func TestPlanReviewEndedFromOutside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no signals to send")
	}
	for name, sig := range map[string]syscall.Signal{"SIGINT": syscall.SIGINT, "SIGTERM": syscall.SIGTERM, "SIGHUP": syscall.SIGHUP, "SIGKILL": syscall.SIGKILL} {
		t.Run(name, func(t *testing.T) {
			e := newReviewEnv(t)
			e.writeConfig(t, `{"planReview": {"keys": {"gemini": "`+fakeAPIKey+`"}}}`)
			dry := e.run(t, "", []*fakeReviewer{{name: planreview.NameGemini}, {name: planreview.NameCodex}},
				"review", e.plan, "--reviewer", "gemini", "--reviewer", "codex", "--dry-run")
			digest := digestOf(t, dry)
			cmd := osexec.Command(os.Args[0], "-test.run=^TestPlanReviewChild$")
			cmd.Env = append(os.Environ(), reviewChildEnv+"="+e.plan, reviewChildDigest+"="+digest, reviewChildHome+"="+os.Getenv("HOME"))
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			read := func() run { return e.run(t, "", nil, "review", e.plan, "--results", digest) }

			var going run
			for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if going = read(); going.code == 0 && len(reviewsOf(t, going)) == 1 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("no review in the file: %+v", going)
				}
			}
			if got := result(t, going); got["ended"] != false || fmt.Sprint(got["unfinished"]) != "[map[reviewer:gemini status:running]]" || got["plan"] != e.plan {
				t.Errorf("while it goes on: %v", got)
			}
			raw := readFile(t, e.reviewFiles(t)[0])
			for _, never := range []string{fakeAPIKey, fakeCredential, "customer-4711", "You review the design"} {
				if strings.Contains(raw, never) {
					t.Errorf("the file holds %q", never)
				}
			}

			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			err := cmd.Wait()
			var exit *osexec.ExitError
			if killed := errors.As(err, &exit) && !exit.Exited(); killed != (sig == syscall.SIGKILL) {
				t.Errorf("the command ended with %v", err)
			}
			if sig == syscall.SIGKILL {
				// Nobody wrote the end: the limit of 1 minute has to pass.
				if got := result(t, read()); got["ended"] != false {
					t.Errorf("before the limit: %v", got)
				}
				path := e.reviewFiles(t)[0]
				started, _, _ := strings.Cut(strings.SplitN(raw, `"started":"`, 2)[1], `"`)
				if err := os.WriteFile(path, []byte(strings.Replace(raw, started, "2026-01-02T03:04:05Z", 1)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := read()
			got := result(t, r)
			if r.code != 0 || got["ended"] != true {
				t.Fatalf("after the end: %+v", r)
			}
			reviews := reviewsOf(t, r)
			if sig == syscall.SIGKILL {
				if len(reviews) != 1 || fmt.Sprint(got["unfinished"]) != "[map[reviewer:gemini status:stopped]]" {
					t.Errorf("after SIGKILL: %v", got)
				}
			} else if len(reviews) != 2 || reviews[0]["reviewer"] != "gemini" || reviews[0]["reason"] != "the review was cancelled" ||
				reviews[1]["status"] != "ok" || fmt.Sprint(got["unfinished"]) != "[]" {
				t.Errorf("after a signal: %v", got)
			}
			if again := read(); again.code != 4 || len(e.reviewFiles(t)) != 0 {
				t.Errorf("a second read: %+v", again)
			}
		})
	}
}

// A run that has ended without a review reads as it would have ended.
func TestPlanReviewResultsWithoutAReview(t *testing.T) {
	e := newReviewEnv(t)
	digest := "sha256:" + strings.Repeat("a", 64)
	path := filepath.Join(filepath.Dir(e.config), "plan-reviews", strings.Repeat("a", 64)+".json")
	put := func(started time.Time) {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(`{"plan":"`+e.plan+`","digest":"`+digest+`","masked":[],"started":"`+
			started.Format(time.RFC3339)+`","reviewers":[{"reviewer":"codex","timeout_ms":300000}]}`), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	put(time.Now())
	if r := e.run(t, "", nil, "review", e.plan, "--results", digest); r.code != 0 || !envelopeOK(t, r.stdout) || r.stderr != "" {
		t.Errorf("going: %+v", r)
	}
	put(time.Now().Add(-time.Hour))
	if r := e.run(t, "", nil, "review", e.plan, "--results", digest); r.code != 1 || envelopeOK(t, r.stdout) || !strings.Contains(r.stderr, `"NoReview"`) {
		t.Errorf("ended: %+v", r)
	}
	put(time.Now())
	if r := e.run(t, "", nil, "review", "0099-zzz", "--results", digest); r.code != 4 || !strings.Contains(r.stderr, "another plan") || r.stdout != "" {
		t.Errorf("another plan: %+v", r)
	}
	// The plan's id in its other forms, as every command takes it.
	if r := e.run(t, "", nil, "review", strings.TrimPrefix(e.plan, "0"), "--results", digest); r.code != 0 {
		t.Errorf("a short id: %+v", r)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("no space left") }

// A result that did not reach the caller stays readable.
func TestPlanReviewKeepsTheFileOfAResultThatWasNotPrinted(t *testing.T) {
	e := newReviewEnv(t)
	app := New()
	app.Stdout, app.Stderr = brokenWriter{}, brokenWriter{}
	app.reviewers = func(planreview.Settings) []planreview.Reviewer {
		return []planreview.Reviewer{&fakeReviewer{name: planreview.NameCodex}}
	}
	seen := digestOf(t, e.run(t, "", []*fakeReviewer{{name: planreview.NameCodex}}, "review", e.plan, "--reviewer", "codex", "--dry-run"))
	app.Run([]string{"plan", "review", e.plan, "--reviewer", "codex", "--expect", seen})
	if found := e.reviewFiles(t); len(found) != 1 {
		t.Errorf("files %q, want the one of the run", found)
	}
}
