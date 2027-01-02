package cli

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"

	"github.com/robbiebyrd/clued/mind-palace/planreview"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/gitinfo"
)

// kindNoReview is what `plan review` exits with (exit code 1) when no
// reviewer gave a review.
const kindNoReview = "NoReview"

// dryRun is the result of `plan review --dry-run`.
type dryRun struct {
	Plan    string `json:"plan"`
	Updated string `json:"updated"`
	// Reviewers are the --reviewer values as typed.
	Reviewers []string `json:"reviewers"`
	planreview.Preview
}

// reviewerEntry is one reviewer in the result of `plan reviewers`.
type reviewerEntry struct {
	Name    string `json:"name"`
	Company string `json:"company"`
	Kind    string `json:"kind"`
	planreview.Availability
	// TimeoutSeconds is the time limit of a review without --timeout.
	TimeoutSeconds int64 `json:"timeout_seconds"`
	Preselected    bool  `json:"preselected"`
	// KeySource says where an API reviewer's key comes from, never the key.
	KeySource string `json:"key_source,omitempty"`
}

// reviewerList is the result of `plan reviewers`.
type reviewerList struct {
	Reviewers []reviewerEntry `json:"reviewers"`
	// UnknownPreselected are the names in planReview.reviewers that no
	// reviewer has.
	UnknownPreselected []string `json:"unknown_preselected,omitempty"`
}

// reviewKeyResult is the result of `plan review-key`. It never holds a key.
type reviewKeyResult struct {
	Provider string `json:"provider"`
	// Stored says whether the config file holds a key now.
	Stored bool `json:"stored"`
	// Removed says whether `remove` found a key; `set` leaves it out.
	Removed *bool `json:"removed,omitempty"`
	// OverriddenBy is the provider's own variable, when it is set.
	OverriddenBy string `json:"overridden_by,omitempty"`
	Note         string `json:"note,omitempty"`
}

func (kc *kindCommands) planReviewCmd() *cobra.Command {
	var (
		specs   []string
		focus   string
		timeout time.Duration
		dry     bool
		expect  string
		inRepo  bool
		open    bool
		results string
	)
	c := &cobra.Command{
		Use:   "review " + kc.arg() + " --reviewer name[:model]",
		Short: "Have a design reviewed by other AI models",
		Long: `Sends a design (a plan of type dsgn or drft) to the named reviewers at the
same time and prints their findings. "plan reviewers" lists the reviewers.

The plan is masked before it is sent: credentials, <private> spans and matches
of your redactPatterns are taken out. The rest leaves this machine for each
reviewer's company.

Do a dry run first: --dry-run with the same flags contacts nobody and prints
the exact text, who would get it, the folder that --repository opens, and a
digest of all that. A run sends nothing without that digest in --expect, nor
when the plan, the text, a reviewer, its model, the cloud or gateway that gets
the text, that folder or --unconfined is not what the dry run showed.

A reviewer of kind cli gets that text alone and starts in an empty folder. With
--repository it starts in the repository, for this run, and can read every file
there: the unmasked plan file and files that git ignores too.

Codex is started only when its commands were seen to read nothing of yours
outside that folder. --unconfined starts it all the same, for this run: it can
then read every file of yours, and its review has a "warning".

Exit code 0 when at least one reviewer gave a review, 1 when none did; the
result on stdout then has "ok": false and says why for each.

Each review is kept in a file of clued's data folder as it finishes, until the
result is printed. When the command was ended before that, --results with the
digest of the dry run prints the reviews that are in and names the reviewers
that are still running or were stopped. It removes the file of a run that has
ended; a file that nobody reads goes after a day.

This is not ` + "`mind-palace review`" + `, which lists finished plans and stories whose
status is still open.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("results") {
				return kc.planReviewResults(cmd, args[0], results)
			}
			if cmd.Flags().Changed("timeout") && timeout <= 0 {
				return kc.badRequest("--timeout must be more than zero")
			}
			if cmd.Flags().Changed("expect") {
				switch {
				case dry:
					return kc.badRequest("--expect is for a run that sends the plan, not for --dry-run")
				case !planreview.IsDigest(expect):
					return kc.badRequest("--expect takes the digest that --dry-run prints, sha256: and 64 hex digits; nothing was sent")
				}
			}
			// Interrupted, the reviewers' processes are ended first.
			ctx, stop := signal.NotifyContext(cmd.Context(), endSignals()...)
			defer stop()
			return kc.planReview(ctx, args[0], specs, focus, timeout, dry, inRepo, open, expect)
		},
	}
	f := c.Flags()
	f.StringArrayVar(&specs, "reviewer", nil, "a reviewer, name or name:model (repeatable)")
	f.StringVar(&focus, "focus", "", "what the reviewers should look at most")
	f.DurationVar(&timeout, "timeout", 0, "time limit of each reviewer, such as 5m (default: planReview.timeoutSeconds, else the reviewer's own)")
	f.BoolVar(&inRepo, "repository", false, "let the reviewers of kind cli read the repository in this run, unmasked files included")
	f.BoolVar(&open, "unconfined", false, "start Codex in this run also where its commands could read every file of yours")
	f.BoolVar(&dry, "dry-run", false, "contact nobody; print the masked prompt, who would get it and the digest for --expect")
	f.StringVar(&expect, "expect", "", "the digest of a dry run with the same flags, required to send; send nothing when the text, the reviewers or the access changed")
	f.StringVar(&results, "results", "", "contact nobody; print what the run with this digest has so far")
	return c
}

func (kc *kindCommands) planReview(ctx context.Context, plan string, specs []string, focus string, timeout time.Duration, dry, inRepo, unconfined bool, expect string) error {
	if err := kc.checkSessionConfig(); err != nil {
		return kc.badRequest(err.Error())
	}
	kc.proc.NoRefresh = dry // it contacts nobody
	if !dry {
		// What is sent is masked by the repository's patterns too.
		if err := kc.proc.Settle(ctx, workingDir()); err != nil {
			return kc.sessionFail(err)
		}
	}
	cfg := kc.sessionConfig()
	all := kc.reviewers(reviewSettings(cfg))
	if len(specs) == 0 && !dry {
		return kc.badRequest("--reviewer is required; " + readyReviewers(ctx, all))
	}
	chosen := make([]planreview.Reviewer, len(specs))
	for i, spec := range specs {
		r, err := planreview.Find(all, spec)
		if err != nil {
			return kc.badRequest(err.Error())
		}
		chosen[i] = r
	}

	if err := kc.init(ctx); err != nil {
		return kc.fail(err)
	}
	svc, err := kc.palace.Service(kc.k.Name)
	if err != nil {
		return kc.fail(err)
	}
	doc, err := svc.Get(ctx, plan)
	if err != nil {
		return kc.fail(err)
	}
	if err := planreview.CheckPlanType(doc.FrontMatter.Type); err != nil {
		return kc.badRequest(err.Error())
	}
	in := planreview.Input{Plan: doc.ID(), Updated: doc.FrontMatter.Updated, Content: doc.Content, Focus: focus}
	if inRepo {
		dir := workingDir()
		in.Dir = cmp.Or(gitinfo.Root(ctx, dir), dir)
	}

	opts := planreview.Options{
		Timeout:        cmp.Or(timeout, configuredTimeout(cfg)),
		Unconfined:     unconfined,
		RedactPatterns: cfg.RedactPatterns,
		Expect:         expect,
		Cost:           reviewCost(cfg.ModelPrices),
		RunDir:         kc.reviewRunDir(),
	}

	if dry {
		preview, err := planreview.DryRun(ctx, chosen, in, opts)
		if err != nil {
			return kc.badRequest(err.Error())
		}
		return kc.printReview(true, dryRun{Plan: in.Plan, Updated: in.Updated, Reviewers: append([]string{}, specs...), Preview: preview})
	}

	res, err := planreview.Run(ctx, chosen, in, opts)
	if errors.Is(err, planreview.ErrChanged) {
		return kc.fail(&service.Error{Kind: service.KindConflict, Message: err.Error()})
	}
	if err != nil {
		return kc.badRequest(err.Error())
	}
	return kc.printRun(ctx, res, res)
}

// reviewCost prices a review at this machine's price table. The price of a
// long prompt is never applied: a review's usage can add several requests, so
// the size of one prompt is not known.
func reviewCost(prices map[string]session.ModelPrice) func(string, planreview.Usage) (float64, bool) {
	return func(model string, u planreview.Usage) (float64, bool) {
		price, ok := session.PriceFor(model, prices)
		if !ok {
			return 0, false
		}
		return session.UsageTotal{
			InputTokens:              u.InputTokens,
			CacheCreationInputTokens: u.CacheWriteInputTokens,
			CacheReadInputTokens:     u.CacheReadInputTokens,
			OutputTokens:             u.OutputTokens,
		}.Cost(price), true
	}
}

// checkSessionConfig returns an error when the config file is there but can
// not be read. LoadConfig then goes on with the defaults, and a review
// without the user's redactPatterns would send what they were to hide.
func (a *App) checkSessionConfig() error {
	raw, err := os.ReadFile(a.sess.configPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &session.Config{})
	}
	if err != nil {
		// Without the cause, which could quote the file.
		return fmt.Errorf("nothing was sent, because the config file %s, which may hold redactPatterns, can not be read as valid settings", a.sess.configPath)
	}
	return nil
}

// reviewSettings is what the reviewers get of this machine's config. Nothing
// of a repository's mind-palace.config.yaml goes in.
func reviewSettings(cfg session.Config) planreview.Settings {
	return planreview.Settings{Models: cfg.PlanReview.Models, Key: cfg.PlanReview.Key}
}

// configuredTimeout is planReview.timeoutSeconds, zero when it is not set.
func configuredTimeout(cfg session.Config) time.Duration {
	return time.Duration(cfg.PlanReview.TimeoutSeconds) * time.Second
}

// checkReviewers asks all reviewers at once whether they can be used, since
// one may run its CLI for that. It sends nothing of a plan.
func checkReviewers(ctx context.Context, all []planreview.Reviewer) []planreview.Availability {
	out := make([]planreview.Availability, len(all))
	var wg sync.WaitGroup
	for i, r := range all {
		wg.Go(func() { out[i] = r.Check(ctx) })
	}
	wg.Wait()
	return out
}

// readyReviewers says which reviewers are ready, or what would make one so.
func readyReviewers(ctx context.Context, all []planreview.Reviewer) string {
	var ready, others []string
	for i, a := range checkReviewers(ctx, all) {
		name := all[i].Name()
		if a.Ready() {
			ready = append(ready, name)
			continue
		}
		why := name + ": " + cmp.Or(a.Reason, a.State)
		if fix := a.HowToFix(); fix != "" {
			why += " (" + fix + ")"
		}
		others = append(others, why)
	}
	switch {
	case len(ready) > 0:
		return "ready: " + strings.Join(ready, ", ")
	case len(others) > 0:
		return "none is ready: " + strings.Join(others, "; ")
	}
	return "none is ready: this build has no reviewer"
}

func (kc *kindCommands) planReviewersCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reviewers",
		Short: "List the reviewers of `plan review` and whether each is ready; sends nothing of a plan",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			kc.proc.NoRefresh = true // it contacts nobody
			cfg := kc.sessionConfig()
			all := kc.reviewers(reviewSettings(cfg))
			res := reviewerList{Reviewers: []reviewerEntry{}}
			unknown := slices.Clone(cfg.PlanReview.Reviewers)
			for i, a := range checkReviewers(cmd.Context(), all) {
				r := all[i]
				e := reviewerEntry{
					Name: r.Name(), Company: r.Company(), Kind: planreview.Kind(r.Name()), Availability: a,
					TimeoutSeconds: int64(planreview.TimeLimit(r.Name(), configuredTimeout(cfg)).Seconds()),
					Preselected:    slices.Contains(cfg.PlanReview.Reviewers, r.Name()),
				}
				if e.Kind == planreview.KindAPI {
					// An API reviewer has the name of its key's provider.
					_, e.KeySource = cfg.PlanReview.Key(e.Name)
				}
				res.Reviewers = append(res.Reviewers, e)
				unknown = slices.DeleteFunc(unknown, func(name string) bool { return name == e.Name })
			}
			res.UnknownPreselected = unknown
			return kc.printReview(true, res)
		},
	}
}

func (kc *kindCommands) planReviewKeyCmd() *cobra.Command {
	providers := strings.Join(session.PlanReviewProviders, ", ")
	c := &cobra.Command{
		Use:   "review-key set|remove <provider>",
		Short: "Store or remove an API key for `plan review` in this machine's config file",
		Long: `Stores or removes the API key of a provider (` + providers + `) in the
clued config file of this machine. "set" asks for the key without showing it,
or reads the first line of stdin when that is no terminal. The key is never
taken from an argument and never printed. The provider's own variable, such
as OPENAI_API_KEY, wins over the stored key.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				// The argument could be a key, so it is not quoted.
				return kc.badRequest("review-key takes set or remove, then a provider")
			}
			return cmd.Help()
		},
	}
	// provider checks the arguments; its errors quote none, which may be keys.
	provider := func(args []string, tooMany string) (string, error) {
		switch {
		case len(args) > 1:
			return "", errors.New(tooMany)
		case len(args) == 0 || !slices.Contains(session.PlanReviewProviders, args[0]):
			return "", errors.New("name one provider: " + providers)
		}
		return args[0], nil
	}
	c.AddCommand(&cobra.Command{
		Use:   "set <provider>",
		Short: "Store a key, read from the terminal without echo or from stdin",
		RunE: func(_ *cobra.Command, args []string) error {
			name, err := provider(args, "the key is never taken from an argument, where the shell's history and other processes can see it: run the command with the provider alone and enter the key when asked, or pipe it to stdin")
			if err != nil {
				return kc.badRequest(err.Error())
			}
			key, err := kc.readReviewKey(name)
			if err != nil {
				return kc.badRequest("the key was not read: " + err.Error())
			}
			if key == "" {
				return kc.badRequest("the key is empty; nothing was stored")
			}
			if err := session.SetPlanReviewKey(kc.sess.configPath, name, key); err != nil {
				return kc.fail(err)
			}
			return kc.printReviewKey(reviewKeyResult{Provider: name, Stored: true})
		},
	}, &cobra.Command{
		Use:   "remove <provider>",
		Short: "Remove a stored key",
		RunE: func(_ *cobra.Command, args []string) error {
			name, err := provider(args, "remove takes one provider and nothing else")
			if err != nil {
				return kc.badRequest(err.Error())
			}
			removed, err := session.RemovePlanReviewKey(kc.sess.configPath, name)
			if err != nil {
				return kc.fail(err)
			}
			return kc.printReviewKey(reviewKeyResult{Provider: name, Removed: &removed})
		},
	})
	return c
}

func (a *App) printReviewKey(res reviewKeyResult) error {
	if env := session.PlanReviewKeyEnv(res.Provider); strings.TrimSpace(os.Getenv(env)) != "" {
		res.OverriddenBy = env
		res.Note = env + " is set and is used instead of a stored key"
	}
	return a.printReview(true, res)
}

// readReviewKey reads the key from the terminal without echo, else the first
// line of stdin.
func (a *App) readReviewKey(provider string) (string, error) {
	read := a.terminalSecret()
	if read == nil {
		line, err := bufio.NewReader(a.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimSpace(line), nil
	}
	fmt.Fprintf(a.Stderr, "API key for %s (not shown): ", provider)
	key, err := read()
	fmt.Fprintln(a.Stderr)
	return strings.TrimSpace(string(key)), err
}

// stdinSecret is App.terminalSecret for the App's own stdin.
func (a *App) stdinSecret() func() ([]byte, error) {
	f, ok := a.Stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return nil
	}
	return func() ([]byte, error) { return term.ReadPassword(int(f.Fd())) }
}

// printReview prints the envelope of a review command. The results have JSON
// names only, so YAML is made from the JSON, which it can read.
func (a *App) printReview(ok bool, result any) error {
	if a.format == "yaml" {
		raw, err := json.Marshal(result)
		if err != nil {
			return a.fail(err)
		}
		var named any
		if err := yaml.Unmarshal(raw, &named); err != nil {
			return a.fail(err)
		}
		result = named
	}
	a.print(a.Stdout, map[string]any{"ok": ok, "result": result})
	return nil
}
