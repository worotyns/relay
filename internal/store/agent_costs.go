package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// LLMCostsSlug is the per-Space collection that records every terminal agent
// run. It is created lazily (and seeded on startup) so teams can query cost
// statistics with relay.collections.query without extra setup.
const LLMCostsSlug = "llm_costs"

const llmCostsSchemaJSON = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["run_id","agent","agent_id","provider","model","status",
               "input_tokens","output_tokens","total_tokens","cost_usd",
               "iterations","tool_calls","duration_ms","date","created_at"],
  "properties": {
    "run_id":       {"type": "string"},
    "agent":        {"type": "string"},
    "agent_id":     {"type": "string"},
    "provider":     {"type": "string"},
    "model":        {"type": "string"},
    "status":       {"type": "string", "enum": ["completed","failed","cancelled"]},
    "input_tokens": {"type": "integer", "minimum": 0},
    "output_tokens":{"type": "integer", "minimum": 0},
    "total_tokens": {"type": "integer", "minimum": 0},
    "cost_usd":     {"type": "number", "minimum": 0},
    "iterations":   {"type": "integer", "minimum": 0},
    "tool_calls":   {"type": "integer", "minimum": 0},
    "duration_ms":  {"type": "integer", "minimum": 0},
    "date":         {"type": "string"},
    "created_at":   {"type": "string"},
    "post_id":      {"type": "string"},
    "comment_id":   {"type": "string"},
    "error_code":   {"type": "string"}
  }
}`

func llmCostsSchema() json.RawMessage { return json.RawMessage(llmCostsSchemaJSON) }

// ensureLLMCostsCollection returns the Space's llm_costs collection, creating
// it on first use. A user-defined collection with the same slug is respected;
// recording then follows whatever schema that collection has.
func (s *Store) ensureLLMCostsCollection(ctx context.Context, spaceID string) (*Collection, error) {
	collection, err := s.CollectionBySlug(ctx, spaceID, LLMCostsSlug)
	if err == nil {
		return collection, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	var creator string
	if err := s.db.QueryRowContext(ctx, `SELECT created_by FROM spaces WHERE id = ?`,
		spaceID).Scan(&creator); err != nil {
		return nil, err
	}
	collection, err = s.CreateCollection(ctx, spaceID, creator, LLMCostsSlug, "LLM costs",
		"Automatically recorded agent runs: model, tokens, cost, iterations and tool calls.",
		llmCostsSchema())
	if errors.Is(err, ErrConflict) {
		return s.CollectionBySlug(ctx, spaceID, LLMCostsSlug)
	}
	return collection, err
}

// RecordRunCost appends one terminal agent run to the Space's llm_costs
// collection. It is idempotent per run_id, so worker retries do not duplicate
// rows.
func (s *Store) RecordRunCost(ctx context.Context, runID, errorCode string) error {
	run, err := s.GetRun(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status != "completed" && run.Status != "failed" && run.Status != "cancelled" {
		return nil
	}
	agent, err := s.AgentByID(ctx, run.AgentID)
	if err != nil {
		return err
	}
	collection, err := s.ensureLLMCostsCollection(ctx, run.SpaceID)
	if err != nil {
		return err
	}

	var existing int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM collection_items
		WHERE collection_id = ? AND deleted_at IS NULL
		AND json_extract(data_json, '$.run_id') = ?`, collection.ID, run.ID).Scan(&existing); err != nil {
		return err
	}
	if existing > 0 {
		return nil
	}

	var iterations, toolCalls int
	if err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM agent_run_events WHERE run_id = ? AND type = 'message'
			AND json_extract(payload_json, '$.role') = 'assistant'),
		(SELECT COUNT(*) FROM agent_run_events WHERE run_id = ? AND type = 'tool_call')`,
		runID, runID).Scan(&iterations, &toolCalls); err != nil {
		return err
	}

	if errorCode == "" {
		errorCode = s.runErrorCode(ctx, runID)
	}

	var duration int64
	if run.StartedAt != nil && run.FinishedAt != nil {
		if start, e1 := time.Parse(time.RFC3339Nano, *run.StartedAt); e1 == nil {
			if finish, e2 := time.Parse(time.RFC3339Nano, *run.FinishedAt); e2 == nil {
				duration = finish.Sub(start).Milliseconds()
				if duration < 0 {
					duration = 0
				}
			}
		}
	}

	item := map[string]any{
		"run_id":        run.ID,
		"agent":         agent.Username,
		"agent_id":      agent.ID,
		"provider":      agent.Provider,
		"model":         run.Model,
		"status":        run.Status,
		"input_tokens":  run.InputTokens,
		"output_tokens": run.OutputTokens,
		"total_tokens":  run.InputTokens + run.OutputTokens,
		"cost_usd":      run.CostUSD,
		"iterations":    iterations,
		"tool_calls":    toolCalls,
		"duration_ms":   duration,
		"date":          dateOf(run.CreatedAt),
		"created_at":    run.CreatedAt,
	}
	if run.TriggerPostID != nil {
		item["post_id"] = *run.TriggerPostID
	}
	if run.TriggerComment != nil {
		item["comment_id"] = *run.TriggerComment
	}
	if errorCode != "" {
		item["error_code"] = errorCode
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		return err
	}
	_, err = s.AddCollectionItem(ctx, collection.ID, agent.UserID, encoded,
		run.TriggerPostID, run.TriggerComment)
	return err
}

func (s *Store) runErrorCode(ctx context.Context, runID string) string {
	var payload string
	err := s.db.QueryRowContext(ctx, `SELECT payload_json FROM agent_run_events
		WHERE run_id = ? AND type = 'error' ORDER BY created_at DESC, id DESC LIMIT 1`,
		runID).Scan(&payload)
	if err != nil {
		return ""
	}
	var parsed struct {
		Code string `json:"code"`
	}
	if json.Unmarshal([]byte(payload), &parsed) != nil {
		return ""
	}
	return parsed.Code
}

func dateOf(timestamp string) string {
	if len(timestamp) >= 10 && timestamp[4] == '-' && timestamp[7] == '-' {
		return timestamp[:10]
	}
	return timestamp
}

// SeedLLMCosts creates the collection in Spaces that already have agents and
// backfills terminal runs that predate the recorder. Failures are non-fatal for
// the caller; the collection is also created lazily on the next run.
func (s *Store) SeedLLMCosts(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT s.id FROM spaces s
		JOIN space_agents sa ON sa.space_id = s.id
		WHERE s.archived_at IS NULL`)
	if err != nil {
		return err
	}
	spaces := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		spaces = append(spaces, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, spaceID := range spaces {
		if _, err := s.ensureLLMCostsCollection(ctx, spaceID); err != nil {
			return err
		}
	}

	runs, err := s.db.QueryContext(ctx, `SELECT id FROM agent_runs
		WHERE status IN ('completed','failed','cancelled') ORDER BY created_at ASC`)
	if err != nil {
		return err
	}
	ids := []string{}
	for runs.Next() {
		var id string
		if err := runs.Scan(&id); err != nil {
			runs.Close()
			return err
		}
		ids = append(ids, id)
	}
	runs.Close()
	if err := runs.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.RecordRunCost(ctx, id, ""); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}
