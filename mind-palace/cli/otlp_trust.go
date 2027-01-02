package cli

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/server/stack"
	"github.com/robbiebyrd/clued/mind-palace/session/otlptls"
)

// otlpVerify checks the receiver's certificate against the system's trust
// store; tests replace it.
var otlpVerify = otlptls.VerifySystem

// otlpTrustResult is what `session otlp-trust` prints.
type otlpTrustResult struct {
	CA          string            `json:"ca"`
	Fingerprint string            `json:"fingerprint,omitempty"`
	Removed     bool              `json:"removed,omitempty"`
	Steps       []stack.TrustStep `json:"steps"`
	// Pending are the shell lines left for the person to run (root, or a
	// prompt this process could not show).
	Pending []string `json:"pending"`
	Notes   []string `json:"notes,omitempty"`
	// Trusted says whether the receiver's certificate now verifies with
	// the system's trust store alone; TrustError says why not. Absent
	// with --remove and --dry-run.
	Trusted    *bool  `json:"trusted,omitempty"`
	TrustError string `json:"trust_error,omitempty"`
}

// sessionOTLPTrustCmd is `session otlp-trust`: puts the OTLP receiver's CA
// in the system's trust store, where Claude Code's exporter reads it.
func (a *App) sessionOTLPTrustCmd() *cobra.Command {
	var remove, check, dryRun bool
	cmd := &cobra.Command{
		Use:   "otlp-trust [--check] [--remove] [--dry-run]",
		Short: "Trust the daemon's OTLP receiver CA in the system's trust store, so Claude Code's telemetry export accepts it",
		Long: `Claude Code's OpenTelemetry export reaches the daemon over HTTPS
(session otlp-env). Its exporter trusts the receiver's CA once the CA is in
the system's trust store; NODE_EXTRA_CA_CERTS in settings.json's env block
is not read for it. This makes the certificate ready and installs the CA:

  macOS    the login keychain, as a trusted root (macOS may ask for the
           account password)
  Linux    the system store (update-ca-certificates, update-ca-trust or
           p11-kit trust; needs root)
  Windows  the current user's Root store (Windows asks to confirm)

Steps that need root run when this runs as root or sudo works without a
password; otherwise they are listed under "pending" as the exact commands
to run. "trusted" then says whether the receiver's certificate verifies for
127.0.0.1 with the system's roots alone. The CA is name-constrained to
localhost, 127.0.0.1 and ::1, so trusting it vouches for nothing else.

--check only reports "trusted" and changes nothing (check-setup runs it);
--remove takes the CA out of the same stores (otlp-settings --off and
/clued-uninstall); --dry-run lists the steps.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a.proc.NoRefresh = true // it changes this machine's trust stores alone, and --check nothing
			cfg := a.sessionConfig()
			dir := cfg.OTLPCertDir
			caPath := otlptls.CAPath(dir)
			res := otlpTrustResult{CA: caPath, Removed: remove, Steps: []stack.TrustStep{}, Pending: []string{}}
			if check {
				trusted(&res, otlpVerify(dir))
				a.print(a.Stdout, map[string]any{"ok": true, "result": res})
				return nil
			}
			if !remove {
				if _, err := otlptls.Ensure(dir, time.Now()); err != nil {
					return a.sessionFail(err)
				}
			}
			cert, err := stack.ReadCA(caPath)
			if err != nil {
				if remove && errors.Is(err, fs.ErrNotExist) {
					// Nothing was ever made, so nothing was trusted.
					a.print(a.Stdout, map[string]any{"ok": true, "result": res})
					return nil
				}
				return a.sessionFail(err)
			}
			res.Fingerprint = stack.Fingerprint(cert)
			fp := res.Fingerprint[:12]
			steps, notes := stack.TrustPlanFor(trustEnv(), caPath, cert, remove, stack.TrustSubject{
				Nickname: "clued OTLP CA " + fp,
				File:     "clued-otlp-ca-" + fp + ".crt",
			})
			res.Notes = notes
			if dryRun {
				res.Steps = steps
				for _, s := range steps {
					res.Pending = append(res.Pending, s.Line())
				}
				a.print(a.Stdout, map[string]any{"ok": true, "result": res})
				return nil
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()
			res.Steps, res.Pending = stack.ApplyTrust(ctx, steps, trustRunner, trustAsRoot())
			if res.Steps == nil {
				res.Steps = []stack.TrustStep{}
			}
			if res.Pending == nil {
				res.Pending = []string{}
			}
			if !remove {
				trusted(&res, otlpVerify(dir))
			}
			a.print(a.Stdout, map[string]any{"ok": true, "result": res})
			return nil
		},
	}
	f := cmd.Flags()
	f.BoolVar(&check, "check", false, "only report whether the system's trust store accepts the receiver")
	f.BoolVar(&remove, "remove", false, "take the CA out of the system's trust store")
	f.BoolVar(&dryRun, "dry-run", false, "list the steps without running them")
	cmd.MarkFlagsMutuallyExclusive("check", "remove")
	cmd.MarkFlagsMutuallyExclusive("check", "dry-run")
	return cmd
}

func trusted(res *otlpTrustResult, err error) {
	ok := err == nil
	res.Trusted = &ok
	if err != nil {
		res.TrustError = err.Error()
		if errors.Is(err, fs.ErrNotExist) {
			res.TrustError = "no receiver certificate yet (" + err.Error() + ")"
		}
	}
}
