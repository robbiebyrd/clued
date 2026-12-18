package ctxsource

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

// healthTimeout bounds one health probe.
const healthTimeout = time.Second

// WhoamiPath is the clued server's connectivity probe: it answers with the
// principal the bearer token resolves to.
const WhoamiPath = "/api/v1/whoami"

// Principal is what the server answers to GET /api/v1/whoami: the token's
// name, the account its writes are stamped with, the projects it may use
// and the server's version.
type Principal struct {
	Name      string   `json:"name"`
	AccountID string   `json:"account_id"`
	Projects  []string `json:"projects"`
	Version   string   `json:"version"`
	// Assignee is the provider:handle the server suggests for claims ("" when it has none).
	Assignee string `json:"assignee,omitempty"`
}

// Whoami asks the server c talks to who its token is. A rejected token is
// remote.ErrUnauthorized; a server that cannot be reached is the transport
// error.
func Whoami(ctx context.Context, c *remote.Client) (Principal, error) {
	var p Principal
	if err := c.Do(ctx, http.MethodGet, WhoamiPath, nil, &p); err != nil {
		return Principal{}, err
	}
	if p.Projects == nil {
		p.Projects = []string{}
	}
	return p, nil
}

// healthyServers remembers, per server (URL and token), the principal that
// answered the whoami probe in this process.
var healthyServers sync.Map

// ServerPrincipal asks the server c talks to who its token is, by GET
// /api/v1/whoami within one second, and reports whether it answered. A
// success is remembered for the rest of the process for that server and
// token, so a long-lived MCP server probes once; a failure is probed again
// on the next call.
func ServerPrincipal(ctx context.Context, c *remote.Client) (Principal, bool) {
	if c == nil {
		return Principal{}, false
	}
	key := c.BaseURL() + "\x00" + c.Token()
	if p, ok := healthyServers.Load(key); ok {
		return p.(Principal), true
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	p, err := Whoami(ctx, c)
	if err != nil {
		return Principal{}, false
	}
	healthyServers.Store(key, p)
	return p, true
}

// ServerHealthy is DaemonHealthy for remote mode: it reports whether the
// server c talks to accepts its token (ServerPrincipal).
func ServerHealthy(ctx context.Context, c *remote.Client) bool {
	_, ok := ServerPrincipal(ctx, c)
	return ok
}

// DaemonHealthy reports whether the clued daemon answers GET /health at ep
// within one second: on its Unix socket, or (Windows) on 127.0.0.1:port.
func DaemonHealthy(ctx context.Context, ep daemonsock.Endpoint) bool {
	return ep.Healthy(ctx)
}
