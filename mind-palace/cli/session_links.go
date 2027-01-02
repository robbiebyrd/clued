package cli

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/query"
)

// sessionLinksCmd is `session links`: the tickets, pull requests and
// documents a session is linked to, and the user's changes to them.
func (a *App) sessionLinksCmd() *cobra.Command {
	var args query.SessionLinksArgs
	var add []string
	var kind, title string
	c := &cobra.Command{
		Use:   "links [session] [--add ref [--kind k] [--title t]] [--remove ref]",
		Short: "Show, add and remove the tickets, pull requests, documents, stories and plans a session is linked to",
		Long: `Shows what a session is linked to: what clued detected in its prompts and
commands and what was added by hand. --add and --remove change that first, and
may be given more than once. A ref is a web address, a ticket key (ACME-123),
owner/repo#7, or the id of a story or plan with its --kind. A link that was removed stays off the session, also when it is
detected again, until it is added.

The session is $CLAUDE_SESSION_ID when none is given, else the newest one
captured in the working directory.`,
		Args: cobra.MaximumNArgs(1),
	}
	change := func(ctx context.Context, _ session.Store, svc *query.Service) (any, error) {
		if args.SessionID == "" {
			args.SessionID = currentSession("")()
		}
		if args.SessionID == "" {
			docs, err := svc.FindSessions(ctx, query.FindSessionsArgs{Query: "^" + regexp.QuoteMeta(filepath.ToSlash(a.contextRoot())) + "$", Limit: 1})
			if err != nil {
				return nil, err
			}
			if len(docs) == 0 {
				return nil, errors.New("no session was captured in this directory; name one")
			}
			args.SessionID, _ = docs[0].String("session_id")
		}
		return svc.Links(ctx, args)
	}
	c.RunE = func(cmd *cobra.Command, positional []string) error {
		if (kind != "" || title != "") && len(add) != 1 {
			return a.sessionBadRequest("--kind and --title go with exactly one --add")
		}
		for _, ref := range add {
			args.Add = append(args.Add, query.LinkRef{Ref: ref, Kind: kind, Title: title})
		}
		if len(positional) == 1 {
			args.SessionID = positional[0]
		}
		if len(add)+len(args.Remove) > 0 {
			return a.storingAction(a.proc.SettleHere, change)(cmd, positional)
		}
		return a.sessionAction(change)(cmd, positional)
	}
	f := c.Flags()
	f.StringArrayVar(&add, "add", nil, "link the session to this ref")
	f.StringVar(&kind, "kind", "", "kind of the added link: ticket, pull_request, document, design, story, plan or link (default: from the ref)")
	f.StringVar(&title, "title", "", "title of the added link")
	f.StringArrayVar(&args.Remove, "remove", nil, "take this link off the session")
	return c
}
