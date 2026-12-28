package planreview

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// digestVersion starts what a digest is taken of, so that no digest of another
// form fits. The first ones were of the text alone and had no version.
const digestVersion = "clued plan review v4"

// ErrNoDryRun is the error of Run without Options.Expect.
var ErrNoDryRun = errors.New("a plan is sent only as a dry run showed it, so nothing was sent; " +
	"run the same command with --dry-run first, then pass the `digest` it prints in --expect")

// ErrChanged is the error of Run when what it would send, or to whom, is not
// what Options.Expect names.
var ErrChanged = errors.New("the plan changed since the dry run, or the focus, a masking pattern, the reviewers or their models, " +
	"the cloud or gateway that gets the text, --repository or the folder it opens, --unconfined or clued itself did, so nothing was sent; " +
	"do the dry run again with the flags of the send and confirm what it shows")

// Recipient is who gets the text: a reviewer, its company and the model that
// it is asked for.
type Recipient struct {
	Reviewer string `json:"reviewer"`
	Company  string `json:"company"`
	// Provider is who gets the text in place of Company, such as a cloud;
	// empty for Company itself.
	Provider string `json:"provider,omitempty"`
	// Gateway is the host of the address that the environment sets for the
	// reviewer's CLI in place of its own, or the name of a Foundry resource;
	// empty without one.
	Gateway string `json:"gateway,omitempty"`
	Model   string `json:"model"`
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
	// RepositoryPath is the folder that they could read then, with its links
	// followed; empty without Repository. Only a dry run shows it.
	RepositoryPath string `json:"repository_path,omitempty"`
	// Unconfined is Options.Unconfined.
	Unconfined bool `json:"unconfined"`
}

// DryRun returns what Run would send with the same arguments, and to whom. It
// contacts nobody and checks no reviewer. For a reviewer whose text can go to
// somebody else than its company it may run the CLI's own status command,
// which contacts nobody either. There may be no reviewers.
func DryRun(ctx context.Context, reviewers []Reviewer, in Input, opts Options) (Preview, error) {
	prompt, err := BuildPrompt(in, opts.RedactPatterns)
	if err != nil {
		return Preview{}, err
	}
	preview, _ := bind(ctx, prompt, reviewers, in, opts)
	return preview, nil
}

// bind makes the request of each reviewer. The digest is taken of the
// requests themselves, so that what is confirmed is what is sent.
func bind(ctx context.Context, prompt Prompt, reviewers []Reviewer, in Input, opts Options) (Preview, []Request) {
	folder := resolvedFolder(in.Dir)
	prompt.folders = folderSpellings(folder, in.Dir)
	p := Preview{Prompt: prompt, Repository: folder != "", RepositoryPath: folder, Unconfined: opts.Unconfined}
	reqs, recipients := make([]Request, len(reviewers)), make([]Recipient, len(reviewers))
	to := destinations(ctx, reviewers)
	for i, r := range reviewers {
		reqs[i] = Request{Prompt: prompt.Text, Dir: folder, Unconfined: opts.Unconfined, Model: r.Model(), Provider: to[i].provider, Schema: Schema()}
		recipients[i] = Recipient{Reviewer: r.Name(), Company: r.Company(), Provider: to[i].provider, Gateway: to[i].gateway, Model: reqs[i].Model}
	}
	if len(reviewers) > 0 {
		p.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(digestInput(in.Plan, recipients, to, reqs))))
	}
	slices.SortFunc(recipients, func(a, b Recipient) int {
		return cmp.Or(cmp.Compare(a.Reviewer, b.Reviewer), cmp.Compare(a.Company, b.Company), cmp.Compare(a.Model, b.Model))
	})
	p.Recipients = slices.Compact(recipients)
	return p, reqs
}

// digestInput is what a digest is taken of: digestVersion, the plan's id, then
// one record for each different request, sorted. A record says who gets which
// text, by which way, with what access.
func digestInput(plan string, recipients []Recipient, to []destination, reqs []Request) string {
	records := make([]string, len(reqs))
	for i, req := range reqs {
		records[i] = joinParts(recipients[i].Reviewer, recipients[i].Company, req.Provider, to[i].address, req.Model,
			req.Dir, strconv.FormatBool(req.Unconfined), req.Prompt)
	}
	slices.Sort(records)
	return joinParts(append([]string{digestVersion, plan}, slices.Compact(records)...)...)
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
