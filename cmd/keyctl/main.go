// Command keyctl manages API keys and admin panel accounts for the
// url-shortener service.
//
//	keyctl create -name <name>
//	keyctl list
//	keyctl revoke -id <id>
//	keyctl admin create -username <name>   (password read from stdin)
//	keyctl admin passwd -username <name>   (password read from stdin)
//	keyctl admin list
//	keyctl admin delete -username <name>
//
// It reads DATABASE_URL from the environment.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/aminshahid573/url-shortener/internal/auth"
	"github.com/aminshahid573/url-shortener/internal/storage/postgres"
)

const usage = `usage: keyctl <command> [flags]

commands:
  create -name <name>             create an API key and print it once
  list                            list API keys
  revoke -id <id>                 revoke an API key

  admin create -username <name>   create an admin panel account
  admin passwd -username <name>   change an admin's password
  admin list                      list admin accounts
  admin delete -username <name>   delete an admin account

Passwords are read from standard input, for example:
  read -rs PW && printf '%s' "$PW" | keyctl admin create -username shahid
`

var errUsage = errors.New("missing or unknown command")

func main() {
	err := run(os.Args[1:], os.Stdin, os.Stdout)
	switch {
	case errors.Is(err, errUsage):
		fmt.Fprintf(os.Stderr, "keyctl: %v\n\n%s", err, usage)
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, "keyctl:", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}

	var buf bytes.Buffer
	if err := execute(args, in, &buf); err != nil {
		return err
	}
	_, err := out.Write(buf.Bytes())
	return err
}

func execute(args []string, in io.Reader, out *bytes.Buffer) error {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return errors.New("DATABASE_URL is not set")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	pool, err := postgres.Connect(ctx, postgres.PoolConfig{URL: dbURL, MaxConns: 2})
	if err != nil {
		return err
	}
	defer pool.Close()

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := postgres.Migrate(ctx, pool, quiet); err != nil {
		return err
	}
	keys := auth.NewService(postgres.NewKeyStore(pool))

	cmd, rest := args[0], args[1:]
	switch cmd {
	case "admin":
		return adminCommand(ctx, postgres.NewAdminStore(pool), rest, in, out)

	case "create":
		fs := flag.NewFlagSet("create", flag.ContinueOnError)
		name := fs.String("name", "", "what the key is for")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		token, key, err := keys.Issue(ctx, *name)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "id:   %s\nname: %s\nkey:  %s\n\nStore the key now, it cannot be shown again.\n", key.ID, key.Name, token)
		return nil

	case "list":
		list, err := keys.List(ctx)
		if err != nil {
			return err
		}
		nameWidth := len("NAME")
		for _, k := range list {
			nameWidth = max(nameWidth, len(k.Name))
		}
		fmt.Fprintf(out, "%-8s  %-*s  %-10s  %s\n", "ID", nameWidth, "NAME", "CREATED", "STATUS")
		for _, k := range list {
			status := "active"
			if k.Revoked() {
				status = "revoked " + k.RevokedAt.Format(time.DateOnly)
			}
			fmt.Fprintf(out, "%-8s  %-*s  %-10s  %s\n", k.ID, nameWidth, k.Name, k.CreatedAt.Format(time.DateOnly), status)
		}
		return nil

	case "revoke":
		fs := flag.NewFlagSet("revoke", flag.ContinueOnError)
		id := fs.String("id", "", "key id")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" {
			return errors.New("revoke: -id is required")
		}
		if err := keys.Revoke(ctx, *id); err != nil {
			return err
		}
		fmt.Fprintf(out, "revoked %s\n", *id)
		return nil

	default:
		return fmt.Errorf("%w: %q", errUsage, cmd)
	}
}
