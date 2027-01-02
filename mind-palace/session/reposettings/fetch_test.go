package reposettings_test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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

// renew renews the copy for id, which the machine is linked to.
func renew(t *testing.T, s reposettings.Store, c reposettings.Sender, id reposettings.Identity) reposettings.Copy {
	t.Helper()
	got, written, err := s.Renew(t.Context(), c, slug, id, linkedTo(&id))
	if err != nil || !written {
		t.Fatalf("Renew = %v, %v; want it written", written, err)
	}
	return got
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
	revised := func(revision string) http.HandlerFunc {
		return result(fmt.Sprintf(`{"project":"p","revision":%q,"settings":{}}`, revision))
	}
	longest := strings.Repeat("r", 128)
	ofWorkspace := func(id string) http.HandlerFunc {
		return result(fmt.Sprintf(`{"project":"p","workspace":"Acme","workspace_id":%s,"revision":"r","settings":{"codeSync":{"value":false,"from":"workspace"}}}`, quoted(t, id)))
	}
	longestID := strings.Repeat("w", reposettings.MaxWorkspaceID)
	workspaces := fresh(reposettings.Answer{Project: "p", Workspace: "Acme", WorkspaceID: longestID, Revision: "r", Settings: map[string]reposettings.Setting{"codeSync": from("workspace", "false")}})
	bare := func(revision string) reposettings.Outcome {
		return fresh(reposettings.Answer{Project: "p", Revision: revision, Settings: map[string]reposettings.Setting{}})
	}
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		want    reposettings.Outcome
	}{
		"200":                         {result(quoted(t, a)), fresh(a)},
		"304":                         {reply(http.StatusNotModified, ""), reposettings.Outcome{Kind: reposettings.Same, Revision: revision}},
		"401":                         {reply(http.StatusUnauthorized, refused("unauthorized")), gone},
		"403":                         {reply(http.StatusForbidden, refused("forbidden")), gone},
		"404":                         {reply(http.StatusNotFound, refused("not_found")), reposettings.Outcome{Kind: reposettings.NotFound}},
		"401 with a page":             {reply(http.StatusUnauthorized, page), failed},
		"403 with a page":             {reply(http.StatusForbidden, page), failed},
		"403 of a JSON gateway":       {reply(http.StatusForbidden, `{"message":"Forbidden"}`), failed},
		"404 with plain text":         {reply(http.StatusNotFound, "404 page not found\n"), noRoute},
		"404 with a page":             {reply(http.StatusNotFound, page), noRoute},
		"404 of a JSON gateway":       {reply(http.StatusNotFound, `{"message":"no Route matched"}`), noRoute},
		"429":                         {reply(http.StatusTooManyRequests, refused("rate_limited")), failed},
		"500":                         {reply(http.StatusInternalServerError, refused("internal")), failed},
		"no answer in time":           {hang, failed},
		"an HTML page":                {reply(http.StatusOK, "<html><body>Sign in</body></html>"), failed},
		"no result":                   {reply(http.StatusOK, `{"ok":true}`), failed},
		"a result of null":            {result(`null`), failed},
		"an error with 200":           {reply(http.StatusOK, `{"ok":false,"result":`+quoted(t, a)+`}`), failed},
		"a result of 2 MiB":           {result(`{"revision":"r","settings":{},"more":"` + strings.Repeat("x", 2<<20) + `"}`), failed},
		"no revision":                 {result(`{"project":"p","settings":{}}`), failed},
		"settings of null":            {result(`{"project":"p","revision":"r","settings":null}`), failed},
		"no settings":                 {result(`{"project":"p","revision":"r"}`), failed},
		"settings of a list":          {result(`{"project":"p","revision":"r","settings":[]}`), failed},
		"settings without a key":      {result(`{"project":"p","revision":"r","settings":{}}`), bare("r")},
		"a line feed in the revision": {revised("r\n"), failed},
		"a space in the revision":     {revised("r r"), failed},
		"a quote in the revision":     {revised(`r"r`), failed},
		"no ASCII in the revision":    {revised("é"), failed},
		"a revision of 129 bytes":     {revised(longest + "r"), failed},
		"a revision of 128 bytes":     {revised(longest), bare(longest)},
		"a workspace id of 128 bytes": {ofWorkspace(longestID), workspaces},
		"a workspace id of 129 bytes": {ofWorkspace(longestID + "w"), failed},
		"a line feed in the id":       {ofWorkspace("w1\n"), failed},
		"an ESC in the id":            {ofWorkspace("w1\x1b[2J"), failed},
		"a space in the id":           {ofWorkspace("w 1"), failed},
		"no ASCII in the id":          {ofWorkspace("wé"), failed},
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
func TestFetchWithARefusedEnvironmentKey(t *testing.T) {
	const envelope, page = `{"ok":false,"error":{"kind":"refused","message":"no"}}`, "<html><body>Blocked</body></html>"
	exchange := func(t *testing.T, status int, body string) *remote.Client {
		srv := httptest.NewServer(reply(status, body))
		t.Cleanup(srv.Close)
		return connect(t, session.Config{ServerURL: srv.URL, ServerKey: "key"})
	}
	for _, tc := range []struct {
		status int
		body   string
		want   reposettings.OutcomeKind
	}{
		{http.StatusUnauthorized, envelope, reposettings.Gone},
		{http.StatusForbidden, envelope, reposettings.Gone},
		{http.StatusUnauthorized, page, reposettings.Failed},
		{http.StatusForbidden, page, reposettings.Failed},
		{http.StatusNotFound, envelope, reposettings.Failed}, // a server without the exchange
		{http.StatusTooManyRequests, envelope, reposettings.Failed},
	} {
		if got := reposettings.Fetch(t.Context(), exchange(t, tc.status, tc.body), slug, ""); got.Kind != tc.want {
			t.Errorf("an exchange answered %d %s: kind %d, want %d", tc.status, tc.body, got.Kind, tc.want)
		}
	}

	a := answer("true", "project")
	a.Settings["redactPatterns"] = entries("acme-[0-9]+")
	a = a.WithRevision()
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		s, _ := clock(t)
		commit(t, s, 1, dana, fresh(a))
		if got := renew(t, s, exchange(t, status, page), dana); !reflect.DeepEqual(got.Answer, a) {
			t.Errorf("after an exchange that a page answered %d the copy holds %+v", status, got.Answer)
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
		"excludePaths": {"entries":[{"value":"../other","from":"project"},{"value":"`+strings.Repeat("a", reposettings.MaxPathBytes+1)+`","from":"project"}]}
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
			want.Checked = *now // and not Fetch: nothing of the server came
			want.Failed = name == "a 403 page"
			if got := renew(t, s, serve(t, handler), dana); !reflect.DeepEqual(got, want) {
				t.Errorf("Renew = %+v\nwant %+v", got, want)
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
	for range 2 {
		renew(t, s, c, dana)
		want := reposettings.Copy{Answer: nothing, Identity: dana, Checked: *now, NotFoundUntil: now.Add(time.Hour)}
		if got := read(t, s); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v\nwant %+v", got, want)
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
	wantRenewed := func() {
		t.Helper()
		if got := renew(t, s, c, dana); !reflect.DeepEqual(got, want) {
			t.Errorf("Renew = %+v\nwant %+v", got, want)
		}
		if stored := read(t, s); !reflect.DeepEqual(stored, want) {
			t.Errorf("stored %+v\nwant %+v", stored, want)
		}
	}
	wantRenewed()

	// The second request names the revision, and its 304 renews the answer.
	*now = now.Add(time.Minute)
	want.Fetch, want.LastAnswered, want.Checked = n+2, *now, *now
	wantRenewed()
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
	if got := renew(t, s, c, dana); got.Identity != dana || !reflect.DeepEqual(got.Answer, a) {
		t.Errorf("Renew = %+v; want the answer for the new login", got)
	}
}

// A number file that was restored from a backup must not have every renewal refused.
func TestANumberFileBehindACopyHealsAtTheFirstRefusal(t *testing.T) {
	s, _ := clock(t)
	commit(t, s, 1000, dana, fresh(answer("true", "project")))
	if err := os.WriteFile(filepath.Join(s.Dir, "repositories.seq"), []byte("5"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := answer("false", "project")
	c, _ := settingsServer(t, a)
	if got, written, err := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana)); written || err != nil {
		t.Fatalf("the first Renew = %+v, %v, %v; want it refused", got, written, err)
	}
	if got := renew(t, s, c, dana); got.Fetch != 1001 || !reflect.DeepEqual(got.Answer, a) {
		t.Errorf("the second Renew = %+v; want the answer as fetch 1001", got)
	}
}

func TestNoFileOfTheStoreHoldsACredential(t *testing.T) {
	a := answer("true", "project")
	var fail atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case fail.Load():
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == remote.PathTokenExchange:
			result(`{"token":"cle_exchanged","expires_at":"2100-01-01T00:00:00Z"}`)(w, r)
		default:
			result(quoted(t, a))(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, cfg := range map[string]session.Config{
		"a token":                          {ServerURL: srv.URL, ServerToken: "clt_token"},
		"a key and a login in the address": {ServerURL: strings.Replace(srv.URL, "://", "://robot:s3cret@", 1) + "/", ServerKey: "cle_key"},
	} {
		t.Run(name, func(t *testing.T) {
			fail.Store(false)
			cfg.ServerCAFile = ca
			s, _ := clock(t)
			c := connect(t, cfg)
			id, ok := reposettings.IdentityOf(cfg)
			if !ok {
				t.Fatal("not linked")
			}
			if got := renew(t, s, c, id); !reflect.DeepEqual(got.Answer, a) {
				t.Fatalf("Renew = %+v; want the answer", got)
			}
			d := yes()
			d.Identity = id
			decide(t, s, d)
			announce(t, s, id, []reposettings.Mark{mark("true", "project")}, a.GuidanceRevision(), "s1")
			fail.Store(true)
			renew(t, s, c, id)

			names := files(t, s.Dir)
			if len(names) < 3 { // the copy, the decisions and the number
				t.Errorf("the files are %q", names)
			}
			for _, name := range names {
				data, err := os.ReadFile(filepath.Join(s.Dir, name))
				if err != nil {
					t.Fatal(err)
				}
				for _, secret := range []string{"clt_token", "cle_key", "cle_exchanged", "s3cret"} {
					if strings.Contains(string(data), secret) {
						t.Errorf("%s holds %q:\n%s", name, secret, data)
					}
				}
			}
		})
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
		if got := renew(t, s, c, dana); got.Client != "1.0.1" {
			t.Errorf("Renew = %+v; want a copy of client 1.0.1", got)
		}
		if stored := read(t, s); stored.Client != "1.0.1" {
			t.Errorf("the stored copy is of client %q, want 1.0.1", stored.Client)
		}
	}
	if want := []string{"", `"` + a.Revision + `"`}; !reflect.DeepEqual(sent, want) {
		t.Errorf("If-None-Match was %q, want %q", sent, want)
	}
}

func TestRenewGivesNothingOfAnotherLogin(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"a failed fetch":              reply(http.StatusBadGateway, ""),
		"a 304 that nobody asked for": reply(http.StatusNotModified, ""),
	} {
		t.Run(name, func(t *testing.T) {
			s, now := clock(t)
			commit(t, s, 1, erin, fresh(answer("true", "project")))
			want := reposettings.Copy{Identity: dana, Fetch: 1, OthersFetch: true, Checked: *now, Failed: name == "a failed fetch"}
			if got := renew(t, s, serve(t, handler), dana); !reflect.DeepEqual(got, want) {
				t.Errorf("Renew = %+v\nwant %+v", got, want)
			}
			want.Answer = nothing
			if stored := read(t, s); !reflect.DeepEqual(stored, want) {
				t.Errorf("stored %+v\nwant %+v", stored, want)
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
	got, written, err := s.Renew(t.Context(), c, slug, dana, linkedTo(nil))
	if err != nil || written || !reflect.DeepEqual(got, reposettings.Copy{}) {
		t.Errorf("Renew = %+v, %v, %v; want none and no error", got, written, err)
	}
	if stored := read(t, s); !reflect.DeepEqual(stored, want) {
		t.Errorf("stored %+v\nwant %+v", stored, want)
	}
}

// After a logout that leaves the machine linked only the number tells that it was.
func TestRenewOfAMachineThatStaysLinkedWritesNothingAfterALogout(t *testing.T) {
	for name, later := range map[string]func(s reposettings.Store) error{
		"nothing since":      func(reposettings.Store) error { return nil },
		"another one begins": func(s reposettings.Store) error { _, err := s.Begin(t.Context()); return err },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := clock(t)
			s.Unkept = new(reposettings.Unkept)
			for range 3 {
				if _, err := s.Begin(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			a := answer("true", "project")
			c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				if err := errors.Join(s.Logout(t.Context()), later(s)); err != nil {
					t.Error(err)
				}
				raw, _ := json.Marshal(a)
				_, _ = w.Write([]byte(`{"ok":true,"result":` + string(raw) + `}`))
			})
			if got, written, err := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana)); !errors.Is(err, reposettings.ErrNotKept) || written || !reflect.DeepEqual(got, reposettings.Copy{}) {
				t.Errorf("Renew = %+v, %v, %v; want none, as the answer could not be kept", got, written, err)
			}
			// This process has the answer in hand, and tells nobody else of it.
			if c, ok := s.Read(slug); !ok || c.Answer.Revision != a.Revision {
				t.Errorf("Read = %+v, %v; want the answer", c, ok)
			}
			if err := s.Announce(t.Context(), slug, dana, nil, "", "sid"); !errors.Is(err, reposettings.ErrNotKept) {
				t.Errorf("Announce = %v, want nothing recorded of an answer that is not kept", err)
			}
			if _, err := os.Stat(filepath.Join(s.Dir, "repositories")); !os.IsNotExist(err) {
				t.Errorf("there is a folder of copies (%v)", err)
			}
			if _, written, err := s.Renew(t.Context(), serve(t, func(w http.ResponseWriter, _ *http.Request) {
				raw, _ := json.Marshal(a)
				_, _ = w.Write([]byte(`{"ok":true,"result":` + string(raw) + `}`))
			}), slug, dana, linkedTo(&dana)); err != nil || !written {
				t.Errorf("the next fetch = %v, %v; want it written", written, err)
			}
			if err := s.Announce(t.Context(), slug, dana, nil, "", "sid"); err != nil {
				t.Errorf("Announce of the copy on disk = %v", err)
			}
		})
	}
}

// A fetch that used up its time still counts as one that ended, so that the next
// process does not wait for the same server again.
func TestRenewRecordsAFetchThatRanOutOfTime(t *testing.T) {
	s, now := clock(t)
	want := commit(t, s, 1, dana, fresh(answer("true", "project")))
	*now = now.Add(time.Hour)
	want.Checked, want.Failed = *now, true // and not Fetch: an earlier fetch can still bring an answer
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	got, written, err := s.Renew(ctx, serve(t, hang), slug, dana, linkedTo(&dana))
	if err != nil || !written || !reflect.DeepEqual(got, want) {
		t.Errorf("Renew = %+v, %v, %v\nwant %+v", got, written, err, want)
	}
}

func TestRenewDoesNotAskForWhatItCannotKeep(t *testing.T) {
	c := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
	s, _ := clock(t)
	if got, written, err := s.Renew(t.Context(), c, "..", dana, linkedTo(&dana)); written || err == nil || errors.Is(err, reposettings.ErrLocked) {
		t.Errorf("for an unsafe slug Renew = %+v, %v, %v; want an error", got, written, err)
	}

	s.LockWait = 20 * time.Millisecond
	release, held, err := statefile.TryLock(filepath.Join(s.Dir, "repositories.lock"))
	if err != nil || held {
		t.Fatal(held, err)
	}
	defer release()
	if got, written, err := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana)); written || !errors.Is(err, reposettings.ErrLocked) || !errors.Is(err, reposettings.ErrAskLater) {
		t.Errorf("without the lock Renew = %+v, %v, %v; want ErrLocked before the request", got, written, err)
	}
}

// overAfter is a context whose time is over once Err was asked n times, without a word on
// Done: what a wait for the lock sees that gets it at the last moment.
type overAfter struct {
	context.Context
	n int
}

func (c *overAfter) Err() error {
	if c.n--; c.n < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

// A request without time brings no answer, and would count as a server that gave none: the
// data of the repository would go out.
func TestRenewAsksLaterWhenTheWaitForTheLockTookTheTime(t *testing.T) {
	s, _ := clock(t)
	var asked atomic.Int32
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		result(quoted(t, answer("true", "project")))(w, r)
	})
	_, written, err := s.Renew(&overAfter{t.Context(), 1}, c, slug, dana, linkedTo(&dana))
	if written || !errors.Is(err, reposettings.ErrAskLater) || asked.Load() != 0 {
		t.Errorf("Renew = %v, %v after %d requests; want ErrAskLater before one", written, err, asked.Load())
	}
	if _, there := s.Read(slug); there || s.FailedLately(slug, dana) {
		t.Error("it is kept as a server without an answer")
	}
}

// The lock can also be taken while the request is under way.
func TestRenewSaysWhyItDidNotWrite(t *testing.T) {
	a := answer("true", "project")
	// inHand fails the test when the answer is not in the store of this process, or is in
	// that of another one.
	inHand := func(t *testing.T, s reposettings.Store) {
		t.Helper()
		if c, ok := s.Read(slug); !ok || c.Answer.Revision != a.Revision || c.Unanswered(ok, c.Checked, dana) {
			t.Errorf("Read = %+v, %v; want the answer", c, ok)
		}
		if c, ok := (reposettings.Store{Dir: s.Dir}).Read(slug); ok {
			t.Errorf("another process reads %+v", c)
		}
	}
	t.Run("the lock is held", func(t *testing.T) {
		s, _ := clock(t)
		s.Unkept = new(reposettings.Unkept)
		s.LockWait = 20 * time.Millisecond
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			release, held, err := statefile.TryLock(filepath.Join(s.Dir, "repositories.lock"))
			if err != nil || held {
				t.Error(held, err)
				return
			}
			t.Cleanup(release)
			result(quoted(t, a))(w, r)
		})
		if got, written, err := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana)); written || !errors.Is(err, reposettings.ErrLocked) || !errors.Is(err, reposettings.ErrNotKept) {
			t.Errorf("Renew = %+v, %v, %v; want ErrLocked after the answer", got, written, err)
		}
		inHand(t, s)
	})
	t.Run("the write fails", func(t *testing.T) {
		s, _ := clock(t)
		s.Unkept = new(reposettings.Unkept)
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			// A file where the folder of the copies belongs.
			if err := os.WriteFile(filepath.Join(s.Dir, "repositories"), nil, 0o600); err != nil {
				t.Error(err)
			}
			result(quoted(t, a))(w, r)
		})
		if got, written, err := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana)); written || err == nil {
			t.Errorf("Renew = %+v, %v, %v; want an error", got, written, err)
		}
		inHand(t, s)
		// A later one that is kept counts instead.
		if err := os.Remove(filepath.Join(s.Dir, "repositories")); err != nil {
			t.Fatal(err)
		}
		c = serve(t, reply(http.StatusForbidden, `{"error":{"kind":"forbidden","message":"no"}}`))
		if got, written, err := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana)); !written || err != nil {
			t.Errorf("Renew = %+v, %v, %v; want it kept", got, written, err)
		}
		if c, _ := s.Read(slug); !c.LastAnswered.IsZero() {
			t.Errorf("Read = %+v, want the later word of the server", c)
		}
	})
	t.Run("a later fetch wrote first", func(t *testing.T) {
		s, _ := clock(t)
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			n, err := s.Begin(t.Context())
			if err == nil {
				_, _, err = s.Commit(t.Context(), slug, n, dana, linkedTo(&dana), fresh(a))
			}
			if err != nil {
				t.Error(err)
			}
			result(quoted(t, answer("false", "project")))(w, r)
		})
		got, written, err := s.Renew(t.Context(), c, slug, dana, linkedTo(&dana))
		if err != nil || written || !reflect.DeepEqual(got, reposettings.Copy{}) {
			t.Errorf("Renew = %+v, %v, %v; want none and no error", got, written, err)
		}
	})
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
