package runtime

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/database"
	"github.com/worotyns/relay/internal/events"
	"github.com/worotyns/relay/internal/store"
)

func newRuntimeStore(t *testing.T) *store.Store {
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

type runtimeFixture struct {
	admin *store.User
	space *store.Space
	agent *store.Agent
	post  *store.Post
}

func newRuntimeFixture(t *testing.T, st *store.Store) runtimeFixture {
	t.Helper()
	ctx := context.Background()
	admin, err := st.CreateUser(ctx, "admin@example.com", "admin", "Admin", true)
	if err != nil {
		t.Fatalf("admin: %v", err)
	}
	if err := st.EnsureDefaultSpaces(ctx, admin.ID); err != nil {
		t.Fatalf("spaces: %v", err)
	}
	sp, err := st.SpaceBySlug(ctx, "general", admin.ID)
	if err != nil {
		t.Fatalf("space: %v", err)
	}
	agent, err := st.CreateAgent(ctx, "bot", "Bot", "openrouter", "test/model", "Reply briefly.", "{}")
	if err != nil {
		t.Fatalf("agent: %v", err)
	}
	if err := st.SetSpaceAgent(ctx, sp.ID, agent.ID, true, ""); err != nil {
		t.Fatalf("assign: %v", err)
	}
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: admin.ID, Content: "How do agents work?", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	return runtimeFixture{admin: admin, space: sp, agent: agent, post: post}
}

type fakeProvider struct {
	mu           sync.Mutex
	calls        int
	postID       string
	toolFirst    bool
	toolName     string
	toolArgs     string
	block        chan struct{}
	started      chan struct{}
	startedOnce  sync.Once
	sawTools     bool
	sawAuth      bool
	syncSubagent bool
	sawChild     bool
}

func (f *fakeProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls++
	call := f.calls
	f.mu.Unlock()

	if r.Header.Get("Authorization") == "Bearer test-key" {
		f.mu.Lock()
		f.sawAuth = true
		f.mu.Unlock()
	}
	var req struct {
		Messages []ChatMessage     `json:"messages"`
		Tools    []json.RawMessage `json:"tools"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if len(req.Tools) > 0 {
		f.mu.Lock()
		f.sawTools = true
		f.mu.Unlock()
	}
	for _, m := range req.Messages {
		if strings.Contains(m.Content, "Child answer.") {
			f.mu.Lock()
			f.sawChild = true
			f.mu.Unlock()
		}
	}

	if call == 1 && f.block != nil {
		f.startedOnce.Do(func() { close(f.started) })
		<-f.block
	}

	w.Header().Set("Content-Type", "application/json")
	if f.syncSubagent {
		if call == 1 {
			_, _ = io.WriteString(w, `{
				"id":"gen-parent-tool","model":"test/model",
				"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[
					{"id":"call_1","type":"function","function":{"name":"relay.agents.invoke","arguments":"{\"agent\":\"helper\",\"prompt\":\"Do the subwork.\"}"}}
				]},"finish_reason":"tool_calls"}],
				"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110,"cost":0.001}
			}`)
			return
		}
		if call == 2 {
			_, _ = io.WriteString(w, `{
				"id":"gen-child","model":"test/model",
				"choices":[{"message":{"role":"assistant","content":"Child answer."},"finish_reason":"stop"}],
				"usage":{"prompt_tokens":30,"completion_tokens":5,"total_tokens":35,"cost":0.0005}
			}`)
			return
		}
	}
	if call == 1 && f.toolFirst {
		name := f.toolName
		if name == "" {
			name = "relay.post.get"
		}
		args := f.toolArgs
		if args == "" {
			args = `{"post_id":"` + f.postID + `"}`
		}
		_, _ = io.WriteString(w, `{
			"id":"gen-1","model":"test/model",
			"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[
				{"id":"call_1","type":"function","function":{"name":"`+name+`","arguments":`+strconv.Quote(args)+`}}
			]},"finish_reason":"tool_calls"}],
			"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110,"cost":0.001}
		}`)
		return
	}
	_, _ = io.WriteString(w, `{
		"id":"gen-2","model":"test/model",
		"choices":[{"message":{"role":"assistant","content":"Here is the answer."},"finish_reason":"stop"}],
		"usage":{"prompt_tokens":50,"completion_tokens":20,"total_tokens":70,"cost":0.002}
	}`)
}

func newTestWorker(t *testing.T, st *store.Store, providerURL string) *Worker {
	t.Helper()
	cfg := config.Defaults()
	cfg.Agents.BaseURL = providerURL
	cfg.Agents.APIKey = "test-key"
	cfg.Agents.MaxIterations = 4
	cfg.Agents.MaxRuntimeSeconds = 10
	cfg.Agents.MaxCostUSDPerRun = 1
	cfg.Agents.MaxAgentDepth = 2
	cfg.Workers.AgentConcurrency = 1
	ev := events.NewService(st, events.NewHub(), slog.Default())
	return New(cfg, st, ev, slog.Default())
}

func TestWorkerSubagentRunDoesNotPublish(t *testing.T) {
	st := newRuntimeStore(t)
	f := newRuntimeFixture(t, st)
	fake := &fakeProvider{postID: f.post.ID}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	worker := newTestWorker(t, st, srv.URL)
	run, err := st.CreateRun(context.Background(), f.agent.ID, f.space.ID, &f.post.ID, nil, "", 1, nil)
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	if claimed, err := worker.runOnce(context.Background()); err != nil || !claimed {
		t.Fatalf("run once: claimed=%v err=%v", claimed, err)
	}
	run, err = st.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "completed" || run.ResultComment != nil || run.ResultPostID != nil {
		t.Fatalf("subagent published or did not complete: %+v", run)
	}
	thread, err := st.GetThread(context.Background(), f.post.ID, f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Comments) != 0 {
		t.Fatalf("subagent leaked %d comments into the thread", len(thread.Comments))
	}
	events, err := st.ListRunEvents(context.Background(), run.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	foundOutput := false
	for _, event := range events {
		if event.Type == "output" && strings.Contains(string(event.Payload), "Here is the answer") {
			foundOutput = true
		}
	}
	if !foundOutput {
		t.Fatal("subagent output was not recorded in run events")
	}
}

func TestWorkerSubagentIsSynchronous(t *testing.T) {
	st := newRuntimeStore(t)
	f := newRuntimeFixture(t, st)
	ctx := context.Background()
	helper, err := st.CreateAgent(ctx, "helper", "Helper", "openrouter", "test/model", "Help briefly.", "{}")
	if err != nil {
		t.Fatalf("helper: %v", err)
	}
	if err := st.SetSpaceAgent(ctx, f.space.ID, helper.ID, true, ""); err != nil {
		t.Fatalf("assign helper: %v", err)
	}
	fake := &fakeProvider{syncSubagent: true}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	worker := newTestWorker(t, st, srv.URL)
	run, err := st.CreateRun(ctx, f.agent.ID, f.space.ID, &f.post.ID, nil, "", 0, nil)
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	claimed, err := worker.runOnce(ctx)
	if err != nil || !claimed {
		t.Fatalf("run once: claimed=%v err=%v", claimed, err)
	}

	parent, err := st.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if parent.Status != "completed" {
		t.Fatalf("parent status = %q, want completed", parent.Status)
	}
	thread, err := st.GetThread(ctx, f.post.ID, f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Comments) != 1 || !strings.Contains(thread.Comments[0].Content, "Here is the answer.") {
		t.Fatalf("unexpected parent thread output: %+v", thread.Comments)
	}

	var childID string
	if err := st.DB().QueryRowContext(ctx,
		`SELECT id FROM agent_runs WHERE parent_run_id = ?`, parent.ID).Scan(&childID); err != nil {
		t.Fatalf("child run: %v", err)
	}
	child, err := st.GetRun(ctx, childID)
	if err != nil {
		t.Fatal(err)
	}
	if child.Status != "completed" || child.ResultComment != nil || child.ResultPostID != nil {
		t.Fatalf("child did not finish internally: %+v", child)
	}

	fake.mu.Lock()
	sawChild := fake.sawChild
	fake.mu.Unlock()
	if !sawChild {
		t.Fatal("parent did not receive the subagent output before its final turn")
	}
}

func TestWorkerToolLoopAndPublish(t *testing.T) {
	st := newRuntimeStore(t)
	f := newRuntimeFixture(t, st)
	fake := &fakeProvider{postID: f.post.ID, toolFirst: true}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	worker := newTestWorker(t, st, srv.URL)
	run, err := st.CreateRun(context.Background(), f.agent.ID, f.space.ID, &f.post.ID, nil, "", 0, nil)
	if err != nil {
		t.Fatalf("create run: %v", err)
	}

	claimed, err := worker.runOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if !claimed {
		t.Fatal("expected a claimed job")
	}

	run, err = st.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Status != "completed" {
		t.Fatalf("run status = %q, want completed", run.Status)
	}
	if run.ResultComment == nil {
		t.Fatal("expected a result comment id")
	}
	if run.InputTokens != 150 || run.OutputTokens != 30 {
		t.Fatalf("tokens = %d/%d, want 150/30", run.InputTokens, run.OutputTokens)
	}
	if run.CostUSD < 0.0029 || run.CostUSD > 0.0031 {
		t.Fatalf("cost = %f, want ~0.003", run.CostUSD)
	}

	thread, err := st.GetThread(context.Background(), f.post.ID, f.admin.ID)
	if err != nil {
		t.Fatalf("thread: %v", err)
	}
	found := false
	for _, c := range thread.Comments {
		if c.Author.Username == f.agent.Username && strings.Contains(c.Content, "Here is the answer") {
			found = true
		}
	}
	if !found {
		t.Fatal("agent reply was not published")
	}

	runEvents, err := st.ListRunEvents(context.Background(), run.ID, 100)
	if err != nil {
		t.Fatalf("run events: %v", err)
	}
	types := map[string]bool{}
	for _, e := range runEvents {
		types[e.Type] = true
	}
	for _, want := range []string{"started", "tool_call", "tool_result", "message", "finished"} {
		if !types[want] {
			t.Fatalf("missing run event %q in %v", want, types)
		}
	}

	fake.mu.Lock()
	sawTools, sawAuth := fake.sawTools, fake.sawAuth
	fake.mu.Unlock()
	if !sawTools {
		t.Fatal("model request did not include tools")
	}
	if !sawAuth {
		t.Fatal("model request did not include the bearer token")
	}
}

func TestWorkerCancellationBetweenTurns(t *testing.T) {
	st := newRuntimeStore(t)
	f := newRuntimeFixture(t, st)
	fake := &fakeProvider{
		postID:    f.post.ID,
		toolFirst: true,
		block:     make(chan struct{}),
		started:   make(chan struct{}),
	}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	worker := newTestWorker(t, st, srv.URL)
	run, err := st.CreateRun(context.Background(), f.agent.ID, f.space.ID, &f.post.ID, nil, "", 0, nil)
	if err != nil {
		t.Fatalf("create run: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = worker.runOnce(context.Background())
	}()

	select {
	case <-fake.started:
	case <-time.After(5 * time.Second):
		t.Fatal("provider was not called")
	}
	if err := st.CancelRun(context.Background(), run.ID); err != nil {
		t.Fatalf("cancel run: %v", err)
	}
	close(fake.block)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not finish after cancellation")
	}

	run, err = st.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Status != "cancelled" {
		t.Fatalf("run status = %q, want cancelled", run.Status)
	}
	thread, err := st.GetThread(context.Background(), f.post.ID, f.admin.ID)
	if err != nil {
		t.Fatalf("thread: %v", err)
	}
	if len(thread.Comments) != 0 {
		t.Fatalf("cancelled run published %d comments", len(thread.Comments))
	}
}

func TestWorkerPublishesPostWithoutTrigger(t *testing.T) {
	st := newRuntimeStore(t)
	f := newRuntimeFixture(t, st)
	fake := &fakeProvider{postID: f.post.ID}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	worker := newTestWorker(t, st, srv.URL)
	run, err := st.CreateRun(context.Background(), f.agent.ID, f.space.ID, nil, nil, "Write a short update.", 0, nil)
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	if _, err := worker.runOnce(context.Background()); err != nil {
		t.Fatalf("run once: %v", err)
	}
	run, err = st.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Status != "completed" || run.ResultPostID == nil {
		t.Fatalf("expected completed post run, got status=%q post=%v", run.Status, run.ResultPostID)
	}
	post, err := st.GetPost(context.Background(), *run.ResultPostID, f.admin.ID)
	if err != nil {
		t.Fatalf("get result post: %v", err)
	}
	if post.Author.Username != f.agent.Username || !strings.Contains(post.Content, "Here is the answer") {
		t.Fatalf("unexpected result post: %+v", post)
	}
}

func TestWorkerChatOnlyFallback(t *testing.T) {
	st := newRuntimeStore(t)
	f := newRuntimeFixture(t, st)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req struct {
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if len(req.Tools) > 0 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"tools are not supported by this model"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Chat fallback."},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`)
	}))
	defer srv.Close()

	worker := newTestWorker(t, st, srv.URL)
	run, err := st.CreateRun(context.Background(), f.agent.ID, f.space.ID, &f.post.ID, nil, "", 0, nil)
	if err != nil {
		t.Fatalf("create run: %v", err)
	}
	if _, err := worker.runOnce(context.Background()); err != nil {
		t.Fatalf("run once: %v", err)
	}
	run, _ = st.GetRun(context.Background(), run.ID)
	if run.Status != "completed" {
		t.Fatalf("run status = %q, want completed", run.Status)
	}
	if calls < 2 {
		t.Fatalf("expected a retry without tools, got %d calls", calls)
	}
}

func TestWorkerUsesOutboundMCPTools(t *testing.T) {
	st := newRuntimeStore(t)
	f := newRuntimeFixture(t, st)

	var mcpCalled bool
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     float64 `json:"id"`
			Method string  `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "mcp-session")
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"search","version":"1"}}}`)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"lookup","description":"Search the web","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}]}}`)
		case "tools/call":
			mcpCalled = true
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"found 42"}],"isError":false}}`)
		}
	}))
	defer mcpSrv.Close()

	providerCalls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls++
		w.Header().Set("Content-Type", "application/json")
		if providerCalls == 1 {
			_, _ = io.WriteString(w, `{"id":"1","model":"test/model","choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_mcp","type":"function","function":{"name":"mcp__search__lookup","arguments":"{\"q\":\"relay\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"2","model":"test/model","choices":[{"message":{"role":"assistant","content":"MCP answer."},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer provider.Close()

	cfg := config.Defaults()
	cfg.Agents.BaseURL = provider.URL
	cfg.Agents.APIKey = "test-key"
	cfg.Agents.MCPServers = []config.MCPServerConfig{{ID: "search", Name: "Search", URL: mcpSrv.URL}}
	worker := New(cfg, st, events.NewService(st, events.NewHub(), slog.Default()), slog.Default())
	if err := st.SetAgentMCPServers(context.Background(), f.agent.ID, []string{"search"}); err != nil {
		t.Fatal(err)
	}
	run, err := st.CreateRun(context.Background(), f.agent.ID, f.space.ID, &f.post.ID, nil, "", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := worker.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	run, err = st.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "completed" || !mcpCalled {
		t.Fatalf("run status=%s mcpCalled=%v", run.Status, mcpCalled)
	}
}

func TestWorkerMailPrepareSuppressesFinalComment(t *testing.T) {
	st := newRuntimeStore(t)
	f := newRuntimeFixture(t, st)
	parent, err := st.CreateComment(context.Background(), store.CreateCommentInput{
		PostID: f.post.ID, AuthorID: f.admin.ID, Content: "Please draft an email", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeProvider{
		postID:    f.post.ID,
		toolFirst: true,
		toolName:  "relay.mail.prepare",
		toolArgs:  `{"space_slug":"general","to":["anna@example.com"],"subject":"Hello","body":"Draft body"}`,
	}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	worker := newTestWorker(t, st, srv.URL)
	run, err := st.CreateRun(context.Background(), f.agent.ID, f.space.ID, &f.post.ID, &parent.ID, "", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := worker.runOnce(context.Background()); err != nil || !claimed {
		t.Fatalf("run once: claimed=%v err=%v", claimed, err)
	}
	run, err = st.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "completed" || run.ResultComment == nil {
		t.Fatalf("run did not complete with the draft: %+v", run)
	}
	thread, err := st.GetThread(context.Background(), f.post.ID, f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Comments) != 1 || len(thread.Comments[0].Replies) != 1 {
		t.Fatalf("expected one reply draft under the parent, got %+v", thread.Comments)
	}
	comment := thread.Comments[0].Replies[0]
	if comment.ParentID == nil || *comment.ParentID != parent.ID {
		t.Fatalf("draft parent = %v, want %s", comment.ParentID, parent.ID)
	}
	if comment.EmailCard == nil || !comment.EmailCard.Draft {
		t.Fatalf("draft card missing: %+v", comment.EmailCard)
	}
}

func TestWorkerReplyStaysUnderTriggerComment(t *testing.T) {
	st := newRuntimeStore(t)
	f := newRuntimeFixture(t, st)
	parent, err := st.CreateComment(context.Background(), store.CreateCommentInput{
		PostID: f.post.ID, AuthorID: f.admin.ID, Content: "Parent question", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeProvider{postID: f.post.ID}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	worker := newTestWorker(t, st, srv.URL)
	run, err := st.CreateRun(context.Background(), f.agent.ID, f.space.ID, &f.post.ID, &parent.ID, "", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if claimed, err := worker.runOnce(context.Background()); err != nil || !claimed {
		t.Fatalf("run once: claimed=%v err=%v", claimed, err)
	}
	thread, err := st.GetThread(context.Background(), f.post.ID, f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Comments) != 1 || len(thread.Comments[0].Replies) != 1 {
		t.Fatalf("agent reply did not stay under the parent: %+v", thread.Comments)
	}
	reply := thread.Comments[0].Replies[0]
	if reply.ParentID == nil || *reply.ParentID != parent.ID {
		t.Fatalf("reply parent = %v, want %s", reply.ParentID, parent.ID)
	}
	if run.ID == "" {
		t.Fatal("missing run")
	}
}
