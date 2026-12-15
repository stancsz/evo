package search

import (
	"context"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBrowserUsesOnlyOwnedTarget(t *testing.T) {
	done := make(chan bool, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for _, method := range []string{"Target.createBrowserContext", "Target.createTarget", "Target.attachToTarget", "Page.navigate", "Runtime.evaluate", "Target.disposeBrowserContext"} {
			var req struct {
				ID                int
				Method, SessionID string
				Params            map[string]any
			}
			if c.ReadJSON(&req) != nil || req.Method != method {
				t.Errorf("unexpected CDP method %s", req.Method)
				return
			}
			if method == "Target.attachToTarget" && req.Params["targetId"] != "owned" {
				t.Error("foreign target")
			}
			if method == "Target.createTarget" && (req.Params["browserContextId"] != "isolated" || req.Params["background"] != true) {
				t.Error("expected isolated target")
			}
			if (method == "Runtime.evaluate" || method == "Page.navigate") && req.SessionID != "session" {
				t.Error("wrong session")
			}
			c.WriteJSON(map[string]any{"id": req.ID, "result": map[string]any{"browserContextId": "isolated", "targetId": "owned", "sessionId": "session", "result": map[string]any{"value": []map[string]string{{"url": "https://example.org/public", "title": "public"}}}}})
		}
		done <- true
	}))
	defer server.Close()
	hits, err := searchCDP(context.Background(), "ws"+strings.TrimPrefix(server.URL, "http")+"/devtools/browser/isolated", "google", "public")
	if err != nil || len(hits) != 1 {
		t.Fatalf("unexpected results %v %v", hits, err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("missing context disposal")
	}
}
