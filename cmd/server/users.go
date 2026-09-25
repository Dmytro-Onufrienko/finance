package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"finance/internal/core/security"
	"finance/internal/core/config"
	"finance/internal/core/database"

	"golang.org/x/term"
)

// createUser: server create-user --username NAME; password is read without echo.
func createUser(cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("create-user", flag.ContinueOnError)
	username := fs.String("username", "", "username")
	group := fs.String("group", "", "group to join (created if missing); group members see each other's shared assets")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *username == "" {
		return errors.New("usage: server create-user --username NAME [--group NAME]")
	}
	pw, err := readPassword("Пароль: ")
	if err != nil {
		return err
	}
	confirm, err := readPassword("Повторіть пароль: ")
	if err != nil {
		return err
	}
	if pw != confirm {
		return errors.New("паролі не збігаються")
	}

	ctx := context.Background()
	sqlDB, err := database.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()
	if err := database.Migrate(ctx, sqlDB); err != nil {
		return err
	}
	start := time.Now()
	id, err := security.CreateUser(ctx, sqlDB, *username, pw, security.DefaultParams)
	if err != nil {
		return err
	}
	fmt.Printf("Користувача %q створено (id=%d). argon2id %+v: %v\n", *username, id, security.DefaultParams, time.Since(start).Round(time.Millisecond))
	if *group == "" {
		return nil
	}
	return joinGroup(ctx, sqlDB, id, *group)
}

// joinGroup puts the user into the named group, creating it if needed.
func joinGroup(ctx context.Context, sqlDB *sql.DB, userID int64, name string) error {
	var gid int64
	err := sqlDB.QueryRowContext(ctx, `SELECT id FROM groups WHERE name = ?`, name).Scan(&gid)
	if errors.Is(err, sql.ErrNoRows) {
		err = sqlDB.QueryRowContext(ctx, `INSERT INTO groups(name) VALUES (?) RETURNING id`, name).Scan(&gid)
	}
	if err != nil {
		return err
	}
	if _, err := sqlDB.ExecContext(ctx, `UPDATE users SET group_id = ? WHERE id = ?`, gid, userID); err != nil {
		return err
	}
	fmt.Printf("Додано до групи %q.\n", name)
	return nil
}

var stdin = bufio.NewReader(os.Stdin)

func readPassword(prompt string) (string, error) {
	fd := int(os.Stdin.Fd()) //nolint:gosec // fd fits in int
	if term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := stdin.ReadString('\n') // non-interactive (piped) input
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}
