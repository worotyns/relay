package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CreateAgent creates the backing user and the agent definition atomically.
func (s *Store) CreateAgent(ctx context.Context, username, displayName, provider, model, systemPrompt, config string) (*Agent, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if username == "" || displayName == "" || model == "" {
		return nil, invalid("username, display_name and model are required")
	}
	if config == "" {
		config = "{}"
	}
	userID := NewID()
	agentID := NewID()
	now := Now()
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		email := "agent-" + username + "@relay.invalid"
		if _, err := tx.ExecContext(ctx, `INSERT INTO users
			(id,email,username,display_name,user_type,status,is_instance_admin,created_at)
			VALUES (?,?,?,?, 'agent','active',0,?)`,
			userID, email, username, displayName, now); err != nil {
			if isUnique(err) {
				return ErrConflict
			}
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO agents
			(id,user_id,provider,model,system_prompt,config_json,enabled,created_at)
			VALUES (?,?,?,?,?,?,1,?)`,
			agentID, userID, provider, model, systemPrompt, config, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.AgentByID(ctx, agentID)
}

// SetAgentToolPermissions stores the agent-level default tool allowlist.
func (s *Store) SetAgentToolPermissions(ctx context.Context, agentID string, raw string) error {
	if raw == "" {
		raw = "{}"
	}
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET tool_permissions_json = ? WHERE id = ?`, raw, agentID)
	return err
}

// SetAgentMCPServers stores the selected outbound MCP server ids.
func (s *Store) SetAgentMCPServers(ctx context.Context, agentID string, ids []string) error {
	raw, _ := json.Marshal(ids)
	_, err := s.db.ExecContext(ctx, `UPDATE agents SET mcp_servers_json = ? WHERE id = ?`, string(raw), agentID)
	return err
}

// UpdateAgent patches an agent definition.
func (s *Store) UpdateAgent(ctx context.Context, id string, displayName, model, systemPrompt, config string, enabled *bool) (*Agent, error) {
	a, err := s.AgentByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if displayName != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE users SET display_name = ? WHERE id = ?`,
			displayName, a.UserID); err != nil {
			return nil, err
		}
	}
	if model != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE agents SET model = ? WHERE id = ?`, model, id); err != nil {
			return nil, err
		}
	}
	if systemPrompt != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE agents SET system_prompt = ? WHERE id = ?`,
			systemPrompt, id); err != nil {
			return nil, err
		}
	}
	if config != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE agents SET config_json = ? WHERE id = ?`,
			config, id); err != nil {
			return nil, err
		}
	}
	if enabled != nil {
		val := 0
		if *enabled {
			val = 1
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE agents SET enabled = ? WHERE id = ?`, val, id); err != nil {
			return nil, err
		}
	}
	return s.AgentByID(ctx, id)
}

// CreateRun enqueues a run and its job in one transaction.
func (s *Store) CreateRun(ctx context.Context, agentID, spaceID string, triggerPostID, triggerCommentID *string, prompt string, depth int, parentRunID *string) (*AgentRun, error) {
	agent, err := s.AgentByID(ctx, agentID)
	if err != nil {
		return nil, err
	}
	runID := NewID()
	now := Now()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_runs
			(id,agent_id,space_id,trigger_post_id,trigger_comment_id,status,model,prompt,
			 depth,parent_run_id,created_at)
			VALUES (?,?,?,?,?, 'queued',?,?,?,?,?)`,
			runID, agentID, spaceID, triggerPostID, triggerCommentID, agent.Model, prompt,
			depth, parentRunID, now); err != nil {
			return err
		}
		return enqueueJobTx(ctx, tx, "agent.run", fmt.Sprintf(`{"run_id":%q}`, runID), now, 3)
	})
	if err != nil {
		return nil, err
	}
	return s.GetRun(ctx, runID)
}

const runCols = `r.id,r.agent_id,u.username,r.space_id,r.trigger_post_id,r.trigger_comment_id,
	r.result_post_id,r.result_comment_id,r.status,r.model,r.prompt,r.input_tokens,
	r.output_tokens,r.cost_usd,r.depth,r.parent_run_id,r.error_message,r.started_at,
	r.finished_at,r.created_at`

func scanRun(row chainScanner) (*AgentRun, error) {
	var r AgentRun
	var triggerPost, triggerComment, resultPost, resultComment, parent, errMsg, started, finished sql.NullString
	if err := row.Scan(&r.ID, &r.AgentID, &r.AgentUsername, &r.SpaceID, &triggerPost,
		&triggerComment, &resultPost, &resultComment, &r.Status, &r.Model, &r.Prompt,
		&r.InputTokens, &r.OutputTokens, &r.CostUSD, &r.Depth, &parent, &errMsg,
		&started, &finished, &r.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if triggerPost.Valid {
		r.TriggerPostID = &triggerPost.String
	}
	if triggerComment.Valid {
		r.TriggerComment = &triggerComment.String
	}
	if resultPost.Valid {
		r.ResultPostID = &resultPost.String
	}
	if resultComment.Valid {
		r.ResultComment = &resultComment.String
	}
	if parent.Valid {
		r.ParentRunID = &parent.String
	}
	if errMsg.Valid {
		r.ErrorMessage = &errMsg.String
	}
	if started.Valid {
		r.StartedAt = &started.String
	}
	if finished.Valid {
		r.FinishedAt = &finished.String
	}
	return &r, nil
}

// GetRun returns one run.
func (s *Store) GetRun(ctx context.Context, id string) (*AgentRun, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+runCols+`
		FROM agent_runs r JOIN agents a ON a.id = r.agent_id
		JOIN users u ON u.id = a.user_id WHERE r.id = ?`, id)
	return scanRun(row)
}

// ListRuns returns an agent's recent runs.
func (s *Store) ListRuns(ctx context.Context, agentID string, limit int) ([]AgentRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+runCols+`
		FROM agent_runs r JOIN agents a ON a.id = r.agent_id
		JOIN users u ON u.id = a.user_id
		WHERE r.agent_id = ? ORDER BY r.created_at DESC, r.id DESC LIMIT ?`, agentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentRun{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// MarkRunRunning transitions a queued run.
func (s *Store) MarkRunRunning(ctx context.Context, runID string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agent_runs SET status = 'running', started_at = ?
		WHERE id = ? AND status = 'queued'`, Now(), runID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrConflict
	}
	return nil
}

// FinishRun completes, fails or cancels a run.
func (s *Store) FinishRun(ctx context.Context, runID, status, resultPostID, resultCommentID, errMsg string, inputTokens, outputTokens int, cost float64) error {
	if status != "completed" && status != "failed" && status != "cancelled" {
		return invalid("invalid run status")
	}
	_, err := s.db.ExecContext(ctx, `UPDATE agent_runs SET status = ?, finished_at = ?,
		result_post_id = ?, result_comment_id = ?, error_message = ?,
		input_tokens = input_tokens + ?, output_tokens = output_tokens + ?, cost_usd = cost_usd + ?
		WHERE id = ?`,
		status, Now(), nullString(resultPostID), nullString(resultCommentID), nullString(errMsg),
		inputTokens, outputTokens, cost, runID)
	return err
}

// CancelRun cancels a queued or running run and its job.
func (s *Store) CancelRun(ctx context.Context, runID string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE agent_runs SET status = 'cancelled', finished_at = ?
			WHERE id = ? AND status IN ('queued','running','waiting_for_tool')`, Now(), runID)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `UPDATE jobs SET status = 'cancelled', finished_at = ?
			WHERE type = 'agent.run' AND status IN ('queued','running')
			AND payload_json LIKE ?`, Now(), fmt.Sprintf(`%%%s%%`, runID))
		return err
	})
}

// AddRunEvent appends execution metadata.
func (s *Store) AddRunEvent(ctx context.Context, runID, eventType, payload string) error {
	if payload == "" {
		payload = "{}"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_run_events
		(id,run_id,type,payload_json,created_at) VALUES (?,?,?,?,?)`,
		NewID(), runID, eventType, payload, Now())
	return err
}

// ListRunEvents returns the run timeline.
func (s *Store) ListRunEvents(ctx context.Context, runID string, limit int) ([]AgentRunEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,run_id,type,payload_json,created_at
		FROM agent_run_events WHERE run_id = ? ORDER BY created_at ASC, id ASC LIMIT ?`, runID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentRunEvent{}
	for rows.Next() {
		var e AgentRunEvent
		var payload string
		if err := rows.Scan(&e.ID, &e.RunID, &e.Type, &payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Payload = []byte(payload)
		out = append(out, e)
	}
	return out, rows.Err()
}

// LatestRunEvent returns the newest event of one type for a run.
func (s *Store) LatestRunEvent(ctx context.Context, runID, eventType string) (*AgentRunEvent, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id,run_id,type,payload_json,created_at
		FROM agent_run_events WHERE run_id = ? AND type = ?
		ORDER BY created_at DESC, id DESC LIMIT 1`, runID, eventType)
	var e AgentRunEvent
	var payload string
	if err := row.Scan(&e.ID, &e.RunID, &e.Type, &payload, &e.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	e.Payload = []byte(payload)
	return &e, nil
}

// RunningRunCount counts active runs for an agent.
func (s *Store) RunningRunCount(ctx context.Context, agentID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_runs
		WHERE agent_id = ? AND status IN ('running','waiting_for_tool')`, agentID).Scan(&n)
	return n, err
}

// AgentDailyCost sums today's spend for an agent.
func (s *Store) AgentDailyCost(ctx context.Context, agentID string) (float64, error) {
	start := time.Now().UTC().Truncate(24 * time.Hour).Format("2006-01-02T15:04:05.000Z")
	var cost float64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(cost_usd),0) FROM agent_runs
		WHERE agent_id = ? AND created_at >= ?`, agentID, start).Scan(&cost)
	return cost, err
}

// CleanupAgentRunEvents trims execution event history.
func (s *Store) CleanupAgentRunEvents(ctx context.Context, olderThan time.Duration) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_run_events WHERE created_at < ?`,
		FormatTime(time.Now().Add(-olderThan)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
