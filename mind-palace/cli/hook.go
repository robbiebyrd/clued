package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/store"
)

// hookCmd groups the hooks served by the binary. `run` is the one entry
// point of every agent's hooks (hooks/hooks.json, Codex's hooks.json): it
// reads the hook's JSON payload on stdin and prints exactly what the agent
// expects on stdout (no {"ok": ...} envelope). `status` is Claude Code's
// status line. `generate` renders the hook registration from the listener registry.
func (a *App) hookCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hook",
		Short: "Hooks served by the binary (read hook JSON on stdin)",
		// The subcommands older versions registered (hook prime, hook
		// write-guard, …) may still be in a settings mirror: they do nothing,
		// and never exit 2, which blocks the agent. Not aliases.
		Args:               cobra.ArbitraryArgs,
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		SilenceUsage:       true,
		SilenceErrors:      true,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _ = io.Copy(io.Discard, a.Stdin)
			if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				a.hookLogf("unknown hook subcommand %s", filepath.Base(args[0]))
			} else {
				a.hookLogf("hook: no subcommand")
			}
			return nil
		},
	}
	cmd.AddCommand(a.hookRunCmd(), a.hookStatusCmd(), a.hookGenerateCmd(), a.hookInstallCmd(), a.hookCheckCmd(), a.hookUninstallCmd())
	return cmd
}

// sharedName names a shared project in the write guard's answer: its
// workspace, else its project slug.
func sharedName(info store.SharedInfo) string {
	if info.Workspace != "" {
		return "workspace " + info.Workspace
	}
	return "project " + info.Project
}

// listenStatusReview asks about plans and stories whose work is finished
// but still open: on SessionStart every time, on a prompt at most once per
// statusReviewInterval per directory (the time is kept per directory under
// the review state directory). It adds nothing when nothing needs attention,
// when the directory holds no plans or stories, or when the directory is gone.
func (a *App) listenStatusReview(ctx context.Context, ev *agenthook.Event) (agenthook.Response, error) {
	dir := ev.Session.CWD
	if dir == "" {
		dir, _ = os.Getwd()
	}
	stateDir := defaultReviewStateDir()
	throttled := ev.Kind == agenthook.KindPromptSubmitted
	if throttled && !dueFor(stateDir, dir, statusReviewInterval) {
		return agenthook.Response{}, nil
	}
	if dir != "" {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return agenthook.Response{}, nil // nothing to review where the hook cannot look
		}
	}
	if err := a.initIn(ctx, dir); err != nil {
		// A directory without mind-palace documents or a usable config is
		// not an error for a hook: stay silent.
		a.hookLogf("status-review: %v", err)
		return agenthook.Response{}, nil
	}
	r, err := a.palace.Review(ctx, a.reviewOptions()...)
	if err != nil {
		a.hookLogf("status-review: %v", err)
		return agenthook.Response{}, nil
	}
	if throttled {
		markReviewed(stateDir, dir)
	}
	if r.IsEmpty() {
		return agenthook.Response{}, nil
	}
	return agenthook.Response{Context: reviewContext(r)}, nil
}

// reviewContext words the review as an instruction to the assistant.
func reviewContext(r *service.Review) string {
	var b strings.Builder
	b.WriteString("mind-palace status review: the following documents look finished but are still open. Ask the user whether to close them; do not change their status without an answer.\n")
	for _, p := range r.Plans {
		fmt.Fprintf(&b, "- Plan %s %q (status %s): %s (%s). To complete it: plan_setStatus or `mind-palace plan set-status %s complete`.\n", p.ID, p.Title, p.Status, p.Reason, strings.Join(p.Stories, ", "), p.ID)
	}
	for _, s := range r.Stories {
		fmt.Fprintf(&b, "- Story %s %q (status %s): %s. To close it: story_setStatus or `mind-palace story set-status %s complete`.\n", s.ID, s.Title, s.Status, s.Reason, s.ID)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "Note: %s\n", n)
	}
	return b.String()
}

func defaultReviewStateDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "mind-palace-status-review")
	}
	return filepath.Join(home, ".claude", "plugins", "data", "clued", "status-review")
}

func reviewStamp(stateDir, dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(stateDir, hex.EncodeToString(sum[:8]))
}

// dueFor reports whether dir has not been reviewed within every.
func dueFor(stateDir, dir string, every time.Duration) bool {
	info, err := os.Stat(reviewStamp(stateDir, dir))
	if err != nil {
		return true
	}
	return time.Since(info.ModTime()) >= every
}

func markReviewed(stateDir, dir string) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return
	}
	stamp := reviewStamp(stateDir, dir)
	now := time.Now()
	if err := os.Chtimes(stamp, now, now); err != nil {
		_ = os.WriteFile(stamp, []byte(dir+"\n"), 0o600)
	}
}
