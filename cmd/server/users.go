package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"finance/internal/auth"
	"finance/internal/config"
	"finance/internal/db"

	"golang.org/x/term"
)

// createUser: server create-user --username NAME; password is read without echo.
func createUser(cfg *config.Config, args []string) error {
	fs := flag.NewFlagSet("create-user", flag.ContinueOnError)
	username := fs.String("username", "", "username (3–32 chars)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *username == "" {
		return errors.New("usage: server create-user --username NAME")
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
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer func() { _ = database.Close() }()
	if err := db.Migrate(ctx, database); err != nil {
		return err
	}
	start := time.Now()
	id, err := auth.CreateUser(ctx, database, *username, pw, auth.DefaultParams)
	if err != nil {
		return err
	}
	fmt.Printf("Користувача %q створено (id=%d). argon2id %+v: %v\n", *username, id, auth.DefaultParams, time.Since(start).Round(time.Millisecond))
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
