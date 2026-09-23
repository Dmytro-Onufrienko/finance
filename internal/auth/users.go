package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

var (
	ErrUsername     = errors.New("ім'я користувача: 3–32 символи, літери, цифри, «.», «_» або «-»")
	ErrUsernameTake = errors.New("таке ім'я вже зайняте")
)

// NormalizeUsername trims and lowercases: SQLite NOCASE folds ASCII only, so
// Cyrillic names would otherwise be case-sensitive.
func NormalizeUsername(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func ValidateUsername(s string) error {
	if n := utf8.RuneCountInString(s); n < 3 || n > 32 {
		return ErrUsername
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-", r) {
			return ErrUsername
		}
	}
	return nil
}

// CreateUser validates input, hashes the password and inserts the user.
func CreateUser(ctx context.Context, db *sql.DB, username, password string, p Params) (int64, error) {
	username = NormalizeUsername(username)
	if err := ValidateUsername(username); err != nil {
		return 0, err
	}
	if err := ValidatePassword(password); err != nil {
		return 0, err
	}
	hash, err := HashPassword(password, p)
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(ctx, `INSERT INTO users(username, password_hash) VALUES (?, ?)`, username, hash)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return 0, ErrUsernameTake
		}
		return 0, err
	}
	return res.LastInsertId()
}

var ErrBadCredentials = errors.New("неправильне ім'я користувача або пароль")

// dummyHashes: verified when the user doesn't exist, so "no such user" and
// "wrong password" take the same time. Computed lazily (per Params) — not at
// init, which would cost a full hash on every `server healthcheck`.
var dummyHashes sync.Map // Params → string

func dummyHash(p Params) string {
	if h, ok := dummyHashes.Load(p); ok {
		return h.(string)
	}
	h, _ := HashPassword("dummy-password-for-timing", p)
	dummyHashes.Store(p, h)
	return h
}

// Authenticate checks credentials and transparently upgrades outdated hashes.
func Authenticate(ctx context.Context, db *sql.DB, username, password string, p Params) (*User, error) {
	username = NormalizeUsername(username)
	if len(password) > MaxPasswordLen*4 { // bytes; cheap guard before hashing
		return nil, ErrBadCredentials
	}
	var u User
	var hash string
	err := db.QueryRowContext(ctx, `SELECT id, username, password_hash FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		_, _, _ = VerifyPassword(password, dummyHash(p), p)
		return nil, ErrBadCredentials
	}
	if err != nil {
		return nil, err
	}
	ok, rehash, err := VerifyPassword(password, hash, p)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrBadCredentials
	}
	if rehash {
		if newHash, err := HashPassword(password, p); err == nil {
			_, _ = db.ExecContext(ctx, `UPDATE users SET password_hash = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE id = ?`, newHash, u.ID)
		}
	}
	return &u, nil
}
