package ws

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
const maxTopicProjects = 32

// kindForbidden is the reply kind of a refused project or viewer.
const kindForbidden = "forbidden"

// topicState is a connection's topic mode: one stream, opened by the first
// topic subscribe, and the selectors added to it. Guarded by conn.mu.
type topicState struct {
	stream  *events.Stream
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
	if len(p.Projects) > maxTopicProjects {
		return cn.topicErr(resp, service.KindBadRequest, fmt.Sprintf("at most %d projects per subscription", maxTopicProjects))
	}
	cn.mu.Lock()
	full := len(cn.topics.sels) >= maxTopicSubs
	cn.mu.Unlock()
	if full {
		return cn.topicErr(resp, service.KindBadRequest, fmt.Sprintf("at most %d topic subscriptions per connection", maxTopicSubs))
	}
	sel := events.Selector{Topics: p.Topics, Types: p.Types, Subjects: p.Subjects, Projects: p.Projects, Scope: p.Scope}
	if err := sel.Validate(); err != nil {
		return cn.topicErr(resp, service.KindBadRequest, err.Error())
	}
	if sel.Scope == "" {
		sel.Scope = events.ScopeProject
	}
	if sel.Scope == events.ScopeAccount && len(sel.Projects) > 0 {
		shared, err := cn.opts.Resolver.Shared(ctx, sel.Projects)
		switch {
		case errors.Is(err, eventstream.ErrForbidden):
			return cn.topicErr(resp, kindForbidden, err.Error())
		case err != nil:
			return cn.topicErr(resp, service.KindStorage, err.Error())
		}
		sel.Shared = shared
	}
	// Resolve the viewer outside the lock (a resolver may call out).
	cn.mu.Lock()
	needViewer := cn.topics.stream == nil
	cn.mu.Unlock()
	var viewer events.Viewer
	if needViewer {
		v, err := cn.opts.Resolver.Viewer(cn.r)
		if err != nil {
			return cn.topicErr(resp, kindForbidden, err.Error())
		}
		viewer = v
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
		t.stream = cn.opts.Hub.Subscribe(viewer)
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
	if len(sel.Shared) > 0 && !t.recheck {
		t.recheck = true
		go eventstream.Recheck(cn.ctx, t.stream, cn.selectors, cn.opts.Resolver, cn.opts.Recheck)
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

// selectors is a copy of the connection's topic selectors, for Recheck.
func (cn *conn) selectors() []events.Selector {
	cn.mu.Lock()
	defer cn.mu.Unlock()
	out := make([]events.Selector, 0, len(cn.topics.sels))
	for _, id := range slices.Sorted(mapKeys(cn.topics.sels)) {
		out = append(out, cn.topics.sels[id])
	}
	return out
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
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
	if cn.ctx.Err() == nil {
		cn.c.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseTryAgainLater, "event stream closed"), time.Now().Add(cn.opts.WriteTimeout))
		cn.cancel()
	}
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
