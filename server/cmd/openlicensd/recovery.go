package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/alvarorg14/openlicensd/server/internal/auth"
	"github.com/alvarorg14/openlicensd/server/internal/config"
	"github.com/alvarorg14/openlicensd/server/internal/store"
)

func runRecovery(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("admin recover", flag.ContinueOnError)
	flags.SetOutput(output)
	email := flags.String("email", "", "email for a new recovery administrator")
	name := flags.String("name", "Recovery Administrator", "display name")
	stdin := flags.Bool("password-stdin", false, "read the password from standard input")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !*stdin || *email == "" {
		return fmt.Errorf("usage: openlicensd admin recover --email ADDRESS --password-stdin [--name NAME]; supply the password through a protected pipe")
	}
	secret, err := io.ReadAll(io.LimitReader(input, 1026))
	if err != nil {
		return fmt.Errorf("read recovery password: %w", err)
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(secret), "\n"), "\r")
	if strings.ContainsAny(password, "\r\n") || len(password) < 8 || len(password) > 72 {
		return fmt.Errorf("recovery password must be a single line of 8 to 72 bytes")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("hash recovery password: %w", err)
	}
	database, err := config.LoadDatabase()
	if err != nil {
		return err
	}
	st, err := store.NewWithPool(ctx, database.ConnectionString(), store.PoolConfig{MaxConns: database.MaxConns, MinConns: database.MinConns, MaxConnIdleMinutes: database.MaxConnIdleMinutes, StatementTimeoutSeconds: database.StatementTimeoutSeconds})
	if err != nil {
		return fmt.Errorf("connect recovery database: %w", err)
	}
	defer st.Close()
	user, err := st.RecoverAdmin(ctx, *email, *name, hash)
	if err != nil {
		return fmt.Errorf("create recovery administrator (existing accounts are never modified): %w", err)
	}
	_, err = fmt.Fprintf(output, "Created recovery administrator %s. Enable local login if necessary, sign in, and remove this account after recovery.\n", user.ID)
	return err
}

func recoveryMain(args []string) int {
	if len(args) < 2 || args[0] != "admin" || args[1] != "recover" {
		fmt.Fprintln(os.Stderr, "usage: openlicensd admin recover --email ADDRESS --password-stdin [--name NAME]")
		return 2
	}
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice != 0 {
		fmt.Fprintln(os.Stderr, "supply the recovery password through a protected pipe, not an interactive terminal")
		return 2
	}
	if err := runRecovery(context.Background(), args[2:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
