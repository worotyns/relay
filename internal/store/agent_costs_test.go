package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/worotyns/relay/internal/store"
)

func TestRecordRunCostCreatesIdempotentCollection(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()

	agent, err := st.CreateAgent(ctx, "costbot", "Cost Bot", "openrouter", "deepseek/test-model", "Be useful.", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSpaceAgent(ctx, sp.ID, agent.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: admin.ID, Content: "Run something", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.CreateRun(ctx, agent.ID, sp.ID, &post.ID, nil, "", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.MarkRunRunning(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.AddRunEvent(ctx, run.ID, "message", `{"role":"assistant","iteration":0,"tool_calls":["relay.timeline.list"]}`); err != nil {
		t.Fatal(err)
	}
	if err := st.AddRunEvent(ctx, run.ID, "tool_call", `{"tool":"relay.timeline.list"}`); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(ctx, run.ID, "completed", "", "", "", 1200, 300, 0.0123); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordRunCost(ctx, run.ID, ""); err != nil {
		t.Fatal(err)
	}

	collection, err := st.CollectionBySlug(ctx, sp.ID, store.LLMCostsSlug)
	if err != nil {
		t.Fatalf("llm_costs not created: %v", err)
	}
	items, total, err := st.ListCollectionItems(ctx, collection.ID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("expected one cost row, got %d/%d", total, len(items))
	}
	var item map[string]any
	if err := json.Unmarshal(items[0].Item, &item); err != nil {
		t.Fatal(err)
	}
	if item["run_id"] != run.ID || item["agent"] != "costbot" ||
		item["provider"] != "openrouter" || item["model"] != "deepseek/test-model" {
		t.Fatalf("unexpected item identity: %+v", item)
	}
	if item["input_tokens"] != float64(1200) || item["output_tokens"] != float64(300) ||
		item["cost_usd"] != 0.0123 || item["iterations"] != float64(1) ||
		item["tool_calls"] != float64(1) {
		t.Fatalf("unexpected usage fields: %+v", item)
	}
	if item["post_id"] != post.ID {
		t.Fatalf("source post missing: %+v", item)
	}

	// Worker retries must not duplicate the row.
	if err := st.RecordRunCost(ctx, run.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, total, _ := st.ListCollectionItems(ctx, collection.ID, 10, 0); total != 1 {
		t.Fatalf("duplicate cost row: %d", total)
	}
}
