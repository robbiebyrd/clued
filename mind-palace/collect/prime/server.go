package prime

import (
	"context"

	"github.com/robbiebyrd/clued/mind-palace/collect/ctxsource"
	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

// WhoamiPath is the clued server's connectivity probe.
const WhoamiPath = ctxsource.WhoamiPath

// Principal is what the server answers to GET /api/v1/whoami.
type Principal = ctxsource.Principal

// Whoami asks the server c talks to who its token is.
func Whoami(ctx context.Context, c *remote.Client) (Principal, error) {
	return ctxsource.Whoami(ctx, c)
}

// ServerHealthy reports whether the server c talks to accepts its token.
func ServerHealthy(ctx context.Context, c *remote.Client) bool {
	return ctxsource.ServerHealthy(ctx, c)
}

// DaemonHealthy reports whether the clued daemon answers GET /health at ep
// (its Unix socket; 127.0.0.1:port on Windows) within one second.
func DaemonHealthy(ctx context.Context, ep daemonsock.Endpoint) bool {
	return ctxsource.DaemonHealthy(ctx, ep)
}
