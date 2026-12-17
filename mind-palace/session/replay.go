package session

import "context"

// replayKey marks a context whose writes replay history.
type replayKey struct{}

// WithReplay marks ctx as replaying what was captured before: backfill
// re-upserts every transcript line and the metadata derived from it. The
// writes still happen; the event decorator (session/sessionevents) publishes
// nothing for its idempotent upserts, inserts and meta writes, since they
// report nothing new. Deletes and live state changes publish whatever the
// mark says. A store that forwards
// writes to a clued server (session/remotesession) sends the mark as a
// request header, which the server turns back into it.
func WithReplay(ctx context.Context) context.Context {
	return context.WithValue(ctx, replayKey{}, true)
}

// IsReplay reports whether WithReplay marked ctx.
func IsReplay(ctx context.Context) bool {
	v, _ := ctx.Value(replayKey{}).(bool)
	return v
}
