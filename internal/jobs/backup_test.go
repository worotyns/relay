package jobs

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/relay/internal/database"
	"github.com/worotyns/relay/internal/store"
)

func TestBackupSnapshotAndPrune(t *testing.T) {
	dir := t.TempDir()
	db, err := database.Open(filepath.Join(dir, "relay.db"), true, 5000)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := NewBackup(store.New(db), log, filepath.Join(dir, "backups"), time.Hour, 2)

	worker.once(context.Background())
	entries, err := os.ReadDir(worker.dir)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "relay-") && strings.HasSuffix(entry.Name(), ".db") {
			snapshot = entry.Name()
		}
	}
	if snapshot == "" {
		t.Fatal("no snapshot written")
	}
	info, err := os.Stat(filepath.Join(worker.dir, snapshot))
	if err != nil || info.Size() == 0 {
		t.Fatalf("empty snapshot: %v", err)
	}

	// Keep only the newest two relay-*.db files.
	for _, name := range []string{"relay-20200101T000000Z.db", "relay-20200102T000000Z.db", "relay-20200103T000000Z.db"} {
		if err := os.WriteFile(filepath.Join(worker.dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	worker.prune()
	entries, err = os.ReadDir(worker.dir)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "relay-") && strings.HasSuffix(entry.Name(), ".db") {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("expected 2 retained snapshots, got %d", count)
	}
}
