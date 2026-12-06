package mcpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamableHTTPClient(t *testing.T) {
	var called bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") == "" || !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			t.Errorf("missing Accept header: %q", r.Header.Get("Accept"))
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		method, _ := req["method"].(string)
		id, _ := req["id"].(float64)
		switch method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "session-1")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": id,
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "test", "version": "1"},
				},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			if r.Header.Get("Mcp-Session-Id") != "session-1" {
				t.Errorf("missing session id")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": id,
				"result": map[string]any{"tools": []map[string]any{{
					"name":        "lookup",
					"description": "Look something up",
					"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
				}}},
			})
		case "tools/call":
			called = true
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"id\":" + jsonNumber(id) + ",\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"result text\"}]}}\n\n"))
		default:
			t.Errorf("unexpected method %s", method)
		}
	}))
	defer srv.Close()

	c := New(Config{ID: "search", URL: srv.URL, Timeout: 5 * time.Second})
	ctx := context.Background()
	if err := c.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	tools, err := c.ListTools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "lookup" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	res, err := c.CallTool(ctx, "lookup", json.RawMessage(`{"q":"relay"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !called || res.Text != "result text" {
		t.Fatalf("unexpected result: %+v called=%v", res, called)
	}
}

func jsonNumber(id float64) string {
	b, _ := json.Marshal(id)
	return string(b)
}
