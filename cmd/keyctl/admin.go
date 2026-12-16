package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aminshahid573/url-shortener/internal/admin"
)

func adminCommand(ctx context.Context, store admin.Store, args []string, in io.Reader, out *bytes.Buffer) error {
	if len(args) == 0 {
		return fmt.Errorf("%w: admin needs a subcommand", errUsage)
	}
	svc, err := admin.NewService(store)
	if err != nil {
		return err
	}

	cmd, rest := args[0], args[1:]
	usernameFlag := func() (string, error) {
		fs := flag.NewFlagSet("admin "+cmd, flag.ContinueOnError)
		username := fs.String("username", "", "admin username")
		if err := fs.Parse(rest); err != nil {
			return "", err
		}
		if *username == "" {
			return "", fmt.Errorf("admin %s: -username is required", cmd)
		}
		return *username, nil
	}

	switch cmd {
	case "create":
		username, err := usernameFlag()
		if err != nil {
			return err
		}
		password, err := readPassword(in)
		if err != nil {
			return err
		}
		u, err := svc.CreateUser(ctx, username, password)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "created admin %q\n", u.Username)
		return nil

	case "passwd":
		username, err := usernameFlag()
		if err != nil {
			return err
		}
		password, err := readPassword(in)
		if err != nil {
			return err
		}
		if err := svc.SetPassword(ctx, username, password); err != nil {
			return err
		}
		fmt.Fprintf(out, "password changed for %q; existing sessions were signed out\n", username)
		return nil

	case "list":
		users, err := svc.ListUsers(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%-32s  %-10s  %s\n", "USERNAME", "CREATED", "LAST LOGIN")
		for _, u := range users {
			last := "never"
			if !u.LastLoginAt.IsZero() {
				last = u.LastLoginAt.Format(time.DateTime)
			}
			fmt.Fprintf(out, "%-32s  %-10s  %s\n", u.Username, u.CreatedAt.Format(time.DateOnly), last)
		}
		return nil

	case "delete":
		username, err := usernameFlag()
		if err != nil {
			return err
		}
		if err := svc.DeleteUser(ctx, username); err != nil {
			return err
		}
		fmt.Fprintf(out, "deleted admin %q\n", username)
		return nil

	default:
		return fmt.Errorf("%w: admin %q", errUsage, cmd)
	}
}

// readPassword reads the first line of stdin. Passing passwords as flags
// would leave them in shell history and the process list.
func readPassword(in io.Reader) (string, error) {
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" {
		return "", errors.New("no password on standard input")
	}
	return pw, admin.ValidatePassword(pw)
}
