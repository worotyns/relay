package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/worotyns/relay/internal/store"
)

const collectionSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["name", "email"],
  "properties": {
    "name": {"type": "string"},
    "email": {"type": "string", "format": "email"},
    "status": {"type": "string", "enum": ["lead", "active", "closed"]},
    "amount": {"type": "number"}
  }
}`

type collectionItemResponse struct {
	ID            string          `json:"id"`
	CollectionID  string          `json:"collection_id"`
	SchemaVersion int             `json:"schema_version"`
	Item          json.RawMessage `json:"item"`
	SourcePostID  *string         `json:"source_post_id"`
	CreatedBy     store.Author    `json:"created_by"`
}

func TestCollectionsAPIAndPermissions(t *testing.T) {
	h := newHarness(t)
	admin := h.user("admin@example.com")
	member := h.user("member@example.com")
	readonly := h.user("readonly@example.com")
	outsider := h.user("outsider@example.com")

	// Only the admin may create the collection contract.
	resp, body := member.do(http.MethodPost, "/api/v1/spaces/general/collections", map[string]any{
		"slug": "contacts", "name": "Contacts", "schema": json.RawMessage(collectionSchema),
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member schema create: %d %s", resp.StatusCode, body)
	}

	resp, body = admin.do(http.MethodPost, "/api/v1/spaces/general/collections", map[string]any{
		"slug": "contacts", "name": "Contacts", "description": "People", "schema": json.RawMessage(collectionSchema),
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create collection: %d %s", resp.StatusCode, body)
	}
	collection := decode[store.Collection](t, body)
	if collection.CurrentSchemaVersion != 1 {
		t.Fatalf("new collection version: %+v", collection)
	}

	for _, u := range []struct {
		username string
		role     string
	}{{"member", "member"}, {"readonly", "readonly"}} {
		resp, body = admin.do(http.MethodPost, "/api/v1/spaces/general/members", map[string]any{
			"username": u.username, "role": u.role,
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("add %s: %d %s", u.username, resp.StatusCode, body)
		}
	}

	// Every authenticated user may read the collection.
	resp, body = outsider.do(http.MethodGet, "/api/v1/spaces/general/collections", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("outsider list: %d %s", resp.StatusCode, body)
	}
	resp, body = outsider.do(http.MethodGet, "/api/v1/spaces/general/collections/contacts", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("outsider get: %d %s", resp.StatusCode, body)
	}

	// Readonly members cannot add items.
	resp, body = readonly.do(http.MethodPost, "/api/v1/spaces/general/collections/contacts/items", map[string]any{
		"item": map[string]any{"name": "Nope", "email": "nope@example.com"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("readonly add: %d %s", resp.StatusCode, body)
	}
	// Non-members cannot add items either.
	resp, body = outsider.do(http.MethodPost, "/api/v1/spaces/general/collections/contacts/items", map[string]any{
		"item": map[string]any{"name": "Nope", "email": "nope@example.com"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("outsider add: %d %s", resp.StatusCode, body)
	}

	// Members can add schema-valid items.
	resp, body = member.do(http.MethodPost, "/api/v1/spaces/general/collections/contacts/items", map[string]any{
		"item": map[string]any{"name": "Anna", "email": "anna@example.com", "status": "lead", "amount": 1200},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("member add: %d %s", resp.StatusCode, body)
	}
	memberItem := decode[collectionItemResponse](t, body)
	if memberItem.SchemaVersion != 1 || memberItem.CreatedBy.Username != "member" {
		t.Fatalf("unexpected item: %+v", memberItem)
	}

	// Invalid items are rejected with a validation message.
	resp, body = member.do(http.MethodPost, "/api/v1/spaces/general/collections/contacts/items", map[string]any{
		"item": map[string]any{"name": "No Email"},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid item: %d %s", resp.StatusCode, body)
	}

	// Members cannot edit someone else's item, admins can.
	resp, body = admin.do(http.MethodPost, "/api/v1/spaces/general/collections/contacts/items", map[string]any{
		"item": map[string]any{"name": "Admin", "email": "admin@example.com"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("admin add: %d %s", resp.StatusCode, body)
	}
	adminItem := decode[collectionItemResponse](t, body)
	resp, body = member.do(http.MethodPatch, "/api/v1/collections/items/"+adminItem.ID, map[string]any{
		"item": map[string]any{"name": "Hijack", "email": "admin@example.com"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member edit other item: %d %s", resp.StatusCode, body)
	}
	resp, body = member.do(http.MethodPatch, "/api/v1/collections/items/"+memberItem.ID, map[string]any{
		"item": map[string]any{"name": "Anna K", "email": "anna@example.com"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("member edit own item: %d %s", resp.StatusCode, body)
	}
	resp, body = admin.do(http.MethodPatch, "/api/v1/collections/items/"+adminItem.ID, map[string]any{
		"item": map[string]any{"name": "Admin Edit", "email": "admin@example.com"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin edit item: %d %s", resp.StatusCode, body)
	}

	// Query is safe and available to any authenticated reader.
	resp, body = outsider.do(http.MethodPost, "/api/v1/spaces/general/collections/contacts/query", map[string]any{
		"filter":    map[string]any{"name": map[string]any{"$contains": "Admin"}},
		"sort":      []map[string]any{{"field": "amount", "dir": "desc"}},
		"aggregate": []map[string]any{{"op": "count"}, {"op": "sum", "field": "amount"}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("query: %d %s", resp.StatusCode, body)
	}
	result := decode[store.CollectionQueryResult](t, body)
	if result.Total != 1 || len(result.Aggregates) != 2 {
		t.Fatalf("unexpected query result: %+v", result)
	}
	resp, body = outsider.do(http.MethodPost, "/api/v1/spaces/general/collections/contacts/query", map[string]any{
		"filter": map[string]any{"bogus": "x"},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field query: %d %s", resp.StatusCode, body)
	}

	// Only Space admins may change the schema; a change appends a version.
	resp, body = member.do(http.MethodPatch, "/api/v1/spaces/general/collections/contacts", map[string]any{
		"name": "Renamed",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("member patch collection: %d %s", resp.StatusCode, body)
	}
	updatedSchema := `{"type":"object","additionalProperties":false,"required":["name","email","company"],"properties":{"name":{"type":"string"},"email":{"type":"string","format":"email"},"company":{"type":"string"},"status":{"type":"string"},"amount":{"type":"number"}}}`
	resp, body = admin.do(http.MethodPatch, "/api/v1/spaces/general/collections/contacts", map[string]any{
		"name": "Contacts v2", "schema": json.RawMessage(updatedSchema),
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin patch collection: %d %s", resp.StatusCode, body)
	}
	updated := decode[store.Collection](t, body)
	if updated.CurrentSchemaVersion != 2 || updated.Name != "Contacts v2" {
		t.Fatalf("schema update: %+v", updated)
	}
	resp, body = member.do(http.MethodGet, "/api/v1/spaces/general/collections/contacts/items?limit=1&offset=0", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("items after schema update: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Items []collectionItemResponse `json:"items"`
		Total int                      `json:"total"`
	}
	list = decode[struct {
		Items []collectionItemResponse `json:"items"`
		Total int                      `json:"total"`
	}](t, body)
	if list.Total != 2 || len(list.Items) != 1 {
		t.Fatalf("old items not readable after schema update: %+v", list)
	}
	if list.Items[0].SchemaVersion != 1 {
		t.Fatalf("old item schema version changed: %+v", list.Items[0])
	}

	// The admin can archive the collection; it disappears from the list.
	resp, body = admin.do(http.MethodDelete, "/api/v1/spaces/general/collections/contacts", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("archive collection: %d %s", resp.StatusCode, body)
	}
	resp, body = admin.do(http.MethodGet, "/api/v1/spaces/general/collections", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list after archive: %d %s", resp.StatusCode, body)
	}
	var collections struct {
		Items []store.Collection `json:"items"`
	}
	collections = decode[struct {
		Items []store.Collection `json:"items"`
	}](t, body)
	if len(collections.Items) != 0 {
		t.Fatalf("archived collection still listed: %+v", collections.Items)
	}
}
