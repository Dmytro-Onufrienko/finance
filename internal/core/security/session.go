package security

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

// Timestamps are stored as fixed-width UTC strings so they compare correctly as text.
const tsLayout = "2006-01-02T15:04:05.000Z"

func ts(t time.Time) string { return t.UTC().Format(tsLayout) }

// touchEvery limits last_seen_at writes.
const touchEvery = 5 * time.Minute

type User struct {
	ID        int64
	Username  string
	GroupID   int64 // 0 = not in a group
	GroupName string
}

// Sessions are server-side: the cookie carries a random 32-byte token, the DB
// stores only its SHA-256, so a DB leak does not leak live sessions.
type Sessions struct {
	DB      *sql.DB
	TTL     time.Duration // absolute lifetime
	IdleTTL time.Duration // max inactivity
	Now     func() time.Time
}

var ErrNoSession = errors.New("no valid session")

func (s *Sessions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func hashToken(token string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, ErrNoSession
	}
	sum := sha256.Sum256(raw)
	return sum[:], nil
}

// Create starts a new session (always new on login → no session fixation).
func (s *Sessions) Create(ctx context.Context, userID int64, ip, userAgent string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256(raw)
	now := s.now()
	if len(userAgent) > 256 {
		userAgent = userAgent[:256]
	}
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO sessions(id_hash, user_id, created_at, last_seen_at, expires_at, ip, user_agent) VALUES (?,?,?,?,?,?,?)`,
		sum[:], userID, ts(now), ts(now), ts(now.Add(s.TTL)), ip, userAgent)
	return token, err
}

// Lookup returns the session's user if the token is valid, not expired and not idle.
func (s *Sessions) Lookup(ctx context.Context, token string) (*User, error) {
	h, err := hashToken(token)
	if err != nil {
		return nil, err
	}
	now := s.now()
	var u User
	var lastSeen string
	err = s.DB.QueryRowContext(ctx, `
		SELECT u.id, u.username, coalesce(u.group_id, 0), coalesce(g.name, ''), s.last_seen_at
		FROM sessions s JOIN users u ON u.id = s.user_id LEFT JOIN groups g ON g.id = u.group_id
		WHERE s.id_hash = ? AND s.expires_at > ? AND s.last_seen_at > ?`,
		h, ts(now), ts(now.Add(-s.IdleTTL))).Scan(&u.ID, &u.Username, &u.GroupID, &u.GroupName, &lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	if seen, err := time.Parse(tsLayout, lastSeen); err == nil && now.Sub(seen) > touchEvery {
		if _, err := s.DB.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id_hash = ?`, ts(now), h); err != nil {
			return nil, err
		}
	}
	return &u, nil
}

func (s *Sessions) Delete(ctx context.Context, token string) error {
	h, err := hashToken(token)
	if err != nil {
		return nil //nolint:nilerr // malformed token: nothing to delete
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, h)
	return err
}

// Cleanup removes expired and idle sessions; returns the number removed.
func (s *Sessions) Cleanup(ctx context.Context) (int64, error) {
	now := s.now()
	res, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ? OR last_seen_at <= ?`,
		ts(now), ts(now.Add(-s.IdleTTL)))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
