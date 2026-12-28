// Package planreview asks other AI models to judge a plan. It holds the
// prompt, the format of the answer, the masking of what leaves the machine,
// and Run, which asks several reviewers at the same time. Each reviewer (an
// installed CLI or a provider's API) is an adapter behind Reviewer, listed in
// All.
package planreview

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

// DefaultTimeout is how long a reviewer may take that has no limit of its own
// (TimeLimit), when Options does not say.
const DefaultTimeout = 5 * time.Minute

const (
	// stopGrace is how long Run waits, after the timeout, for a reviewer to
	// end what it started, such as a child process. Then it goes on without it.
	stopGrace = 10 * time.Second
	// cancelled is the reason of a review that the end of the command cut short.
	cancelled = "the review was cancelled"
	// maxReason caps the reason of a Review, in bytes.
	maxReason = 1000
)

// States of an Availability.
const (
	StateReady        = "ready"
	StateNotInstalled = "not_installed"
	StateNoKey        = "no_key"
	StateNoLogin      = "no_login" // installed, but not signed in
	// StateNotConfined is a CLI that could read files outside the folder it
	// starts in. Options.Unconfined has it asked all the same.
	StateNotConfined = "not_confined"
)

// Statuses of a Review.
const (
	StatusOK            = "ok"
	StatusFailed        = "failed"
	StatusTimeout       = "timeout"
	StatusRefused       = "refused"
	StatusInvalidAnswer = "invalid_answer"
)

// The errors an adapter returns for what Run or the user can act on. An
// adapter wraps one with the details, which Run keeps in the reason:
//
//	fmt.Errorf("%w: run `codex login`", ErrUnauthorized)
//
// The text never holds a key, a token, the prompt or a response body.
var (
	ErrRefused       = errors.New("the model refused to review the plan")
	ErrUnauthorized  = errors.New("the login or the API key was not accepted")
	ErrRateLimited   = errors.New("the provider's rate limit is reached")
	ErrTooLarge      = errors.New("the plan is too large for the model")
	ErrInvalidAnswer = errors.New("the answer does not have the asked format")
)

// Reviewer is one way to have a plan reviewed. Its methods can be called from
// several goroutines at once.
type Reviewer interface {
	// Name is what the user types: one of the Name constants.
	Name() string
	// Company is who receives the plan: one of the Company constants.
	Company() string
	// Model is the model that Review uses for a Request without one: the one
	// the user named, else the configured one, else the adapter's default.
	Model() string
	// Check reports whether the reviewer can be used, without contacting anyone.
	Check(ctx context.Context) Availability
	// Review sends the prompt once and returns the answer, read with
	// ParseAnswer. It neither retries nor changes or cuts the prompt, and
	// returns soon after ctx is done, with every process it started ended.
	Review(ctx context.Context, req Request) (Answer, error)
}

// Availability says whether a reviewer can be used on this machine.
type Availability struct {
	State string `json:"state"`
	// Reason says in a few words why the reviewer is not ready.
	Reason string `json:"reason,omitempty"`
	// Fix is the command that makes it ready, when there is one; for
	// StateNotConfined it is a text that says what the user can do.
	Fix string `json:"fix,omitempty"`
	// Notice is something to tell the user before the first use.
	Notice string `json:"notice,omitempty"`
}

// Ready reports whether the reviewer can be used.
func (a Availability) Ready() bool { return a.State == StateReady }

// HowToFix is Fix as a part of a sentence, "" without one.
func (a Availability) HowToFix() string {
	if a.Fix == "" || a.State == StateNotConfined {
		return a.Fix
	}
	return "run `" + a.Fix + "`"
}

// why says in one line why the reviewer can not be used, and what makes it
// ready.
func (a Availability) why() string {
	text := cmp.Or(a.Reason, "the reviewer is not ready ("+a.State+")")
	if fix := a.HowToFix(); fix != "" {
		text += "; " + fix
	}
	return text
}

// Request is what one reviewer is asked.
type Request struct {
	// Prompt is the whole masked text, the same for every reviewer.
	Prompt string
	// Dir is the folder that a reviewer which can read files starts in: the
	// repository's when the user allowed it for this run, else an empty one
	// that Run makes and removes. For an API reviewer it means nothing.
	Dir string
	// Unconfined is Options.Unconfined.
	Unconfined bool
	// Model is the model to ask. Run always sets it, to Reviewer.Model, which
	// is what the digest binds; empty means the same one.
	Model string
	// Provider is who gets the text in place of the reviewer's company, as the
	// user confirmed it; empty for the company itself. A reviewer that finds
	// another one when it starts sends nothing.
	Provider string
	// Schema is the JSON Schema of the answer.
	Schema []byte
}

// Input is the plan to review.
type Input struct {
	// Plan is the plan's id.
	Plan string
	// Updated is the plan's `updated` time (RFC 3339) when it was read.
	Updated string
	// Content is the plan's text.
	Content string
	// Focus is what the user wants looked at most; it may be empty.
	Focus string
	// Dir is the repository's folder, set only when the user allowed CLI
	// reviewers to read it in this run. Empty, they get the text alone. The
	// prompt says which of the two it is, and never names the folder.
	Dir string
}

// Options sets how Run works.
type Options struct {
	// Timeout is the time each reviewer has, a second try included; zero means
	// each reviewer's own (TimeLimit).
	Timeout time.Duration
	// Unconfined asks a reviewer whose Check says StateNotConfined all the
	// same: the user chose that for this run. Its Review has a Warning then.
	Unconfined bool
	// RedactPatterns are the user's redactPatterns.
	RedactPatterns []string
	// Expect is the digest of the DryRun that the user agreed to. When the
	// plan, the text, a reviewer, its model, who gets the text, the folder of
	// the repository or Unconfined is another one, Run contacts nobody and returns ErrChanged; without a
	// digest it does the same and returns ErrNoDryRun.
	Expect string
	// Cost returns what the tokens of a review cost in US dollars, and false
	// for a model whose price it does not know. It may be nil.
	Cost func(model string, usage Usage) (usd float64, ok bool)
	// RunDir is the folder where Run keeps the reviews that are in, for
	// ReadRun, until Result.Discard; empty means that it keeps none.
	RunDir string
}

// Result is the `result` object that `plan review` prints.
type Result struct {
	Plan string `json:"plan"`
	// Updated is the `updated` time of the plan that was reviewed.
	Updated string `json:"updated"`
	// Digest names what was sent and to whom, as Preview.Digest does.
	Digest string `json:"digest"`
	// Masked names the masking rules that fired; never nil.
	Masked []string `json:"masked"`
	// Repository says whether the CLI reviewers could read the repository.
	Repository bool `json:"repository"`
	// Unconfined is Options.Unconfined.
	Unconfined bool `json:"unconfined"`
	// Reviews has one entry for each reviewer, in the order asked for.
	Reviews []Review `json:"reviews"`
	// Warning says that the reviews could not be kept in Options.RunDir.
	Warning string `json:"warning,omitempty"`

	file *runFile
}

// Succeeded reports whether at least one reviewer gave a review.
func (r Result) Succeeded() bool {
	for _, review := range r.Reviews {
		if review.Status == StatusOK {
			return true
		}
	}
	return false
}

// Review is the outcome of one reviewer.
type Review struct {
	Reviewer string `json:"reviewer"`
	Model    string `json:"model,omitempty"`
	Status   string `json:"status"`
	// Reason says why there is no review, for a status other than ok.
	Reason string `json:"reason,omitempty"`
	// Warning says what the reviewer could reach that it should not, whatever
	// came of the review.
	Warning    string `json:"warning,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	// Usage is the sum of both tries; left out when no tokens were reported.
	Usage Usage `json:"usage,omitzero"`
	// CostUSD is the estimated price of Usage in US dollars; left out when
	// the model's price is not known (Options.Cost).
	CostUSD float64 `json:"cost_usd,omitzero"`
	Verdict string  `json:"verdict,omitempty"`
	Summary string  `json:"summary,omitempty"`
	// Findings and Questions are never nil when the status is ok, and nil,
	// which leaves them out, otherwise.
	Findings  []Finding `json:"findings,omitzero"`
	Questions []string  `json:"questions,omitzero"`
	// Answer is the raw text of an invalid answer.
	Answer string `json:"answer,omitempty"`
}

// Run sends the plan to all reviewers at the same time and waits for them.
// What goes wrong with one of them is in its Review and touches no other: a
// reviewer whose Check says it is not ready is not contacted, and its Review
// says why. The error is for what stops the run before anyone is contacted,
// such as an invalid masking pattern, or a digest that is missing or is not
// the one of this send.
func Run(ctx context.Context, reviewers []Reviewer, in Input, opts Options) (Result, error) {
	if len(reviewers) == 0 {
		return Result{}, errors.New("no reviewer was chosen")
	}
	prompt, err := BuildPrompt(in, opts.RedactPatterns)
	if err != nil {
		return Result{}, err
	}
	if opts.Expect == "" {
		return Result{}, ErrNoDryRun
	}
	bound, reqs := bind(ctx, prompt, reviewers, in, opts)
	if opts.Expect != bound.Digest {
		return Result{}, ErrChanged
	}
	res := Result{Plan: in.Plan, Updated: in.Updated, Digest: bound.Digest, Masked: bound.Masked, Repository: bound.Repository, Unconfined: bound.Unconfined, Reviews: make([]Review, len(reviewers))}
	res.file = startRunFile(opts.RunDir, res, reviewers, opts.Timeout)
	var (
		wg      sync.WaitGroup
		pricing sync.Mutex // Cost need not be safe for concurrent use
	)
	for i, r := range reviewers {
		wg.Go(func() {
			out := review(ctx, r, reqs[i], TimeLimit(r.Name(), opts.Timeout))
			out.mask(bound.Prompt)
			if opts.Cost != nil && out.Usage != (Usage{}) {
				pricing.Lock()
				if usd, ok := opts.Cost(out.Model, out.Usage); ok {
					out.CostUSD = usd
				}
				pricing.Unlock()
			}
			res.Reviews[i] = out
			res.file.set(i, out)
		})
	}
	wg.Wait()
	res.Warning = res.file.warning()
	return res, nil
}

// mask masks what the reviewer wrote, as the prompt was masked. A reviewer
// that reads files can quote a secret or a private span, and its answer is
// printed and may be saved in the plan. The folder of the repository is taken
// out too. The reason is cut last: half a secret or half a path would not be
// recognised.
func (r *Review) mask(p Prompt) {
	text := func(s *string) { *s = p.hideFolders(p.maskAnswer(*s)) }
	for _, s := range []*string{&r.Reason, &r.Summary} {
		text(s)
	}
	if len(r.Reason) > maxReason {
		r.Reason = strings.ToValidUTF8(r.Reason[:maxReason], "") + "…"
	}
	if r.Answer != "" {
		r.Answer = p.hideFolders(p.maskAnswerText(r.Answer))
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		for _, s := range []*string{&f.Section, &f.Title, &f.Problem, &f.Evidence, &f.Suggestion} {
			text(s)
		}
	}
	for i := range r.Questions {
		text(&r.Questions[i])
	}
}

// review asks one reviewer, and once more after an invalid answer.
func review(ctx context.Context, r Reviewer, req Request, timeout time.Duration) Review {
	available, err := check(ctx, r)
	if errors.Is(ctx.Err(), context.Canceled) {
		// A check that was cut short says something wrong of the login.
		return Review{Reviewer: r.Name(), Model: req.Model, Status: StatusFailed, Reason: cancelled}
	}
	if err != nil || !available.Ready() && !(req.Unconfined && available.State == StateNotConfined) {
		out := Review{Reviewer: r.Name(), Model: req.Model, Status: StatusFailed, Reason: available.why()}
		if err != nil {
			out.Reason = reasonText(err)
		}
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	answer, err := ask(ctx, r, req)
	if errors.Is(err, ErrInvalidAnswer) && ctx.Err() == nil {
		first := answer
		answer, err = ask(ctx, r, req)
		answer.Usage.add(first.Usage)
		answer.Warning = cmp.Or(answer.Warning, first.Warning)
	}
	out := Review{
		Reviewer:   r.Name(),
		Model:      cmp.Or(answer.Model, req.Model),
		Status:     StatusOK,
		Warning:    answer.Warning,
		DurationMS: time.Since(start).Milliseconds(),
		Usage:      answer.Usage,
	}
	if err != nil {
		out.Status, out.Reason = outcome(ctx, err, len(req.Prompt), timeout)
		var invalid *InvalidAnswerError
		if out.Status == StatusInvalidAnswer && errors.As(err, &invalid) {
			out.Answer = invalid.Text
		}
		return out
	}
	out.Verdict, out.Summary = answer.Verdict, answer.Summary
	out.Findings = append([]Finding{}, answer.Findings...)
	out.Questions = append([]string{}, answer.Questions...)
	return out
}

// check is r.Check, with a panic turned into an error.
func check(ctx context.Context, r Reviewer) (a Availability, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = panicError(p)
		}
	}()
	return r.Check(ctx), nil
}

// ask calls the reviewer once. A panic becomes an error, and a reviewer that
// does not return after ctx is done is left behind. A reviewer that could read
// files starts in an empty folder of its own unless req names one.
func ask(ctx context.Context, r Reviewer, req Request) (Answer, error) {
	if req.Dir == "" && Kind(r.Name()) != KindAPI {
		empty, err := os.MkdirTemp("", "clued-review-") // mode 0700
		if err != nil {
			return Answer{}, errors.New("no temporary folder could be made")
		}
		defer os.RemoveAll(empty)
		req.Dir = empty
	}
	type reply struct {
		answer Answer
		err    error
	}
	done := make(chan reply, 1)
	go func() {
		var got reply
		defer func() {
			if p := recover(); p != nil {
				got = reply{err: panicError(p)}
			}
			done <- got
		}()
		got.answer, got.err = r.Review(ctx, req)
	}()
	select {
	case got := <-done:
		return got.answer, got.err
	case <-ctx.Done():
	}
	select {
	case got := <-done:
		return got.answer, got.err
	case <-time.After(stopGrace):
		return Answer{}, ctx.Err()
	}
}

// panicError describes a panic without its value, which could hold the prompt
// or a key. A runtime error holds only types and numbers.
func panicError(p any) error {
	if err, ok := p.(runtime.Error); ok {
		return fmt.Errorf("internal error: %w", err)
	}
	return fmt.Errorf("internal error: panic with a %T", p)
}

// outcome is the status and the reason for an error of a reviewer.
func outcome(ctx context.Context, err error, promptBytes int, timeout time.Duration) (status, reason string) {
	switch {
	case errors.Is(err, ErrRefused):
		return StatusRefused, reasonText(err)
	case errors.Is(err, ErrTooLarge):
		return StatusFailed, fmt.Sprintf("%s (the text sent has %d bytes)", reasonText(err), promptBytes)
	case errors.Is(err, ErrUnauthorized), errors.Is(err, ErrRateLimited):
		return StatusFailed, reasonText(err)
	case errors.Is(ctx.Err(), context.Canceled):
		return StatusFailed, cancelled
	case ctx.Err() != nil:
		return StatusTimeout, fmt.Sprintf("no answer within %s", timeout)
	case errors.Is(err, ErrInvalidAnswer):
		return StatusInvalidAnswer, reasonText(err)
	}
	return StatusFailed, reasonText(err)
}

// reasonText is the text of err, masked in case a tool's own message holds a
// credential. Review.mask masks it further and then cuts it.
func reasonText(err error) string {
	text, _ := maskBuiltin(strings.TrimSpace(err.Error()))
	return text
}
