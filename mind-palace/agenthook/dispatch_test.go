package agenthook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

// fakeAdapter decodes {"kind": "...", "pad": "..."} and encodes the merged
// response as JSON; it replies nothing for no opinion.
type fakeAdapter struct {
	name  string
	limit int
}

func (f fakeAdapter) Agent() string { return f.name }
func (f fakeAdapter) Decode(p []byte, now time.Time) (*Event, error) {
	var v struct{ Kind string }
	if err := json.Unmarshal(p, &v); err != nil {
		return nil, err
	}
	return &Event{Agent: f.name, Kind: Kind(v.Kind), Time: now}, nil
}
func (f fakeAdapter) Encode(ev *Event, r Response) ([]byte, error) { return json.Marshal(r) }
func (fakeAdapter) NoOpinion(*Event) []byte                        { return nil }
func (fakeAdapter) Capabilities() Capabilities {
	all := CapDeny | CapAsk | CapAllow | CapAddContext | CapSystemMessage
	return Capabilities{KindToolPre: all, KindPromptSubmitted: all}
}
func (f fakeAdapter) ContextLimit() int         { return f.limit }
func (fakeAdapter) NativeEvents() []string      { return nil }
func (fakeAdapter) KindOf(string) Kind          { return KindOther }
func (fakeAdapter) ToolNames(ToolKind) []string { return nil }

func newDisp(t *testing.T, agent string, limit int, ls ...Listener) (*Dispatcher, *[]string) {
	t.Helper()
	reg := &Registry{}
	for _, l := range ls {
		if l.Timeout == 0 {
			l.Timeout = time.Second
		}
		if err := reg.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	var logs []string
	return &Dispatcher{
		Registry: reg,
		Adapters: map[string]Adapter{agent: fakeAdapter{agent, limit}},
		Log:      func(s string) { logs = append(logs, s) },
		LogPath:  "hook.log",
	}, &logs
}

func run(d *Dispatcher, agent string, bg bool, payload string) string {
	var out bytes.Buffer
	d.Run(context.Background(), agent, bg, strings.NewReader(payload), &out)
	return out.String()
}

const prePayload = `{"kind":"tool.pre"}`

func ctxListener(name string, prio int, text string, seen *[]int) Listener {
	return Listener{Name: name, Priority: prio, Handle: func(ctx context.Context, ev *Event) (Response, error) {
		if seen != nil {
			*seen = append(*seen, ContextBudget(ctx))
		}
		return Response{Context: text}, nil
	}}
}

func TestRunsSyncListenersInPriorityOrderWithBudget(t *testing.T) {
	var seen []int
	d, _ := newDisp(t, "x", 100,
		ctxListener("second", 2, "bb", &seen),
		ctxListener("first", 1, strings.Repeat("a", 30), &seen))
	out := run(d, "x", false, prePayload)
	if len(seen) != 2 || seen[0] != 100 || seen[1] != 68 { // 100 - 30 - the 2-rune blank line
		t.Fatalf("budgets %v", seen)
	}
	var r Response
	if err := json.Unmarshal([]byte(out), &r); err != nil || !strings.HasPrefix(r.Context, "aaa") || !strings.HasSuffix(r.Context, "bb") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestBudgetCutsContextAtLimit(t *testing.T) {
	d, _ := newDisp(t, "x", 40, ctxListener("big", 1, strings.Repeat("é", 100), nil))
	var r Response
	if err := json.Unmarshal([]byte(run(d, "x", false, prePayload)), &r); err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(r.Context) || utf8.RuneCountInString(r.Context) != 40 || !strings.HasSuffix(r.Context, "[clued: cut]") {
		t.Fatalf("%q", r.Context)
	}
}

func TestTimedOutListenerIsNamedAndOthersStand(t *testing.T) {
	d, logs := newDisp(t, "x", 100,
		Listener{Name: "sleeper", Priority: 1, Timeout: 50 * time.Millisecond, Handle: func(ctx context.Context, ev *Event) (Response, error) {
			time.Sleep(300 * time.Millisecond)
			return Response{Permission: PermissionAllow}, nil
		}},
		Listener{Name: "denier", Priority: 2, Handle: func(context.Context, *Event) (Response, error) {
			return Response{Permission: PermissionDeny, Reason: "no"}, nil
		}})
	var r Response
	if err := json.Unmarshal([]byte(run(d, "x", false, prePayload)), &r); err != nil {
		t.Fatal(err)
	}
	if r.Permission != PermissionDeny || r.UserMessage != "clued: sleeper did not answer (timeout); see hook.log" {
		t.Fatalf("%+v", r)
	}
	if len(*logs) == 0 {
		t.Fatal("not logged")
	}
}

func TestPanicRecovered(t *testing.T) {
	d, _ := newDisp(t, "x", 100, Listener{Name: "boom", Handle: func(context.Context, *Event) (Response, error) { panic("x") }})
	var r Response
	if err := json.Unmarshal([]byte(run(d, "x", false, prePayload)), &r); err != nil || !strings.Contains(r.UserMessage, "boom did not answer (panic)") {
		t.Fatalf("%+v %v", r, err)
	}
}

// A panic value may hold hook content (a plan body, a secret): the log gets
// the fact, never the value.
func TestPanicValueStaysOutOfTheLog(t *testing.T) {
	d, logs := newDisp(t, "x", 100,
		Listener{Name: "boom", Handle: func(context.Context, *Event) (Response, error) { panic("PLAN BODY sk-secret") }},
		Listener{Name: "obs", Mode: Background, Observe: func(context.Context, *Event) error { panic("PLAN BODY sk-secret") }})
	run(d, "x", false, prePayload)
	run(d, "x", true, prePayload)
	d.Adapters["x"] = panicAdapter{fakeAdapter{"x", 100}, true, false}
	run(d, "x", false, prePayload)
	if len(*logs) < 3 {
		t.Fatalf("logs = %q, want a line per panic", *logs)
	}
	for _, l := range *logs {
		if strings.Contains(l, "PLAN BODY") || strings.Contains(l, "sk-secret") {
			t.Errorf("log line holds a panic value: %q", l)
		}
	}
}

func TestErrorListenerContributesNothing(t *testing.T) {
	d, _ := newDisp(t, "x", 100, Listener{Name: "bad", Handle: func(context.Context, *Event) (Response, error) {
		return Response{Permission: PermissionDeny, Context: "leak"}, errors.New("nope")
	}})
	var r Response
	if err := json.Unmarshal([]byte(run(d, "x", false, prePayload)), &r); err != nil {
		t.Fatal(err)
	}
	if r.Permission != PermissionNone || r.Context != "" || !strings.Contains(r.UserMessage, "bad did not answer (error)") {
		t.Fatalf("%+v", r)
	}
}

func TestBackgroundNeverWritesStdout(t *testing.T) {
	var ran, detached atomic.Int32
	d, _ := newDisp(t, "x", 100,
		Listener{Name: "obs", Mode: Background, Observe: func(context.Context, *Event) error { ran.Add(1); return nil }},
		Listener{Name: "obs2", Mode: Background, Observe: func(context.Context, *Event) error { panic("x") }},
		ctxListener("sync", 1, "c", nil))
	d.Detach = func(string, []byte) error { detached.Add(1); return nil }
	if out := run(d, "x", true, prePayload); out != "" {
		t.Fatalf("stdout %q", out)
	}
	if out := run(d, "x", true, "not json"); out != "" {
		t.Fatalf("stdout %q", out)
	}
	if ran.Load() != 1 || detached.Load() != 0 {
		t.Fatalf("ran %d detached %d", ran.Load(), detached.Load())
	}
}

func TestCodexDetachesOnlyWhenABackgroundListenerApplies(t *testing.T) {
	var calls atomic.Int32
	var gotAgent string
	var gotPayload []byte
	obs := Listener{Name: "obs", Mode: Background, Kinds: []Kind{KindToolPre}, Observe: func(context.Context, *Event) error { return nil }}
	d, _ := newDisp(t, "codex", 100, obs)
	d.Adapters["codex"] = detachingAdapter{fakeAdapter{"codex", 100}}
	d.Detach = func(a string, p []byte) error { calls.Add(1); gotAgent, gotPayload = a, p; return nil }
	run(d, "codex", false, `{"kind":"tool.post"}`)
	if calls.Load() != 0 {
		t.Fatal("detached without a matching listener")
	}
	run(d, "codex", false, prePayload)
	if calls.Load() != 1 || gotAgent != "codex" || string(gotPayload) != prePayload {
		t.Fatalf("%d %q %q", calls.Load(), gotAgent, gotPayload)
	}
	d2, _ := newDisp(t, "claude-code", 100, obs)
	d2.Detach = d.Detach
	run(d2, "claude-code", false, prePayload)
	if calls.Load() != 1 {
		t.Fatal("detached for another agent")
	}
}

func TestNoCaptureSkipsMarkedListeners(t *testing.T) {
	d, _ := newDisp(t, "x", 100,
		Listener{Name: "cap", SkipNoCapture: true, Handle: func(context.Context, *Event) (Response, error) {
			return Response{Context: "captured"}, nil
		}},
		ctxListener("plain", 2, "plain", nil))
	d.NoCapture = true
	if out := run(d, "x", false, prePayload); strings.Contains(out, "captured") || !strings.Contains(out, "plain") {
		t.Fatal(out)
	}
}

func TestUndecodableAndUnknownAgentGiveNoOpinion(t *testing.T) {
	d, logs := newDisp(t, "x", 100, ctxListener("l", 1, "c", nil))
	if out := run(d, "x", false, "garbage"); out != "" {
		t.Fatal(out)
	}
	if out := run(d, "nope", false, prePayload); out != "" {
		t.Fatal(out)
	}
	if len(*logs) != 2 {
		t.Fatalf("logs %v", *logs)
	}
	big := `{"kind":"tool.pre","pad":"` + strings.Repeat("a", MaxPayload) + `"}`
	if out := run(d, "x", false, big); out != "" {
		t.Fatal("over cap answered")
	}
	if len(*logs) != 3 {
		t.Fatalf("logs %v", *logs)
	}
}

func TestAcceptsSixteenMiBPayload(t *testing.T) {
	var got int
	d, _ := newDisp(t, "x", 100, Listener{Name: "l", Handle: func(context.Context, *Event) (Response, error) {
		got++
		return Response{}, nil
	}})
	head, tail := `{"kind":"tool.pre","pad":"`, `"}`
	payload := head + strings.Repeat("a", MaxPayload-len(head)-len(tail)) + tail
	if len(payload) != MaxPayload {
		t.Fatalf("len %d", len(payload))
	}
	run(d, "x", false, payload)
	if got != 1 {
		t.Fatal("listener did not run")
	}
}

func TestNoListenerChangesWorkingDirectory(t *testing.T) {
	before, _ := os.Getwd()
	var in, after string
	d, _ := newDisp(t, "x", 100, Listener{Name: "l", Handle: func(context.Context, *Event) (Response, error) {
		in, _ = os.Getwd()
		return Response{}, nil
	}})
	run(d, "x", false, prePayload)
	after, _ = os.Getwd()
	if in != before || after != before {
		t.Fatalf("%q %q %q", before, in, after)
	}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), "os.Chdir") {
			t.Errorf("%s calls os.Chdir", f)
		}
	}
}

func TestRegistryAddValidatesModeAndCopies(t *testing.T) {
	r := &Registry{}
	h := func(context.Context, *Event) (Response, error) { return Response{}, nil }
	if err := r.Add(Listener{Name: "m", Mode: 7, Timeout: time.Second, Handle: h}); err == nil {
		t.Fatal("bad mode accepted")
	}
	kinds := []Kind{KindToolPre}
	nt := map[string][]string{"x": {"a"}}
	if err := r.Add(Listener{Name: "c", Kinds: kinds, NativeTools: nt, Timeout: time.Second, Handle: h}); err != nil {
		t.Fatal(err)
	}
	kinds[0] = KindSessionEnd
	nt["x"][0] = "z"
	got := r.All()[0]
	if got.Kinds[0] != KindToolPre || got.NativeTools["x"][0] != "a" {
		t.Fatalf("aliased: %+v", got)
	}
}

type panicAdapter struct {
	fakeAdapter
	decode, encode bool
}

func (p panicAdapter) Decode(b []byte, now time.Time) (*Event, error) {
	if p.decode {
		panic("decode")
	}
	return p.fakeAdapter.Decode(b, now)
}
func (p panicAdapter) Encode(ev *Event, r Response) ([]byte, error) {
	if p.encode {
		panic("encode")
	}
	return p.fakeAdapter.Encode(ev, r)
}

func TestRunNeverPanics(t *testing.T) {
	for _, pa := range []panicAdapter{{fakeAdapter{"x", 100}, true, false}, {fakeAdapter{"x", 100}, false, true}} {
		d, logs := newDisp(t, "x", 100, ctxListener("l", 1, "c", nil))
		d.Adapters["x"] = pa
		if out := run(d, "x", false, prePayload); out != "" {
			t.Fatalf("stdout %q", out)
		}
		if len(*logs) == 0 {
			t.Fatal("not logged")
		}
	}
	d, _ := newDisp(t, "x", 100)
	d.Log = func(string) { panic("log") }
	run(d, "x", false, "garbage")
}

func TestCancelledParentIsNotATimeout(t *testing.T) {
	d, _ := newDisp(t, "x", 100, Listener{Name: "slow", Timeout: time.Minute, Handle: func(ctx context.Context, ev *Event) (Response, error) {
		<-ctx.Done()
		return Response{}, ctx.Err()
	}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	d.Run(ctx, "x", false, strings.NewReader(prePayload), &out)
	if strings.Contains(out.String(), "timeout") || !strings.Contains(out.String(), "cancelled") {
		t.Fatal(out.String())
	}
}

func TestResultAtDeadlineIsKept(t *testing.T) {
	o := call(context.Background(), 20*time.Millisecond, func(ctx context.Context) (Response, error) {
		<-ctx.Done()
		return Response{Context: "late"}, nil
	})
	if o.fail != "" || o.resp.Context != "late" {
		t.Fatalf("%+v", o)
	}
}

type detachingAdapter struct{ fakeAdapter }

func (detachingAdapter) DetachesBackground() bool { return true }

func TestDetachFollowsTheAdapterNotTheName(t *testing.T) {
	var calls int
	obs := Listener{Name: "obs", Mode: Background, Observe: func(context.Context, *Event) error { return nil }}
	d, _ := newDisp(t, "third", 100, obs)
	d.Adapters["third"] = detachingAdapter{fakeAdapter{"third", 100}}
	d.Detach = func(string, []byte) error { calls++; return nil }
	run(d, "third", false, prePayload)
	if calls != 1 {
		t.Fatal("no detach")
	}
}

// A listener's Prepare starts with the first listener, not at its own turn;
// its Handle still runs in priority order with the budget left to it.
func TestPreparedListenerWorksBesideTheEarlierOnes(t *testing.T) {
	started := make(chan struct{})
	var seen []int
	d, _ := newDisp(t, "x", 100,
		Listener{Name: "first", Priority: 1, Timeout: 5 * time.Second, Handle: func(ctx context.Context, _ *Event) (Response, error) {
			select {
			case <-started:
				return Response{Context: "aa"}, nil
			case <-ctx.Done():
				return Response{}, ctx.Err()
			}
		}},
		Listener{Name: "second", Priority: 2, Timeout: 5 * time.Second,
			Prepare: func(context.Context, *Event) (any, error) { close(started); return "bb", nil },
			Handle: func(ctx context.Context, _ *Event) (Response, error) {
				seen = append(seen, ContextBudget(ctx))
				v, err, ok := Prepared(ctx)
				if err != nil || !ok {
					t.Errorf("Prepared = %v %v %v", v, err, ok)
				}
				return Response{Context: v.(string)}, nil
			}})
	var r Response
	if err := json.Unmarshal([]byte(run(d, "x", false, prePayload)), &r); err != nil || r.Context != "aa\n\nbb" {
		t.Fatalf("%+v %v", r, err)
	}
	if len(seen) != 1 || seen[0] != 96 {
		t.Fatalf("budgets %v, want 96", seen)
	}
}

func TestPrepareFailuresAreNamedLikeHandleFailures(t *testing.T) {
	handle := func(ctx context.Context, _ *Event) (Response, error) {
		_, err, _ := Prepared(ctx)
		return Response{}, err
	}
	for want, l := range map[string]Listener{
		"p did not answer (panic)":   {Prepare: func(context.Context, *Event) (any, error) { panic("PLAN BODY") }},
		"p did not answer (error)":   {Prepare: func(context.Context, *Event) (any, error) { return nil, errors.New("nope") }},
		"p did not answer (timeout)": {Timeout: 30 * time.Millisecond, Prepare: func(context.Context, *Event) (any, error) { time.Sleep(300 * time.Millisecond); return nil, nil }},
	} {
		l.Name, l.Handle = "p", handle
		d, logs := newDisp(t, "x", 100, l)
		var r Response
		if err := json.Unmarshal([]byte(run(d, "x", false, prePayload)), &r); err != nil || !strings.Contains(r.UserMessage, want) {
			t.Errorf("%+v %v, want %q", r, err, want)
		}
		if s := strings.Join(*logs, "\n"); s == "" || strings.Contains(s, "PLAN BODY") {
			t.Errorf("log %q", s)
		}
	}
}

// Outside a dispatcher that prepared it, a Handle does the work itself.
func TestPreparedWithoutADispatcher(t *testing.T) {
	if _, _, ok := Prepared(context.Background()); ok {
		t.Fatal("nothing was prepared")
	}
}

func TestPrepareRunsOnlyForSelectedListeners(t *testing.T) {
	var ran atomic.Int32
	d, _ := newDisp(t, "x", 100, Listener{Name: "p", SkipNoCapture: true,
		Prepare: func(context.Context, *Event) (any, error) { ran.Add(1); return nil, nil },
		Handle:  func(context.Context, *Event) (Response, error) { return Response{}, nil }})
	d.NoCapture = true
	run(d, "x", false, prePayload)
	d.NoCapture = false
	run(d, "x", true, prePayload)
	if ran.Load() != 0 {
		t.Fatalf("prepared %d times", ran.Load())
	}
}

func TestBeforeRunsOnceAfterDecodingAndBeforeTheFirstListener(t *testing.T) {
	for _, background := range []bool{false, true} {
		var order []string
		handle := func(context.Context, *Event) (Response, error) {
			order = append(order, "handle")
			return Response{}, nil
		}
		l := Listener{Name: "l", Priority: 1, Handle: handle}
		if background {
			l = Listener{Name: "l", Mode: Background, Observe: func(context.Context, *Event) error {
				order = append(order, "observe")
				return nil
			}}
		}
		d, logs := newDisp(t, "x", 100, l)
		if !background {
			// A Prepare starts before every Handle, so it has to wait as well. It writes
			// order alone: the Handle of its listener waits for it.
			if err := d.Registry.Add(Listener{
				Name: "prepared", Priority: 0, Timeout: time.Second,
				Prepare: func(context.Context, *Event) (any, error) {
					order = append(order, "prepare")
					return nil, nil
				},
				Handle: func(ctx context.Context, _ *Event) (Response, error) {
					_, err, _ := Prepared(ctx)
					return Response{}, err
				},
			}); err != nil {
				t.Fatal(err)
			}
		}
		d.Before = func(_ context.Context, ev *Event, bg bool) {
			if ev == nil || ev.Kind != KindToolPre || bg != background {
				t.Errorf("Before got %+v, background %v", ev, bg)
			}
			order = append(order, "before")
		}
		run(d, "x", background, prePayload)
		want := "before prepare handle"
		if background {
			want = "before observe"
		}
		if got := strings.Join(order, " "); got != want || len(*logs) != 0 {
			t.Errorf("background %v: %q, want %q; log %q", background, got, want, *logs)
		}

		order = nil
		run(d, "x", background, "no JSON")
		if len(order) != 0 {
			t.Errorf("background %v: %q ran for a payload that does not decode", background, order)
		}
	}
}

func TestAPanicInBeforeStillAnswers(t *testing.T) {
	d, logs := newDisp(t, "x", 100, ctxListener("l", 1, "answer", nil))
	d.Before = func(context.Context, *Event, bool) { panic("sk-secret") }
	if out := run(d, "x", false, prePayload); !strings.Contains(out, "answer") {
		t.Errorf("reply = %q", out)
	}
	if len(*logs) != 1 || !strings.Contains((*logs)[0], "panic") || strings.Contains((*logs)[0], "sk-secret") {
		t.Errorf("log = %q, want one line without the value", *logs)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// after is a listener whose AfterReply notes its name in did.
func after(name string, prio int, did *[]string) Listener {
	return Listener{Name: name, Priority: prio, Handle: func(context.Context, *Event) (Response, error) {
		return Response{Context: name, AfterReply: func(context.Context) { *did = append(*did, name) }}, nil
	}}
}

func TestAfterReplyRunsOnceTheReplyIsWritten(t *testing.T) {
	var did []string
	d, logs := newDisp(t, "codex", 1000, after("b", 2, &did), after("a", 1, &did))
	d.Registry.ls = append(d.Registry.ls, Listener{Name: "capture", Mode: Background, Timeout: time.Second, Observe: func(context.Context, *Event) error { return nil }})
	d.Adapters = map[string]Adapter{"codex": detachingAdapter{fakeAdapter{"codex", 1000}}}
	d.Detach = func(string, []byte) error { did = append(did, "detach"); return nil }
	d.Run(t.Context(), "codex", false, strings.NewReader(prePayload), writerFunc(func(p []byte) (int, error) {
		did = append(did, "reply")
		return len(p), nil
	}))
	if got := strings.Join(did, " "); got != "reply a b detach" || len(*logs) != 0 {
		t.Errorf("order = %q, log = %q", got, *logs)
	}
}

type failingEncoder struct{ fakeAdapter }

func (failingEncoder) Encode(*Event, Response) ([]byte, error) { return nil, errors.New("no") }

// silent is an agent for which no opinion is no output.
type silent struct{ fakeAdapter }

func (silent) Encode(*Event, Response) ([]byte, error) { return nil, nil }

func TestAfterReplyRunsWhenThereIsNothingToSay(t *testing.T) {
	var did []string
	d, _ := newDisp(t, "claude-code", 1000, after("a", 1, &did))
	d.Adapters["claude-code"] = silent{}
	if out := run(d, "claude-code", false, prePayload); out != "" || len(did) != 1 {
		t.Errorf("reply %q, did %q", out, did)
	}
}

func TestAfterReplyDoesNotRunWithoutTheReply(t *testing.T) {
	ends := func(f func(context.Context) (Response, error)) Listener {
		return Listener{Name: "late", Priority: 2, Handle: func(ctx context.Context, _ *Event) (Response, error) { return f(ctx) }}
	}
	for name, tc := range map[string]struct {
		out     writerFunc
		adapter Adapter
		later   func(cancel func()) Listener
	}{
		"the write fails":     {out: func([]byte) (int, error) { return 0, errors.New("closed") }},
		"a part is written":   {out: func(p []byte) (int, error) { return len(p) / 2, nil }},
		"no reply is encoded": {adapter: failingEncoder{fakeAdapter{"claude-code", 1000}}},
		"a later listener was cancelled": {later: func(cancel func()) Listener {
			return ends(func(ctx context.Context) (Response, error) { cancel(); <-ctx.Done(); return Response{}, ctx.Err() })
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var did []string
			ls := []Listener{after("a", 1, &did)}
			if tc.later != nil {
				ls = append(ls, tc.later(cancel))
			}
			d, _ := newDisp(t, "claude-code", 1000, ls...)
			if tc.adapter != nil {
				d.Adapters["claude-code"] = tc.adapter
			}
			if tc.out == nil {
				tc.out = func(p []byte) (int, error) { return len(p), nil }
			}
			d.Run(ctx, "claude-code", false, strings.NewReader(prePayload), tc.out)
			if len(did) != 0 {
				t.Errorf("it ran: %q", did)
			}
		})
	}
}

// What a listener does after the reply is in the sum of the timeouts that an agent's own
// timeout has to cover.
func TestAfterReplyHasWhatIsLeftOfTheTimeout(t *testing.T) {
	const timeout, used = 300 * time.Millisecond, 100 * time.Millisecond
	lefts := make(chan time.Duration, 1)
	d, logs := newDisp(t, "claude-code", 1000, Listener{Name: "a", Timeout: timeout, Handle: func(context.Context, *Event) (Response, error) {
		time.Sleep(used)
		return Response{AfterReply: func(ctx context.Context) {
			at, _ := ctx.Deadline()
			lefts <- time.Until(at)
			select {} // and it is not waited for past that
		}}, nil
	}})
	began := time.Now()
	run(d, "claude-code", false, prePayload)
	took := time.Since(began)
	var left time.Duration
	select {
	case left = <-lefts:
	default: // it did not run
	}
	if left <= 0 || left > timeout-used || took > 2*timeout {
		t.Errorf("left %v of %v, the run took %v", left, timeout, took)
	}
	if len(*logs) != 1 || !strings.Contains((*logs)[0], "listener a: after the reply: timeout") {
		t.Errorf("log = %q", *logs)
	}
}

func TestAPanicAfterTheReplyIsContained(t *testing.T) {
	var did []string
	d, logs := newDisp(t, "claude-code", 1000, Listener{Name: "a", Priority: 1, Handle: func(context.Context, *Event) (Response, error) {
		return Response{AfterReply: func(context.Context) { panic("secret") }}, nil
	}}, after("b", 2, &did))
	if out := run(d, "claude-code", false, prePayload); !strings.Contains(out, `"Context":"b"`) {
		t.Errorf("reply = %q", out)
	}
	if len(did) != 1 || len(*logs) != 1 || !strings.Contains((*logs)[0], "panic") || strings.Contains((*logs)[0], "secret") {
		t.Errorf("did %q, log %q", did, *logs)
	}
}
