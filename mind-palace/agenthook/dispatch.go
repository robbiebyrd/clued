package agenthook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"
)

// MaxPayload is the most payload bytes a hook run reads: the daemon's
// maxBodyBytes, so anything the daemon would take still decodes here.
const MaxPayload = 16 << 20

// BackgroundDetacher is implemented by an adapter whose agent runs every hook
// synchronously (Codex): the dispatcher then hands the event's background
// listeners to a detached child instead of running them in the hook.
type BackgroundDetacher interface{ DetachesBackground() bool }

// Dispatcher runs the registered listeners for one hook payload. It never
// changes the working directory and never fails: every problem is logged and
// answered with the adapter's no-opinion reply.
type Dispatcher struct {
	Registry *Registry
	Adapters map[string]Adapter
	// Log gets one line per problem; nil discards.
	Log func(string)
	// LogPath names the log in the "see ..." hint of a contained failure;
	// `hook run` must pass the absolute <config dir>/hook.log.
	LogPath   string
	NoCapture bool
	// Before, when set, runs once for each event that decodes, before every
	// listener and its Prepare. It is waited for, unlike a listener past its
	// timeout: it has to return in time itself, also when its work hangs.
	Before func(ctx context.Context, ev *Event, background bool)
	// Detach starts the background run of a Codex event (hook run
	// --background) with the payload on its stdin; nil never detaches.
	Detach func(agent string, payload []byte) error
	// Now stamps the decoded event; nil is time.Now.
	Now func() time.Time
}

func (d *Dispatcher) logf(format string, a ...any) {
	defer func() { _ = recover() }() // a failing logger must not fail the hook
	if d.Log != nil {
		d.Log(fmt.Sprintf(format, a...))
	}
}

// Run reads one payload from stdin, runs the listeners of agent and writes
// the reply to stdout. A background run writes nothing.
func (d *Dispatcher) Run(ctx context.Context, agent string, background bool, stdin io.Reader, stdout io.Writer) {
	defer func() {
		// The panic value is left out of the log: it may hold what was being read.
		if recover() != nil {
			d.logf("%s: panic in dispatcher", agent)
		}
	}()
	ad, ok := d.Adapters[agent]
	if !ok {
		d.logf("unknown agent %q", agent)
		return
	}
	noOpinion := func(ev *Event) {
		if background {
			return
		}
		if b := ad.NoOpinion(ev); len(b) > 0 {
			_, _ = stdout.Write(b)
		}
	}
	payload, err := io.ReadAll(io.LimitReader(stdin, MaxPayload+1))
	if err != nil {
		d.logf("%s: reading payload: %v", agent, err)
		noOpinion(nil)
		return
	}
	if len(payload) > MaxPayload {
		d.logf("%s: payload over %d bytes", agent, MaxPayload)
		noOpinion(nil)
		return
	}
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	ev, err := ad.Decode(payload, now())
	if err != nil || ev == nil {
		d.logf("%s: decoding payload: %v", agent, err)
		noOpinion(nil)
		return
	}
	d.before(ctx, agent, ev, background)
	if background {
		d.runBackground(ctx, agent, ev)
		return
	}
	d.runSync(ctx, ad, ev, stdout)
	if bd, ok := ad.(BackgroundDetacher); ok && bd.DetachesBackground() && d.Detach != nil &&
		len(d.Registry.Select(ev, Background, d.NoCapture)) > 0 {
		if err := d.Detach(agent, payload); err != nil {
			d.logf("%s: detaching background run: %v", agent, err)
		}
	}
}

// before runs Before. A panic in it costs the listeners nothing but what it was
// to do for them.
func (d *Dispatcher) before(ctx context.Context, agent string, ev *Event, background bool) {
	defer func() {
		// The panic value is left out of the log: it may hold hook content.
		if recover() != nil {
			d.logf("%s: panic in the step before the listeners", agent)
		}
	}()
	if d.Before != nil {
		d.Before(ctx, ev, background)
	}
}

// outcome of one listener call.
type outcome struct {
	resp Response
	err  error
	// fail is "timeout", "error" or "panic" when the listener did not answer.
	fail string
}

// call runs fn under timeout in its own goroutine, recovering a panic. A
// listener that ignores its context is abandoned, not waited for.
func call(ctx context.Context, timeout time.Duration, fn func(context.Context) (Response, error)) outcome {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	done := make(chan outcome, 1)
	go func() {
		defer func() {
			// The panic value is left out of the log: it may hold hook content.
			if recover() != nil {
				done <- outcome{fail: "panic", err: errors.New("value withheld")}
			}
		}()
		r, err := fn(cctx)
		if errors.Is(err, errPrepareTimeout) {
			done <- outcome{fail: "timeout", err: err}
			return
		}
		if err != nil {
			done <- outcome{fail: "error", err: err}
			return
		}
		done <- outcome{resp: r}
	}()
	select {
	case o := <-done:
		if o.fail == "error" && ctx.Err() != nil {
			return outcome{fail: "cancelled", err: ctx.Err()}
		}
		return o
	case <-cctx.Done():
		select { // a result that arrived with the deadline wins
		case o := <-done:
			if o.fail == "error" && ctx.Err() != nil {
				return outcome{fail: "cancelled", err: ctx.Err()}
			}
			return o
		case <-time.After(5 * time.Millisecond):
		}
		if ctx.Err() != nil {
			return outcome{fail: "cancelled", err: ctx.Err()}
		}
		return outcome{fail: "timeout", err: cctx.Err()}
	}
}

// preparation is the running Prepare of one listener.
type preparation struct {
	ctx      context.Context
	done     chan struct{} // closed once the fields below are set
	value    any
	err      error
	panicked bool
}

type preparedKey struct{}

// errPrepareTimeout is a Prepare that outlived the listener's timeout.
var errPrepareTimeout = errors.New("the listener's Prepare timed out")

// prepare starts l's Prepare in its own goroutine, bounded by l.Timeout from
// now, and returns ctx carrying it for l's Handle. The returned function
// cancels it.
func prepare(ctx context.Context, l Listener, ev *Event) (context.Context, context.CancelFunc) {
	pctx, cancel := context.WithTimeout(ctx, l.Timeout)
	p := &preparation{ctx: pctx, done: make(chan struct{})}
	go func() {
		defer close(p.done)
		defer func() {
			// The panic value is left out: it may hold hook content.
			if recover() != nil {
				p.panicked = true
			}
		}()
		p.value, p.err = l.Prepare(pctx, ev)
	}()
	return context.WithValue(ctx, preparedKey{}, p), cancel
}

// Prepared waits for the result of the listener's Prepare. ok is false when
// nothing was prepared (a Handle called without a dispatcher), and the caller
// then does the work itself. A Prepare that panicked panics here, and one
// that outlived the listener's timeout is an error the dispatcher knows, so
// both are reported as the listener's own panic and timeout.
func Prepared(ctx context.Context) (value any, err error, ok bool) {
	p, ok := ctx.Value(preparedKey{}).(*preparation)
	if !ok {
		return nil, nil, false
	}
	select {
	case <-p.done:
	case <-p.ctx.Done():
		select { // a result that arrived with the deadline wins
		case <-p.done:
		default:
			if errors.Is(p.ctx.Err(), context.DeadlineExceeded) {
				return nil, errPrepareTimeout, true
			}
			return nil, p.ctx.Err(), true
		}
	}
	if p.panicked {
		panic("the listener's Prepare panicked")
	}
	return p.value, p.err, true
}

func (d *Dispatcher) runBackground(ctx context.Context, agent string, ev *Event) {
	for _, l := range d.Registry.Select(ev, Background, d.NoCapture) {
		o := call(ctx, l.Timeout, func(c context.Context) (Response, error) {
			return Response{}, l.Observe(c, ev)
		})
		if o.fail != "" {
			d.logf("%s: background listener %s: %s: %v", agent, l.Name, o.fail, o.err)
		}
	}
}

func (d *Dispatcher) runSync(ctx context.Context, ad Adapter, ev *Event, stdout io.Writer) {
	limit := ad.ContextLimit()
	used := 0
	var answers []Answer
	var after []afterReply
	listeners := d.Registry.Select(ev, Sync, d.NoCapture)
	ctxs := make([]context.Context, len(listeners))
	for i, l := range listeners {
		ctxs[i] = ctx
		if l.Prepare != nil {
			var cancel context.CancelFunc
			ctxs[i], cancel = prepare(ctx, l, ev)
			defer cancel()
		}
	}
	for i, l := range listeners {
		// Answers join with a blank line (2 runes) each: charge it up front,
		// so a full budget is not cut again by the final pass.
		sep := 0
		if used > 0 {
			sep = 2
		}
		left := max(limit-used-sep, 0)
		began := time.Now()
		o := call(WithContextBudget(ctxs[i], left), l.Timeout, func(c context.Context) (Response, error) {
			return l.Handle(c, ev)
		})
		if o.fail != "" {
			d.logf("%s: listener %s: %s: %v", ev.Agent, l.Name, o.fail, o.err)
			path := d.LogPath
			if path == "" {
				path = "hook.log"
			}
			answers = append(answers, Answer{Listener: l.Name, Response: Response{
				UserMessage: fmt.Sprintf("clued: %s did not answer (%s); see %s", l.Name, o.fail, path),
			}})
			continue
		}
		r := o.resp
		if r.Context != "" {
			r.Context = Cut(r.Context, left)
			used += len([]rune(r.Context)) + sep
		}
		if r.AfterReply != nil {
			after = append(after, afterReply{l.Name, l.Timeout - time.Since(began), r.AfterReply})
		}
		answers = append(answers, Answer{Listener: l.Name, Response: r})
	}
	merged := Merge(answers)
	// Each answer was cut already, so a second marker is possible here; cosmetic.
	merged.Context = Cut(merged.Context, limit)
	lowered, dropped := ad.Capabilities().Lower(ev.Kind, merged)
	if len(dropped) > 0 {
		d.logf("%s: %s: dropped %v", ev.Agent, ev.Kind, dropped)
	}
	out, err := ad.Encode(ev, lowered)
	if err != nil {
		d.logf("%s: encoding reply: %v", ev.Agent, err)
		out, after = ad.NoOpinion(ev), nil // which says nothing of the answers
	}
	if len(out) > 0 {
		if n, err := stdout.Write(out); err != nil || n < len(out) {
			d.logf("%s: %s: the reply was not written: %v", ev.Agent, ev.Kind, err)
			return
		}
	}
	d.runAfterReply(ctx, ev, after)
}

// afterReply is the AfterReply of one listener's answer, and the time it has.
type afterReply struct {
	listener string
	left     time.Duration
	run      func(context.Context)
}

// runAfterReply does what had to wait for the reply, which was written. A cancelled run is one
// that the agent has given up, so nobody reads that reply.
func (d *Dispatcher) runAfterReply(ctx context.Context, ev *Event, after []afterReply) {
	for _, a := range after {
		if ctx.Err() != nil || a.left <= 0 {
			d.logf("%s: listener %s: after the reply: not run", ev.Agent, a.listener)
			continue
		}
		o := call(ctx, a.left, func(c context.Context) (Response, error) {
			a.run(c)
			return Response{}, nil
		})
		if o.fail != "" {
			d.logf("%s: listener %s: after the reply: %s: %v", ev.Agent, a.listener, o.fail, o.err)
		}
	}
}
