// Package backup makes daily compressed SQLite snapshots with rotation.
package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // driver
)

const (
	prefix = "finance-"
	suffix = ".db.gz"
	layout = "2006-01-02"
)

type Backup struct {
	DB          *sql.DB
	Dir         string
	KeepDaily   int
	KeepMonthly int
	Loc         *time.Location // dates in file names, schedule
	Log         *slog.Logger
	Now         func() time.Time
}

type Result struct {
	Path    string // created file ("" when skipped)
	Skipped bool   // no changes since the last backup
	Removed []string
}

func (b *Backup) now() time.Time {
	if b.Now != nil {
		return b.Now().In(b.Loc)
	}
	return time.Now().In(b.Loc)
}

// Run takes a consistent snapshot (VACUUM INTO), verifies it, and stores it
// gzipped as finance-YYYY-MM-DD.db.gz — unless it is identical to the latest
// backup. Then applies rotation.
func (b *Backup) Run(ctx context.Context) (Result, error) {
	var res Result
	if err := os.MkdirAll(b.Dir, 0o750); err != nil {
		return res, err
	}
	snap := filepath.Join(b.Dir, fmt.Sprintf(".snapshot-%d.db", time.Now().UnixNano()))
	defer os.Remove(snap) //nolint:errcheck // best-effort cleanup of the temp file

	if _, err := b.DB.ExecContext(ctx, `VACUUM INTO ?`, snap); err != nil {
		return res, fmt.Errorf("vacuum into: %w", err)
	}
	if err := integrityCheck(snap); err != nil {
		return res, err
	}
	// ponytail: whole snapshot in memory — fine for a two-user DB of a few MB;
	// stream through the hash + gzip if it ever grows past tens of MB.
	data, err := os.ReadFile(snap) //nolint:gosec // path built above
	if err != nil {
		return res, err
	}

	existing, err := b.list()
	if err != nil {
		return res, err
	}
	if len(existing) > 0 {
		last, err := gunzipHash(filepath.Join(b.Dir, existing[len(existing)-1]))
		if err == nil && last == sha256.Sum256(data) {
			res.Skipped = true
			b.Log.Info("backup skipped: no changes", "latest", existing[len(existing)-1])
			return res, nil
		}
	}

	res.Path = filepath.Join(b.Dir, prefix+b.now().Format(layout)+suffix)
	if err := writeGzipAtomic(res.Path, data); err != nil {
		return res, err
	}
	b.Log.Info("backup created", "path", res.Path, "bytes", len(data))

	res.Removed, err = b.rotate()
	return res, err
}

// integrityCheck opens the snapshot read-only, so the bytes we hash are untouched.
func integrityCheck(path string) error {
	d, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer d.Close() //nolint:errcheck // read-only
	var out string
	if err := d.QueryRow(`PRAGMA integrity_check`).Scan(&out); err != nil {
		return fmt.Errorf("integrity_check: %w", err)
	}
	if out != "ok" {
		return fmt.Errorf("integrity_check: %s", out)
	}
	return nil
}

func gunzipHash(path string) ([32]byte, error) {
	f, err := os.Open(path) //nolint:gosec // our backup dir
	if err != nil {
		return [32]byte{}, err
	}
	defer f.Close() //nolint:errcheck // read-only
	zr, err := gzip.NewReader(f)
	if err != nil {
		return [32]byte{}, err
	}
	h := sha256.New()
	if _, err := io.Copy(h, zr); err != nil { //nolint:gosec // our own backups, bounded by DB size
		return [32]byte{}, err
	}
	return [32]byte(h.Sum(nil)), nil
}

// writeGzipAtomic writes to a temp file, fsyncs, then renames over path.
func writeGzipAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640) //nolint:gosec // our backup dir
	if err != nil {
		return err
	}
	zw, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	_, err = io.Copy(zw, bytes.NewReader(data))
	err = errors.Join(err, zw.Close(), f.Sync(), f.Close())
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// list returns backup file names sorted oldest → newest (names sort by date).
func (b *Backup) list() ([]string, error) {
	entries, err := os.ReadDir(b.Dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && strings.HasPrefix(n, prefix) && strings.HasSuffix(n, suffix) {
			if _, err := time.Parse(layout, strings.TrimSuffix(strings.TrimPrefix(n, prefix), suffix)); err == nil {
				names = append(names, n)
			}
		}
	}
	sort.Strings(names)
	return names, nil
}

// rotate keeps the newest KeepDaily backups plus the first backup of each of
// the newest KeepMonthly months; everything else is deleted.
func (b *Backup) rotate() ([]string, error) {
	names, err := b.list()
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	for i := len(names) - 1; i >= 0 && i >= len(names)-b.KeepDaily; i-- {
		keep[names[i]] = true
	}
	var months []string // first backup per month, newest month first
	seen := map[string]bool{}
	for _, n := range names { // oldest first → first seen = first of month
		month := n[len(prefix) : len(prefix)+7]
		if !seen[month] {
			seen[month] = true
			months = append([]string{n}, months...)
		}
	}
	for i := 0; i < len(months) && i < b.KeepMonthly; i++ {
		keep[months[i]] = true
	}
	var removed []string
	for _, n := range names {
		if !keep[n] {
			if err := os.Remove(filepath.Join(b.Dir, n)); err != nil {
				return removed, err
			}
			removed = append(removed, n)
		}
	}
	if len(removed) > 0 {
		b.Log.Info("backup rotation", "removed", removed)
	}
	return removed, nil
}

// Schedule runs Run daily at hour:minute (in Loc) until ctx is cancelled.
func (b *Backup) Schedule(ctx context.Context, hour, minute int) {
	for {
		now := b.now()
		next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, b.Loc)
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		b.Log.Info("next backup", "at", next.Format(time.RFC3339))
		t := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		if _, err := b.Run(ctx); err != nil {
			b.Log.Error("backup failed", "err", err)
		}
	}
}
