package security

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"finance/internal/core/database"
)

func newSessions(t *testing.T) (*Sessions, *time.Time, int64) {
	t.Helper()
	d, err := database.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()
	if err := database.Migrate(ctx, d); err != nil {
		t.Fatal(err)
	}
	uid, err := CreateUser(ctx, d, "Alice", "correct horse battery", fast)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	return &Sessions{DB: d, TTL: 30 * 24 * time.Hour, IdleTTL: 7 * 24 * time.Hour, Now: func() time.Time { return now }}, &now, uid
}

func TestSessionLifecycle(t *testing.T) {
	ctx := context.Background()
	s, now, uid := newSessions(t)

	tok, err := s.Create(ctx, uid, "1.2.3.4", "test")
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.Lookup(ctx, tok)
	if err != nil || u.ID != uid || u.Username != "alice" {
		t.Fatalf("lookup: %+v %v", u, err)
	}
	// only the hash is stored
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM sessions WHERE id_hash = ?`, tok).Scan(&n)
	if n != 0 {
		t.Fatal("raw token stored in DB")
	}
	for _, bad := range []string{"", "garbage", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"} {
		if _, err := s.Lookup(ctx, bad); !errors.Is(err, ErrNoSession) {
			t.Errorf("bad token %q: %v", bad, err)
		}
	}

	// idle timeout: activity keeps it alive, 8 days of silence kills it
	*now = now.Add(6 * 24 * time.Hour)
	if _, err := s.Lookup(ctx, tok); err != nil {
		t.Fatal("session should survive 6 idle days:", err)
	}
	*now = now.Add(8 * 24 * time.Hour)
	if _, err := s.Lookup(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Fatal("session should expire after idle TTL")
	}

	// absolute TTL even with constant activity
	tok2, _ := s.Create(ctx, uid, "", "")
	for range 31 {
		*now = now.Add(24 * time.Hour)
		s.Lookup(ctx, tok2)
	}
	if _, err := s.Lookup(ctx, tok2); !errors.Is(err, ErrNoSession) {
		t.Fatal("session should expire after absolute TTL")
	}

	if removed, err := s.Cleanup(ctx); err != nil || removed != 2 {
		t.Fatalf("cleanup removed %d, %v", removed, err)
	}

	tok3, _ := s.Create(ctx, uid, "", "")
	if err := s.Delete(ctx, tok3); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(ctx, tok3); !errors.Is(err, ErrNoSession) {
		t.Fatal("deleted session still valid")
	}
}

func TestAuthenticate(t *testing.T) {
	ctx := context.Background()
	s, _, uid := newSessions(t)
	if u, err := Authenticate(ctx, s.DB, " ALICE ", "correct horse battery", fast); err != nil || u.ID != uid {
		t.Fatalf("auth: %v", err)
	}
	if _, err := Authenticate(ctx, s.DB, "alice", "wrong password!!", fast); !errors.Is(err, ErrBadCredentials) {
		t.Fatal(err)
	}
	if _, err := Authenticate(ctx, s.DB, "nobody", "correct horse battery", fast); !errors.Is(err, ErrBadCredentials) {
		t.Fatal(err)
	}
	// outdated params → hash upgraded on login
	stronger := Params{Memory: 2048, Time: 1, Threads: 1}
	if _, err := Authenticate(ctx, s.DB, "alice", "correct horse battery", stronger); err != nil {
		t.Fatal(err)
	}
	var h string
	s.DB.QueryRow(`SELECT password_hash FROM users WHERE id = ?`, uid).Scan(&h)
	if _, rehash, _ := VerifyPassword("correct horse battery", h, stronger); rehash {
		t.Fatal("hash was not upgraded")
	}
	// no content rules: any non-empty username/password
	if _, err := CreateUser(ctx, s.DB, "Dmytro O. @home", "1!", fast); err != nil {
		t.Fatal("free-form credentials rejected:", err)
	}
	if _, err := Authenticate(ctx, s.DB, "dmytro o. @HOME", "1!", fast); err != nil {
		t.Fatal("login with free-form credentials failed:", err)
	}
	if _, err := CreateUser(ctx, s.DB, "  ", "x", fast); !errors.Is(err, ErrUsername) {
		t.Fatal("blank username accepted")
	}
}
