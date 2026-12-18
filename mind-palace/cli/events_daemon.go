package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/server/ws"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/daemon"
	"github.com/robbiebyrd/clued/mind-palace/session/daemonsock"
)

// Reconnect delays of tailDaemon after a connection it had drops.
const (
	daemonTailBackoffMin = 100 * time.Millisecond
	daemonTailBackoffMax = 5 * time.Second
)

// daemonTailOptions is the topic subscription of tailDaemon: the selector
// of a WebSocket subscribe and the position to resume from (nil: from now).
// No Topics means "*" (every topic but hook and transcript), as in the
// remote `events tail`; an empty Scope is account scope, since the
// daemon's events are all the local account's.
type daemonTailOptions struct {
	Topics, Types, Subjects, Projects []string
	Scope                             string
	Since                             *events.Position
}

// eventsTokenPath is the daemon's event token file: events.token in the
// directory of the clued config file (the one TokenCache sits in).
func eventsTokenPath(cfg session.Config) string {
	base := cfg.TokenCache
	if base == "" {
		base = session.DefaultConfigPath()
	}
	return filepath.Join(filepath.Dir(base), daemon.EventsTokenFile)
}

// errTailFatal marks a failure a reconnect would not cure; err is a
// *service.Error.
type errTailFatal struct{ err error }

func (e errTailFatal) Error() string { return e.err.Error() }
func (e errTailFatal) Unwrap() error { return e.err }

// tailDaemon follows the local daemon's event stream (/ws over its Unix
// socket, so the bearer token from the token file never goes to the TCP
// port; ws://127.0.0.1:<port>/ws on Windows only) and prints each CloudEvent it
// receives as one line of JSON, control events included. When a connection
// that had subscribed drops, it reconnects (100 ms, doubling to 5 s),
// resuming after the last event printed, until ctx ends; then it returns
// nil. Failures are *service.Error: a refused token is "unauthorized" or
// "forbidden", a refused subscription keeps the daemon's kind, and a
// missing token file or a first connection that fails is ConnectError. The
// token never appears in one.
func tailDaemon(ctx context.Context, cfg session.Config, o daemonTailOptions, out io.Writer) error {
	t := &daemonTail{
		url:       fmt.Sprintf("ws://127.0.0.1:%d%s", cfg.Port, daemon.PathWS),
		tokenPath: eventsTokenPath(cfg),
		opts:      o,
		out:       json.NewEncoder(out),
	}
	t.out.SetEscapeHTML(false)
	if ep := cfg.DaemonEndpoint(); !ep.TCP() {
		if ep.Socket == "" {
			return &service.Error{Kind: kindConnect, Message: "no daemon socket configured"}
		}
		t.url = "ws://" + daemonsock.SocketHost + daemon.PathWS
		t.dial = daemonsock.Dial(ep.Socket)
	}
	if o.Since != nil {
		since := *o.Since
		t.since = &since
	}
	if len(t.opts.Topics) == 0 {
		t.opts.Topics = []string{"*"}
	}
	if t.opts.Scope == "" {
		t.opts.Scope = events.ScopeAccount
	}
	backoff := daemonTailBackoffMin
	for {
		err := t.once(ctx)
		if ctx.Err() != nil {
			return nil
		}
		var fatal errTailFatal
		if errors.As(err, &fatal) {
			return fatal.err
		}
		if !t.subscribed {
			return &service.Error{Kind: kindConnect, Message: err.Error()}
		}
		if t.fresh {
			backoff = daemonTailBackoffMin
		}
		t.fresh = false
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, daemonTailBackoffMax)
	}
}

type daemonTail struct {
	url, tokenPath string
	// dial, when set, connects to the daemon's socket whatever the URL says.
	dial       func(ctx context.Context, network, addr string) (net.Conn, error)
	opts       daemonTailOptions
	out        *json.Encoder // one event per line, compact as the daemon sent it
	since      *events.Position
	subscribed bool // a subscription has succeeded once
	fresh      bool // the last connection subscribed
}

// tailSubID is the id of the tail's subscribe request.
const tailSubID = `"tail"`

// once runs one connection: dial, subscribe, print until it fails.
func (t *daemonTail) once(ctx context.Context) error {
	raw, err := os.ReadFile(t.tokenPath)
	tok := strings.TrimSpace(string(raw))
	if err == nil && tok == "" {
		err = errors.New("empty file")
	}
	if err != nil {
		return errTailFatal{&service.Error{Kind: kindConnect, Message: fmt.Sprintf("read the daemon's event token (is the daemon running?): %v", err)}}
	}
	d := websocket.Dialer{Subprotocols: []string{ws.Subprotocol}, HandshakeTimeout: 10 * time.Second, NetDialContext: t.dial}
	c, res, err := d.DialContext(ctx, t.url, http.Header{"Authorization": {"Bearer " + tok}})
	if err != nil {
		if res != nil && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
			kind := "unauthorized"
			if res.StatusCode == http.StatusForbidden {
				kind = "forbidden"
			}
			return errTailFatal{&service.Error{Kind: kind, Message: "the daemon refused the connection: " + res.Status}}
		}
		return fmt.Errorf("connect to the daemon at %s: %w", t.url, err)
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()

	params := map[string]any{"topics": t.opts.Topics, "scope": t.opts.Scope}
	for k, v := range map[string][]string{"types": t.opts.Types, "subjects": t.opts.Subjects, "projects": t.opts.Projects} {
		if len(v) > 0 {
			params[k] = v
		}
	}
	if t.since != nil {
		params["since"] = *t.since
	}
	if err := c.WriteJSON(map[string]any{"id": json.RawMessage(tailSubID), "op": "subscribe", "params": params}); err != nil {
		return err
	}
	for {
		_, data, err := c.ReadMessage()
		if err != nil {
			return err
		}
		var f struct {
			ID     json.RawMessage `json:"id"`
			OK     *bool           `json:"ok"`
			Error  *struct{ Kind, Message string }
			Result struct {
				Epoch string `json:"epoch"`
				Seq   int64  `json:"seq"`
			} `json:"result"`

			SpecVersion string `json:"specversion"`
			Seq         int64  `json:"cluedseq"`
			Epoch       string `json:"cluedepoch"`
		}
		if err := json.Unmarshal(data, &f); err != nil {
			continue
		}
		switch {
		case f.SpecVersion != "":
			if err := t.out.Encode(json.RawMessage(data)); err != nil {
				return errTailFatal{&service.Error{Kind: service.KindStorage, Message: "write: " + err.Error()}}
			}
			if f.Seq > 0 && f.Epoch != "" { // control events carry seq 0
				t.since = &events.Position{Epoch: f.Epoch, Seq: f.Seq}
			}
		case string(f.ID) == tailSubID && f.OK != nil:
			if !*f.OK {
				se := &service.Error{Kind: service.KindBadRequest, Message: "the daemon refused the subscription"}
				if f.Error != nil {
					if f.Error.Kind != "" {
						se.Kind = f.Error.Kind
					}
					se.Message += ": " + f.Error.Message
				}
				return errTailFatal{se}
			}
			t.subscribed, t.fresh = true, true
			if t.since == nil && f.Result.Epoch != "" {
				// The stream is complete through this position: a
				// reconnect resumes after it.
				t.since = &events.Position{Epoch: f.Result.Epoch, Seq: f.Result.Seq}
			}
		}
	}
}

// eventsTailDaemon is `events tail --daemon`: the flags as a
// daemonTailOptions, then tailDaemon on stdout until ctx ends.
func (a *App) eventsTailDaemon(ctx context.Context, cfg session.Config, o eventsTailOptions) error {
	opts := daemonTailOptions{Topics: o.Topics, Types: o.Types, Subjects: o.Subjects, Projects: o.Projects, Scope: o.Scope}
	if o.Since != "" {
		p, err := events.ParsePosition(o.Since)
		if err != nil {
			return a.fail(&service.Error{Kind: service.KindBadRequest, Message: err.Error()})
		}
		opts.Since = &p
	}
	if err := tailDaemon(ctx, cfg, opts, a.Stdout); err != nil && ctx.Err() == nil {
		return a.fail(err)
	}
	return nil
}
