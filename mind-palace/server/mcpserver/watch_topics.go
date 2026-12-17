package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/ops"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
	"github.com/robbiebyrd/clued/mind-palace/service"
)

// Limits of one topic-mode watch call.
const (
	// maxWatchEvents is how many events one call returns; the rest stay in
	// the hub's ring for the call that resumes from next.
	maxWatchEvents = 500
	// watchSettle is how long the call keeps collecting after the first event.
	watchSettle = 100 * time.Millisecond
	// maxWatchProjects caps the projects one call may name.
	maxWatchProjects = 32
)

// watchTopics is watch with topics: a long-poll over the event hub. It opens
// a stream for the viewer, resumes it from since (from now when absent),
// collects up to maxWatchEvents events within the wait, closes the stream and
// returns the events with next, the position to pass as since to the next
// call. Control events do not move next; stream.gap is returned so the
// caller knows what it missed; stream.resumed is dropped.
func (s *Server) watchTopics(ctx context.Context, req *mcp.CallToolRequest, topics []string, timeout time.Duration) (*mcp.CallToolResult, error) {
	bad := func(msg string) (*mcp.CallToolResult, error) {
		return errorResult(&service.Error{Kind: service.KindBadRequest, Message: msg}), nil
	}
	if s.opts.Hub == nil {
		return bad("topic watching is not enabled on this server")
	}
	var p struct {
		Types    []string         `json:"types"`
		Subjects []string         `json:"subjects"`
		Scope    string           `json:"scope"`
		Projects []string         `json:"projects"`
		Since    *events.Position `json:"since"`
	}
	if err := json.Unmarshal(req.Params.Arguments, &p); err != nil {
		return bad(err.Error())
	}
	if len(p.Projects) > maxWatchProjects {
		return bad(fmt.Sprintf("at most %d projects per call", maxWatchProjects))
	}
	sel := events.Selector{Topics: topics, Types: p.Types, Subjects: p.Subjects, Projects: p.Projects, Scope: p.Scope}
	if err := sel.Validate(); err != nil {
		return bad(err.Error())
	}
	if sel.Scope == "" {
		sel.Scope = events.ScopeProject
	}
	res := s.opts.Resolver
	if res == nil {
		res = eventstream.Default{}
	}
	viewer, err := res.Viewer(requestOf(ctx, req))
	if err != nil {
		return errorResult(&service.Error{Kind: "forbidden", Message: err.Error()}), nil
	}
	if err := eventstream.ConfineTicketed(ctx, viewer, &sel); err != nil {
		return errorResult(&service.Error{Kind: "forbidden", Message: err.Error()}), nil
	}
	if sel.Scope == events.ScopeAccount && len(sel.Projects) > 0 {
		shared, err := res.Shared(ctx, sel.Projects)
		switch {
		case errors.Is(err, eventstream.ErrForbidden):
			return errorResult(&service.Error{Kind: "forbidden", Message: err.Error()}), nil
		case err != nil:
			return errorResult(&service.Error{Kind: service.KindStorage, Message: err.Error()}), nil
		}
		sel.Shared = shared
	}

	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > 10*time.Minute {
		timeout = 10 * time.Minute
	}
	st := s.opts.Hub.Subscribe(viewer)
	defer st.Close()
	if _, err := st.Add(sel, p.Since); err != nil {
		return errorResult(&service.Error{Kind: service.KindStorage, Message: err.Error()}), nil
	}
	epoch := s.opts.Hub.Epoch()
	// Last right after Add is the position the stream is complete through
	// whatever since was: since itself when the ring serves it, else (a gap)
	// the hub's seq. The caller's own since is never trusted for next.
	base := st.Last().Seq
	if sel.Scope == events.ScopeAccount && len(sel.Shared) > 0 {
		// A call may run for minutes: recheck the shared projects as a
		// long-lived subscription does, for the call's duration only.
		rc, stop := context.WithCancel(ctx)
		defer stop()
		go eventstream.Recheck(rc, st, res, s.opts.Recheck)
	}

	out := []events.CloudEvent{}
	var lastSeq int64
	var settle <-chan time.Time
	timer := time.NewTimer(timeout)
	defer timer.Stop()
collect:
	for len(out) < maxWatchEvents {
		select {
		case <-ctx.Done():
			return errorResult(ctx.Err()), nil
		case <-timer.C:
			break collect
		case <-settle:
			break collect
		case e, ok := <-st.C:
			if !ok {
				break collect
			}
			if e.Type == events.TypeStreamResumed {
				continue
			}
			out = append(out, e)
			if first, ok := overflowFirst(e); ok {
				// Events from first_seq on were dropped from this call's
				// queue but are in the ring: the next call replays them.
				lastSeq = first - 1
				break collect
			}
			if e.Type == events.TypeStreamRevoked {
				break collect
			}
			if !strings.HasPrefix(e.Type, events.TypePrefix+events.TopicStream+".") {
				lastSeq = e.Seq
			}
			if settle == nil {
				settle = time.After(watchSettle)
			}
		}
	}
	if lastSeq > 0 {
		base = lastSeq
	} else {
		// Nothing but control events came: the stream is complete through
		// Last, so the next call need not look at what it passed.
		base = max(base, st.Last().Seq)
	}
	return result(&ops.Result{Value: map[string]any{
		"events":   out,
		"next":     events.Position{Epoch: epoch, Seq: base},
		"timedOut": len(out) == 0,
	}})
}

// overflowFirst is first_seq of a stream.gap with reason overflow.
func overflowFirst(e events.CloudEvent) (int64, bool) {
	if e.Type != events.TypeStreamGap {
		return 0, false
	}
	var d struct {
		Reason   string `json:"reason"`
		FirstSeq int64  `json:"first_seq"`
	}
	if json.Unmarshal(e.Data, &d) != nil || d.Reason != events.GapOverflow || d.FirstSeq < 1 {
		return 0, false
	}
	return d.FirstSeq, true
}

// requestOf builds the request a eventstream.Resolver reads its viewer from:
// the call's context (which carries the principal) and the headers of the MCP
// HTTP request, none on stdio.
func requestOf(ctx context.Context, req *mcp.CallToolRequest) *http.Request {
	h := http.Header{}
	if req.Extra != nil && req.Extra.Header != nil {
		h = req.Extra.Header
	}
	return (&http.Request{Method: http.MethodPost, Header: h, URL: &url.URL{}}).WithContext(ctx)
}
