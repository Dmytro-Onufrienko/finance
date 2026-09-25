package database

import (
	"context"
	"io/fs"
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
	files, _ := fs.Glob(migrations, "migrations/*.sql")
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil || n != len(files) {
		t.Fatalf("migrations recorded = %d, want %d, %v", n, len(files), err)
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

// Existing users (created before the groups migration) end up in one group.
func TestGroupsMigrationAssignsExistingUsers(t *testing.T) {
	ctx := context.Background()
	d, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// apply only 001, add users, then the rest
	body, _ := migrations.ReadFile("migrations/001_auth.sql")
	if _, err := d.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT '') STRICT`); err != nil {
		t.Fatal(err)
	}
	if err := apply(ctx, d, 1, string(body)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO users(username, password_hash) VALUES ('a','x'), ('b','x')`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	var groups, inGroup int
	d.QueryRow(`SELECT count(*) FROM groups`).Scan(&groups)
	d.QueryRow(`SELECT count(*) FROM users WHERE group_id = (SELECT id FROM groups)`).Scan(&inGroup)
	if groups != 1 || inGroup != 2 {
		t.Fatalf("groups=%d users in group=%d", groups, inGroup)
	}
}
