package server

import (
	"bytes"
	"context"
	"net/http"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/robbiebyrd/clued/mind-palace/server/auth"
)

// mcpSessionHeader is the Streamable HTTP session header.
const mcpSessionHeader = "Mcp-Session-Id"

// sdkSessionMismatch is the body the go-sdk's Streamable HTTP handler
// writes, with 403, when a request names a session another user started.
var sdkSessionMismatch = []byte("session user mismatch")

// bindMCPSessions binds every HTTPS MCP session to the token that started
// it, with the go-sdk's own check: the request's principal (set by
// auth.Middleware, which already rejected a missing, unknown, revoked or
// expired token) is handed to the go-sdk as TokenInfo whose UserID is the
// token's identity (auth.TokenIdentity: account, name, TokenID). The
// go-sdk records it on initialize and refuses a later request on the
// session whose UserID differs. That refusal is answered as the go-sdk
// answers an unknown session, 404 "session not found", so a token learns
// nothing about the sessions of others; a client told 404 initializes a
// new session, under its own token.
func bindMCPSessions(next http.Handler) http.Handler {
	verify := func(ctx context.Context, _ string, _ *http.Request) (*mcpauth.TokenInfo, error) {
		p, ok := auth.FromContext(ctx)
		if !ok {
			return nil, mcpauth.ErrInvalidToken
		}
		return &mcpauth.TokenInfo{UserID: auth.TokenIdentity(p), Expiration: p.Expires}, nil
	}
	bound := mcpauth.RequireBearerToken(verify, &mcpauth.RequireBearerTokenOptions{AllowMissingExpiration: true})(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(mcpSessionHeader) == "" {
			bound.ServeHTTP(w, r)
			return
		}
		hw := &hideMismatch{ResponseWriter: w}
		bound.ServeHTTP(hw, r)
		hw.finish()
	})
}

// hideMismatch rewrites the go-sdk's 403 "session user mismatch" into the
// response it gives an unknown session. A 403 is held back until its body
// shows which it is; any other response passes through untouched.
type hideMismatch struct {
	http.ResponseWriter
	started bool // a status went out, or is held
	held    bool // a 403 is held back
	hidden  bool // the mismatch was answered as an unknown session
}

func (h *hideMismatch) WriteHeader(code int) {
	if h.started {
		return
	}
	h.started = true
	if code == http.StatusForbidden {
		h.held = true
		return
	}
	h.ResponseWriter.WriteHeader(code)
}

func (h *hideMismatch) Write(b []byte) (int, error) {
	if h.hidden {
		return len(b), nil
	}
	if h.held {
		h.held = false
		if bytes.HasPrefix(b, sdkSessionMismatch) {
			h.hidden = true
			http.Error(h.ResponseWriter, "session not found", http.StatusNotFound)
			return len(b), nil
		}
		h.ResponseWriter.WriteHeader(http.StatusForbidden)
	}
	h.started = true
	return h.ResponseWriter.Write(b)
}

// finish sends a 403 still held back (one that had no body).
func (h *hideMismatch) finish() {
	if h.held {
		h.held = false
		h.ResponseWriter.WriteHeader(http.StatusForbidden)
	}
}

// Flush flushes a streamed response; a held 403 goes out first.
func (h *hideMismatch) Flush() {
	if h.hidden {
		return
	}
	h.finish()
	if f, ok := h.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (h *hideMismatch) Unwrap() http.ResponseWriter { return h.ResponseWriter }
