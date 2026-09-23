package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenAndMigrate(t *testing.T) {
	ctx := context.Background()
	d, err := Open(filepath.Join(t.TempDir(), "sub", "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	for range 2 { // second run must be a no-op
		if err := Migrate(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("migrations recorded = %d, %v", n, err)
	}

	var mode string
	if err := d.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	var fk int
	if err := d.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}

	// username is case-insensitive unique
	if _, err := d.Exec(`INSERT INTO users(username, password_hash) VALUES ('Alice','x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO users(username, password_hash) VALUES ('alice','x')`); err == nil {
		t.Fatal("expected unique violation for case-insensitive duplicate")
	}
	// FK enforced
	if _, err := d.Exec(`INSERT INTO sessions(id_hash,user_id,created_at,last_seen_at,expires_at) VALUES (x'00',999,'','','')`); err == nil {
		t.Fatal("expected FK violation")
	}
}
