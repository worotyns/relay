package jobs

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/worotyns/relay/internal/store"
)

// Backup writes consistent local SQLite snapshots with VACUUM INTO and prunes
// old ones. It is the always-on local copy; Litestream adds continuous
// replication on top (local file replica or S3/Tigris).
type Backup struct {
	db       *sql.DB
	dir      string
	keep     int
	interval time.Duration
	log      *slog.Logger
}

// NewBackup creates the snapshot worker. interval <= 0 falls back to one hour.
func NewBackup(st *store.Store, log *slog.Logger, dir string, interval time.Duration, keep int) *Backup {
	if interval <= 0 {
		interval = time.Hour
	}
	if keep <= 0 {
		keep = 14
	}
	if log == nil {
		log = slog.Default()
	}
	if dir == "" {
		dir = "backups"
	}
	return &Backup{
		db:       st.DB(),
		dir:      dir,
		keep:     keep,
		interval: interval,
		log:      log,
	}
}

// Run takes one snapshot immediately, then on the configured interval.
func (b *Backup) Run(ctx context.Context) {
	b.once(ctx)
	ticker := time.NewTicker(b.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.once(ctx)
		}
	}
}

func (b *Backup) once(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		b.log.Warn("backup directory", "dir", b.dir, "error", err)
		return
	}
	name := filepath.Join(b.dir, "relay-"+time.Now().UTC().Format("20060102T150405Z")+".db")
	if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
		b.log.Warn("backup remove stale target", "path", name, "error", err)
		return
	}
	if _, err := b.db.ExecContext(ctx, `VACUUM INTO ?`, name); err != nil {
		b.log.Warn("backup snapshot", "path", name, "error", err)
		return
	}
	b.log.Info("backup snapshot", "path", name)
	b.prune()
}

func (b *Backup) prune() {
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		b.log.Warn("backup prune", "error", err)
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.HasPrefix(entry.Name(), "relay-") && strings.HasSuffix(entry.Name(), ".db") {
			names = append(names, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for i, name := range names {
		if i < b.keep {
			continue
		}
		if err := os.Remove(filepath.Join(b.dir, name)); err != nil {
			b.log.Warn("backup prune", "path", name, "error", err)
		}
	}
}
