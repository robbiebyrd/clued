package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/clientcfg"
	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/events/eventstest"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
)

// kindConformance is the error kind of a conformance run with failures;
// it has no exit code of its own, so the command exits 1.
const kindConformance = "ConformanceFailed"

// Reconnect back-off of `events tail`.
const (
	tailRetryMin = 250 * time.Millisecond
	tailRetryMax = 30 * time.Second
)

// eventsTailOptions are the flags of `events tail`: the selector, the
// resume position and where the events come from.
type eventsTailOptions struct {
	Topics, Types, Subjects, Projects []string
	Scope                             string
	// Since is the resume position <epoch>:<seq>; "" starts from now.
	Since string
	// SessionConfig is the clued config file (serverUrl, serverToken, …).
	SessionConfig string
	// Daemon follows the local session daemon's event socket instead of
	// the clued server (local mode; the token file and port from
	// SessionConfig).
	Daemon bool
}

// query is the selector as the SSE stream's query parameters.
func (o eventsTailOptions) query() url.Values {
	q := url.Values{}
	set := func(k string, vs []string) {
		if len(vs) > 0 {
			q.Set(k, strings.Join(vs, ","))
		}
	}
	topics := o.Topics
	if len(topics) == 0 {
		topics = []string{"*"}
	}
	set("topics", topics)
	set("types", o.Types)
	set("subjects", o.Subjects)
	set("projects", o.Projects)
	if o.Scope != "" {
		q.Set("scope", o.Scope)
	}
	return q
}

// eventsCmd is `events`: the open event protocol's reference client.
func (a *App) eventsCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "events",
		Short: "Follow the clued event stream (tail) or check a server's event protocol (conformance)",
	}
	c.AddCommand(a.eventsTailCmd(), a.eventsConformanceCmd())
	return c
}

func (a *App) eventsTailCmd() *cobra.Command {
	var o eventsTailOptions
	c := &cobra.Command{
		Use:   "tail [--daemon] [--topics t,…] [--types t,…] [--subjects s,…] [--scope project|account] [--projects p,…] [--since epoch:seq]",
		Short: "Print the server's events as CloudEvents JSON, one per line, until interrupted",
		Long: `Follows GET /api/v1/events (SSE) of the clued server the clued config names
(serverUrl, serverToken; remote mode) for the repository's project
(remote.project in mind-palace.config.yaml, else the git origin) and prints
each event, control events (stream.gap, stream.resumed, stream.revoked)
included, as one line of CloudEvent JSON. --topics defaults to * (every topic
but hook and transcript). When the stream ends it reconnects and resumes from
the last event printed (Last-Event-ID); a refused request (400, 401, 403)
ends the command.

With --daemon it follows the local session daemon's event stream instead
(/ws over the daemon's Unix socket from the clued config, so the bearer
token from events.token next to it never goes to the TCP port;
ws://127.0.0.1:<port>/ws on Windows; no serverUrl needed): the same topics
default, scope account unless --scope says otherwise, and on a dropped
connection it reconnects and resumes after the last event printed. A missing
token file or a daemon that is not running ends the command.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.eventsTail(cmd.Context(), o)
		},
	}
	f := c.Flags()
	f.StringSliceVar(&o.Topics, "topics", nil, "topics (default *: every topic but hook and transcript)")
	f.StringSliceVar(&o.Types, "types", nil, "event types, exact or with one trailing *")
	f.StringSliceVar(&o.Subjects, "subjects", nil, "subjects (session ids, document ids, …)")
	f.StringVar(&o.Scope, "scope", "", "project (default) or account")
	f.StringSliceVar(&o.Projects, "projects", nil, "account scope: the projects to follow")
	f.StringVar(&o.Since, "since", "", "resume after <epoch>:<seq>")
	f.StringVar(&o.SessionConfig, "session-config", session.DefaultConfigPath(), "clued config file (serverUrl, serverToken)")
	f.BoolVar(&o.Daemon, "daemon", false, "follow the local session daemon instead of the clued server")
	return c
}

// eventsTail is `events tail` against the clued server of the config.
func (a *App) eventsTail(ctx context.Context, o eventsTailOptions) error {
	cfg := session.LoadConfig(o.SessionConfig)
	if o.Daemon {
		return a.eventsTailDaemon(ctx, cfg, o)
	}
	if !cfg.Remote() {
		return a.fail(&service.Error{Kind: service.KindBadRequest, Message: fmt.Sprintf("events tail needs remote mode: set serverUrl and serverToken in %s (or CLUED_SERVER_URL)", o.SessionConfig)})
	}
	client, err := remote.New(cfg)
	if err != nil {
		return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
	}
	if o.Since != "" {
		if _, err := events.ParsePosition(o.Since); err != nil {
			return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
		}
	}
	override := ""
	if repo, err := config.Load(a.configPath); err == nil {
		override = repo.Remote.Project
	}
	project := clientcfg.ResolveProject(ctx, workingDir(), override)
	if note := project.Note(); note != "" {
		fmt.Fprintln(a.Stderr, note)
	}
	err = tailSSE(ctx, client, project.Slug, o, a.Stdout, a.Stderr)
	if err != nil && ctx.Err() == nil {
		return a.fail(err)
	}
	return nil
}

// tailSSE prints the events of the server's SSE stream to out until ctx is
// done, reconnecting with Last-Event-ID after the stream ends or fails. A
// refusal (400, 401, 403, 404) is returned as a service error.
func tailSSE(ctx context.Context, client *remote.Client, project string, o eventsTailOptions, out, errw io.Writer) error {
	last := o.Since
	path := "/api/v1/events?" + o.query().Encode()
	retry := tailRetryMin
	for ctx.Err() == nil {
		h := http.Header{"X-Clued-Project": {project}}
		if last != "" {
			h.Set("Last-Event-ID", last)
		}
		resp, err := client.Stream(ctx, path, h)
		if err != nil {
			if serr := tailRefusal(err); serr != nil {
				return serr
			}
			if ctx.Err() != nil {
				return nil
			}
			fmt.Fprintf(errw, "events tail: %v; reconnecting in %s\n", err, retry)
		} else {
			printed, rerr := tailFrames(resp.Body, out, &last)
			resp.Body.Close()
			if printed {
				retry = tailRetryMin
			}
			if ctx.Err() != nil {
				return nil
			}
			if rerr != nil {
				fmt.Fprintf(errw, "events tail: %v; reconnecting in %s\n", rerr, retry)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(retry):
		}
		retry = min(retry*2, tailRetryMax)
	}
	return nil
}

// tailRefusal maps a refused stream request to the service error the
// command fails with; nil for a failure worth retrying.
func tailRefusal(err error) error {
	switch {
	case errors.Is(err, remote.ErrUnauthorized):
		return &service.Error{Kind: "unauthorized", Message: err.Error()}
	case errors.Is(err, remote.ErrForbidden):
		return &service.Error{Kind: "forbidden", Message: err.Error()}
	}
	var re *remote.Error
	if errors.As(err, &re) && re.Status >= 400 && re.Status < 500 && re.Status != http.StatusRequestTimeout && re.Status != http.StatusTooManyRequests {
		kind := service.KindBadRequest
		if re.Status == http.StatusNotFound {
			kind = service.KindNotFound
		}
		return &service.Error{Kind: kind, Message: re.Message}
	}
	return nil
}

// tailFrames prints each event of one SSE response as a line and keeps the
// id of the last one with an id; printed reports whether anything was
// printed. The ready frame is not an event and is skipped.
func tailFrames(body io.Reader, out io.Writer, last *string) (printed bool, err error) {
	rd := eventstream.NewSSEReader(body)
	for {
		f, err := rd.Next()
		if errors.Is(err, io.EOF) {
			return printed, nil
		}
		if err != nil {
			return printed, err
		}
		if f.Event == "ready" {
			continue
		}
		if _, err := io.WriteString(out, f.Data+"\n"); err != nil {
			return printed, err
		}
		printed = true
		if f.ID != "" {
			*last = f.ID
		}
	}
}

func (a *App) eventsConformanceCmd() *cobra.Command {
	var tg eventstest.Target
	c := &cobra.Command{
		Use:   "conformance --url URL --token TOKEN --project SLUG [--other-token TOKEN]",
		Short: "Check a server's event protocol: write through its APIs and check its WebSocket and SSE events",
		Long: `Runs the conformance suite of the clued open event protocol (events/eventstest)
against a server: the catalogue and schema routes, a ticket from a foreign
origin, story.created on a bearer and a ticketed WebSocket and SSE stream,
session.updated, every frame against its JSON Schema, increasing cluedseq,
resume with stream.resumed, and with --other-token (a token of another
account allowed the project) that its own session's events reach it and
none of the token's account events do. It creates one story and one session
in the project (and one session of the other account) and deletes them.
It prints {"ok", "result": {"url", "project", "failures": [{"check",
"detail"}]}} and exits 1 when anything failed. The tokens are never printed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if tg.BaseURL == "" || tg.Token == "" || tg.Project == "" {
				return a.fail(&service.Error{Kind: service.KindBadRequest, Message: "--url, --token and --project are required"})
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
			defer cancel()
			fails := eventstest.Check(ctx, tg)
			if fails == nil {
				fails = []eventstest.Failure{}
			}
			a.print(a.Stdout, map[string]any{"ok": len(fails) == 0, "result": map[string]any{
				"url": tg.BaseURL, "project": tg.Project, "failures": fails,
			}})
			if len(fails) > 0 {
				return &cliError{err: &service.Error{Kind: kindConformance, Message: fmt.Sprintf("%d conformance checks failed", len(fails))}}
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&tg.BaseURL, "url", "", "server URL (https://host:port)")
	f.StringVar(&tg.Token, "token", "", "bearer token allowed --project")
	f.StringVar(&tg.Project, "project", "", "project slug the checks write to")
	f.StringVar(&tg.OtherToken, "other-token", "", "a token of another account allowed --project (checks account isolation)")
	return c
}
