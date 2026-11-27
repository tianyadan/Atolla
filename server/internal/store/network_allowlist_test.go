package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDropDeprecatedNetworkAllowlistSchema(t *testing.T) {
	db, err := openDB(DriverSQLite, filepath.Join(t.TempDir(), "network-allowlist.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	s := &Store{db: db, driver: DriverSQLite}
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `CREATE TABLE network_allowlist (id INTEGER PRIMARY KEY, pattern TEXT)`); err != nil {
		t.Fatal(err)
	}
	if err := s.dropDeprecatedNetworkAllowlistSchema(ctx); err != nil {
		t.Fatal(err)
	}

	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'network_allowlist'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("network_allowlist table still exists: count=%d", count)
	}
}
