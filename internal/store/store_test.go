package store_test

import (
	"atelier/internal/audit"
	"atelier/internal/store"
	"context"
	"path/filepath"
	"testing"
)

func TestWALMigrationAndAudit(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state #.db")
	for range 2 {
		db, err := store.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		var wal string
		var foreign int
		if err = db.QueryRow("PRAGMA journal_mode").Scan(&wal); err != nil || wal != "wal" {
			t.Fatalf("journal %s: %v", wal, err)
		}
		if err = db.QueryRow("PRAGMA foreign_keys").Scan(&foreign); err != nil || foreign != 1 {
			t.Fatalf("foreign keys %d: %v", foreign, err)
		}
		log := audit.New(db, make([]byte, 32))
		if err = log.Append(ctx, "owner", "test", "target", "", nil); err != nil {
			t.Fatal(err)
		}
		if err = log.Verify(ctx); err != nil {
			t.Fatal(err)
		}
		for _, query := range []string{"UPDATE audit_logs SET actor='other'", "DELETE FROM audit_logs", "INSERT OR REPLACE INTO audit_logs SELECT * FROM audit_logs WHERE id=1"} {
			if _, err = db.Exec(query); err == nil {
				t.Fatalf("audit was editable with %q", query)
			}
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
