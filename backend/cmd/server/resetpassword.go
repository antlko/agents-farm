package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"agent-farm/internal/api/dto"
	"agent-farm/internal/auth"
	"agent-farm/internal/db"
	"agent-farm/internal/store"

	"golang.org/x/term"
)

// resetPassword implements `server reset-password <email>`: it asks for a new
// password (hidden when typed in a terminal, one line when piped), stores it
// and ends every session of that account.
func resetPassword(ctx context.Context, args []string) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: server reset-password EMAIL\nIn Docker: docker compose exec server /server reset-password you@example.com")
	}
	email := strings.ToLower(strings.TrimSpace(args[0]))
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is not set. Run this inside the server container: docker compose exec server /server reset-password " + email)
	}
	pool, err := db.Open(ctx, dsn, 10*time.Second)
	if err != nil {
		return err
	}
	defer pool.Close()
	st := store.New(pool)
	u, err := st.Q().UserByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("there is no account with the email %s", email)
	}
	if err != nil {
		return err
	}
	pw, err := readNewPassword()
	if err != nil {
		return err
	}
	if len([]rune(pw)) < dto.MinPasswordLen {
		return fmt.Errorf("the password must have at least %d characters", dto.MinPasswordLen)
	}
	err = st.Tx(ctx, func(q store.Q) error {
		if err := q.SetPassword(ctx, u.ID, auth.HashPassword(pw)); err != nil {
			return err
		}
		return q.DeleteUserSessions(ctx, u.ID)
	})
	if err != nil {
		return err
	}
	fmt.Printf("Password changed for %s. All sessions were ended; sign in again.\n", u.Email)
	return nil
}

func readNewPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", errors.New("no password was given on standard input")
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fmt.Fprint(os.Stderr, "New password (at least 10 characters): ")
	a, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Repeat it: ")
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("the two passwords differ. Nothing was changed")
	}
	return string(a), nil
}
