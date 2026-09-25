package backup

import (
	"compress/gzip"
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"finance/internal/core/database"
)

func setup(t *testing.T) (*Backup, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	d, err := database.Open(filepath.Join(dir, "data", "finance.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := database.Migrate(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Europe/Kyiv")
	now := time.Date(2026, 1, 1, 3, 0, 0, 0, loc)
	b := &Backup{
		DB: d, Dir: filepath.Join(dir, "backups"), KeepDaily: 3, KeepMonthly: 2, Loc: loc,
		Log: slog.New(slog.DiscardHandler), Now: func() time.Time { return now },
	}
	return b, &now
}

func addUser(t *testing.T, d *sql.DB, name string) {
	t.Helper()
	if _, err := d.Exec(`INSERT INTO users(username, password_hash) VALUES (?, 'x')`, name); err != nil {
		t.Fatal(err)
	}
}

func TestBackupChangesAndSkip(t *testing.T) {
	ctx := context.Background()
	b, now := setup(t)
	addUser(t, b.DB, "alice")

	r, err := b.Run(ctx)
	if err != nil || r.Skipped || filepath.Base(r.Path) != "finance-2026-01-01.db.gz" {
		t.Fatalf("first backup: %+v %v", r, err)
	}
	*now = now.AddDate(0, 0, 1)
	if r, err := b.Run(ctx); err != nil || !r.Skipped {
		t.Fatalf("unchanged DB must be skipped: %+v %v", r, err)
	}
	addUser(t, b.DB, "bob")
	if r, err := b.Run(ctx); err != nil || r.Skipped || filepath.Base(r.Path) != "finance-2026-01-02.db.gz" {
		t.Fatalf("changed DB must be backed up: %+v %v", r, err)
	}
	// no temp files left behind
	entries, _ := os.ReadDir(b.Dir)
	if len(entries) != 2 {
		t.Fatalf("expected 2 files in backup dir, got %d", len(entries))
	}
}

func TestRotation(t *testing.T) {
	ctx := context.Background()
	b, now := setup(t)
	// one changed backup per day for Jan 1 … Mar 10
	for i := 0; ; i++ {
		addUser(t, b.DB, "u"+time.Duration(i).String())
		if _, err := b.Run(ctx); err != nil {
			t.Fatal(err)
		}
		if now.Month() == time.March && now.Day() == 10 {
			break
		}
		*now = now.AddDate(0, 0, 1)
	}
	got, _ := b.list()
	want := []string{
		"finance-2026-02-01.db.gz",                                                         // first of Feb (monthly)
		"finance-2026-03-01.db.gz",                                                         // first of Mar (monthly); Jan is outside KeepMonthly=2
		"finance-2026-03-08.db.gz", "finance-2026-03-09.db.gz", "finance-2026-03-10.db.gz", // last 3 daily
	}
	if !slices.Equal(got, want) {
		t.Fatalf("after rotation:\n got %v\nwant %v", got, want)
	}
}

// TestRestore follows the README procedure: gunzip the backup into place and open it.
func TestRestore(t *testing.T) {
	ctx := context.Background()
	b, _ := setup(t)
	addUser(t, b.DB, "alice")
	addUser(t, b.DB, "bob")
	r, err := b.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}

	restored := filepath.Join(t.TempDir(), "finance.db")
	in, _ := os.Open(r.Path)
	zr, err := gzip.NewReader(in)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := os.Create(restored)
	if _, err := io.Copy(out, zr); err != nil {
		t.Fatal(err)
	}
	out.Close()
	in.Close()

	d, err := database.Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := database.Migrate(ctx, d); err != nil { // already applied → no-op
		t.Fatal(err)
	}
	rows, err := d.Query(`SELECT username FROM users ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		names = append(names, n)
	}
	if !slices.Equal(names, []string{"alice", "bob"}) {
		t.Fatalf("restored users = %v", names)
	}
}
