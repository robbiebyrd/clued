package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/robbiebyrd/clued/mind-palace/events"
)

type authTransport struct{ h http.Header }

func (a authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range a.h {
		r.Header[k] = v
	}
	return http.DefaultTransport.RoundTrip(r)
}

// TestMCPWatchTopicsFollowsPrincipalAndProject: the MCP watch tool's topic
// mode sees the events of the token's account and the X-Clued-Project of
// the request, and nothing of another account or project.
func TestMCPWatchTopicsFollowsPrincipalAndProject(t *testing.T) {
	c, ts := newEventsClued(t, nil)
	hub := c.Hub()
	publish(t, hub, "cloud.clued.session.started", events.Route{Account: "acct-1", Namespace: "ws__p1", Project: "p1", Session: "s1"}, "mine")
	publish(t, hub, "cloud.clued.session.started", events.Route{Account: "acct-star", Namespace: "ws__p1", Project: "p1", Session: "sx"}, "other-account")
	publish(t, hub, "cloud.clued.session.started", events.Route{Account: "acct-1", Namespace: "ws__p2", Project: "p2", Session: "s2"}, "other-project")

	hc := &http.Client{Transport: authTransport{http.Header{"Authorization": {"Bearer " + tokenP1}, ProjectHeader: {"p1"}}}}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: ts.URL + PathMCP, HTTPClient: hc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "watch", Arguments: map[string]any{
		"topics": []string{"session"}, "since": hub.Epoch() + ":0", "timeoutSeconds": 2,
	}})
	if err != nil || res.IsError {
		t.Fatalf("watch: %v %+v", err, res)
	}
	var body struct {
		Result struct {
			Events []struct {
				Subject string `json:"subject"`
			} `json:"events"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &body); err != nil {
		t.Fatal(err)
	}
	if got := body.Result.Events; len(got) != 1 || got[0].Subject != "mine" {
		t.Fatalf("events %+v; want only mine", got)
	}
}
