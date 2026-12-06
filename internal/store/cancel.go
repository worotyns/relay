package store

import "context"

// CancelQueuedMailForComment drops notifications that have not been picked up
// by the SMTP worker yet. Already sent mail cannot be recalled.
func (s *Store) CancelQueuedMailForComment(ctx context.Context, commentID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM mail_outbox
		WHERE status = 'queued'
		AND json_extract(headers_json, '$.X-Relay-Comment-Id') = ?`, commentID)
	return err
}

// CancelQueuedMailForPost drops queued notifications for a deleted post.
func (s *Store) CancelQueuedMailForPost(ctx context.Context, postID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM mail_outbox
		WHERE status = 'queued'
		AND json_extract(headers_json, '$.X-Relay-Post-Id') = ?`, postID)
	return err
}

// CancelRunsForComment stops queued/running agent runs triggered by a comment.
func (s *Store) CancelRunsForComment(ctx context.Context, commentID string) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM agent_runs
		WHERE trigger_comment_id = ? AND status IN ('queued','running','waiting_for_tool')`, commentID)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.CancelRun(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// CancelRunsForPost stops queued/running agent runs triggered by a post.
func (s *Store) CancelRunsForPost(ctx context.Context, postID string) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM agent_runs
		WHERE trigger_post_id = ? AND status IN ('queued','running','waiting_for_tool')`, postID)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.CancelRun(ctx, id); err != nil {
			return err
		}
	}
	return nil
}
