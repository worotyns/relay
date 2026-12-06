// Package jobs runs background maintenance workers inside the same process.
package jobs

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/media"
	"github.com/worotyns/relay/internal/store"
)

// Cleanup periodically trims retention tables, orphaned media and the WAL.
type Cleanup struct {
	store    *store.Store
	media    *media.Service
	log      *slog.Logger
	interval time.Duration
	logDir   string
}

// NewCleanup creates the cleanup worker.
func NewCleanup(st *store.Store, m *media.Service, log *slog.Logger, dataDir string, interval time.Duration) *Cleanup {
	if interval <= 0 {
		interval = time.Hour
	}
	return &Cleanup{store: st, media: m, log: log, interval: interval, logDir: filepath.Join(dataDir, "logs")}
}

// Run blocks until the context is cancelled.
func (c *Cleanup) Run(ctx context.Context) {
	// Requeue jobs whose worker died before doing anything else.
	if n, err := c.store.RequeueStaleJobs(ctx); err != nil {
		c.log.Warn("requeue stale jobs", "error", err)
	} else if n > 0 {
		c.log.Info("requeued stale jobs", "count", n)
	}
	c.once(ctx)
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.once(ctx)
		}
	}
}

func (c *Cleanup) once(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	report := func(name string, n int64, err error) {
		if err != nil {
			c.log.Warn("cleanup failed", "task", name, "error", err)
			return
		}
		if n > 0 {
			c.log.Info("cleanup", "task", name, "deleted", n)
		}
	}

	n, err := c.store.DeleteExpiredSessions(ctx)
	report("sessions", n, err)
	n, err = c.store.CleanupLoginTokens(ctx)
	report("login_tokens", n, err)
	n, err = c.store.CleanupJobs(ctx, 7*24*time.Hour)
	report("jobs", n, err)
	n, err = c.store.CleanupEvents(ctx, 24*7)
	report("events", n, err)
	n, err = c.store.CleanupIdempotency(ctx, 24)
	report("idempotency", n, err)
	n, err = c.store.CleanupAgentRunEvents(ctx, 30*24*time.Hour)
	report("agent_run_events", n, err)
	if c.logDir != "" {
		deleted, err := pruneFiles(c.logDir, 30*24*time.Hour)
		report("agent_run_logs", deleted, err)
	}

	orphans, err := c.store.ListOrphanAttachments(ctx, 24*time.Hour)
	if err != nil {
		report("orphans", 0, err)
	} else {
		for _, a := range orphans {
			if err := c.media.Delete(ctx, a.ID); err != nil {
				c.log.Warn("delete orphan media", "id", a.ID, "error", err)
			}
		}
		if len(orphans) > 0 {
			c.log.Info("cleanup", "task", "orphan_media", "deleted", len(orphans))
		}
	}

	if _, err := c.store.DB().ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`); err != nil {
		c.log.Warn("wal checkpoint", "error", err)
	}
}

// pruneFiles removes regular files in dir older than maxAge and reports how
// many were deleted. Missing directories are not an error.
func pruneFiles(dir string, maxAge time.Duration) (int64, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cutoff := time.Now().Add(-maxAge)
	var deleted int64
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err == nil {
				deleted++
			}
		}
	}
	return deleted, nil
}
