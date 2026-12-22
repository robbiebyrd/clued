package cli

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/collect"
	"github.com/robbiebyrd/clued/mind-palace/collect/ctxtmpl"
	"github.com/robbiebyrd/clued/mind-palace/collect/prime"
	"github.com/robbiebyrd/clued/mind-palace/service"
)

// defaultRenderChars is the longest text `context render` prints for a
// template that sets no maxChars (and what a template may not exceed
// without saying so).
const defaultRenderChars = 8000

// kindUnavailable is what `render --strict` exits with (exit code 1): the
// text is printed, and nothing else.
const kindUnavailable = "Unavailable"

func (a *App) renderCmd() *cobra.Command {
	var vars []string
	var sessionID string
	var strict bool
	var o prime.RenderOptions
	c := &cobra.Command{
		Use:   "render <template>",
		Short: "Fill a context template with freshly checked context",
		Long: `Prints the template, looked up in <config dir>/context-templates, then among
the built-in ones, then in the repository's .clued/context-templates. It exits
0 like every probe: a template that is unknown or fails prints
[FALLBACK: template <name>: <reason>], and a source that could not be read is
named in a footer. With --strict both exit 1. Output is cut to --max-chars,
else to the template's maxChars, else to 8000 characters; a repository
template's maxChars is held to at most 8000.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			parsed := map[string]string{}
			for _, v := range vars {
				key, value, ok := strings.Cut(v, "=")
				if !ok || key == "" {
					return a.fail(&service.Error{Kind: service.KindBadRequest, Message: "--var wants key=value, got " + v})
				}
				parsed[key] = value
			}
			if _, ok := parsed["session"]; !ok {
				if env := os.Getenv("CLAUDE_SESSION_ID"); env != "" {
					parsed["session"] = env
				}
			}
			if sessionID != "" {
				parsed["session"] = sessionID
			}
			if len(args) == 0 {
				a.answer(collect.Fallback("render", nil))
				return nil
			}
			collector, closeAll := a.primeCollector(cmd.Context(), a.contextRoot(), o.Options)
			defer closeAll()
			// The session the template reads (--session, else
			// CLAUDE_SESSION_ID) is the sources' current session.
			collector.SessionID = func() string { return parsed["session"] }
			o.Vars, o.DefaultMaxChars = parsed, defaultRenderChars
			var res ctxtmpl.Result
			tpl, err := collector.Lookup(args[0])
			if err != nil {
				res, err = collector.Render(cmd.Context(), args[0], o) // the failure text
			} else {
				// A repository's template cannot raise the cap past the
				// default; the user's own --max-chars still can.
				if o.MaxChars <= 0 && tpl.Layer == ctxtmpl.LayerRepoName {
					o.MaxChars = defaultRenderChars
					if tpl.MaxChars > 0 && tpl.MaxChars < defaultRenderChars {
						o.MaxChars = tpl.MaxChars
					}
				}
				res, err = collector.RenderTemplate(cmd.Context(), tpl, o)
			}
			text := res.Text
			if err != nil {
				text = cappedText(res, defaultRenderChars) // the reason quotes the template
			}
			a.answer(collect.Truncate(strings.TrimRight(text, "\n"), a.ctx.limit))
			if strict && (err != nil || len(res.Unavailable) > 0) {
				return &cliError{err: &service.Error{Kind: kindUnavailable, Message: "context unavailable"}}
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringArrayVar(&vars, "var", nil, "key=value the template reads as .Vars.key (repeatable)")
	f.StringVar(&sessionID, "session", "", "session id, read as .Vars.session (default: $CLAUDE_SESSION_ID)")
	f.IntVar(&o.MaxChars, "max-chars", 0, "longest text to print (default: the template's maxChars, at most 8000 for a repository template, else 8000)")
	f.DurationVar(&o.Budget, "budget", time.Duration(0), "time allowed to collect (default: the template's budget, else 2s)")
	f.BoolVar(&strict, "strict", false, "exit 1 when a source the template uses is unavailable or the template fails")
	return c
}

func (a *App) templatesCmd() *cobra.Command {
	return a.probe("templates", "The context templates: name, layer and description, ignored files included", 0, func(ctx context.Context, _ []string) string {
		collector, closeAll := a.primeCollector(ctx, a.contextRoot(), prime.Options{NoStore: true, NoDocs: true})
		defer closeAll()
		var lines []string
		for _, in := range collector.Templates() {
			text := ctxtmpl.Listed(in.Description)
			if in.Ignored != "" {
				text = "ignored: " + ctxtmpl.Listed(in.Ignored)
			}
			lines = append(lines, in.Name+"\t"+in.Layer+"\t"+text)
		}
		return strings.Join(lines, "\n")
	})
}

func (a *App) refreshCmd() *cobra.Command {
	return a.probe("refresh", "Collect the context now, cached values ignored, and cache what can be cached", 0, func(ctx context.Context, _ []string) string {
		// Plans and stories are asked for on every render, never cached.
		opts := prime.Options{NoDocs: true}
		collector, closeAll := a.primeCollector(ctx, a.contextRoot(), opts)
		defer closeAll()
		collector.Refresh(ctx, opts)
		return "refreshed"
	})
}

func (a *App) dataCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "data",
		Short: "The collected context as one JSON object keyed by field, for template authors",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			collector, closeAll := a.primeCollector(cmd.Context(), a.contextRoot(), prime.Options{})
			defer closeAll()
			enc := json.NewEncoder(a.Stdout)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			if err := enc.Encode(collector.Data(cmd.Context(), prime.Options{})); err != nil {
				return a.fail(err)
			}
			return nil
		},
	}
}
