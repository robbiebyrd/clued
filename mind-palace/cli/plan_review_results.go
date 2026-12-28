package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/robbiebyrd/clued/mind-palace/model"
	"github.com/robbiebyrd/clued/mind-palace/planreview"
	"github.com/robbiebyrd/clued/mind-palace/service"
)

// reviewRunDir is the folder of the clued data folder that has the reviews of
// runs whose result nobody has printed yet (planreview.ReadRun).
func (a *App) reviewRunDir() string { return a.besideConfig("plan-reviews") }

// endSignals are the signals that end a review in order. A closed terminal
// sends SIGHUP, which stays ignored under nohup.
func endSignals() []os.Signal {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	return signals
}

// planReviewResults is `plan review <plan> --results <digest>`. It reads one
// file, and neither the plan, the config file nor a reviewer.
func (kc *kindCommands) planReviewResults(cmd *cobra.Command, plan, digest string) error {
	var other string
	cmd.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		if f.Changed && f.Name != "results" && other == "" {
			other = f.Name
		}
	})
	if other != "" {
		return kc.badRequest("--results reads what a run has so far and sends nothing, so it does not go with --" + other)
	}
	if !planreview.IsDigest(digest) {
		return kc.badRequest("--results takes the digest that --dry-run prints, sha256: and 64 hex digits")
	}
	id := model.NormalizeID(strings.TrimSpace(plan))
	if named, _, _, ok := model.ParseFileName(id); ok {
		id = named
	}
	res, err := planreview.ReadRun(kc.reviewRunDir(), id, digest)
	if errors.Is(err, planreview.ErrNoResults) {
		return kc.fail(&service.Error{Kind: service.KindNotFound, Message: err.Error()})
	}
	if err != nil {
		return kc.fail(&service.Error{Kind: service.KindStorage, Message: err.Error()})
	}
	if !res.Ended {
		return kc.printReview(true, res)
	}
	return kc.printRun(cmd.Context(), res.Result, res)
}

// printRun prints shown, the result of a run that has ended, and then removes
// the run's file. The file stays when the command is being ended, since
// nobody may read what it prints then, and when printing failed.
func (kc *kindCommands) printRun(ctx context.Context, res planreview.Result, shown any) error {
	out := &checkedWriter{w: kc.Stdout}
	kc.Stdout = out
	err := kc.printReview(res.Succeeded(), shown)
	kc.Stdout = out.w
	if err != nil {
		return err
	}
	if ctx.Err() == nil && out.err == nil {
		res.Discard()
	}
	if !res.Succeeded() {
		return kc.fail(&service.Error{Kind: kindNoReview, Message: "no reviewer gave a review; the result on stdout has the reason of each"})
	}
	return nil
}

// checkedWriter remembers that a write failed.
type checkedWriter struct {
	w   io.Writer
	err error
}

func (c *checkedWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if err != nil {
		c.err = err
	}
	return n, err
}
