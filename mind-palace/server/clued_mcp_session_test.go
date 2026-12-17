package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/events"
)

// Tokens the MCP session binding tests add to newEventsClued's: another
// token of tokenP1's account, and one with tokenP1's very name and account
// that its Source tells apart by TokenID.
const (
	tokenP1Other = "tok-p1-other" // account acct-1, project p1, another name
	tokenP1Twin  = "tok-p1-twin"  // account acct-1, project p1, name p1only, TokenID twin
)

func newMCPSessionClued(t *testing.T) (*Clued, string) {
	t.Helper()
	c, ts := newEventsClued(t, nil, func(o *CluedOptions) {
		toks := o.Tokens.(stubTokens)
		toks[tokenP1Other] = toks[tokenP1]
		p := toks[tokenP1Other]
		p.Name = "p1second"
		toks[tokenP1Other] = p
		twin := toks[tokenP1]
		twin.TokenID = "twin"
		toks[tokenP1Twin] = twin
	})
	return c, ts.URL
}

// startMCP starts an MCP session on project p1 with token.
func startMCP(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	sess, err := connectMCP(t, url+PathMCP, token, "p1")
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

// rawMCP sends one request on MCP session sid with token, on project p1,
// and answers the status and body.
func rawMCP(t *testing.T, url, method, token, sid, body string) (int, http.Header, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url+PathMCP, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(ProjectHeader, "p1")
	req.Header.Set("Mcp-Session-Id", sid)
	if method == http.MethodGet {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(raw)
}

// planCreateCall is a JSON-RPC tools/call of plan_create.
func planCreateCall(t *testing.T) string {
	t.Helper()
	var input map[string]any
	if err := json.Unmarshal([]byte(planInput(t)), &input); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 7, "method": "tools/call",
		"params": map[string]any{"name": "plan_create", "arguments": map[string]any{"input": input}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A request on an MCP session must carry the token that started it: another
// account's token, another token of the same account and a token with the
// same name and account but another TokenID are all answered exactly as an
// unknown session is (404 "session not found"), on POST, GET and DELETE,
// and run nothing. The starting token keeps working, watch included.
func TestMCPSessionBelongsToItsToken(t *testing.T) {
	c, url := newMCPSessionClued(t)
	sess := startMCP(t, url, tokenP1)
	sid := sess.ID()
	if sid == "" {
		t.Fatal("no session id")
	}
	prefix, _, ok := strings.Cut(sid, ".")
	if !ok {
		t.Fatalf("session id %q has no project prefix", sid)
	}
	unknownStatus, unknownHeader, unknownBody := rawMCP(t, url, http.MethodPost, tokenP1, prefix+".UNKNOWNSESSIONID", planCreateCall(t))
	if unknownStatus != http.StatusNotFound {
		t.Fatalf("unknown session: %d %s", unknownStatus, unknownBody)
	}

	for _, tok := range []string{tokenStar, tokenP1Other, tokenP1Twin} {
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
			body := ""
			if method == http.MethodPost {
				body = planCreateCall(t)
			}
			status, header, got := rawMCP(t, url, method, tok, sid, body)
			if status != unknownStatus || got != unknownBody || header.Get("Content-Type") != unknownHeader.Get("Content-Type") {
				t.Errorf("%s %s on another token's session: %d %q (%s); want it answered as an unknown session: %d %q (%s)",
					tok, method, status, got, header.Get("Content-Type"), unknownStatus, unknownBody, unknownHeader.Get("Content-Type"))
			}
		}
	}
	if status, env := call(t, httptestURL(url), "GET", "/api/v1/plans", "", tokenP1, "p1"); status != http.StatusOK || count(t, env) != 0 {
		t.Fatalf("a refused plan_create wrote: %d %s", status, env.Result)
	}

	// The starting token still works on its session (the refused DELETEs
	// closed nothing), and so does watch.
	res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "plan_list", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("plan_list on the starting token: %v %+v", err, res)
	}
	publish(t, c.Hub(), "cloud.clued.session.started", events.Route{Account: "acct-1", Namespace: "ws__p1", Project: "p1", Session: "s1"}, "mine")
	res, err = sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "watch", Arguments: map[string]any{
		"topics": []string{"session"}, "since": c.Hub().Epoch() + ":0", "timeoutSeconds": 2,
	}})
	if err != nil || res.IsError {
		t.Fatalf("watch on the starting token: %v %+v", err, res)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, `"mine"`) {
		t.Fatalf("watch: %s; want the event", text)
	}
}

// A token revoked while its MCP session is open fails its next request on
// that session with 401, and the session runs nothing for it.
func TestMCPSessionRevokedTokenFails(t *testing.T) {
	_, lt, url := newLiveClued(t, "p1")
	sess := startMCP(t, url, tokenLive)
	if res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "plan_list", Arguments: map[string]any{}}); err != nil || res.IsError {
		t.Fatalf("plan_list before revocation: %v %+v", err, res)
	}
	lt.set(tokenLive, nil)
	if status, _, body := rawMCP(t, url, http.MethodPost, tokenLive, sess.ID(), planCreateCall(t)); status != http.StatusUnauthorized {
		t.Fatalf("revoked token on its session: %d %s; want 401", status, body)
	}
	lt.set(tokenLive, []string{"p1"})
	if status, env := call(t, httptestURL(url), "GET", "/api/v1/plans", "", tokenLive, "p1"); status != http.StatusOK || count(t, env) != 0 {
		t.Fatalf("the revoked token's plan_create wrote: %d %s", status, env.Result)
	}
}

// httptestURL lets call reach a server known by its URL only.
func httptestURL(url string) *httptest.Server { return &httptest.Server{URL: url} }

// The 404 rewrite touches only the go-sdk's session-user mismatch: a real
// 403 on a request naming the session's own id (the starting token asking
// for a project outside its list) goes out unchanged, JSON envelope and all.
func TestMCPSessionOrdinaryForbiddenPassesThrough(t *testing.T) {
	_, url := newMCPSessionClued(t)
	sess := startMCP(t, url, tokenP1)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+PathMCP, strings.NewReader(planCreateCall(t)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tokenP1)
	req.Header.Set(ProjectHeader, "p2")
	req.Header.Set("Mcp-Session-Id", sess.ID())
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("%d: not an envelope: %s", resp.StatusCode, raw)
	}
	wantEnvelopeError(t, "a project outside the token's list on its own session", resp.StatusCode, env, http.StatusForbidden, "forbidden")
}

// hideMismatch rewrites only a 403 whose body is the go-sdk's mismatch; any
// other 403, with a body, without one or flushed first, and any other
// status pass through.
func TestHideMismatch(t *testing.T) {
	cases := []struct {
		name       string
		write      func(w http.ResponseWriter)
		wantStatus int
		wantBody   string
	}{
		{"mismatch", func(w http.ResponseWriter) { http.Error(w, "session user mismatch", http.StatusForbidden) }, http.StatusNotFound, "session not found\n"},
		{"other 403", func(w http.ResponseWriter) { http.Error(w, "forbidden", http.StatusForbidden) }, http.StatusForbidden, "forbidden\n"},
		{"403 without a body", func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) }, http.StatusForbidden, ""},
		{"403 flushed before its body", func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusForbidden)
			w.(http.Flusher).Flush()
			w.Write([]byte("session user mismatch\n"))
		}, http.StatusForbidden, "session user mismatch\n"},
		{"200", func(w http.ResponseWriter) { w.Write([]byte("ok")) }, http.StatusOK, "ok"},
		{"404", func(w http.ResponseWriter) { http.Error(w, "session not found", http.StatusNotFound) }, http.StatusNotFound, "session not found\n"},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		h := &hideMismatch{ResponseWriter: rec}
		tc.write(h)
		h.finish()
		if rec.Code != tc.wantStatus || rec.Body.String() != tc.wantBody {
			t.Errorf("%s: %d %q; want %d %q", tc.name, rec.Code, rec.Body.String(), tc.wantStatus, tc.wantBody)
		}
	}
}
