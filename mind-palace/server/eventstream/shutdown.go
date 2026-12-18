package eventstream

import "context"

type shutdownKey struct{}

// WithShutdown returns ctx carrying done, the context a server cancels when
// it shuts down. Nothing ends with it by itself: a stream opts in with
// UntilShutdown, so an ordinary request in flight still finishes.
func WithShutdown(ctx, done context.Context) context.Context {
	return context.WithValue(ctx, shutdownKey{}, done)
}

// UntilShutdown returns a context that ends with ctx or with the shutdown
// context ctx carries (WithShutdown), whichever comes first. A stream (a
// WebSocket, an SSE response, an MCP watch call) runs under it, so a
// shutdown ends it at once instead of waiting for it; without a shutdown
// context it ends with ctx alone. cancel releases it.
func UntilShutdown(ctx context.Context) (context.Context, context.CancelFunc) {
	done, _ := ctx.Value(shutdownKey{}).(context.Context)
	ctx, cancel := context.WithCancel(ctx)
	if done == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(done, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}
