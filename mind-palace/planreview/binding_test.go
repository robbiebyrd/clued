package planreview

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// confirmed is opts with the digest of a dry run, as the user confirms it.
func confirmed(t *testing.T, reviewers []Reviewer, in Input, opts Options) Options {
	t.Helper()
	preview, err := DryRun(t.Context(), reviewers, in, opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.Expect = preview.Digest
	return opts
}

// company is a reviewer whose text goes to another company.
type company struct {
	Reviewer
	name string
}

func (c company) Company() string { return c.name }

func TestRunSendsOnlyWhatWasConfirmed(t *testing.T) {
	a, b := &fake{name: "a", model: "m-1", review: good}, &fake{name: "b", model: "m-2", review: good}
	var started atomic.Bool
	for _, f := range []*fake{a, b} {
		f.check = func() Availability {
			started.Store(true)
			return Availability{State: StateReady}
		}
	}
	calls := func() int { return len(a.calls()) + len(b.calls()) }
	seen := confirmed(t, []Reviewer{a, b}, input, Options{})
	unconfined := seen
	unconfined.Unconfined = true
	pattern := seen
	pattern.RedactPatterns = []string{"Do it"}
	plan, focus, alone := input, input, input
	plan.Content += "More.\n"
	focus.Focus = "errors"
	alone.Dir = ""
	for name, tc := range map[string]struct {
		reviewers []Reviewer
		in        Input
		opts      Options
	}{
		"another reviewer":   {[]Reviewer{a, &fake{name: "c", model: "m-2", review: good}}, input, seen},
		"one more":           {[]Reviewer{a, b, withModel{b, "m-3"}}, input, seen},
		"one less":           {[]Reviewer{a}, input, seen},
		"another model":      {[]Reviewer{a, withModel{b, "m-3"}}, input, seen},
		"exchanged models":   {[]Reviewer{withModel{a, "m-2"}, withModel{b, "m-1"}}, input, seen},
		"another company":    {[]Reviewer{a, company{b, "Elsewhere"}}, input, seen},
		"unconfined":         {[]Reviewer{a, b}, input, unconfined},
		"another repository": {[]Reviewer{a, b}, alone, seen},
		"another plan":       {[]Reviewer{a, b}, plan, seen},
		"another focus":      {[]Reviewer{a, b}, focus, seen},
		"another pattern":    {[]Reviewer{a, b}, input, pattern},
	} {
		if _, err := Run(t.Context(), tc.reviewers, tc.in, tc.opts); !errors.Is(err, ErrChanged) || started.Load() || calls() != 0 {
			t.Errorf("%s: err = %v, checked %v, %d calls", name, err, started.Load(), calls())
		}
	}
	// The other way round: a digest with the flag is none for a send without it.
	opts := confirmed(t, []Reviewer{a, b}, input, Options{Unconfined: true})
	opts.Unconfined = false
	if _, err := Run(t.Context(), []Reviewer{a, b}, input, opts); !errors.Is(err, ErrChanged) || started.Load() || calls() != 0 {
		t.Errorf("unconfined taken away: err = %v, checked %v, %d calls", err, started.Load(), calls())
	}

	_, err := Run(t.Context(), []Reviewer{a, b}, input, Options{})
	if !errors.Is(err, ErrNoDryRun) || started.Load() || calls() != 0 {
		t.Errorf("without a digest: err = %v, checked %v, %d calls", err, started.Load(), calls())
	}

	res, err := Run(t.Context(), []Reviewer{b, a, withModel{b, "m-2"}}, input, seen)
	if err != nil || res.Digest != seen.Expect || !res.Succeeded() || len(res.Reviews) != 3 {
		t.Errorf("another order and one of them twice: %v, %+v", err, res)
	}
	// Each is asked for the model that was bound.
	for f, model := range map[*fake]string{a: "m-1", b: "m-2"} {
		for _, req := range f.calls() {
			if req.Model != model {
				t.Errorf("%s was asked for %q, want %q", f.name, req.Model, model)
			}
		}
	}
}

func TestDigestIsStable(t *testing.T) {
	a := &fake{name: "a", review: good}
	digest := func(in Input) string { return confirmed(t, []Reviewer{a}, in, Options{}).Expect }
	same := digest(input)
	if !IsDigest(same) {
		t.Errorf("%q has not the form of a digest", same)
	}
	// The time of the last change does not count: the text does.
	later := input
	later.Updated = "2027-01-01T00:00:00Z"
	if digest(input) != same || digest(later) != same {
		t.Error("the same plan and text, or the time, changed the digest")
	}
}

// No two different sends have the same input to the hash.
func TestDigestPartsAreUnambiguous(t *testing.T) {
	seen := map[string][]string{}
	for _, texts := range [][]string{{}, {""}, {"", ""}, {"ab"}, {"a", "b"}, {"b", "a"}, {"a", "", "b"}, {"1:a", "b"}, {"1:a1:b"}, {"a1:b"}} {
		joined := joinParts(texts...)
		if other, ok := seen[joined]; ok {
			t.Errorf("%q and %q are both %q", other, texts, joined)
		}
		seen[joined] = texts
	}
	if got := joinParts("ab", "", "é"); got != "2:ab0:2:é" {
		t.Errorf("got %q", got)
	}
}

// A dry run and a send can be of two versions of clued, so the form of the
// digest does not change without another digestVersion.
func TestDigestInput(t *testing.T) {
	b := Recipient{Reviewer: "b", Company: "Fake"}
	got := digestInput("0001-abc", []Recipient{b, {Reviewer: "a", Company: "Fake"}, b}, []destination{{}, {provider: "Cloud", address: "http://g/", gateway: "g"}, {}}, []Request{
		{Prompt: "text", Model: "m"},
		{Prompt: "text", Model: "m", Dir: "/repo", Unconfined: true, Provider: "Cloud"},
		{Prompt: "text", Model: "m"},
	})
	if want := "20:clued plan review v4" + "8:0001-abc" + "49:1:a4:Fake5:Cloud9:http://g/1:m5:/repo4:true4:text" + "31:1:b4:Fake0:0:1:m0:5:false4:text"; got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestDryRunNamesTheRecipients(t *testing.T) {
	a, b := &fake{name: "a", model: "m-1", review: good}, &fake{name: "b", model: "m-2", review: good}
	p, err := DryRun(t.Context(), []Reviewer{b, withModel{a, "m-3"}, a, b}, input, Options{Unconfined: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []Recipient{{Reviewer: "a", Company: "Fake", Model: "m-1"}, {Reviewer: "a", Company: "Fake", Model: "m-3"}, {Reviewer: "b", Company: "Fake", Model: "m-2"}}
	if !slices.Equal(p.Recipients, want) || !p.Repository || !p.Unconfined || !IsDigest(p.Digest) {
		t.Errorf("got %+v, want the recipients %+v", p, want)
	}
	p, err = DryRun(t.Context(), nil, input, Options{})
	if err != nil || p.Digest != "" || p.Recipients == nil || len(p.Recipients) != 0 || !strings.Contains(p.Text, "Do it.") {
		t.Errorf("without a reviewer: %v, %+v", err, p)
	}
	if len(a.calls())+len(b.calls()) != 0 {
		t.Error("a dry run contacted a reviewer")
	}
}

// The model that is bound is the one of the spec, else the configured one,
// else the adapter's default, for every reviewer of this build.
func TestModelOfEveryReviewer(t *testing.T) {
	defaults := map[string]string{
		NameCodex: codexDefaultModel, NameClaude: claudeDefaultModel, NameAntigravity: antigravityDefaultModel,
		NameOpenAI: openAIModel, NameGemini: geminiModel, NameAnthropic: anthropicModel,
	}
	for _, r := range All(Settings{}) {
		name := r.Name()
		if r.Model() == "" || r.Model() != defaults[name] {
			t.Errorf("%s: the default model is %q, want %q", name, r.Model(), defaults[name])
		}
		all := All(Settings{Models: map[string]string{name: "configured"}})
		for spec, want := range map[string]string{name: "configured", name + ":named": "named"} {
			if found, err := Find(all, spec); err != nil || found.Model() != want {
				t.Errorf("%s: %v, want the model %q", spec, err, want)
			}
		}
	}
}
