//go:build unix

package main

import (
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// ask sends one request to the model as Codex does.
func ask(t *testing.T, m *model, session, thread string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://"+m.addr+"/v1/responses", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Session-Id", session)
	req.Header.Set("Thread-Id", thread)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestModelAnswersEachThreadFromItsList(t *testing.T) {
	m, err := startModel()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.script([]item{text("one"), text("two")}, []item{text("child")})
	for _, step := range []struct{ thread, want string }{
		{"s", "one"}, {"c", "child"}, {"s", "two"}, {"s", "nothing more"},
	} {
		if body := ask(t, m, "s", step.thread); !strings.Contains(body, step.want) || !strings.Contains(body, "event: response.completed") {
			t.Errorf("the thread %s got %q, want %q", step.thread, body, step.want)
		}
	}
	if n := len(m.got()); n != 4 {
		t.Errorf("%d requests are kept, want 4", n)
	}
}

// TestModelKeepsOtherAddresses: as a proxy it refuses, for both kinds of
// request a proxy gets, and tells which address was asked for.
func TestModelKeepsOtherAddresses(t *testing.T) {
	m, err := startModel()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	proxy := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: m.addr})}}
	for _, address := range []string{"http://one.example/v1/responses", "https://two.example/x"} {
		if resp, err := proxy.Get(address); err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s answered %s", address, resp.Status)
			}
		}
	}
	if got, want := m.otherAddresses(), []string{"GET one.example/v1/responses", "CONNECT two.example:443"}; !slices.Equal(got, want) {
		t.Errorf("kept %q, want %q", got, want)
	}
}

func TestCodexTotalIsTheLastOne(t *testing.T) {
	line := func(input string) string {
		return `{"payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + input + `,"cached_input_tokens":2,"output_tokens":3}}}}`
	}
	got, err := codexTotal([]string{line("5"), line("9"), `{"payload":{"type":"token_count","info":null}}`, `{"payload":{"type":"other"}}`})
	if err != nil || got != (tokens{9, 2, 3}) {
		t.Errorf("codexTotal = %+v, %v", got, err)
	}
	if _, err := codexTotal(nil); err == nil {
		t.Error("a file without a total has one")
	}
}
