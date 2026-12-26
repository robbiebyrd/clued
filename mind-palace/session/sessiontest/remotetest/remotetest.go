// Package remotetest puts a session store behind the HTTP session API, for the
// tests of what reads it through remotesession: which requests it makes, on a
// slow connection too, and against a server from an earlier release.
package remotetest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/server/httpapi"
	"github.com/robbiebyrd/clued/mind-palace/server/sessionapi"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/remotesession"
)

// Server serves one account's part of a store. Set its fields before the
// first request.
type Server struct {
	// Old makes it a release from before POST /hook-events/query and the lists
	// of GET /sessions/{id}/full.
	Old bool
	// BytesPerSecond slows the answers down, 0 not at all.
	BytesPerSecond int
	// Before, when set, runs before a request is served.
	Before func(r *http.Request)

	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	requests []Request
}

// Request is one request the server answered.
type Request struct {
	// Route is the method and the path below sessionapi.Prefix, with the query
	// unless the server is Old: such a server ignores what it does not know.
	Route string
	// Bytes is the size of the answer.
	Bytes int
}

// New serves account's part of store.
func New(t *testing.T, store session.Store, account string) *Server {
	t.Helper()
	s := &Server{t: t}
	api := sessionapi.Handler(store, sessionapi.Options{TranscriptLines: true, Account: func(*http.Request) (string, bool) { return account, true }})
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Before != nil {
			s.Before(r)
		}
		out := &answer{ResponseWriter: w, perSecond: s.BytesPerSecond}
		path := strings.TrimPrefix(r.URL.Path, sessionapi.Prefix)
		route := r.Method + " " + path
		if r.URL.RawQuery != "" && !s.Old {
			route += "?" + r.URL.RawQuery
		}
		if s.Old {
			r.URL.RawQuery = strings.ReplaceAll(r.URL.RawQuery, "lists=", "unknown=")
		}
		if s.Old && path == "/hook-events/query" {
			httpapi.WriteError(out, http.StatusNotFound, sessionapi.KindNotFound, "no route")
		} else {
			api.ServeHTTP(out, r)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.requests = append(s.requests, Request{Route: route, Bytes: out.bytes})
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// Store is a client of the server whose requests may take timeout each, or
// remote.DefaultTimeout when it is 0.
func (s *Server) Store(timeout time.Duration) session.Store {
	s.t.Helper()
	c, err := remote.New(session.Config{ServerURL: s.srv.URL, ServerToken: "token"})
	if err != nil {
		s.t.Fatal(err)
	}
	if timeout > 0 {
		c.Timeout = timeout
	}
	return remotesession.New(c)
}

// Requests are the requests answered since the last call.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.requests
	s.requests = nil
	return out
}

// Count is how many of the requests went to route.
func Count(requests []Request, route string) (n int) {
	for _, r := range requests {
		if r.Route == route {
			n++
		}
	}
	return n
}

// answer counts the bytes of an answer and sends them at a rate.
type answer struct {
	http.ResponseWriter
	perSecond, bytes int
}

func (a *answer) Write(b []byte) (int, error) {
	a.bytes += len(b)
	if a.perSecond > 0 {
		time.Sleep(time.Duration(len(b)) * time.Second / time.Duration(a.perSecond))
	}
	return a.ResponseWriter.Write(b)
}
