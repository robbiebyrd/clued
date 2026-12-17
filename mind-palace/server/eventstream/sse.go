package eventstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/auth"
	"github.com/robbiebyrd/clued/mind-palace/server/httpapi"
	"github.com/robbiebyrd/clued/mind-palace/service"
)

// Defaults of SSEOptions.
const (
	DefaultSSEKeepalive    = 25 * time.Second
	DefaultSSEWriteTimeout = 10 * time.Second
)

// kindForbidden is the envelope kind of a refused viewer or project.
const kindForbidden = "forbidden"

// SSEOptions configures SSEHandler; zero values take the defaults.
type SSEOptions struct {
	// Recheck is how often the shared projects of an account-scope stream
	// are checked again (DefaultRecheck).
	Recheck time.Duration
	// Keepalive is how often a comment line is sent on an idle stream
	// (DefaultSSEKeepalive).
	Keepalive time.Duration
	// WriteTimeout bounds each write to the client (DefaultSSEWriteTimeout),
	// so a client that stops reading does not hold its stream.
	WriteTimeout time.Duration
}

// SSEHandler serves the open event protocol's SSE transport: one topic
// subscription per request, from the query parameters topics, types,
// subjects and projects (comma lists, or repeated) and scope, resumed from
// the Last-Event-ID header or, without one, ?since=<epoch>:<seq>. The
// subscription is checked as on every transport (Check, the viewer from
// res, Authorize) before the response starts, and a refusal answers in the
// httpapi envelope: 400 BadRequest, 403 forbidden, 500 StorageError.
//
// The stream starts with `event: ready` whose data is {epoch, seq, topics,
// scope}. Each hub event follows as `event: <type>`, `id: <epoch>:<seq>`
// and `data: <CloudEvent>`; control events (stream.gap, stream.resumed,
// stream.revoked) have no id line, so the Last-Event-ID an EventSource
// sends on reconnect always names a real event. The shared projects of an
// account-scope selector are rechecked every Recheck. A stream the hub
// closes ends the response. A request authenticated by an event ticket
// (auth.Ticketed) is answered with Access-Control-Allow-Origin: *. hub
// must not be nil; res nil is Default.
func SSEHandler(hub events.Hub, res Resolver, o SSEOptions) http.Handler {
	if o.Recheck <= 0 {
		o.Recheck = DefaultRecheck
	}
	if o.Keepalive <= 0 {
		o.Keepalive = DefaultSSEKeepalive
	}
	if o.WriteTimeout <= 0 {
		o.WriteTimeout = DefaultSSEWriteTimeout
	}
	if res == nil {
		res = Default{}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth.Ticketed(r.Context()) {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		serveSSE(w, r, hub, res, o)
	})
}

func serveSSE(w http.ResponseWriter, r *http.Request, hub events.Hub, res Resolver, o SSEOptions) {
	badRequest := func(msg string) {
		httpapi.WriteError(w, http.StatusBadRequest, service.KindBadRequest, msg)
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		badRequest("streaming not supported")
		return
	}
	q := r.URL.Query()
	sel := events.Selector{
		Topics:   queryList(q["topics"]),
		Types:    queryList(q["types"]),
		Subjects: queryList(q["subjects"]),
		Projects: queryList(q["projects"]),
		Scope:    strings.TrimSpace(q.Get("scope")),
	}
	var since *events.Position
	pos := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if pos == "" {
		pos = strings.TrimSpace(q.Get("since"))
	}
	if pos != "" {
		p, err := events.ParsePosition(pos)
		if err != nil {
			badRequest(err.Error())
			return
		}
		since = &p
	}
	if err := Check(&sel); err != nil {
		badRequest(err.Error())
		return
	}
	viewer, err := res.Viewer(r)
	if err != nil {
		httpapi.WriteError(w, http.StatusForbidden, kindForbidden, err.Error())
		return
	}
	switch err := Authorize(r.Context(), res, viewer, &sel); {
	case errors.Is(err, ErrForbidden):
		httpapi.WriteError(w, http.StatusForbidden, kindForbidden, err.Error())
		return
	case err != nil:
		httpapi.WriteError(w, http.StatusInternalServerError, service.KindStorage, err.Error())
		return
	}

	st, err := hub.Open(viewer)
	if err != nil {
		httpapi.WriteError(w, http.StatusTooManyRequests, "rate_limited", err.Error())
		return
	}
	defer st.Close()
	if _, err := st.Add(sel, since); err != nil {
		if errors.Is(err, events.ErrInvalidSelector) {
			badRequest(err.Error())
		} else {
			httpapi.WriteError(w, http.StatusInternalServerError, service.KindStorage, err.Error())
		}
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Every stream is rechecked: shared projects, and the token behind it
	// (revoked: the stream ends).
	go Recheck(ctx, st, res, o.Recheck)

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	write := func(frame string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(o.WriteTimeout)) // unsupported: no deadline
		if _, err := fmt.Fprint(w, frame); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	readyData, _ := json.Marshal(map[string]any{
		"epoch": hub.Epoch(), "seq": st.Last().Seq, "topics": sel.Topics, "scope": sel.Scope,
	})
	if !write("event: ready\ndata: " + string(readyData) + "\n\n") {
		return
	}
	keepalive := time.NewTicker(o.Keepalive)
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-keepalive.C:
			if !write(": keepalive\n\n") {
				return
			}
		case e, ok := <-st.C:
			if !ok {
				return // the hub closed the stream: the client reconnects and resumes
			}
			frame, err := sseFrame(e)
			if err != nil {
				continue // the hub refuses events that do not encode
			}
			if !write(frame) {
				return
			}
		}
	}
}

// sseFrame renders one event. Only a hub event (cluedseq > 0) has an id
// line; a control event has none, so it never moves Last-Event-ID.
func sseFrame(e events.CloudEvent) (string, error) {
	data, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("event: ")
	b.WriteString(e.Type)
	b.WriteString("\n")
	if e.Seq > 0 {
		b.WriteString("id: ")
		b.WriteString(events.Position{Epoch: e.Epoch, Seq: e.Seq}.String())
		b.WriteString("\n")
	}
	b.WriteString("data: ")
	b.Write(data)
	b.WriteString("\n\n")
	return b.String(), nil
}

// queryList reads a list parameter: comma-separated, possibly repeated;
// blanks are dropped.
func queryList(vs []string) []string {
	var out []string
	for _, v := range vs {
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
	}
	return out
}
