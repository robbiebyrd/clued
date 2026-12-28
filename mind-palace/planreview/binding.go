package planreview

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// digestVersion starts what a digest is taken of. The first digests were of
// the text alone and had no version, so none of them fits any more.
const digestVersion = "clued plan review v2"

// ErrNoDryRun is the error of Run without Options.Expect.
var ErrNoDryRun = errors.New("a plan is sent only as a dry run showed it, so nothing was sent; " +
	"run the same command with --dry-run first, then pass the `digest` it prints in --expect")

// ErrChanged is the error of Run when what it would send, or to whom, is not
// what Options.Expect names.
var ErrChanged = errors.New("the plan changed since the dry run, or the focus, a masking pattern, the reviewers or their models, " +
	"--repository, --unconfined or clued itself did, so nothing was sent; " +
	"do the dry run again with the flags of the send and confirm what it shows")

// Recipient is who gets the text: a reviewer, its company and the model that
// it is asked for.
type Recipient struct {
	Reviewer string `json:"reviewer"`
	Company  string `json:"company"`
	Model    string `json:"model"`
}

// Preview is what a dry run shows: the text, and what its digest binds a send
// to.
type Preview struct {
	Prompt
	// Digest is for Options.Expect. Without a reviewer there is none: nothing
	// could be confirmed with it.
	Digest string `json:"digest,omitempty"`
	// Recipients are the different ones, sorted; never nil.
	Recipients []Recipient `json:"recipients"`
	// Repository says whether the CLI reviewers could read the repository.
	Repository bool `json:"repository"`
	// Unconfined is Options.Unconfined.
	Unconfined bool `json:"unconfined"`
}

// DryRun returns what Run would send with the same arguments, and to whom. It
// contacts nobody and checks no reviewer. There may be no reviewers.
func DryRun(reviewers []Reviewer, in Input, opts Options) (Preview, error) {
	preview, _, err := prepare(reviewers, in, opts)
	return preview, err
}

// prepare makes the request of each reviewer. The digest is taken of the
// requests themselves, so that what is confirmed is what is sent.
func prepare(reviewers []Reviewer, in Input, opts Options) (Preview, []Request, error) {
	prompt, err := BuildPrompt(in, opts.RedactPatterns)
	if err != nil {
		return Preview{}, nil, err
	}
	p := Preview{Prompt: prompt, Recipients: []Recipient{}, Repository: in.Dir != "", Unconfined: opts.Unconfined}
	reqs := make([]Request, len(reviewers))
	for i, r := range reviewers {
		reqs[i] = Request{Prompt: prompt.Text, Dir: in.Dir, Unconfined: opts.Unconfined, Model: r.Model(), Schema: Schema()}
		p.Recipients = append(p.Recipients, Recipient{Reviewer: r.Name(), Company: r.Company(), Model: reqs[i].Model})
	}
	slices.SortFunc(p.Recipients, func(a, b Recipient) int {
		return cmp.Or(cmp.Compare(a.Reviewer, b.Reviewer), cmp.Compare(a.Company, b.Company), cmp.Compare(a.Model, b.Model))
	})
	p.Recipients = slices.Compact(p.Recipients)
	if len(reviewers) > 0 {
		p.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(digestInput(reviewers, reqs))))
	}
	return p, reqs, nil
}

// digestInput is what a digest is taken of: digestVersion, then one record
// for each different request, sorted. A record says who gets which text, with
// what access.
func digestInput(reviewers []Reviewer, reqs []Request) string {
	records := make([]string, len(reqs))
	for i, req := range reqs {
		records[i] = joinParts(reviewers[i].Name(), reviewers[i].Company(), req.Model,
			strconv.FormatBool(req.Dir != ""), strconv.FormatBool(req.Unconfined), req.Prompt)
	}
	slices.Sort(records)
	return joinParts(append([]string{digestVersion}, slices.Compact(records)...)...)
}

// joinParts writes each part after its length in bytes and a colon, so that
// different parts never come to the same text.
func joinParts(parts ...string) string {
	var b strings.Builder
	for _, part := range parts {
		b.WriteString(strconv.Itoa(len(part)) + ":" + part)
	}
	return b.String()
}

var digestForm = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// IsDigest reports whether s has the form of a digest.
func IsDigest(s string) bool { return digestForm.MatchString(s) }
