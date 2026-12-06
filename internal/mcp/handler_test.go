package mcp

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worotyns/relay/internal/auth"
	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/database"
	"github.com/worotyns/relay/internal/store"
)

func newMCPStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "relay.db"), true, 5000)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store.New(db)
}

func newMCPHandler(t *testing.T, st *store.Store, scopes []string) (http.Handler, *store.User, string) {
	t.Helper()
	ctx := context.Background()
	cfg := config.Defaults()
	log := slog.Default()
	user, err := st.CreateUser(ctx, "user@example.com", "user", "User", true)
	if err != nil {
		t.Fatalf("user: %v", err)
	}
	if err := st.EnsureDefaultSpaces(ctx, user.ID); err != nil {
		t.Fatalf("spaces: %v", err)
	}
	raw, prefix, hash, err := auth.NewAPIToken()
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if _, err := st.CreateAPIToken(ctx, user.ID, "test", prefix, hash, scopes, nil); err != nil {
		t.Fatalf("save token: %v", err)
	}
	authSvc := auth.New(cfg, st, log, nil)
	return NewHandler(cfg, st, authSvc, log), user, raw
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func doRPC(t *testing.T, h http.Handler, token, body string) (*httptest.ResponseRecorder, rpcEnvelope) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var env rpcEnvelope
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
	}
	return rec, env
}

func TestInitialize(t *testing.T) {
	st := newMCPStore(t)
	h, _, token := newMCPHandler(t, st, []string{"posts:read"})

	rec, env := doRPC(t, h, token,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","clientInfo":{"name":"test","version":"1"}}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if env.JSONRPC != "2.0" || env.Error != nil {
		t.Fatalf("bad envelope: %+v", env)
	}
	var result struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools map[string]any `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("result: %v", err)
	}
	if result.ProtocolVersion == "" || result.ServerInfo.Name != "relay" {
		t.Fatalf("unexpected initialize result: %+v", result)
	}
	if result.Capabilities.Tools == nil {
		t.Fatal("tools capability missing")
	}
}

func TestUnauthorized(t *testing.T) {
	st := newMCPStore(t)
	h, _, _ := newMCPHandler(t, st, []string{"posts:read"})

	rec, env := doRPC(t, h, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if env.Error == nil || env.Error.Code != -32001 {
		t.Fatalf("expected auth error, got %+v", env)
	}

	rec, _ = doRPC(t, h, "not-a-real-token", `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token status = %d, want 401", rec.Code)
	}
}

func TestNotificationsInitializedNoContent(t *testing.T) {
	st := newMCPStore(t)
	h, _, token := newMCPHandler(t, st, []string{"posts:read"})
	rec, _ := doRPC(t, h, token, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("notification returned a body: %s", rec.Body.String())
	}
}

func TestToolsListFiltersWritesByScope(t *testing.T) {
	st := newMCPStore(t)
	h, _, token := newMCPHandler(t, st, []string{"posts:read"})

	rec, env := doRPC(t, h, token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("tools/list failed: %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("result: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range result.Tools {
		names[tool.Name] = true
	}
	if !names["relay.timeline.list"] || !names["relay.post.get"] {
		t.Fatalf("read tools missing: %v", names)
	}
	if names["relay.post.create"] || names["relay.comment.create"] {
		t.Fatalf("write tools leaked without scopes: %v", names)
	}

	rec, env = doRPC(t, h, token, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("ping failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestToolsCallAsHuman(t *testing.T) {
	st := newMCPStore(t)
	h, user, token := newMCPHandler(t, st, []string{"posts:read", "comments:write"})
	ctx := context.Background()
	sp, err := st.SpaceBySlug(ctx, "general", user.ID)
	if err != nil {
		t.Fatalf("space: %v", err)
	}
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: user.ID, Content: "MCP test post", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatalf("post: %v", err)
	}

	params, _ := json.Marshal(map[string]any{
		"name":      "relay.post.get",
		"arguments": map[string]any{"post_id": post.ID},
	})
	body := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":` + string(params) + `}`
	rec, env := doRPC(t, h, token, body)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("tools/call failed: %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("result: %v", err)
	}
	if result.IsError || len(result.Content) == 0 || !strings.Contains(result.Content[0].Text, post.ID) {
		t.Fatalf("unexpected tool result: %+v", result)
	}

	// Unknown tool is a structured tool error, not a JSON-RPC failure.
	body = `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"relay.nope","arguments":{}}}`
	rec, env = doRPC(t, h, token, body)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("unknown tool should be a tool result: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("result: %v", err)
	}
	if !result.IsError {
		t.Fatal("unknown tool was not marked as an error")
	}
}

func TestArtifactToolsViaMCP(t *testing.T) {
	st := newMCPStore(t)
	h, user, token := newMCPHandler(t, st, []string{"artifacts:read"})
	ctx := context.Background()
	sp, err := st.SpaceBySlug(ctx, "general", user.ID)
	if err != nil {
		t.Fatalf("space: %v", err)
	}
	if _, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: sp.ID, AuthorID: user.ID, Slug: "brief", Title: "Brief",
		ContentMD: "MCP artifact markdown",
	}); err != nil {
		t.Fatalf("artifact: %v", err)
	}

	rec, env := doRPC(t, h, token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("tools/list failed: %d %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(env.Result, &listed); err != nil {
		t.Fatalf("result: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range listed.Tools {
		names[tool.Name] = true
	}
	if !names["relay.artifacts.list"] || !names["relay.artifacts.get"] {
		t.Fatalf("artifact tools missing: %v", names)
	}

	params, _ := json.Marshal(map[string]any{
		"name": "relay.artifacts.get",
		"arguments": map[string]any{
			"space_slug": "general", "slug": "brief.md",
		},
	})
	body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":` + string(params) + `}`
	rec, env = doRPC(t, h, token, body)
	if rec.Code != http.StatusOK || env.Error != nil {
		t.Fatalf("tools/call failed: %d %s", rec.Code, rec.Body.String())
	}
	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("result: %v", err)
	}
	if result.IsError || len(result.Content) == 0 || !strings.Contains(result.Content[0].Text, "MCP artifact markdown") {
		t.Fatalf("artifact content missing: %+v", result)
	}
}
