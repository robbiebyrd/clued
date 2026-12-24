package daemon

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
	"github.com/robbiebyrd/clued/mind-palace/server/httpapi"
	"github.com/robbiebyrd/clued/mind-palace/server/projects"
	"github.com/robbiebyrd/clued/mind-palace/server/tickets"
	"github.com/robbiebyrd/clued/mind-palace/server/ws"
)

// The event routes the daemon serves when it has a hub (Options.Events).
const (
	// PathWS is the WebSocket of the open event protocol (topic mode only).
	PathWS = "/ws"
	// PathEvents is its SSE transport.
	PathEvents = "/api/v1/events"
	// PathTicket mints an event ticket (tickets.Path).
	PathTicket = tickets.Path
	// PathPublish is where local writers forward their events (POST, not
	// an event route: no token, and refused with any Origin).
	PathPublish = "/publish"

	// EventsTokenFile is the name of the token file in the config directory.
	EventsTokenFile = "events.token"
	// EventsPublishTokenFile is the publish-only token file next to it:
	// accepted on POST PathPublish only, so a local writer never holds (or
	// sends) the token that reads the account's events.
	EventsPublishTokenFile = "events.publish.token"

	ticketQuery   = "ticket"
	projectQuery  = "project"
	projectHeader = "X-Clued-Project"
	tokenBytes    = 32
)

func isEventPath(p string) bool {
	return p == PathWS || p == PathEvents || p == PathTicket
}

// eventSocket serves the daemon's event routes: loopback clients only,
// authenticated by the bearer token in the token file or by an event ticket
// minted with it.
type eventSocket struct {
	tokenPath string
	// publishPath is the publish-only token file (PublishTokenPath).
	publishPath string
	account     string
	tokenErr    error // a token file could not be made ready: every route answers 503
	tickets     *tickets.Store
	ws          http.Handler
	sse         http.Handler

	// ctx ends every open stream when end is called (shutdown).
	ctx context.Context
	end context.CancelFunc
}

func newEventSocket(hub events.Hub, tokenPath, account string) *eventSocket {
	s := &eventSocket{tokenPath: tokenPath, account: account}
	s.ctx, s.end = context.WithCancel(context.Background())
	if tokenPath == "" {
		s.tokenErr = errors.New("events token: no token path")
	} else {
		s.publishPath = PublishTokenPath(tokenPath)
		s.tokenErr = EnsureEventsToken(tokenPath)
		if s.tokenErr == nil {
			s.tokenErr = EnsureEventsToken(s.publishPath)
		}
	}
	// A ticket lives as long as the token that minted it is still the
	// token in the file.
	s.tickets = tickets.New(tickets.Options{Check: func(p auth.Principal) (auth.Principal, bool) {
		tok, ok := readEventsToken(s.tokenPath)
		if !ok {
			return auth.Principal{}, false
		}
		return p, subtle.ConstantTimeCompare([]byte(p.Name), []byte(principalName(tok))) == 1
	}})
	res := resolver{account: account}
	s.ws = ws.Handler(nil, nil, &ws.Options{Hub: hub, Resolver: res})
	s.sse = eventstream.SSEHandler(hub, res, eventstream.SSEOptions{})
	return s
}

// PublishTokenPath is the publish-only token file next to the event token
// file at eventsTokenPath.
func PublishTokenPath(eventsTokenPath string) string {
	return filepath.Join(filepath.Dir(eventsTokenPath), EventsPublishTokenFile)
}

// EnsureEventsToken makes the token file at path ready: created with 32
// random bytes in hex (mode 0600, its directory 0700) when it is missing or
// empty, and its mode tightened to 0600 when it is wider. A path that is not
// a regular file is an error. The token never appears in an error.
func EnsureEventsToken(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("events token: %w", err)
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return writeEventsToken(path)
	case err != nil:
		return fmt.Errorf("events token: %w", err)
	case !info.Mode().IsRegular():
		return fmt.Errorf("events token: %s is not a regular file", path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(path, 0o600); err != nil {
			return fmt.Errorf("events token: %w", err)
		}
	}
	if _, ok := readEventsToken(path); !ok {
		return writeEventsToken(path)
	}
	return nil
}

// writeEventsToken writes a new token through a 0600 temporary file renamed
// into place, so no reader sees a partial token or a wider mode.
func writeEventsToken(path string) error {
	var raw [tokenBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Errorf("events token: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".events.token-*")
	if err != nil {
		return fmt.Errorf("events token: %w", err)
	}
	name := tmp.Name()
	fail := func(err error) error {
		tmp.Close()
		os.Remove(name)
		return fmt.Errorf("events token: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.WriteString(hex.EncodeToString(raw[:]) + "\n"); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return fmt.Errorf("events token: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return fmt.Errorf("events token: %w", err)
	}
	return nil
}

// ReadEventsToken is the token the file at path holds now; false when it
// cannot be read or is empty. A local writer's forwarder reads the publish
// token (PublishTokenPath) with it, never the stream token. Never log it.
func ReadEventsToken(path string) (string, bool) { return readEventsToken(path) }

// readEventsToken is the token the file holds now; false when it cannot be
// read or is empty.
func readEventsToken(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	tok := strings.TrimSpace(string(b))
	return tok, tok != ""
}

// principalName names the daemon's principal after a digest of the token,
// so a ticket can tell whether the token that minted it is still current
// without holding the token itself.
func principalName(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return "events.token:" + hex.EncodeToString(sum[:])
}

// loopback reports whether the request came from a loopback address. The
// parsed IP decides (an IPv4-mapped IPv6 address included), never a string
// prefix.
func loopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackHost reports whether a request's Host is this machine's own name or
// a loopback address, with or without a port.
func loopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.TrimSuffix(strings.TrimPrefix(hostport, "["), "]")
	}
	ip := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}

func (s *eventSocket) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.serve(w, r, false) }

// serve answers an event route on the TCP address (loopback clients only)
// or on the daemon's socket (socket: only the user can open it), with the
// same token, ticket and Origin rules on both.
func (s *eventSocket) serve(w http.ResponseWriter, r *http.Request, socket bool) {
	if !socket && !loopback(r) {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden", "the daemon's event routes answer loopback clients only")
		return
	}
	if s.tokenErr != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, ws.KindUnavailable, "the daemon's event token is not available")
		return
	}
	if r.URL.Path == PathTicket {
		s.mint(w, r)
		return
	}
	s.stream(w, r)
}

// authenticate checks the bearer token against the token file's current
// contents, in constant time; a failure has been answered 401.
func (s *eventSocket) authenticate(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	raw, problem := auth.Bearer(r)
	if problem != "" {
		auth.Unauthorized(w, problem)
		return auth.Principal{}, false
	}
	tok, ok := readEventsToken(s.tokenPath)
	// Digests of equal length, so the comparison leaks nothing about the token's length.
	got, want := sha256.Sum256([]byte(raw)), sha256.Sum256([]byte(tok))
	if !ok || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		auth.Unauthorized(w, "unknown token")
		return auth.Principal{}, false
	}
	return auth.Principal{Name: principalName(tok), AccountID: s.account, Projects: []string{"*"}}, true
}

// publisher checks the bearer of POST PathPublish against the publish-only
// token file, in constant time (503 while the token files are not ready);
// the stream token is not accepted there, and the publish token is accepted
// nowhere else. A failure has been answered.
func (s *eventSocket) publisher(w http.ResponseWriter, r *http.Request) bool {
	if s.tokenErr != nil {
		httpapi.WriteError(w, http.StatusServiceUnavailable, ws.KindUnavailable, "the daemon's event token is not available")
		return false
	}
	raw, problem := auth.Bearer(r)
	if problem != "" {
		auth.Unauthorized(w, problem)
		return false
	}
	tok, ok := readEventsToken(s.publishPath)
	got, want := sha256.Sum256([]byte(raw)), sha256.Sum256([]byte(tok))
	if !ok || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		auth.Unauthorized(w, "unknown token")
		return false
	}
	return true
}

// mint answers POST PathTicket: the bearer token is required and any Origin
// is refused, so tickets are minted by non-browser code (an editor's
// extension host, a CLI) and handed to the page. The project is required.
// The ticket is never logged.
func (s *eventSocket) mint(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		httpapi.WriteError(w, http.StatusForbidden, "forbidden", "tickets are minted by non-browser clients only")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpapi.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST only")
		return
	}
	p, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	project := requestProject(r)
	switch {
	case project == "":
		httpapi.WriteError(w, http.StatusBadRequest, "invalid", "missing project: set the "+projectHeader+" header or ?project=")
		return
	case !projects.ValidSlug(project):
		httpapi.WriteError(w, http.StatusBadRequest, "invalid", "invalid project slug")
		return
	}
	t, expires, err := s.tickets.Mint(p, project)
	switch {
	case errors.Is(err, tickets.ErrFull):
		httpapi.WriteError(w, http.StatusTooManyRequests, "rate_limited", err.Error())
		return
	case err != nil:
		httpapi.WriteError(w, http.StatusInternalServerError, "internal", "could not mint a ticket")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpapi.WriteResult(w, http.StatusOK, map[string]any{"ticket": t, "expires_at": expires.UTC(), "project": project})
}

// stream answers GET PathWS and GET PathEvents. With ?ticket= a live ticket
// serves the request event-only and confined to the ticket's project (the
// ticket and project parameters removed, the project header set to the
// ticket's); any Origin is accepted then. Without one, a request carrying an
// Origin is refused and the bearer token is required.
func (s *eventSocket) stream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		httpapi.WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET only")
		return
	}
	// The stream ends with the client or with the daemon's shutdown.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	r = r.WithContext(ctx)
	q := r.URL.Query()
	var r2 *http.Request
	if q.Has(ticketQuery) {
		if r.URL.Path == PathEvents {
			// A page reads its failures too (never with credentials).
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		p, project, ok := s.tickets.Redeem(q.Get(ticketQuery))
		if !ok {
			auth.Unauthorized(w, "unknown or expired ticket")
			return
		}
		q.Del(ticketQuery)
		q.Del(projectQuery)
		r2 = r.Clone(auth.WithTicket(auth.WithPrincipal(r.Context(), p)))
		r2.URL.RawQuery = q.Encode()
		r2.URL.RawPath = ""
		r2.Header.Del("Authorization")
		r2.Header.Set(projectHeader, project)
	} else {
		if r.Header.Get("Origin") != "" {
			httpapi.WriteError(w, http.StatusForbidden, "forbidden", "a browser connects with an event ticket (POST "+PathTicket+")")
			return
		}
		p, ok := s.authenticate(w, r)
		if !ok {
			return
		}
		r2 = r.WithContext(auth.WithPrincipal(r.Context(), p))
	}
	if r.URL.Path == PathWS {
		s.ws.ServeHTTP(w, r2)
		return
	}
	s.sse.ServeHTTP(w, r2)
}

// requestProject is the project the request names: the X-Clued-Project
// header, else ?project=.
func requestProject(r *http.Request) string {
	if p := strings.TrimSpace(r.Header.Get(projectHeader)); p != "" {
		return p
	}
	return strings.TrimSpace(r.URL.Query().Get(projectQuery))
}

// resolver is the daemon's eventstream.Resolver: every event it publishes
// is its own account's, so the viewer is that account and the request's
// project (validated; empty when it names none), with no namespace, and no
// project is ever shared.
type resolver struct{ account string }

func (res resolver) Viewer(r *http.Request) (events.Viewer, error) {
	p := requestProject(r)
	if p != "" && !projects.ValidSlug(p) {
		return events.Viewer{}, fmt.Errorf("%w: invalid project slug", eventstream.ErrForbidden)
	}
	return events.Viewer{Account: res.account, Project: p}, nil
}

// Shared shares nothing: an account-scope selector naming projects narrows
// the account's own events to them.
func (resolver) Shared(context.Context, []string) (map[string]string, error) { return nil, nil }
