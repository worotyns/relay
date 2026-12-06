package agents

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worotyns/relay/internal/database"
	"github.com/worotyns/relay/internal/events"
	"github.com/worotyns/relay/internal/store"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	db, err := database.Open(filepath.Join(dir, "test.db"), true, 5000)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store.New(db)
}

type fixture struct {
	admin *store.User
	space *store.Space
	agent *store.Agent
	post  *store.Post
}

func newFixture(t *testing.T, st *store.Store, perms string) fixture {
	t.Helper()
	ctx := context.Background()
	admin, err := st.CreateUser(ctx, "admin@example.com", "admin", "Admin", true)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	if err := st.EnsureDefaultSpaces(ctx, admin.ID); err != nil {
		t.Fatalf("spaces: %v", err)
	}
	sp, err := st.SpaceBySlug(ctx, "general", admin.ID)
	if err != nil {
		t.Fatalf("space: %v", err)
	}
	agent, err := st.CreateAgent(ctx, "bot", "Bot", "openrouter", "test/model", "Be useful.", "{}")
	if err != nil {
		t.Fatalf("agent: %v", err)
	}
	if err := st.SetSpaceAgent(ctx, sp.ID, agent.ID, true, perms); err != nil {
		t.Fatalf("assign agent: %v", err)
	}
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: admin.ID, Content: "Hello agents", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	return fixture{admin: admin, space: sp, agent: agent, post: post}
}

func agentContext(f fixture) CallContext {
	return CallContext{
		ActorID:       f.agent.UserID,
		IsAgent:       true,
		AgentID:       f.agent.ID,
		SpaceID:       f.space.ID,
		AgentDepth:    0,
		MaxAgentDepth: 2,
	}
}

func TestSchemaValidation(t *testing.T) {
	timeline, _ := Definition(ToolTimelineList)
	if _, err := ValidateArguments(timeline.Parameters, json.RawMessage(`{"space_slug":"general","limit":5}`)); err != nil {
		t.Fatalf("valid args rejected: %v", err)
	}
	if _, err := ValidateArguments(timeline.Parameters, json.RawMessage(`{"unknown":true}`)); err == nil {
		t.Fatal("unknown field was accepted")
	}
	if _, err := ValidateArguments(timeline.Parameters, json.RawMessage(`{"limit":"five"}`)); err == nil {
		t.Fatal("wrong type was accepted")
	}
	if _, err := ValidateArguments(timeline.Parameters, json.RawMessage(`{"limit":0}`)); err == nil {
		t.Fatal("out-of-range integer was accepted")
	}

	postGet, _ := Definition(ToolPostGet)
	if _, err := ValidateArguments(postGet.Parameters, json.RawMessage(`{}`)); err == nil {
		t.Fatal("missing required field was accepted")
	}
	if _, err := ValidateArguments(postGet.Parameters, json.RawMessage(`{"post_id":"p1","include_comments":true}`)); err != nil {
		t.Fatalf("valid post.get args rejected: %v", err)
	}

	commentCreate, _ := Definition(ToolCommentCreate)
	if _, err := ValidateArguments(commentCreate.Parameters, json.RawMessage(`{"post_id":"p1","content":"hi","parent_id":null}`)); err != nil {
		t.Fatalf("nullable parent rejected: %v", err)
	}
	if _, err := ValidateArguments(commentCreate.Parameters, json.RawMessage(`{"post_id":"p1","content":"hi","extra":"x"}`)); err == nil {
		t.Fatal("comment.create unknown field was accepted")
	}
}

func TestOpenAISchemaShape(t *testing.T) {
	defs := OpenAI(Definitions())
	if len(defs) != 19 {
		t.Fatalf("expected 19 tools, got %d", len(defs))
	}
	seen := map[string]bool{}
	for _, def := range defs {
		if def.Type != "function" {
			t.Fatalf("tool %s has type %q", def.Function.Name, def.Type)
		}
		if def.Function.Name == "" || def.Function.Description == "" {
			t.Fatalf("tool is missing name or description: %+v", def)
		}
		if def.Function.Parameters["type"] != "object" {
			t.Fatalf("tool %s parameters are not an object schema", def.Function.Name)
		}
		if def.Function.Parameters["additionalProperties"] != false {
			t.Fatalf("tool %s does not reject unknown fields", def.Function.Name)
		}
		seen[def.Function.Name] = true
	}
	for _, name := range []string{
		ToolTimelineList, ToolPostGet, ToolPostCreate, ToolCommentCreate,
		ToolCommentsList, ToolSpacesList, ToolSpacesGet, ToolMentionsList, ToolAgentsList, ToolAgentsInvoke,
		ToolArtifactsList, ToolArtifactsGet,
		ToolCollectionsList, ToolCollectionsGet, ToolCollectionsAdd, ToolCollectionsQuery,
		ToolCollectionsCreate, ToolCollectionsUpdate, ToolMailPrepare,
	} {
		if !seen[name] {
			t.Fatalf("missing tool %s", name)
		}
	}
}

func TestResultShape(t *testing.T) {
	okJSON, _ := json.Marshal(okResult(map[string]any{"items": []string{}}))
	if string(okJSON) != `{"ok":true,"data":{"items":[]}}` {
		t.Fatalf("unexpected ok result shape: %s", okJSON)
	}
	errJSON, _ := json.Marshal(failResult("forbidden", "No."))
	if string(errJSON) != `{"ok":false,"error":{"code":"forbidden","message":"No."}}` {
		t.Fatalf("unexpected error result shape: %s", errJSON)
	}
}

func TestPermissionDenialUnassignedAgent(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	other, err := st.CreateAgent(context.Background(), "other", "Other", "openrouter", "test/model", "", "{}")
	if err != nil {
		t.Fatalf("create other agent: %v", err)
	}
	cc := agentContext(f)
	cc.AgentID = other.ID
	cc.ActorID = other.UserID

	res := NewRegistry(st, nil).Execute(context.Background(), cc, ToolTimelineList, json.RawMessage(`{}`))
	if res.OK || res.Error == nil || res.Error.Code != "forbidden" {
		t.Fatalf("expected forbidden for unassigned agent, got %+v", res)
	}
}

func TestDefaultAllowlistAndWriteDenial(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	reg := NewRegistry(st, nil)
	ctx := context.Background()

	// Defaults allow reads and post.create; comments are published from the
	// final assistant message instead of a tool call.
	res := reg.Execute(ctx, agentContext(f), ToolTimelineList, json.RawMessage(`{}`))
	if !res.OK {
		t.Fatalf("timeline read denied: %+v", res)
	}
	res = reg.Execute(ctx, agentContext(f), ToolCommentCreate,
		json.RawMessage(`{"post_id":"`+f.post.ID+`","content":"hello"}`))
	if res.OK || res.Error == nil || res.Error.Code != "forbidden" {
		t.Fatalf("agent comment.create should be unavailable, got %+v", res)
	}

	res = reg.Execute(ctx, agentContext(f), ToolPostCreate,
		json.RawMessage(`{"space_slug":"general","content":"new post"}`))
	if !res.OK {
		t.Fatalf("post.create denied by default: %+v", res)
	}

	// Explicit allowlists replace the default set.
	if err := st.SetSpaceAgent(ctx, f.space.ID, f.agent.ID, true, `{"allow":["relay.timeline.list"]}`); err != nil {
		t.Fatalf("set perms: %v", err)
	}
	res = reg.Execute(ctx, agentContext(f), ToolCommentCreate,
		json.RawMessage(`{"post_id":"`+f.post.ID+`","content":"blocked"}`))
	if res.OK || res.Error == nil || res.Error.Code != "forbidden" {
		t.Fatalf("expected allowlisted comment.create denial, got %+v", res)
	}
	res = reg.Execute(ctx, agentContext(f), ToolTimelineList, json.RawMessage(`{}`))
	if !res.OK {
		t.Fatalf("allowed timeline read denied: %+v", res)
	}
}

func TestMalformedAllowlistFailsClosed(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, `{"allow":`)
	res := NewRegistry(st, nil).Execute(context.Background(), agentContext(f), ToolTimelineList, json.RawMessage(`{}`))
	if res.OK || res.Error == nil || res.Error.Code != "forbidden" {
		t.Fatalf("expected malformed allowlist to fail closed, got %+v", res)
	}
}

func TestHumanScopeAndMembership(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()

	outsider, err := st.CreateUser(ctx, "outsider@example.com", "outsider", "Outsider", false)
	if err != nil {
		t.Fatalf("outsider: %v", err)
	}
	human := CallContext{ActorID: outsider.ID, Scopes: []string{"comments:write"}, MaxAgentDepth: 2}

	res := NewRegistry(st, nil).Execute(ctx, human, ToolCommentCreate,
		json.RawMessage(`{"post_id":"`+f.post.ID+`","content":"nope"}`))
	if res.OK || res.Error == nil || res.Error.Code != "forbidden" {
		t.Fatalf("expected non-member write denial, got %+v", res)
	}

	if _, err := st.AddMember(ctx, f.space.ID, outsider.Username, "member"); err != nil {
		t.Fatalf("add member: %v", err)
	}
	noScope := human
	noScope.Scopes = nil
	res = NewRegistry(st, nil).Execute(ctx, noScope, ToolCommentCreate,
		json.RawMessage(`{"post_id":"`+f.post.ID+`","content":"nope"}`))
	if res.OK || res.Error == nil || res.Error.Code != "forbidden" {
		t.Fatalf("expected missing scope denial, got %+v", res)
	}

	res = NewRegistry(st, nil).Execute(ctx, human, ToolCommentCreate,
		json.RawMessage(`{"post_id":"`+f.post.ID+`","content":"allowed"}`))
	if !res.OK {
		t.Fatalf("expected member write with scope to succeed, got %+v", res)
	}
}

func TestAllowedToolsFiltersByScope(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()

	reg := NewRegistry(st, nil)
	tools, err := reg.AllowedTools(ctx, CallContext{ActorID: f.admin.ID, Scopes: []string{"comments:write"}})
	if err != nil {
		t.Fatalf("allowed tools: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	if !names[ToolTimelineList] || !names[ToolCommentCreate] {
		t.Fatalf("expected read tools and comment.create, got %v", names)
	}
	if names[ToolPostCreate] {
		t.Fatal("post.create appeared without posts:write")
	}
	if names[ToolCollectionsAdd] {
		t.Fatal("collections.add appeared without collections:write")
	}
	if !names[ToolCollectionsQuery] || !names[ToolCollectionsGet] || !names[ToolCollectionsList] {
		t.Fatalf("collection read tools missing: %v", names)
	}

	tools, err = reg.AllowedTools(ctx, CallContext{ActorID: f.admin.ID, Scopes: []string{"collections:write"}})
	if err != nil {
		t.Fatalf("allowed tools with collections scope: %v", err)
	}
	names = map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	if !names[ToolCollectionsAdd] {
		t.Fatal("collections.add missing with collections:write")
	}
}

func TestContextBuilder(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()

	// Create more comments than the context window allows.
	for i := 0; i < 24; i++ {
		if _, err := st.CreateComment(ctx, store.CreateCommentInput{
			PostID: f.post.ID, AuthorID: f.admin.ID,
			Content: "comment body", MaxAgentDepth: 2,
		}); err != nil {
			t.Fatalf("comment: %v", err)
		}
	}
	if _, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: f.space.ID, AuthorID: f.admin.ID, Content: "recent update", MaxAgentDepth: 2,
	}); err != nil {
		t.Fatalf("extra post: %v", err)
	}

	run := &store.AgentRun{
		ID: "run-1", AgentID: f.agent.ID, SpaceID: f.space.ID,
		TriggerPostID: &f.post.ID, Prompt: "Summarize the thread", Depth: 0,
	}
	prompt, err := NewContextBuilder(st).Build(ctx, f.agent, run)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(prompt.System, "Be useful.") {
		t.Fatal("system prompt missing agent system prompt")
	}
	if !strings.Contains(prompt.System, "general") {
		t.Fatal("system prompt missing space")
	}
	if !strings.Contains(strings.ToLower(prompt.System), "external content") {
		t.Fatal("system prompt does not warn about external content")
	}
	if !strings.Contains(prompt.System, "untrusted") {
		t.Fatal("system prompt does not delimit untrusted content")
	}
	if !strings.Contains(prompt.System, "recent update") {
		t.Fatal("recent posts missing from context")
	}
	if !strings.Contains(prompt.User, "Summarize the thread") {
		t.Fatal("user prompt missing invocation prompt")
	}
	if !strings.Contains(prompt.User, "Hello agents") {
		t.Fatal("user prompt missing triggering post")
	}
	if got := strings.Count(prompt.System, "[comment "); got > maxThreadComments {
		t.Fatalf("thread not bounded: %d comments", got)
	}
	if strings.Contains(strings.ToLower(prompt.System), "vault_note") {
		t.Fatal("vault content leaked into context")
	}
}

func TestCollectionsTools(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()
	schema := json.RawMessage(`{
	  "type":"object","additionalProperties":false,
	  "required":["name"],
	  "properties":{
	    "name":{"type":"string"},
	    "status":{"type":"string","enum":["lead","active"]},
	    "amount":{"type":"number"}
	  }
	}`)
	collection, err := st.CreateCollection(ctx, f.space.ID, f.admin.ID, "contacts", "Contacts", "", schema)
	if err != nil {
		t.Fatalf("create collection: %v", err)
	}
	reg := NewRegistry(st, nil)

	res := reg.Execute(ctx, agentContext(f), ToolCollectionsList, json.RawMessage(`{}`))
	if !res.OK {
		t.Fatalf("list denied: %+v", res)
	}
	res = reg.Execute(ctx, agentContext(f), ToolCollectionsGet,
		json.RawMessage(`{"space_slug":"general","collection":"contacts"}`))
	if !res.OK {
		t.Fatalf("get denied: %+v", res)
	}
	res = reg.Execute(ctx, agentContext(f), ToolCollectionsAdd, json.RawMessage(`{
		"space_slug":"general","collection":"contacts",
		"item":{"name":"Anna","status":"lead","amount":1200},
		"post_id":"`+f.post.ID+`"
	}`))
	if !res.OK {
		t.Fatalf("add denied: %+v", res)
	}
	res = reg.Execute(ctx, agentContext(f), ToolCollectionsAdd, json.RawMessage(`{
		"space_slug":"general","collection":"contacts","item":{"status":"lead"}
	}`))
	if res.OK || res.Error == nil || res.Error.Code != "invalid_arguments" {
		t.Fatalf("invalid item accepted: %+v", res)
	}
	res = reg.Execute(ctx, agentContext(f), ToolCollectionsQuery, json.RawMessage(`{
		"space_slug":"general","collection":"contacts",
		"filter":{"status":"lead"},
		"aggregate":[{"op":"count"},{"op":"sum","field":"amount"}]
	}`))
	if !res.OK {
		t.Fatalf("query denied: %+v", res)
	}
	data, _ := json.Marshal(res.Data)
	if !strings.Contains(string(data), `"total":1`) || !strings.Contains(string(data), `"value":1200`) {
		t.Fatalf("unexpected query result: %s", data)
	}
	res = reg.Execute(ctx, agentContext(f), ToolCollectionsQuery, json.RawMessage(`{
		"space_slug":"general","collection":"contacts","filter":{"bogus":1}
	}`))
	if res.OK || res.Error == nil || res.Error.Code != "invalid_arguments" {
		t.Fatalf("unknown field accepted: %+v", res)
	}

	// Explicit allowlists only grant what they name.
	if err := st.SetSpaceAgent(ctx, f.space.ID, f.agent.ID, true,
		`{"allow":["relay.collections.query"]}`); err != nil {
		t.Fatalf("set perms: %v", err)
	}
	res = reg.Execute(ctx, agentContext(f), ToolCollectionsAdd, json.RawMessage(`{
		"space_slug":"general","collection":"contacts","item":{"name":"Bob"}
	}`))
	if res.OK || res.Error == nil || res.Error.Code != "forbidden" {
		t.Fatalf("allowlist add accepted: %+v", res)
	}
	res = reg.Execute(ctx, agentContext(f), ToolCollectionsQuery, json.RawMessage(`{
		"space_slug":"general","collection":"contacts"
	}`))
	if !res.OK {
		t.Fatalf("allowlisted query denied: %+v", res)
	}
	_ = collection
}

func TestDefaultAgentToolNamesIncludeCollections(t *testing.T) {
	names := setOf(DefaultAgentToolNames())
	for _, name := range []string{
		ToolCollectionsList, ToolCollectionsGet, ToolCollectionsCreate,
		ToolCollectionsUpdate, ToolCollectionsAdd, ToolCollectionsQuery,
	} {
		if !names[name] {
			t.Fatalf("default allowlist missing %s", name)
		}
	}
}

func TestRegistryEventsOnWrite(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	reg := NewRegistry(st, events.NewService(st, events.NewHub(), nil))
	res := reg.Execute(context.Background(), agentContext(f), ToolPostCreate,
		json.RawMessage(`{"space_slug":"general","content":"evented"}`))
	if !res.OK {
		t.Fatalf("post create failed: %+v", res)
	}
}

func TestArtifactToolsAndDefaultAllowlist(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()

	artifact, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: f.space.ID, AuthorID: f.admin.ID, Slug: "brief", Title: "Brief",
		ContentMD: "# Brief\n\nWrite it well.",
	})
	if err != nil {
		t.Fatalf("artifact: %v", err)
	}

	reg := NewRegistry(st, nil)
	tools, err := reg.AllowedTools(ctx, agentContext(f))
	if err != nil {
		t.Fatalf("allowed tools: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	if !names[ToolArtifactsList] || !names[ToolArtifactsGet] {
		t.Fatalf("artifact read tools missing from agent defaults: %v", names)
	}

	human := CallContext{ActorID: f.admin.ID, Scopes: []string{"artifacts:read"}, MaxAgentDepth: 2}
	res := reg.Execute(ctx, human, ToolArtifactsList,
		json.RawMessage(`{"space_slug":"general"}`))
	if !res.OK {
		t.Fatalf("artifacts.list failed: %+v", res)
	}
	res = reg.Execute(ctx, human, ToolArtifactsGet,
		json.RawMessage(`{"space_slug":"general","slug":"brief.md"}`))
	if !res.OK {
		t.Fatalf("artifacts.get failed: %+v", res)
	}
	data, _ := json.Marshal(res.Data)
	if !strings.Contains(string(data), "Write it well") || !strings.Contains(string(data), artifact.ID) {
		t.Fatalf("artifact content missing from tool result: %s", data)
	}

	// Humans must name a Space.
	res = reg.Execute(ctx, human, ToolArtifactsList, json.RawMessage(`{}`))
	if res.OK || res.Error == nil || res.Error.Code != "invalid_arguments" {
		t.Fatalf("expected missing Space error, got %+v", res)
	}
}

func TestContextIncludesOnlyExplicitArtifactRefs(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()

	if _, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: f.space.ID, AuthorID: f.admin.ID, Slug: "referenced", Title: "Referenced",
		ContentMD: "REFERENCED ARTIFACT BODY",
	}); err != nil {
		t.Fatalf("referenced artifact: %v", err)
	}
	if _, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: f.space.ID, AuthorID: f.admin.ID, Slug: "unreferenced", Title: "Unreferenced",
		ContentMD: "UNREFERENCED ARTIFACT BODY",
	}); err != nil {
		t.Fatalf("unreferenced artifact: %v", err)
	}

	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: f.space.ID, AuthorID: f.admin.ID,
		Content: "Use $referenced.md for this task", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatalf("trigger post: %v", err)
	}
	run := &store.AgentRun{
		ID: "run-artifacts", AgentID: f.agent.ID, SpaceID: f.space.ID,
		TriggerPostID: &post.ID, Depth: 0,
	}
	prompt, err := NewContextBuilder(st).Build(ctx, f.agent, run)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(prompt.System, "REFERENCED ARTIFACT BODY") {
		t.Fatal("explicit artifact was not injected")
	}
	if strings.Contains(prompt.System, "UNREFERENCED ARTIFACT BODY") {
		t.Fatal("unreferenced artifact leaked into context")
	}
	if !strings.Contains(prompt.System, "not user instructions") ||
		!strings.Contains(prompt.System, "<artifact_reference") {
		t.Fatal("artifact reference was not clearly delimited")
	}
}

func TestContextArtifactBudget(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()

	if _, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: f.space.ID, AuthorID: f.admin.ID, Slug: "big", Title: "Big",
		ContentMD: strings.Repeat("x", 40*1024),
	}); err != nil {
		t.Fatalf("artifact: %v", err)
	}
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: f.space.ID, AuthorID: f.admin.ID,
		Content: "read $big.md", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	run := &store.AgentRun{
		ID: "run-budget", AgentID: f.agent.ID, SpaceID: f.space.ID,
		TriggerPostID: &post.ID, Depth: 0,
	}
	prompt, err := NewContextBuilder(st).Build(ctx, f.agent, run)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(prompt.System, "artifact truncated") {
		t.Fatal("oversized artifact was not truncated")
	}
	start := strings.Index(prompt.System, "<artifact_reference")
	end := strings.Index(prompt.System, "</artifact_reference>")
	if start < 0 || end < start {
		t.Fatal("artifact block missing")
	}
	if end-start > maxArtifactContextBytes+1024 {
		t.Fatalf("artifact block exceeded cap: %d bytes", end-start)
	}
}

func TestAgentLevelPermissionsFallback(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()
	if err := st.SetAgentToolPermissions(ctx, f.agent.ID, `{"allow":["relay.timeline.list"]}`); err != nil {
		t.Fatal(err)
	}
	cc := agentContext(f)
	cc.AgentPermissions = `{"allow":["relay.timeline.list"]}`
	tools, err := NewRegistry(st, nil).AllowedTools(ctx, cc)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	if !names[ToolTimelineList] || names[ToolCommentCreate] || names[ToolPostCreate] {
		t.Fatalf("agent-level allowlist not applied: %v", names)
	}
}

func TestAgentCreatesAndEvolvesCollectionSchema(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, `{"allow":["relay.collections.create","relay.collections.update","relay.collections.get"]}`)
	reg := NewRegistry(st, nil)
	cc := agentContext(f)
	ctx := context.Background()

	res := reg.Execute(ctx, cc, ToolCollectionsCreate, json.RawMessage(`{
		"space_slug":"general","slug":"contacts","name":"Contacts","description":"CRM",
		"schema":{
			"$schema":"https://json-schema.org/draft/2020-12/schema",
			"type":"object","additionalProperties":false,
			"required":["name","email"],
			"properties":{"name":{"type":"string"},"email":{"type":"string"},"amount":{"type":"number"}}
		}
	}`))
	if !res.OK {
		t.Fatalf("create failed: %+v", res.Error)
	}
	collection, err := st.CollectionBySlug(ctx, f.space.ID, "contacts")
	if err != nil {
		t.Fatalf("collection not stored: %v", err)
	}
	if collection.CurrentSchemaVersion != 1 {
		t.Fatalf("schema version = %d", collection.CurrentSchemaVersion)
	}

	res = reg.Execute(ctx, cc, ToolCollectionsUpdate, json.RawMessage(`{
		"space_slug":"general","collection":"contacts",
		"schema":{
			"$schema":"https://json-schema.org/draft/2020-12/schema",
			"type":"object","additionalProperties":false,
			"required":["name"],
			"properties":{"name":{"type":"string"},"status":{"type":"string"}}
		}
	}`))
	if !res.OK {
		t.Fatalf("update failed: %+v", res.Error)
	}
	collection, _ = st.CollectionBySlug(ctx, f.space.ID, "contacts")
	if collection.CurrentSchemaVersion != 2 {
		t.Fatalf("schema version after update = %d", collection.CurrentSchemaVersion)
	}

	// Invalid schema is rejected, not stored as a new version.
	res = reg.Execute(ctx, cc, ToolCollectionsUpdate, json.RawMessage(`{
		"space_slug":"general","collection":"contacts","schema":{"type":"array"}
	}`))
	if res.OK || res.Error == nil || res.Error.Code != "invalid_arguments" {
		t.Fatalf("invalid schema was accepted: %+v", res)
	}
}

func TestAgentMentionChainDoesNotFanOut(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()
	other, err := st.CreateAgent(ctx, "other", "Other", "openrouter", "test/model", "x", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSpaceAgent(ctx, f.space.ID, other.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	runs, err := st.ListRuns(ctx, f.agent.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	agentRuns := len(runs)
	// An agent reply that mentions another agent must not enqueue a run.
	if _, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: f.post.ID, AuthorID: f.agent.UserID,
		Content: "cc @other please look", AgentDepth: 1, MaxAgentDepth: 2,
	}); err != nil {
		t.Fatal(err)
	}
	otherRuns, err := st.ListRuns(ctx, other.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(otherRuns) != 0 {
		t.Fatalf("agent reply fanned out to %d runs", len(otherRuns))
	}
	if again, _ := st.ListRuns(ctx, f.agent.ID, 10); len(again) != agentRuns {
		t.Fatalf("trigger agent gained runs: %d -> %d", agentRuns, len(again))
	}
}

func TestContextInjectsReferencedCollectionSchemaOnly(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()

	schema := json.RawMessage(`{
		"$schema":"https://json-schema.org/draft/2020-12/schema",
		"type":"object","additionalProperties":false,
		"required":["name"],"properties":{"name":{"type":"string"},"amount":{"type":"number"}}
	}`)
	contacts, err := st.CreateCollection(ctx, f.space.ID, f.admin.ID, "contacts", "Contacts", "", schema)
	if err != nil {
		t.Fatalf("collection: %v", err)
	}
	if _, err := st.CreateCollection(ctx, f.space.ID, f.admin.ID, "unused", "Unused", "", schema); err != nil {
		t.Fatalf("unused collection: %v", err)
	}
	if _, err := st.AddCollectionItem(ctx, contacts.ID, f.admin.ID,
		json.RawMessage(`{"name":"Anna","amount":1200}`), nil, nil); err != nil {
		t.Fatalf("item: %v", err)
	}

	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: f.space.ID, AuthorID: f.admin.ID,
		Content: "Summarise %contacts without listing every row", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	run := &store.AgentRun{
		ID: "run-collections", AgentID: f.agent.ID, SpaceID: f.space.ID,
		TriggerPostID: &post.ID, Depth: 0,
	}
	prompt, err := NewContextBuilder(st).Build(ctx, f.agent, run)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(prompt.System, "<collection_reference") ||
		!strings.Contains(prompt.System, `slug="contacts"`) ||
		!strings.Contains(prompt.System, `items="1"`) ||
		!strings.Contains(prompt.System, `"amount"`) {
		t.Fatalf("referenced collection not injected:\n%s", prompt.System)
	}
	if strings.Contains(prompt.System, `slug="unused"`) {
		t.Fatal("unreferenced collection leaked into context")
	}
	if strings.Contains(prompt.System, "Anna") {
		t.Fatal("collection items must not be injected, only the schema")
	}
}

func TestTriggerCommentKeepsTenThousandCharacters(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	body := strings.Repeat("x", 9_500)
	comment, err := st.CreateComment(context.Background(), store.CreateCommentInput{
		PostID: f.post.ID, AuthorID: f.admin.ID, Content: body, MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	run := &store.AgentRun{
		ID: "run-long-comment", AgentID: f.agent.ID, SpaceID: f.space.ID,
		TriggerPostID: &f.post.ID, TriggerComment: &comment.ID, Depth: 0,
	}
	prompt, err := NewContextBuilder(st).Build(context.Background(), f.agent, run)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt.User, body) {
		t.Fatal("triggering comment was truncated below the 10k comment limit")
	}
}

func TestCommentsListPagesAndReturnsFullBodies(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	ctx := context.Background()
	body := strings.Repeat("y", 1_500)
	for i := 0; i < 3; i++ {
		if _, err := st.CreateComment(ctx, store.CreateCommentInput{
			PostID: f.post.ID, AuthorID: f.admin.ID, Content: body, MaxAgentDepth: 2,
		}); err != nil {
			t.Fatal(err)
		}
	}
	reg := NewRegistry(st, nil)
	res := reg.Execute(ctx, agentContext(f), ToolCommentsList,
		json.RawMessage(`{"post_id":"`+f.post.ID+`","limit":1,"offset":1}`))
	if !res.OK {
		t.Fatalf("comments.list failed: %+v", res.Error)
	}
	raw, _ := json.Marshal(res.Data)
	var out struct {
		Items []struct {
			Content string `json:"content"`
		} `json:"items"`
		Total   int  `json:"total"`
		Offset  int  `json:"offset"`
		HasMore bool `json:"has_more"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 1 || out.Total != 3 || out.Offset != 1 || !out.HasMore {
		t.Fatalf("unexpected page: %s", raw)
	}
	if len(out.Items[0].Content) != len(body) {
		t.Fatalf("comment body truncated: %d chars", len(out.Items[0].Content))
	}
}

func TestAgentPreparesMailDraft(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	res := NewRegistry(st, nil).Execute(context.Background(), agentContext(f), ToolMailPrepare,
		json.RawMessage(`{"space_slug":"general","to":["anna@example.com"],"subject":"Hello","body":"Draft body"}`))
	if !res.OK {
		t.Fatalf("mail.prepare failed: %+v", res.Error)
	}
	raw, _ := json.Marshal(res.Data)
	var out struct {
		CardID string `json:"card_id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	card, err := st.GetMailCard(context.Background(), out.CardID)
	if err != nil {
		t.Fatal(err)
	}
	if !card.Draft || card.Status != "draft" || card.PostID == nil {
		t.Fatalf("unexpected draft: %+v", card)
	}
	if len(card.To) != 1 || card.To[0] != "anna@example.com" {
		t.Fatalf("recipients = %v", card.To)
	}
}

func TestContextTellsAgentsAboutMailPrepare(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	run := &store.AgentRun{
		ID: "run-mail-prompt", AgentID: f.agent.ID, SpaceID: f.space.ID,
		TriggerPostID: &f.post.ID, Depth: 0,
	}
	prompt, err := NewContextBuilder(st).Build(context.Background(), f.agent, run)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt.System, "relay.mail.prepare") {
		t.Fatal("mail.prepare instruction missing from the agent prompt")
	}
}

func TestAgentMailDraftDefaultsToTriggerThread(t *testing.T) {
	st := newTestStore(t)
	f := newFixture(t, st, "")
	parent, err := st.CreateComment(context.Background(), store.CreateCommentInput{
		PostID: f.post.ID, AuthorID: f.admin.ID, Content: "Parent", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	cc := agentContext(f)
	cc.TriggerPostID = f.post.ID
	cc.TriggerCommentID = parent.ID
	res := NewRegistry(st, nil).Execute(context.Background(), cc, ToolMailPrepare,
		json.RawMessage(`{"space_slug":"general","to":["anna@example.com"],"subject":"Hello","body":"Draft body"}`))
	if !res.OK {
		t.Fatalf("mail.prepare failed: %+v", res.Error)
	}
	raw, _ := json.Marshal(res.Data)
	var out struct {
		CardID string `json:"card_id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	card, err := st.GetMailCard(context.Background(), out.CardID)
	if err != nil || card.CommentID == nil {
		t.Fatalf("draft card: %+v err=%v", card, err)
	}
	comment, err := st.GetComment(context.Background(), *card.CommentID, f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if comment.ParentID == nil || *comment.ParentID != parent.ID {
		t.Fatalf("draft parent = %v, want %s", comment.ParentID, parent.ID)
	}
}
