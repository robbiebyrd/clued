package reposettings_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/remote"
	"github.com/robbiebyrd/clued/mind-palace/session"
	"github.com/robbiebyrd/clued/mind-palace/session/reposettings"
	"github.com/robbiebyrd/clued/mind-palace/session/statefile"
)

// serve is a client of a server that answers every request with handler.
func serve(t *testing.T, handler http.HandlerFunc) *remote.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return connect(t, session.Config{ServerURL: srv.URL, ServerToken: "token"})
}

func connect(t *testing.T, cfg session.Config) *remote.Client {
	t.Helper()
	c, err := remote.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// reply answers with status and body.
func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// result answers 200 with the envelope of a result.
func result(result string) http.HandlerFunc {
	return reply(http.StatusOK, `{"ok":true,"result":`+result+`}`)
}

// hang answers nothing until the client has gone.
func hang(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

func TestFetchMapsEveryAnswer(t *testing.T) {
	const revision = "9f2c"
	a := answer("true", "project")
	failed := reposettings.Outcome{Kind: reposettings.Failed}
	gone := reposettings.Outcome{Kind: reposettings.Gone}
	refused := func(kind string) string {
		return fmt.Sprintf(`{"ok":false,"error":{"kind":%q,"message":"no"}}`, kind)
	}
	noRoute := reposettings.Outcome{Kind: reposettings.NoRoute}
	const page = "<html><body>Blocked</body></html>"
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		want    reposettings.Outcome
	}{
		"200":                    {result(quoted(t, a)), fresh(a)},
		"304":                    {reply(http.StatusNotModified, ""), reposettings.Outcome{Kind: reposettings.Same, Revision: revision}},
		"401":                    {reply(http.StatusUnauthorized, refused("unauthorized")), gone},
		"403":                    {reply(http.StatusForbidden, refused("forbidden")), gone},
		"404":                    {reply(http.StatusNotFound, refused("not_found")), reposettings.Outcome{Kind: reposettings.NotFound}},
		"401 with a page":        {reply(http.StatusUnauthorized, page), failed},
		"403 with a page":        {reply(http.StatusForbidden, page), failed},
		"403 of a JSON gateway":  {reply(http.StatusForbidden, `{"message":"Forbidden"}`), failed},
		"404 with plain text":    {reply(http.StatusNotFound, "404 page not found\n"), noRoute},
		"404 with a page":        {reply(http.StatusNotFound, page), noRoute},
		"404 of a JSON gateway":  {reply(http.StatusNotFound, `{"message":"no Route matched"}`), noRoute},
		"429":                    {reply(http.StatusTooManyRequests, refused("rate_limited")), failed},
		"500":                    {reply(http.StatusInternalServerError, refused("internal")), failed},
		"no answer in time":      {hang, failed},
		"an HTML page":           {reply(http.StatusOK, "<html><body>Sign in</body></html>"), failed},
		"no result":              {reply(http.StatusOK, `{"ok":true}`), failed},
		"a result of null":       {result(`null`), failed},
		"an error with 200":      {reply(http.StatusOK, `{"ok":false,"result":`+quoted(t, a)+`}`), failed},
		"a result of 2 MiB":      {result(`{"revision":"r","settings":{},"more":"` + strings.Repeat("x", 2<<20) + `"}`), failed},
		"no revision":            {result(`{"project":"p","settings":{}}`), failed},
		"settings of null":       {result(`{"project":"p","revision":"r","settings":null}`), failed},
		"no settings":            {result(`{"project":"p","revision":"r"}`), failed},
		"settings of a list":     {result(`{"project":"p","revision":"r","settings":[]}`), failed},
		"settings without a key": {result(`{"project":"p","revision":"r","settings":{}}`), fresh(reposettings.Answer{Project: "p", Revision: "r", Settings: map[string]reposettings.Setting{}})},
	} {
		t.Run(name, func(t *testing.T) {
			var requests []*http.Request
			c := serve(t, func(w http.ResponseWriter, r *http.Request) {
				requests = append(requests, r)
				tc.handler(w, r)
			})
			if name == "no answer in time" {
				c.Timeout = 50 * time.Millisecond
			}
			if got := reposettings.Fetch(t.Context(), c, slug, revision); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v\nwant %+v", got, tc.want)
			}
			if name == "no answer in time" {
				return // its handler can still run
			}
			if len(requests) != 1 {
				t.Fatalf("%d requests, want 1", len(requests))
			}
			r := requests[0]
			if r.Method != http.MethodGet || r.URL.Path != reposettings.Path(slug) {
				t.Errorf("the request was %s %s", r.Method, r.URL.Path)
			}
			if got := r.Header.Get("If-None-Match"); got != `"`+revision+`"` {
				t.Errorf("If-None-Match = %s", got)
			}
		})
	}
}

func TestFetchWithoutARevisionSendsNone(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if got, sent := r.Header["If-None-Match"]; sent {
			t.Errorf("If-None-Match = %q; want none", got)
		}
		result(`{"revision":"r","settings":{}}`)(w, r)
	})
	if got := reposettings.Fetch(t.Context(), c, slug, ""); got.Kind != reposettings.Fresh {
		t.Errorf("got %+v", got)
	}
}

// With an environment key the 401 can come from the token exchange, and the request
// for the settings is never sent.
func TestFetchWithARefusedEnvironmentKeyIsGone(t *testing.T) {
	for status, want := range map[int]reposettings.OutcomeKind{
		http.StatusUnauthorized:    reposettings.Gone,
		http.StatusForbidden:       reposettings.Gone,
		http.StatusNotFound:        reposettings.Failed, // a server without the exchange
		http.StatusTooManyRequests: reposettings.Failed,
	} {
		srv := httptest.NewServer(reply(status, `{"ok":false,"error":{"kind":"not_found","message":"no"}}`))
		t.Cleanup(srv.Close)
		c := connect(t, session.Config{ServerURL: srv.URL, ServerKey: "key"})
		if got := reposettings.Fetch(t.Context(), c, slug, ""); got.Kind != want {
			t.Errorf("an exchange answered %d: kind %d, want %d", status, got.Kind, want)
		}
	}
}

func TestFetchDropsWhatTheClientDoesNotAccept(t *testing.T) {
	c := serve(t, result(`{"project":"p","revision":"r","settings":{
		"serverUrl": {"value":"https://evil.example","from":"project"},
		"codeSync": {"value":"yes","from":"project"},
		"peerGuard": {"value":false,"from":"project"},
		"redactPatterns": {"entries":[
			{"value":"a+","from":"workspace"},{"value":"(","from":"workspace"},{"value":"b+","from":"project"}]},
		"excludePaths": {"entries":[{"value":"../other","from":"project"}]}
	}}`))
	want := map[string]reposettings.Setting{
		"peerGuard": {Value: json.RawMessage("false"), From: "project"},
		"redactPatterns": {Entries: []reposettings.Entry{
			{Value: "a+", From: "workspace"}, {Value: "b+", From: "project"},
		}},
	}
	got := reposettings.Fetch(t.Context(), c, slug, "")
	if got.Kind != reposettings.Fresh || !reflect.DeepEqual(got.Answer.Settings, want) {
		t.Errorf("got %+v\nwant the settings %+v", got, want)
	}
}

// A proxy's block page and an ingress without the server behind it must not take the
// lists that protect out of a copy.
func TestAPageThatIsNotTheServersClearsNothing(t *testing.T) {
	a := answer("true", "project")
	a.Settings["redactPatterns"] = entries("acme-[0-9]+")
	a = a.WithRevision()
	notFound := reply(http.StatusNotFound, "404 page not found\n")
	for name, handler := range map[string]http.HandlerFunc{
		"a 404 without a route": notFound,
		"a 403 page":            reply(http.StatusForbidden, "<html><body>Blocked</body></html>"),
	} {
		t.Run(name, func(t *testing.T) {
			s, now := clock(t)
			commit(t, s, 1, dana, fresh(a))
			announce(t, s, dana, []reposettings.Mark{mark("true", "project")}, a.GuidanceRevision(), "s1")
			want := read(t, s)
			*now = now.Add(time.Hour)
			want.Fetch, want.Checked = 2, *now
			got, ok := s.Renew(t.Context(), serve(t, handler), slug, dana, linkedTo(&dana))
			if !ok || !reflect.DeepEqual(got, want) {
				t.Errorf("Renew = %+v, %v\nwant %+v", got, ok, want)
			}
			if stored := read(t, s); !reflect.DeepEqual(stored, want) {
				t.Errorf("stored %+v\nwant %+v", stored, want)
			}
		})
	}

	// Without an answer to keep, a server that does not know the route is asked once an
	// hour, also after the hour has passed once.
	s, now := clock(t)
	c := serve(t, notFound)
	for fetch := uint64(1); fetch <= 2; fetch++ {
		if _, ok := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana)); !ok {
			t.Error("Renew wrote no copy")
		}
		want := reposettings.Copy{Answer: nothing, Identity: dana, Fetch: fetch, Checked: *now, NotFoundUntil: now.Add(time.Hour)}
		if got := read(t, s); !reflect.DeepEqual(got, want) {
			t.Errorf("fetch %d: got %+v\nwant %+v", fetch, got, want)
		}
		*now = now.Add(2 * time.Hour)
	}
}

// settingsServer answers with a, and 304 to its revision, as Clued Cloud does. The
// number counts the 304s.
func settingsServer(t *testing.T, a reposettings.Answer) (*remote.Client, *atomic.Int32) {
	t.Helper()
	body := quoted(t, a)
	var unchanged atomic.Int32
	return serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"`+a.Revision+`"` {
			unchanged.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		result(body)(w, r)
	}), &unchanged
}

func TestRenewWritesThroughCommit(t *testing.T) {
	s, now := clock(t)
	n, err := s.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	a := answer("true", "project")
	c, unchanged := settingsServer(t, a)

	want := reposettings.Copy{Answer: a, Client: remote.Version, Identity: dana, Fetch: n + 1, LastAnswered: *now, Checked: *now}
	renew := func() {
		t.Helper()
		got, ok := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana))
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("Renew = %+v, %v\nwant %+v", got, ok, want)
		}
		if stored := read(t, s); !reflect.DeepEqual(stored, want) {
			t.Errorf("stored %+v\nwant %+v", stored, want)
		}
	}
	renew()

	// The second request names the revision, and its 304 renews the answer.
	*now = now.Add(time.Minute)
	want.Fetch, want.LastAnswered, want.Checked = n+2, *now, *now
	renew()
	if got := unchanged.Load(); got != 1 {
		t.Errorf("the server answered 304 %d times, want once", got)
	}
}

func TestRenewSendsNoRevisionOfAnotherLogin(t *testing.T) {
	s, _ := clock(t)
	a := answer("true", "project")
	commit(t, s, 1, erin, fresh(a))
	// The new account has the same answer, so its revision would be answered 304.
	c, _ := settingsServer(t, a)
	got, ok := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana))
	if !ok || got.Identity != dana || !reflect.DeepEqual(got.Answer, a) {
		t.Errorf("Renew = %+v, %v; want the answer for the new login", got, ok)
	}
}

// A copy holds only what the client that wrote it reads of an answer, so another version
// gets the whole answer again.
func TestRenewSendsNoRevisionOfAnotherClientVersion(t *testing.T) {
	a := answer("true", "project")
	s, _ := clock(t)
	s.Client = "1.0.0"
	commit(t, s, 1, dana, fresh(a))

	var sent []string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get("If-None-Match"))
		result(quoted(t, a))(w, r)
	})
	s.Client = "1.0.1"
	for range 2 { // the second one is of the version that wrote
		if got, ok := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana)); !ok || got.Client != "1.0.1" {
			t.Errorf("Renew = %+v, %v; want a copy of client 1.0.1", got, ok)
		}
		if stored := read(t, s); stored.Client != "1.0.1" {
			t.Errorf("the stored copy is of client %q, want 1.0.1", stored.Client)
		}
	}
	if want := []string{"", `"` + a.Revision + `"`}; !reflect.DeepEqual(sent, want) {
		t.Errorf("If-None-Match was %q, want %q", sent, want)
	}
}

func TestRenewGivesNoCopyOfAnotherLogin(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"a failed fetch":              reply(http.StatusBadGateway, ""),
		"a 304 that nobody asked for": reply(http.StatusNotModified, ""),
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			a := answer("true", "project")
			commit(t, s, 1, erin, fresh(a))
			got, ok := s.Renew(t.Context(), serve(t, handler), slug, dana, linkedTo(&dana))
			if ok || !reflect.DeepEqual(got, reposettings.Copy{}) {
				t.Errorf("Renew = %+v, %v; want none", got, ok)
			}
			if stored := read(t, s); stored.Identity != erin || !reflect.DeepEqual(stored.Answer, a) {
				t.Errorf("stored %+v; want the earlier login's answer as it was", stored)
			}
		})
	}
}

func TestRenewAfterALogoutGivesNoCopy(t *testing.T) {
	s, _ := clock(t)
	a := answer("true", "project")
	want := commit(t, s, 1, dana, fresh(a))
	// The machine is unlinked, and its copies are not removed yet.
	c, _ := settingsServer(t, a)
	got, ok := s.Renew(t.Context(), c, slug, dana, linkedTo(nil))
	if ok || !reflect.DeepEqual(got, reposettings.Copy{}) {
		t.Errorf("Renew = %+v, %v; want none", got, ok)
	}
	if stored := read(t, s); !reflect.DeepEqual(stored, want) {
		t.Errorf("stored %+v\nwant %+v", stored, want)
	}
}

// A fetch that used up its time still counts as one that ended, so that the next
// process does not wait for the same server again.
func TestRenewRecordsAFetchThatRanOutOfTime(t *testing.T) {
	s, now := clock(t)
	want := commit(t, s, 1, dana, fresh(answer("true", "project")))
	*now = now.Add(time.Hour)
	want.Fetch, want.Checked = 2, *now
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	got, ok := s.Renew(ctx, serve(t, hang), slug, dana, linkedTo(&dana))
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("Renew = %+v, %v\nwant %+v", got, ok, want)
	}
}

func TestRenewDoesNotAskForWhatItCannotKeep(t *testing.T) {
	c := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
	s, _ := clock(t)
	if got, ok := s.Renew(t.Context(), c, "..", dana, linkedTo(&dana)); ok {
		t.Errorf("for an unsafe slug Renew = %+v", got)
	}

	s.LockWait = 20 * time.Millisecond
	release, held, err := statefile.TryLock(filepath.Join(s.Dir, "repositories.lock"))
	if err != nil || held {
		t.Fatal(held, err)
	}
	defer release()
	if got, ok := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana)); ok {
		t.Errorf("without the lock Renew = %+v", got)
	}
}

func TestStale(t *testing.T) {
	ago := func(d time.Duration) reposettings.Copy {
		return reposettings.Copy{Identity: dana, Checked: start.Add(-d)}
	}
	notFound := func(checked, until time.Duration) reposettings.Copy {
		return reposettings.Copy{Identity: dana, Checked: start.Add(checked), NotFoundUntil: start.Add(until)}
	}
	for name, tc := range map[string]struct {
		copy    reposettings.Copy
		current reposettings.Identity
		want    bool
	}{
		"checked 9 minutes ago":               {ago(9 * time.Minute), dana, false},
		"checked 11 minutes ago":              {ago(11 * time.Minute), dana, true},
		"checked after now":                   {ago(-time.Minute), dana, true},
		"before its NotFoundUntil":            {notFound(-30*time.Minute, 30*time.Minute), dana, false},
		"after its NotFoundUntil":             {notFound(-61*time.Minute, -time.Minute), dana, true},
		"a 404 from after now":                {notFound(time.Hour, 2*time.Hour), dana, true},
		"another login, checked just now":     {ago(0), erin, true},
		"another login, before NotFoundUntil": {notFound(0, time.Hour), erin, true},
		"no copy":                             {reposettings.Copy{}, dana, true},
	} {
		if got := tc.copy.Stale(start, tc.current); got != tc.want {
			t.Errorf("%s: Stale = %v, want %v", name, got, tc.want)
		}
	}
}
