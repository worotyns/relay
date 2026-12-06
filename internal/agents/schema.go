// Package agents defines the shared, permission-checked tool registry used by
// the agent runtime and the MCP server, plus the context builder for prompts.
//
// The registry is deliberately small: every tool is native, validated against a
// JSON Schema subset, and executed through the store's prepared queries. There
// are no shell, filesystem, network or Vault tools.
package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Tool is one native tool exposed to models and MCP clients.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"inputSchema"`
	// Write is true for tools that create content and therefore require write
	// access to the Space.
	Write bool `json:"-"`
	// Scope is the API token scope required for MCP write tools.
	Scope string `json:"-"`
}

// Function is the OpenAI function-calling wrapper.
type Function struct {
	Type     string      `json:"type"`
	Function FunctionDef `json:"function"`
}

// FunctionDef is the OpenAI function body.
type FunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Result is the structured tool result returned to models and MCP clients.
type Result struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error *Error `json:"error,omitempty"`
}

// MarshalJSON emits exactly `{ok:true,data}` or `{ok:false,error}`.
func (r Result) MarshalJSON() ([]byte, error) {
	if r.OK {
		return json.Marshal(struct {
			OK   bool `json:"ok"`
			Data any  `json:"data"`
		}{OK: true, Data: r.Data})
	}
	return json.Marshal(struct {
		OK    bool   `json:"ok"`
		Error *Error `json:"error"`
	}{OK: false, Error: r.Error})
}

// Error is a safe, caller-facing tool error. It never contains provider or
// database internals.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Tool names. Keep these stable; they are part of the public tool contract.
const (
	ToolTimelineList      = "relay.timeline.list"
	ToolPostGet           = "relay.post.get"
	ToolPostCreate        = "relay.post.create"
	ToolCommentCreate     = "relay.comment.create"
	ToolCommentsList      = "relay.comments.list"
	ToolSpacesList        = "relay.spaces.list"
	ToolSpacesGet         = "relay.spaces.get"
	ToolMentionsList      = "relay.mentions.list"
	ToolAgentsList        = "relay.agents.list"
	ToolAgentsInvoke      = "relay.agents.invoke"
	ToolArtifactsList     = "relay.artifacts.list"
	ToolArtifactsGet      = "relay.artifacts.get"
	ToolCollectionsList   = "relay.collections.list"
	ToolCollectionsGet    = "relay.collections.get"
	ToolCollectionsCreate = "relay.collections.create"
	ToolCollectionsUpdate = "relay.collections.update"
	ToolCollectionsAdd    = "relay.collections.add"
	ToolCollectionsQuery  = "relay.collections.query"
	ToolMailPrepare       = "relay.mail.prepare"
)

func okResult(data any) Result { return Result{OK: true, Data: data} }

func failResult(code, message string) Result {
	return Result{OK: false, Error: &Error{Code: code, Message: message}}
}

// Definitions returns the stable tool catalog. The returned slice is copied so
// callers cannot mutate the package-level definitions.
func Definitions() []Tool {
	out := make([]Tool, len(catalog))
	copy(out, catalog)
	return out
}

// Definition returns one tool by name.
func Definition(name string) (Tool, bool) {
	for _, t := range catalog {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// OpenAI converts tools to the OpenAI function-calling schema shape.
func OpenAI(tools []Tool) []Function {
	out := make([]Function, 0, len(tools))
	for _, t := range tools {
		out = append(out, Function{
			Type: "function",
			Function: FunctionDef{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.Parameters,
			},
		})
	}
	return out
}

// MCPTools converts tools to the MCP tools/list shape.
func MCPTools(tools []Tool) []map[string]any {
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		out = append(out, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": t.Parameters,
		})
	}
	return out
}

// ReadToolNames is the set granted to agents by default (all read tools).
func ReadToolNames() []string {
	out := make([]string, 0, len(catalog))
	for _, t := range catalog {
		if !t.Write {
			out = append(out, t.Name)
		}
	}
	return out
}

// DefaultAgentToolNames is what an agent may call when space_agents has no
// allowlist: every read tool plus relay.comment.create.
func DefaultAgentToolNames() []string {
	out := ReadToolNames()
	out = append(out, ToolPostCreate, ToolAgentsInvoke, ToolCollectionsAdd,
		ToolCollectionsCreate, ToolCollectionsUpdate, ToolMailPrepare)
	sort.Strings(out)
	return out
}

// IsKnownTool reports whether name is one of the native tools.
func IsKnownTool(name string) bool {
	_, ok := Definition(name)
	return ok
}

// ValidateArguments validates raw JSON arguments against a tool schema. It
// returns the decoded object so handlers do not need a second decode pass.
// Unknown fields are rejected.
func ValidateArguments(schema map[string]any, raw json.RawMessage) (map[string]any, error) {
	var value any
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		value = map[string]any{}
	} else {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			return nil, fmt.Errorf("invalid JSON: trailing data")
		}
	}
	if err := validateNode(schema, value, "$"); err != nil {
		return nil, err
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("$: expected object")
	}
	return obj, nil
}

func validateNode(schema map[string]any, value any, path string) error {
	if schema == nil {
		return nil
	}

	if rawType, exists := schema["type"]; exists {
		types := schemaTypes(rawType)
		if len(types) > 0 {
			matched := false
			for _, t := range types {
				if matchesType(t, value) {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("%s: expected %s", path, strings.Join(types, " or "))
			}
		}
	}

	if enumRaw, exists := schema["enum"]; exists {
		if list, ok := enumRaw.([]any); ok {
			found := false
			for _, candidate := range list {
				if anyEqual(candidate, value) {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("%s: must be one of the allowed values", path)
			}
		}
	}

	switch v := value.(type) {
	case map[string]any:
		return validateObject(schema, v, path)
	case []any:
		return validateArray(schema, v, path)
	case string:
		if min, ok := schemaInt(schema, "minLength"); ok && len([]rune(v)) < min {
			return fmt.Errorf("%s: must be at least %d characters", path, min)
		}
		if max, ok := schemaInt(schema, "maxLength"); ok && len([]rune(v)) > max {
			return fmt.Errorf("%s: must be at most %d characters", path, max)
		}
		if pattern, ok := schema["pattern"].(string); ok && pattern != "" {
			re, err := regexp.Compile(pattern)
			if err == nil && !re.MatchString(v) {
				return fmt.Errorf("%s: has an invalid format", path)
			}
		}
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return fmt.Errorf("%s: invalid number", path)
		}
		if min, ok := schemaFloat(schema, "minimum"); ok && f < min {
			return fmt.Errorf("%s: must be >= %v", path, min)
		}
		if max, ok := schemaFloat(schema, "maximum"); ok && f > max {
			return fmt.Errorf("%s: must be <= %v", path, max)
		}
	}
	return nil
}

func validateObject(schema map[string]any, obj map[string]any, path string) error {
	props, _ := schema["properties"].(map[string]any)
	if required, ok := schema["required"].([]string); ok {
		for _, key := range required {
			if _, present := obj[key]; !present {
				return fmt.Errorf("%s: missing required field %q", path, key)
			}
		}
	} else if requiredAny, ok := schema["required"].([]any); ok {
		for _, rawKey := range requiredAny {
			key, _ := rawKey.(string)
			if _, present := obj[key]; !present {
				return fmt.Errorf("%s: missing required field %q", path, key)
			}
		}
	}

	if additional, exists := schema["additionalProperties"]; exists {
		if allowed, isBool := additional.(bool); isBool && !allowed {
			keys := make([]string, 0, len(obj))
			for key := range obj {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				if _, known := props[key]; !known {
					return fmt.Errorf("%s: unknown field %q", path, key)
				}
			}
		}
	}

	keys := make([]string, 0, len(obj))
	for key := range obj {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		childSchema, known := props[key]
		if !known {
			continue
		}
		child, ok := childSchema.(map[string]any)
		if !ok {
			continue
		}
		if err := validateNode(child, obj[key], path+"."+key); err != nil {
			return err
		}
	}
	return nil
}

func validateArray(schema map[string]any, arr []any, path string) error {
	if max, ok := schemaInt(schema, "maxItems"); ok && len(arr) > max {
		return fmt.Errorf("%s: must contain at most %d items", path, max)
	}
	if min, ok := schemaInt(schema, "minItems"); ok && len(arr) < min {
		return fmt.Errorf("%s: must contain at least %d items", path, min)
	}
	items, _ := schema["items"].(map[string]any)
	if items == nil {
		return nil
	}
	for i, item := range arr {
		if err := validateNode(items, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
			return err
		}
	}
	return nil
}

func schemaTypes(raw any) []string {
	switch v := raw.(type) {
	case string:
		return []string{v}
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func matchesType(t string, value any) bool {
	switch t {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "null":
		return value == nil
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "integer":
		n, ok := value.(json.Number)
		if !ok {
			return false
		}
		f, err := n.Float64()
		return err == nil && f == float64(int64(f))
	}
	return false
}

func anyEqual(a, b any) bool {
	aj, errA := json.Marshal(a)
	bj, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(aj, bj)
}

func schemaInt(schema map[string]any, key string) (int, bool) {
	switch v := schema[key].(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case float64:
		return int(v), true
	case json.Number:
		n, err := strconv.Atoi(v.String())
		return n, err == nil
	}
	return 0, false
}

func schemaFloat(schema map[string]any, key string) (float64, bool) {
	switch v := schema[key].(type) {
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case float64:
		return v, true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	}
	return 0, false
}

// Schema helpers -------------------------------------------------------------

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		rs := make([]any, len(required))
		for i, r := range required {
			rs[i] = r
		}
		s["required"] = rs
	}
	return s
}

func stringSchema(desc string, minLength, maxLength int) map[string]any {
	s := map[string]any{"type": "string", "description": desc}
	if minLength > 0 {
		s["minLength"] = minLength
	}
	if maxLength > 0 {
		s["maxLength"] = maxLength
	}
	return s
}

func intSchema(desc string, min, max int) map[string]any {
	return map[string]any{
		"type":        "integer",
		"description": desc,
		"minimum":     min,
		"maximum":     max,
	}
}

func boolSchema(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

var catalog = []Tool{
	{
		Name: ToolTimelineList,
		Description: "List recent posts from a Space or the instance-wide timeline. " +
			"Use space_slug to scope to one Space.",
		Parameters: objSchema(map[string]any{
			"space_slug": stringSchema("Space slug. Omit for the current Space (agents) or all Spaces (users).", 2, 40),
			"tag":        stringSchema("Optional tag filter.", 1, 40),
			"limit":      intSchema("Maximum number of posts (default 20).", 1, 50),
			"cursor":     stringSchema("Opaque pagination cursor from a previous call.", 1, 512),
			"archived":   map[string]any{"type": "boolean", "description": "Return archived posts instead of active ones."},
		}),
	},
	{
		Name:        ToolPostGet,
		Description: "Fetch one post and, optionally, its comment thread.",
		Parameters: objSchema(map[string]any{
			"post_id":          stringSchema("Post id.", 1, 64),
			"include_comments": boolSchema("Include the comment thread. Defaults to false."),
		}, "post_id"),
	},
	{
		Name:        ToolPostCreate,
		Description: "Create a new post in a Space the caller can write to.",
		Write:       true,
		Scope:       "posts:write",
		Parameters: objSchema(map[string]any{
			"space_slug": stringSchema("Space slug.", 2, 40),
			"content":    stringSchema("Post body (Markdown, plain text).", 1, 20000),
			"tag_slugs": map[string]any{
				"type":        "array",
				"description": "Optional tag slugs.",
				"maxItems":    10,
				"items":       stringSchema("Tag slug.", 1, 24),
			},
		}, "space_slug", "content"),
	},
	{
		Name:        ToolCommentCreate,
		Description: "Reply with a comment on an existing post.",
		Write:       true,
		Scope:       "comments:write",
		Parameters: objSchema(map[string]any{
			"post_id":   stringSchema("Post id to comment on.", 1, 64),
			"content":   stringSchema("Comment body.", 1, 10000),
			"parent_id": map[string]any{"type": []any{"string", "null"}, "description": "Optional top-level comment id to reply to."},
		}, "post_id", "content"),
	},
	{
		Name: ToolCommentsList,
		Description: "List the comment thread for a post, with full comment bodies. " +
			"Use limit+offset to page through long threads instead of assuming the context " +
			"excerpt contains everything. Returns items, total, offset and has_more.",
		Parameters: objSchema(map[string]any{
			"post_id": stringSchema("Post id.", 1, 64),
			"limit":   intSchema("Maximum number of comments (default 50, max 200).", 1, 200),
			"offset":  intSchema("Pagination offset (default 0).", 0, 100000),
		}, "post_id"),
	},
	{
		Name:        ToolSpacesList,
		Description: "List Spaces the caller can read. Agents only see Spaces where they are enabled.",
		Parameters:  objSchema(map[string]any{}),
	},
	{
		Name:        ToolSpacesGet,
		Description: "Fetch one Space by slug.",
		Parameters: objSchema(map[string]any{
			"slug": stringSchema("Space slug.", 2, 40),
		}, "slug"),
	},
	{
		Name: ToolMentionsList,
		Description: "List recent posts and comments that mention the caller. " +
			"Unread tracking is not available; unread_only is accepted but ignored.",
		Parameters: objSchema(map[string]any{
			"limit":       intSchema("Maximum mentions to return (default 20).", 1, 50),
			"unread_only": boolSchema("Accepted for compatibility; no read state is stored."),
		}),
	},
	{
		Name:        ToolAgentsList,
		Description: "List agents visible to the caller. Agent system prompts and configuration are never returned.",
		Parameters:  objSchema(map[string]any{}),
	},
	{
		Name:        ToolAgentsInvoke,
		Description: "Invoke another agent. Agent callers wait for it to finish and receive its final answer; human/MCP callers queue a durable run. Depth limits apply.",
		Write:       true,
		Scope:       "agents:invoke",
		Parameters: objSchema(map[string]any{
			"agent":      stringSchema("Agent username.", 2, 32),
			"space_slug": stringSchema("Space slug. Omit for the current Space (agents) or use for humans.", 2, 40),
			"prompt":     stringSchema("Instruction for the agent.", 1, 8000),
			"post_id":    stringSchema("Optional post id to attach the run to.", 1, 64),
		}, "agent", "prompt"),
	},
	{
		Name:        ToolArtifactsList,
		Description: "List Markdown artifacts in a Space. Content is not included; use relay.artifacts.get to read one.",
		Parameters: objSchema(map[string]any{
			"space_slug": stringSchema("Space slug. Omit for the current Space (agents).", 2, 40),
			"query":      stringSchema("Optional title/description/slug filter.", 1, 120),
			"limit":      intSchema("Maximum artifacts to return (default 50).", 1, 100),
		}),
	},
	{
		Name:        ToolArtifactsGet,
		Description: "Read one Markdown artifact by id, or by space_slug (or current Space for agents) and slug.",
		Parameters: objSchema(map[string]any{
			"id":         stringSchema("Artifact id. Takes precedence over slug.", 1, 64),
			"space_slug": stringSchema("Space slug. Omit for the current Space (agents).", 2, 40),
			"slug":       stringSchema("Artifact slug (.md is optional).", 1, 80),
		}),
	},
	{
		Name: ToolCollectionsList,
		Description: "List schema-backed collections in a Space, with item counts and schema versions. " +
			"Agents default to their current Space.",
		Parameters: objSchema(map[string]any{
			"space_slug": stringSchema("Space slug. Omit to use the current Space (agents) or all Spaces (users).", 2, 40),
		}),
	},
	{
		Name:        ToolCollectionsGet,
		Description: "Fetch one collection definition, including its JSON Schema and item count.",
		Parameters: objSchema(map[string]any{
			"space_slug": stringSchema("Space slug.", 2, 40),
			"collection": stringSchema("Collection slug.", 2, 40),
		}, "space_slug", "collection"),
	},
	{
		Name: ToolCollectionsCreate,
		Description: "Create a schema-backed collection in a Space. The JSON Schema defines " +
			"the item contract that later adds and queries use. Only create one when explicitly " +
			"asked or when no existing schema fits.",
		Write: true,
		Scope: "collections:write",
		Parameters: objSchema(map[string]any{
			"space_slug":  stringSchema("Space slug.", 2, 40),
			"slug":        stringSchema("Collection slug: a-z, 0-9 or -.", 2, 40),
			"name":        stringSchema("Human-readable name.", 1, 80),
			"description": stringSchema("Purpose of the collection.", 0, 500),
			"schema": map[string]any{
				"type":        "object",
				"description": "JSON Schema (2020-12) for items: type=object plus properties.",
			},
		}, "space_slug", "slug", "name", "schema"),
	},
	{
		Name: ToolCollectionsUpdate,
		Description: "Update a collection's name, description or JSON Schema. A changed schema " +
			"becomes a new version; existing items keep their original version.",
		Write: true,
		Scope: "collections:write",
		Parameters: objSchema(map[string]any{
			"space_slug":  stringSchema("Space slug.", 2, 40),
			"collection":  stringSchema("Collection slug.", 2, 40),
			"name":        stringSchema("New human-readable name.", 1, 80),
			"description": stringSchema("New description.", 0, 500),
			"schema": map[string]any{
				"type":        "object",
				"description": "Full replacement JSON Schema; omit to keep the current one.",
			},
		}, "space_slug", "collection"),
	},
	{
		Name: ToolCollectionsAdd,
		Description: "Add an item to a collection. The item is validated against the collection's " +
			"current JSON Schema; return the new item id.",
		Write: true,
		Scope: "collections:write",
		Parameters: objSchema(map[string]any{
			"space_slug": stringSchema("Space slug.", 2, 40),
			"collection": stringSchema("Collection slug.", 2, 40),
			"item": map[string]any{
				"type":        "object",
				"description": "Item object matching the collection's JSON Schema.",
			},
			"post_id": stringSchema("Optional source post id in the same Space.", 1, 64),
		}, "space_slug", "collection", "item"),
	},
	{
		Name: ToolMailPrepare,
		Description: "Prepare an email draft for human approval. It creates an email card in the Space " +
			"but never sends anything; a human must approve it. Use this whenever the user asks you to " +
			"write or prepare an email: call it with to/cc/subject/body instead of pasting the email body " +
			"only into your reply. In a thread it defaults to a reply under the triggering comment. " +
			"Never claim the mail was sent.",
		Write: true,
		Scope: "mail:send",
		Parameters: objSchema(map[string]any{
			"space_slug": stringSchema("Space slug.", 2, 40),
			"to": map[string]any{
				"type":        "array",
				"description": "Recipient email addresses (at least one).",
				"maxItems":    20,
				"items":       stringSchema("Email address.", 3, 254),
			},
			"cc": map[string]any{
				"type":        "array",
				"description": "Optional Cc addresses.",
				"maxItems":    20,
				"items":       stringSchema("Email address.", 3, 254),
			},
			"bcc": map[string]any{
				"type":        "array",
				"description": "Optional Bcc addresses; hidden from the card.",
				"maxItems":    20,
				"items":       stringSchema("Email address.", 3, 254),
			},
			"subject": stringSchema("Email subject.", 1, 200),
			"body":    stringSchema("Email body (plain text or Markdown).", 1, 30000),
			"post_id": stringSchema("Optional post id. Defaults to the triggering post/thread.", 1, 64),
			"parent_id": map[string]any{
				"type":        []any{"string", "null"},
				"description": "Optional comment id. Defaults to the triggering comment when present.",
			},
			"standalone": boolSchema("Set true only for a new top-level email post; otherwise a thread request replies in the triggering thread."),
		}, "space_slug", "to", "subject", "body"),
	},
	{
		Name: ToolCollectionsQuery,
		Description: "Query a collection with a safe filter, sort, limit and aggregate. " +
			"Supported operators: $eq,$ne,$gt,$gte,$lt,$lte,$in,$contains,$exists and top-level $and/$or. " +
			"Aggregates: count,sum,avg,min,max,group_by. Returns items, aggregates and total.",
		Parameters: objSchema(map[string]any{
			"space_slug": stringSchema("Space slug.", 2, 40),
			"collection": stringSchema("Collection slug.", 2, 40),
			"filter": map[string]any{
				"type":        "object",
				"description": "Filter object keyed by schema field names, e.g. {\"status\":\"active\",\"amount\":{\"$gte\":100}}.",
			},
			"sort": map[string]any{
				"type":        "array",
				"description": "Order clauses, e.g. [{\"field\":\"created_at\",\"dir\":\"desc\"}].",
				"maxItems":    4,
				"items": objSchema(map[string]any{
					"field": stringSchema("Schema property or created_at/updated_at.", 1, 64),
					"dir": map[string]any{
						"type": "string",
						"enum": []any{"asc", "desc"},
					},
				}, "field"),
			},
			"limit":  intSchema("Maximum items to return (default 50, max 200).", 1, 200),
			"offset": intSchema("Pagination offset.", 0, 1000000),
			"aggregate": map[string]any{
				"type":        "array",
				"description": "Aggregates, e.g. [{\"op\":\"count\"},{\"op\":\"sum\",\"field\":\"amount\"}].",
				"maxItems":    10,
				"items": objSchema(map[string]any{
					"op": map[string]any{
						"type": "string",
						"enum": []any{"count", "sum", "avg", "min", "max", "group_by"},
					},
					"field": stringSchema("Field for sum/avg/min/max/group_by.", 1, 64),
				}, "op"),
			},
		}, "space_slug", "collection"),
	},
}
