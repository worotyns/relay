package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/worotyns/relay/internal/store"
)

const contactsSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["name", "email"],
  "properties": {
    "name": {"type": "string"},
    "email": {"type": "string", "format": "email"},
    "company": {"type": "string"},
    "status": {"type": "string", "enum": ["lead", "active", "closed"]},
    "amount": {"type": "number"},
    "date": {"type": "string", "format": "date"},
    "tags": {"type": "array", "items": {"type": "string"}}
  }
}`

func collectionFixture(t *testing.T) (*store.Store, *store.User, *store.Space) {
	t.Helper()
	st := setup(t)
	ctx := context.Background()
	admin, err := st.CreateUser(ctx, "admin@example.com", "admin", "Admin", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureDefaultSpaces(ctx, admin.ID); err != nil {
		t.Fatal(err)
	}
	sp, err := st.SpaceBySlug(ctx, "general", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	return st, admin, sp
}

func addContact(t *testing.T, st *store.Store, admin *store.User, collectionID string, item string) string {
	t.Helper()
	created, err := st.AddCollectionItem(context.Background(), collectionID, admin.ID,
		json.RawMessage(item), nil, nil)
	if err != nil {
		t.Fatalf("add item: %v", err)
	}
	return created.ID
}

func TestCollectionSchemaValidation(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()

	invalidSchemas := []string{
		`[]`,
		`{"type":"not-a-type"}`,
		`{"type":"object","properties":{"x":{"type":"string"}},"required":5}`,
		`{"type":"object","properties":{"x":{"$ref":"file:///etc/passwd"}}}`,
		`{`,
	}
	for _, raw := range invalidSchemas {
		if _, err := st.CreateCollection(ctx, sp.ID, admin.ID, "bad", "Bad", "", json.RawMessage(raw)); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("schema %s should be rejected, got %v", raw, err)
		}
	}

	c, err := st.CreateCollection(ctx, sp.ID, admin.ID, "contacts", "Contacts", "", json.RawMessage(contactsSchema))
	if err != nil {
		t.Fatalf("create collection: %v", err)
	}
	if c.CurrentSchemaVersion != 1 || c.ItemCount != 0 {
		t.Fatalf("unexpected new collection: %+v", c)
	}

	invalidItems := []string{
		`{"name":"Anna"}`,                                      // required email
		`{"name":5,"email":"anna@example.com"}`,                // wrong type
		`{"name":"Anna","email":"nope"}`,                       // format email
		`{"name":"Anna","email":"a@b.co","status":"unknown"}`,  // enum
		`{"name":"Anna","email":"a@b.co","unexpected":true}`,   // additionalProperties
		`{"name":"Anna","email":"a@b.co","date":"not-a-date"}`, // format date
		`"not an object"`,
	}
	for _, raw := range invalidItems {
		if _, err := st.AddCollectionItem(ctx, c.ID, admin.ID, json.RawMessage(raw), nil, nil); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("item %s should be rejected, got %v", raw, err)
		}
	}

	addContact(t, st, admin, c.ID, `{"name":"Anna","email":"anna@example.com","status":"lead","amount":1200}`)
	if _, err := st.AddCollectionItem(ctx, c.ID, admin.ID,
		json.RawMessage(`{"name":"Anna","email":"anna@example.com","status":"lead"}`), nil, nil); err != nil {
		t.Fatalf("valid item rejected: %v", err)
	}
}

func TestCollectionQueryFiltersSortAndAggregates(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()
	c, err := st.CreateCollection(ctx, sp.ID, admin.ID, "contacts", "Contacts", "", json.RawMessage(contactsSchema))
	if err != nil {
		t.Fatal(err)
	}
	addContact(t, st, admin, c.ID, `{"name":"Anna","email":"anna@example.com","company":"Acme","status":"active","amount":1200,"date":"2026-02-01","tags":["vip","eu"]}`)
	addContact(t, st, admin, c.ID, `{"name":"Bob","email":"bob@example.com","company":"Globex","status":"lead","amount":300,"date":"2026-03-01"}`)
	addContact(t, st, admin, c.ID, `{"name":"Cara","email":"cara@example.com","company":"Acme","status":"active","amount":5200,"date":"2026-04-01"}`)
	addContact(t, st, admin, c.ID, `{"name":"Dan","email":"dan@example.com","company":"Initech","status":"closed","amount":900,"date":"2025-12-01"}`)

	query := func(q store.CollectionQuery) *store.CollectionQueryResult {
		t.Helper()
		result, err := st.QueryCollection(ctx, c.ID, q)
		if err != nil {
			t.Fatalf("query: %v", err)
		}
		return result
	}

	result := query(store.CollectionQuery{Filter: map[string]any{"status": "active"}})
	if result.Total != 2 || len(result.Items) != 2 {
		t.Fatalf("status filter: total=%d items=%d", result.Total, len(result.Items))
	}

	result = query(store.CollectionQuery{Filter: map[string]any{
		"amount": map[string]any{"$gte": 1000, "$lt": 5000},
	}})
	if result.Total != 1 || result.Items[0].Item == nil {
		t.Fatalf("range filter: total=%d", result.Total)
	}

	result = query(store.CollectionQuery{Filter: map[string]any{
		"company": map[string]any{"$in": []any{"Acme", "Globex"}},
	}})
	if result.Total != 3 {
		t.Fatalf("$in: %d", result.Total)
	}

	result = query(store.CollectionQuery{Filter: map[string]any{
		"$or": []any{
			map[string]any{"company": "Acme"},
			map[string]any{"status": "closed"},
		},
	}})
	if result.Total != 3 {
		t.Fatalf("$or: %d", result.Total)
	}

	result = query(store.CollectionQuery{Filter: map[string]any{
		"tags": map[string]any{"$contains": "vip"},
	}})
	if result.Total != 1 {
		t.Fatalf("array $contains: %d", result.Total)
	}

	result = query(store.CollectionQuery{Filter: map[string]any{
		"company": map[string]any{"$contains": "Acm"},
	}})
	if result.Total != 2 {
		t.Fatalf("string $contains: %d", result.Total)
	}

	result = query(store.CollectionQuery{Filter: map[string]any{
		"company": map[string]any{"$exists": true},
	}})
	if result.Total != 4 {
		t.Fatalf("$exists true: %d", result.Total)
	}
	result = query(store.CollectionQuery{Filter: map[string]any{
		"tags": map[string]any{"$exists": false},
	}})
	if result.Total != 3 {
		t.Fatalf("$exists false: %d", result.Total)
	}

	result = query(store.CollectionQuery{Sort: []store.CollectionSort{{Field: "amount", Dir: "desc"}}, Limit: 2})
	if len(result.Items) != 2 {
		t.Fatalf("limit: %d", len(result.Items))
	}
	var top struct {
		Amount float64 `json:"amount"`
	}
	if err := json.Unmarshal(result.Items[0].Item, &top); err != nil || top.Amount != 5200 {
		t.Fatalf("sort desc: %s err=%v", result.Items[0].Item, err)
	}

	result = query(store.CollectionQuery{Aggregate: []store.CollectionAggregate{
		{Op: "count"},
		{Op: "sum", Field: "amount"},
		{Op: "avg", Field: "amount"},
		{Op: "min", Field: "amount"},
		{Op: "max", Field: "amount"},
		{Op: "group_by", Field: "status"},
	}})
	if len(result.Aggregates) != 6 {
		t.Fatalf("aggregates: %d", len(result.Aggregates))
	}
	if got := result.Aggregates[0].Value; got != 4 {
		t.Fatalf("count: %#v", got)
	}
	if got, _ := result.Aggregates[1].Value.(int64); got != 7600 {
		t.Fatalf("sum: %#v", result.Aggregates[1].Value)
	}
	if got, _ := result.Aggregates[2].Value.(float64); got != 1900 {
		t.Fatalf("avg: %#v", result.Aggregates[2].Value)
	}
	if got, _ := result.Aggregates[3].Value.(int64); got != 300 {
		t.Fatalf("min: %#v", result.Aggregates[3].Value)
	}
	if got, _ := result.Aggregates[4].Value.(int64); got != 5200 {
		t.Fatalf("max: %#v", result.Aggregates[4].Value)
	}
	groups := result.Aggregates[5].Groups
	if len(groups) != 3 {
		t.Fatalf("groups: %+v", groups)
	}
}

func TestCollectionQueryRejectsUnknownFieldsAndInjections(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()
	c, err := st.CreateCollection(ctx, sp.ID, admin.ID, "contacts", "Contacts", "", json.RawMessage(contactsSchema))
	if err != nil {
		t.Fatal(err)
	}
	addContact(t, st, admin, c.ID, `{"name":"Anna","email":"anna@example.com","amount":10}`)

	queries := []store.CollectionQuery{
		{Filter: map[string]any{"unknown": "x"}},
		{Filter: map[string]any{"amount": map[string]any{"$bogus": 1}}},
		{Filter: map[string]any{"amount); DROP TABLE collection_items; --": 1}},
		{Sort: []store.CollectionSort{{Field: "missing", Dir: "desc"}}},
		{Sort: []store.CollectionSort{{Field: "amount", Dir: "sideways"}}},
		{Aggregate: []store.CollectionAggregate{{Op: "sum", Field: "missing"}}},
		{Aggregate: []store.CollectionAggregate{{Op: "median", Field: "amount"}}},
		{Filter: map[string]any{"$nope": []any{}}},
	}
	for _, q := range queries {
		if _, err := st.QueryCollection(ctx, c.ID, q); !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("query %+v should be rejected, got %v", q, err)
		}
	}
	// Unknown sort fields are rejected even though the item still lists.
	if _, _, err := st.ListCollectionItems(ctx, c.ID, 50, 0); err != nil {
		t.Fatalf("items after rejected queries: %v", err)
	}
}

func TestCollectionSchemaVersioning(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()
	c, err := st.CreateCollection(ctx, sp.ID, admin.ID, "contacts", "Contacts", "", json.RawMessage(contactsSchema))
	if err != nil {
		t.Fatal(err)
	}
	oldID := addContact(t, st, admin, c.ID, `{"name":"Anna","email":"anna@example.com"}`)

	v2 := `{
	  "type":"object",
	  "additionalProperties": false,
	  "required":["name","email","company"],
	  "properties":{
	    "name":{"type":"string"},
	    "email":{"type":"string","format":"email"},
	    "company":{"type":"string"},
	    "status":{"type":"string","enum":["lead","active","closed"]},
	    "amount":{"type":"number"}
	  }
	}`
	updated, err := st.UpdateCollection(ctx, c.ID, admin.ID, nil, nil, json.RawMessage(v2))
	if err != nil {
		t.Fatalf("update schema: %v", err)
	}
	if updated.CurrentSchemaVersion != 2 {
		t.Fatalf("version: %d", updated.CurrentSchemaVersion)
	}
	// New items must satisfy v2.
	if _, err := st.AddCollectionItem(ctx, c.ID, admin.ID,
		json.RawMessage(`{"name":"Bob","email":"bob@example.com"}`), nil, nil); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("expected v2 validation failure, got %v", err)
	}
	newID := addContact(t, st, admin, c.ID, `{"name":"Bob","email":"bob@example.com","company":"Acme"}`)

	items, total, err := st.ListCollectionItems(ctx, c.ID, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("versioned items lost: total=%d items=%+v", total, items)
	}
	versions := map[string]int{}
	for _, item := range items {
		versions[item.ID] = item.SchemaVersion
	}
	if versions[oldID] != 1 || versions[newID] != 2 {
		t.Fatalf("schema versions not retained: %+v", versions)
	}

	// The old item is still validated against v1, so updating metadata works
	// without adding the new required company field.
	if _, err := st.UpdateCollectionItem(ctx, oldID,
		json.RawMessage(`{"name":"Anna K","email":"anna@example.com"}`)); err != nil {
		t.Fatalf("old item update against v1: %v", err)
	}
	if _, err := st.UpdateCollectionItem(ctx, oldID,
		json.RawMessage(`{"name":"Anna","email":"bad"}`)); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("old item still validates: %v", err)
	}

	// Re-saving the same schema does not add a version.
	same, err := st.UpdateCollection(ctx, c.ID, admin.ID, nil, nil, json.RawMessage(v2))
	if err != nil {
		t.Fatal(err)
	}
	if same.CurrentSchemaVersion != 2 {
		t.Fatalf("duplicate schema bumped version: %d", same.CurrentSchemaVersion)
	}
}

func TestCollectionItemDeleteAndListItemPagination(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()
	c, err := st.CreateCollection(ctx, sp.ID, admin.ID, "contacts", "Contacts", "", json.RawMessage(contactsSchema))
	if err != nil {
		t.Fatal(err)
	}
	first := addContact(t, st, admin, c.ID, `{"name":"Anna","email":"anna@example.com"}`)
	addContact(t, st, admin, c.ID, `{"name":"Bob","email":"bob@example.com"}`)
	if err := st.DeleteCollectionItem(ctx, first); err != nil {
		t.Fatal(err)
	}
	items, total, err := st.ListCollectionItems(ctx, c.ID, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("delete/pagination: total=%d items=%d", total, len(items))
	}
	if _, err := st.CollectionItemByID(ctx, first); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted item should be hidden: %v", err)
	}
}

func TestCollectionReferencesHydrateAndResync(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()

	c, err := st.CreateCollection(ctx, sp.ID, admin.ID, "contacts", "Contacts", "", json.RawMessage(contactsSchema))
	if err != nil {
		t.Fatal(err)
	}
	addContact(t, st, admin, c.ID, `{"name":"Anna","email":"anna@example.com"}`)

	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: admin.ID,
		Content:       "See %contacts and %general/contacts; %missing stays literal.",
		MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(post.Collections) != 1 {
		t.Fatalf("post refs = %+v", post.Collections)
	}
	ref := post.Collections[0]
	if ref.Slug != "contacts" || ref.Name != "Contacts" || ref.ItemCount != 1 || ref.SpaceSlug != "general" {
		t.Fatalf("unexpected post ref: %+v", ref)
	}

	comment, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: admin.ID, Content: "Also %contacts", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(comment.Collections) != 1 || comment.Collections[0].Slug != "contacts" {
		t.Fatalf("comment refs = %+v", comment.Collections)
	}

	updated, err := st.UpdatePost(ctx, post.ID, admin.ID, "No references now", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Collections) != 0 {
		t.Fatalf("stale refs after edit: %+v", updated.Collections)
	}

	if err := st.DeleteComment(ctx, comment.ID, admin.ID, true); err != nil {
		t.Fatal(err)
	}
	loaded, err := st.GetComment(ctx, comment.ID, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Collections) != 0 {
		t.Fatalf("deleted comment leaked refs: %+v", loaded.Collections)
	}
}
