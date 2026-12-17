package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/robbiebyrd/clued/mind-palace/config"
	"github.com/robbiebyrd/clued/mind-palace/events"
	"github.com/robbiebyrd/clued/mind-palace/ops"
	"github.com/robbiebyrd/clued/mind-palace/service"
	"github.com/robbiebyrd/clued/mind-palace/store/memstore"
)

// Options.Viewer reaches the WebSocket: the viewer's project is what a
// topic subscription sees, and the legacy subscribe still works.
func TestServerWebSocketTopicsUseViewer(t *testing.T) {
	palace, err := service.NewPalace(config.Default(), memstore.New(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	hub := events.NewHub(events.HubOptions{Epoch: "ep", SingleTenant: true})
	var asked int
	srv := New(palace, ops.All(), Options{WebSocket: true, Hub: hub,
		Viewer: func(r *http.Request) (events.Viewer, error) {
			asked++
			return events.Viewer{Project: r.Header.Get("X-Clued-Project")}, nil
		}})
	t.Cleanup(srv.Close)
	ts := httptest.NewServer(srv.Handler)
	t.Cleanup(ts.Close)
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+PathWS, http.Header{"X-Clued-Project": {"p"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := c.WriteMessage(websocket.TextMessage, []byte(`{"id":1,"op":"subscribe","params":{"topics":["story"]}}`)); err != nil {
		t.Fatal(err)
	}
	_, data, err := c.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &f); err != nil || !f.OK || !strings.Contains(string(f.Result), `"epoch":"ep"`) {
		t.Fatalf("subscribe: %s %v", data, err)
	}
	if asked != 1 {
		t.Errorf("viewer asked %d times", asked)
	}
}
