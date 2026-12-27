package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session"
)

func eachOf(t *testing.T, timeout time.Duration, key string, fn func(n map[string]any, size int) error, h http.HandlerFunc) error {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(session.Config{ServerURL: srv.URL, ServerToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	c.Timeout = timeout
	return Each(context.Background(), c, "GET", "/list", nil, key, fn)
}

func TestEachGivesTheElementsOfAList(t *testing.T) {
	const list = `[{"n":1}, {"n":2,"deep":[{"x":[]}]}]`
	for name, c := range map[string]struct {
		key, body string
		want      int
		fails     bool
	}{
		"the result":                      {"", `{"ok":true,"result":` + list + `}`, 2, false},
		"ok comes last":                   {"", `{"result":` + list + `,"ok":true}`, 2, false},
		"a field, the others skipped":     {"b", `{"ok":true,"result":{"a":[[1],{"b":[{"n":9}]}],"b":` + list + `,"c":"x","d":null}}`, 2, false},
		"no such field":                   {"b", `{"ok":true,"result":{"a":[1]}}`, 0, false},
		"null":                            {"", `{"ok":true,"result":null}`, 0, false},
		"a null field":                    {"b", `{"ok":true,"result":{"b":null}}`, 0, false},
		"an empty list":                   {"", `{"ok":true,"result":[]}`, 0, false},
		"not ok":                          {"", `{"ok":false,"error":{"kind":"x"}}`, 0, true},
		"no envelope":                     {"", `<html>`, 0, true},
		"an object where a list is":       {"", `{"ok":true,"result":{}}`, 0, true},
		"the answer ends within the list": {"", `{"ok":true,"result":[{"n":1},{"n":2,"deep":[{"x":[]}]}`, 2, true},
	} {
		var got []any
		err := eachOf(t, 0, c.key, func(v map[string]any, size int) error {
			if size < len(`{"n":1}`) {
				t.Errorf("%s: an element of %d bytes", name, size)
			}
			got = append(got, v["n"])
			return nil
		}, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, c.body) })
		if want := []any{1.0, 2.0}[:c.want]; len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) || (err != nil) != c.fails {
			t.Errorf("%s: elements %v, err = %v; want %v, an error: %v", name, got, err, want, c.fails)
		}
	}
}

func TestEachErrors(t *testing.T) {
	stop := errors.New("stop")
	first := func(map[string]any, int) error { return stop }
	if err := eachOf(t, 0, "", first, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"ok":true,"result":[{},{}]}`) }); err != stop {
		t.Errorf("err = %v, want that of the function", err)
	}
	none := func(map[string]any, int) error { return nil }
	err := eachOf(t, 0, "", none, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"ok":false,"error":{"kind":"not_found","message":"no session"}}`)
	})
	if !IsNotFound(err) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	err = eachOf(t, 50*time.Millisecond, "", none, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"result":[{}`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a slow answer: err = %v", err)
	}
	err = eachOf(t, 0, "", none, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"ok":true,"result":[{}`)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	if err == nil {
		t.Error("an answer that is cut off is taken")
	}
}

// closedAtTheEnd is a connection whose body ends as net/http sometimes ends it
// when the time is over: closed, without the reason.
type closedAtTheEnd struct{}

func (closedAtTheEnd) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Request: r, Body: io.NopCloser(readFunc(func([]byte) (int, error) {
		<-r.Context().Done()
		return 0, net.ErrClosed
	}))}, nil
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func TestATimeLimitWithinTheBodyIsNamed(t *testing.T) {
	c, err := New(session.Config{ServerURL: "http://localhost", ServerToken: "token"})
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport, c.Timeout = closedAtTheEnd{}, 10*time.Millisecond
	for name, err := range map[string]error{
		"Do":   c.Do(context.Background(), "GET", "/x", nil, nil),
		"Each": Each(context.Background(), c, "GET", "/x", nil, "", func(any, int) error { return nil }),
	} {
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, net.ErrClosed) {
			t.Errorf("%s: err = %v, want the time limit and what the connection said", name, err)
		}
	}
}
