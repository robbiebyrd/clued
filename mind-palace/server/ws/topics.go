package ws

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/eventstream"
	"github.com/robbiebyrd/clued/mind-palace/service"
)

// Subprotocol is the WebSocket subprotocol of the open event protocol; the
// handler echoes it when the client offers it.
const Subprotocol = "clued.events.v1"

// maxTopicSubs caps the topic subscriptions of one connection (the hub caps
// none, so the transport does).
const maxTopicSubs = 32

// maxTopicProjects caps the projects one subscribe may name.
const maxTopicProjects = eventstream.MaxProjects

// kindForbidden is the reply kind of a refused project or viewer.
const kindForbidden = "forbidden"

// kindUnauthorized is the reply kind of an operation whose token is gone
// (the socket then closes).
const kindUnauthorized = "unauthorized"

// kindRateLimited is the error kind of a subscribe the hub refused because
// the account holds too many open streams (events.ErrTooManyStreams).
const kindRateLimited = "rate_limited"

// KindUnavailable is the reply kind of a service operation or legacy
// subscribe on a socket with no palace (the session daemon's).
const KindUnavailable = "unavailable"

// topicState is a connection's topic mode: one stream, opened by the first
// topic subscribe, and the selectors added to it. Guarded by conn.mu.
type topicState struct {
	stream  *events.Stream
	viewer  events.Viewer
	sels    map[string]events.Selector
	recheck bool
}

func (cn *conn) topicErr(resp Response, kind, msg string) Response {
	resp.Error = &service.Error{Kind: kind, Message: msg}
	return resp
}

// topicSubscribe handles a subscribe whose params name topics.
func (cn *conn) topicSubscribe(ctx context.Context, resp Response, p subscribeParams) Response {
	if cn.opts.Hub == nil {
		return cn.topicErr(resp, service.KindBadRequest, "topic subscriptions are not enabled on this server")
	}
	cn.mu.Lock()
	full := len(cn.topics.sels) >= maxTopicSubs
	cn.mu.Unlock()
	if full {
		return cn.topicErr(resp, service.KindBadRequest, fmt.Sprintf("at most %d topic subscriptions per connection", maxTopicSubs))
	}
	sel := events.Selector{Topics: p.Topics, Types: p.Types, Subjects: p.Subjects, Projects: p.Projects, Scope: p.Scope}
	if err := eventstream.Check(&sel); err != nil {
		return cn.topicErr(resp, service.KindBadRequest, err.Error())
	}
	// Resolve the viewer outside the lock (a resolver may call out), once
	// per connection: the stream is opened for it.
	cn.mu.Lock()
	needViewer := cn.topics.stream == nil
	viewer := cn.topics.viewer
	cn.mu.Unlock()
	if needViewer {
		v, err := cn.opts.Resolver.Viewer(cn.r)
		if err != nil {
			return cn.topicErr(resp, kindForbidden, err.Error())
		}
		viewer = v
	}
	// A ticketed connection's account scope is its ticket's project only;
	// the shared projects an account-scope subscription names are resolved.
	switch err := eventstream.Authorize(ctx, cn.opts.Resolver, viewer, &sel); {
	case errors.Is(err, eventstream.ErrForbidden):
		return cn.topicErr(resp, kindForbidden, err.Error())
	case err != nil:
		return cn.topicErr(resp, service.KindStorage, err.Error())
	}

	cn.mu.Lock()
	defer cn.mu.Unlock()
	t := &cn.topics
	if len(t.sels) >= maxTopicSubs {
		return cn.topicErr(resp, service.KindBadRequest, fmt.Sprintf("at most %d topic subscriptions per connection", maxTopicSubs))
	}
	if t.stream == nil {
		if !needViewer {
			return cn.topicErr(resp, service.KindBadRequest, "connection is closing")
		}
		st, err := cn.opts.Hub.Open(viewer)
		if err != nil {
			return cn.topicErr(resp, kindRateLimited, err.Error())
		}
		t.stream = st
		t.viewer = viewer
		t.sels = map[string]events.Selector{}
		go cn.pump(t.stream)
	}
	id, err := t.stream.Add(sel, p.Since)
	switch {
	case errors.Is(err, events.ErrTooManyResumes):
		return cn.topicErr(resp, service.KindConflict, err.Error())
	case errors.Is(err, events.ErrInvalidSelector):
		return cn.topicErr(resp, service.KindBadRequest, err.Error())
	case err != nil:
		return cn.topicErr(resp, service.KindStorage, err.Error())
	}
	t.sels[id] = sel
	if !t.recheck {
		// Every topic stream is rechecked: shared projects, and the token
		// behind the connection (revoked: the stream ends).
		t.recheck = true
		go eventstream.Recheck(cn.ctx, t.stream, cn.opts.Resolver, cn.opts.Recheck)
	}
	resp.OK = true
	resp.Result = map[string]any{
		"subscription": id,
		"epoch":        cn.opts.Hub.Epoch(),
		"seq":          t.stream.Last().Seq,
		"topics":       sel.Topics,
		"scope":        sel.Scope,
	}
	return resp
}

// topicUnsubscribe handles an unsubscribe naming a subscription.
func (cn *conn) topicUnsubscribe(resp Response, id string) Response {
	cn.mu.Lock()
	defer cn.mu.Unlock()
	t := &cn.topics
	if _, ok := t.sels[id]; !ok || t.stream == nil || !t.stream.Remove(id) {
		return cn.topicErr(resp, service.KindNotFound, fmt.Sprintf("no subscription %q", id))
	}
	delete(t.sels, id)
	resp.OK = true
	resp.Result = map[string]any{"subscription": id, "removed": true}
	return resp
}

// pump hands the stream's events to the writer. A stream closed from under
// the connection (the hub shuts one whose reader fell too far behind) ends
// the connection with a close frame, so the client reconnects and resumes.
func (cn *conn) pump(st *events.Stream) {
	for e := range st.C {
		select {
		case cn.evt <- e:
		case <-cn.ctx.Done():
			return
		}
	}
	cn.endStream()
}

// endStream ends the connection as an event stream that ended from under it
// (the hub closed it, or its token was revoked): a CloseTryAgainLater close
// frame, so the client reconnects (and resumes, or is refused), then the
// connection's end. A connection already ending is left alone, and only
// the first call sends the frame.
func (cn *conn) endStream() { cn.endWith("event stream closed") }

// endWith is endStream with the close frame's reason.
func (cn *conn) endWith(reason string) {
	cn.ended.Do(func() {
		if cn.ctx.Err() == nil {
			cn.c.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseTryAgainLater, reason), time.Now().Add(cn.opts.WriteTimeout))
			cn.cancel()
		}
	})
}

// closeTopics closes the connection's stream, which ends pump.
func (cn *conn) closeTopics() {
	cn.cancel() // first, so pump takes the closed stream for the connection ending
	cn.mu.Lock()
	st := cn.topics.stream
	cn.topics.stream = nil
	cn.topics.sels = nil
	cn.mu.Unlock()
	if st != nil {
		st.Close()
	}
}
