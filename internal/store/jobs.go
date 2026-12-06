package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand"
	"time"
)

// enqueueJobTx inserts a job in an existing transaction.
func enqueueJobTx(ctx context.Context, tx *sql.Tx, jobType, payload, availableAt string, maxAttempts int) error {
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO jobs
		(id,type,payload_json,status,attempts,max_attempts,available_at,created_at)
		VALUES (?,?,?, 'queued',0,?,?,?)`,
		NewID(), jobType, payload, maxAttempts, availableAt, Now())
	return err
}

// Enqueue inserts a job outside a transaction.
func (s *Store) Enqueue(ctx context.Context, jobType, payload string, availableAt string, maxAttempts int) error {
	if availableAt == "" {
		availableAt = Now()
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		return enqueueJobTx(ctx, tx, jobType, payload, availableAt, maxAttempts)
	})
}

// ClaimJob atomically leases the oldest runnable job of the given types.
func (s *Store) ClaimJob(ctx context.Context, types []string, workerID string, lease time.Duration) (*Job, error) {
	if len(types) == 0 {
		return nil, ErrNotFound
	}
	ph := placeholders(len(types))
	args := make([]any, 0, len(types)+4)
	args = append(args, FormatTime(time.Now().Add(lease)), workerID, Now())
	args = append(args, stringsToAny(types)...)
	q := `UPDATE jobs SET status = 'running', attempts = attempts + 1,
		locked_until = ?, locked_by = ?
		WHERE id = (SELECT id FROM jobs WHERE status = 'queued' AND available_at <= ?
			AND type IN (` + ph + `) ORDER BY created_at ASC LIMIT 1)
		AND status = 'queued'
		RETURNING id,type,payload_json,status,attempts,max_attempts,available_at,
			locked_until,locked_by,last_error,created_at,finished_at`
	return scanJob(s.db.QueryRowContext(ctx, q, args...))
}

// ClaimJobForRun leases the queued job belonging to one agent run. The worker
// uses it to execute a synchronous subagent inline, which keeps a single worker
// from deadlocking while it waits for the child.
func (s *Store) ClaimJobForRun(ctx context.Context, runID, workerID string, lease time.Duration) (*Job, error) {
	payload := fmt.Sprintf(`{"run_id":%q}`, runID)
	q := `UPDATE jobs SET status = 'running', attempts = attempts + 1,
		locked_until = ?, locked_by = ?
		WHERE id = (SELECT id FROM jobs WHERE status = 'queued' AND available_at <= ?
			AND type = 'agent.run' AND payload_json = ? ORDER BY created_at ASC LIMIT 1)
		AND status = 'queued'
		RETURNING id,type,payload_json,status,attempts,max_attempts,available_at,
			locked_until,locked_by,last_error,created_at,finished_at`
	return scanJob(s.db.QueryRowContext(ctx, q, FormatTime(time.Now().Add(lease)), workerID, Now(), payload))
}

func scanJob(row interface{ Scan(...any) error }) (*Job, error) {
	var j Job
	var lockedUntil, lockedBy, lastErr, finished sql.NullString
	err := row.Scan(&j.ID, &j.Type, &j.Payload, &j.Status, &j.Attempts, &j.MaxAttempts,
		&j.AvailableAt, &lockedUntil, &lockedBy, &lastErr, &j.CreatedAt, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if lockedUntil.Valid {
		j.LockedUntil = &lockedUntil.String
	}
	if lockedBy.Valid {
		j.LockedBy = &lockedBy.String
	}
	if lastErr.Valid {
		j.LastError = &lastErr.String
	}
	if finished.Valid {
		j.FinishedAt = &finished.String
	}
	return &j, nil
}

// CompleteJob marks a job completed.
func (s *Store) CompleteJob(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET status = 'completed', finished_at = ?,
		locked_until = NULL, locked_by = NULL WHERE id = ?`, Now(), id)
	return err
}

// FailJob records an error and either retries with backoff or dead-letters the job.
func (s *Store) FailJob(ctx context.Context, id string, cause error) (retry bool, err error) {
	var attempts, maxAttempts int
	if err := s.db.QueryRowContext(ctx, `SELECT attempts,max_attempts FROM jobs WHERE id = ?`,
		id).Scan(&attempts, &maxAttempts); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	msg := ""
	if cause != nil {
		msg = cause.Error()
		if len(msg) > 2000 {
			msg = msg[:2000]
		}
	}
	if attempts >= maxAttempts {
		_, err = s.db.ExecContext(ctx, `UPDATE jobs SET status = 'dead', last_error = ?,
			finished_at = ?, locked_until = NULL, locked_by = NULL WHERE id = ?`, msg, Now(), id)
		return false, err
	}
	backoff := time.Duration(1<<min(attempts, 8)) * time.Second
	backoff += time.Duration(rand.Intn(1000)) * time.Millisecond
	_, err = s.db.ExecContext(ctx, `UPDATE jobs SET status = 'queued', last_error = ?,
		available_at = ?, locked_until = NULL, locked_by = NULL WHERE id = ?`,
		msg, FormatTime(time.Now().Add(backoff)), id)
	return true, err
}

// ExtendLease keeps a long-running job from being reclaimed.
func (s *Store) ExtendLease(ctx context.Context, id string, lease time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET locked_until = ? WHERE id = ? AND status = 'running'`,
		FormatTime(time.Now().Add(lease)), id)
	return err
}

// RequeueStaleJobs recovers jobs whose worker died.
func (s *Store) RequeueStaleJobs(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE jobs SET status = 'queued', locked_until = NULL,
		locked_by = NULL, last_error = 'lease expired'
		WHERE status = 'running' AND locked_until IS NOT NULL AND locked_until < ?`, Now())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CancelJobsForRun marks jobs cancelled by run id.
func (s *Store) CancelJobsForRun(ctx context.Context, runID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE jobs SET status = 'cancelled', finished_at = ?
		WHERE type = 'agent.run' AND status IN ('queued','running') AND payload_json LIKE ?`,
		Now(), "%"+runID+"%")
	return err
}

// JobStats summarizes queue health for diagnostics.
func (s *Store) JobStats(ctx context.Context) (*JobStats, error) {
	var st JobStats
	row := s.db.QueryRowContext(ctx, `SELECT
		SUM(CASE WHEN status = 'queued' THEN 1 ELSE 0 END),
		SUM(CASE WHEN status = 'running' THEN 1 ELSE 0 END),
		SUM(CASE WHEN status = 'dead' THEN 1 ELSE 0 END),
		COALESCE(MIN(CASE WHEN status = 'queued' THEN created_at END), '')
		FROM jobs`)
	var oldest string
	if err := row.Scan(&st.Queued, &st.Running, &st.Dead, &oldest); err != nil {
		return nil, err
	}
	if oldest != "" {
		if t, err := time.Parse(time.RFC3339Nano, oldest); err == nil {
			st.Oldest = int(time.Since(t).Seconds())
		}
	}
	return &st, nil
}

// CleanupJobs removes old completed/dead/cancelled jobs.
func (s *Store) CleanupJobs(ctx context.Context, olderThan time.Duration) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM jobs WHERE status IN ('completed','dead','cancelled')
		AND created_at < ?`, FormatTime(time.Now().Add(-olderThan)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
