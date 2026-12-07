package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// cliUser is the audit actor of `capsa user …`: the command line holds no
// token of its own.
const cliUser = "cli:user"

// maxPasswordRead bounds what --password-stdin reads: a line longer than
// any password the service takes is refused by length, not by memory.
const maxPasswordRead = 4096

// loginKey is the field of a printed user that names it.
const loginKey = "login"

// userView is a user as the command line prints it: the login and its two
// dates. A hash has no field here, whatever the service answers.
type userView struct {
	Login      string     `json:"login"`
	CreatedAt  time.Time  `json:"created_at"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
}

func viewOf(login string, createdAt time.Time, disabledAt *time.Time) userView {
	return userView{Login: login, CreatedAt: createdAt, DisabledAt: disabledAt}
}

// newUserCmd is `capsa user add|list|passwd|disable|enable`: the logins of
// the console (journal 027). The first user is made here — no route does it
// — and a password never rides a flag: it is typed twice at a terminal, or
// read from the standard input.
func newUserCmd(c *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "user",
		Short: "The console's logins: add, list, passwd, disable, enable",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(newUserAddCmd(c), newUserListCmd(c), newUserPasswdCmd(c), newUserDisableCmd(c), newUserEnableCmd(c))
	return cmd
}

// newUserAddCmd is `capsa user add --login NAME`. The first user's answer
// carries one line on how to sign in.
func newUserAddCmd(c *cli) *cobra.Command {
	var login string
	var fromStdin bool
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Make a user of the console; the password is asked twice, or read with --password-stdin",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// The flag is parsed by now: a wrong invocation is answered
			// before any configuration is read.
			if login == "" {
				return usagef("user add needs --login")
			}
			return c.load(cmd.Name())
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			// The server is reached before the password is asked: nothing is
			// typed for a write that cannot land.
			before, err := svc.ListUsers(cmd.Context())
			if err != nil {
				return fmt.Errorf("user add: %w", err)
			}
			password, err := readPassword(fromStdin)
			if err != nil {
				return fmt.Errorf("user add: %w", err)
			}
			u, err := svc.AddUser(cmd.Context(), cliUser, login, password)
			if err != nil {
				return fmt.Errorf("user add: %w", err)
			}
			out := map[string]any{loginKey: u.Login, "created_at": u.CreatedAt}
			if len(before) == 0 {
				out["note"] = "the first user: the console is at " + consoleAddress(c.cfg.HTTPAddr) +
					" — sign in with this login; nobody without an account is shown it"
			}
			printJSON(out)
			return nil
		},
	}
	cmd.Flags().StringVarP(&login, "login", "l", "", "the login: 1 to 64 bytes of letters, digits, '.', '_', '@' and '-' (stored in lowercase)")
	cmd.Flags().BoolVarP(&fromStdin, "password-stdin", "p", false, "read the password from the first line of the standard input, not from a terminal")
	return cmd
}

// newUserListCmd is `capsa user list`. With no user it says, on stderr, how
// the first is made: the console is shown to nobody until then.
func newUserListCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the users of the console",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			users, err := svc.ListUsers(cmd.Context())
			if err != nil {
				return fmt.Errorf("user list: %w", err)
			}
			if len(users) == 0 {
				c.logger.Warn("no user yet: `capsa user add --login NAME` makes the first; the console is at " + consoleAddress(c.cfg.HTTPAddr))
			}
			out := make([]userView, 0, len(users))
			for i := range users {
				out = append(out, viewOf(users[i].Login, users[i].CreatedAt, users[i].DisabledAt))
			}
			printJSON(out)
			return nil
		},
	}
}

// newUserPasswdCmd is `capsa user passwd LOGIN`. The user's sessions live
// on (a default taken, P3e): `capsa user disable` is what ends them.
func newUserPasswdCmd(c *cli) *cobra.Command {
	var fromStdin bool
	cmd := &cobra.Command{
		Use:   "passwd LOGIN",
		Short: "Replace a user's password; its sessions live on",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			password, err := readPassword(fromStdin)
			if err != nil {
				return fmt.Errorf("user passwd: %w", err)
			}
			if err := svc.SetUserPassword(cmd.Context(), cliUser, args[0], password); err != nil {
				return fmt.Errorf("user passwd: %w", err)
			}
			printJSON(map[string]string{loginKey: typedLogin(args[0]), "password": "replaced"})
			return nil
		},
	}
	cmd.Flags().BoolVarP(&fromStdin, "password-stdin", "p", false, "read the password from the first line of the standard input, not from a terminal")
	return cmd
}

// newUserDisableCmd is `capsa user disable LOGIN`: the user cannot sign in
// from the call on, and its sessions are deleted in the same call.
func newUserDisableCmd(c *cli) *cobra.Command {
	return newUserSetCmd(c, true)
}

// newUserEnableCmd is `capsa user enable LOGIN`: the door back from
// `capsa user disable` — without it a user disabled by mistake would never
// sign in again (a default taken, P3e: the task lists four commands).
func newUserEnableCmd(c *cli) *cobra.Command {
	return newUserSetCmd(c, false)
}

func newUserSetCmd(c *cli, disabled bool) *cobra.Command {
	name, state := "enable", "enabled"
	short := "Let a disabled user sign in again"
	if disabled {
		name, state = "disable", "disabled"
		short = "Refuse a user from now on; its sessions are deleted in the same call"
	}
	return &cobra.Command{
		Use:   name + " LOGIN",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			n, err := svc.SetUserDisabled(cmd.Context(), cliUser, args[0], disabled)
			if err != nil {
				return fmt.Errorf("user %s: %w", name, err)
			}
			out := map[string]any{loginKey: typedLogin(args[0])}
			out[state] = true
			if disabled {
				out["sessions_deleted"] = n
			}
			printJSON(out)
			return nil
		},
	}
}

// typedLogin is the login as the service stores and prints it.
func typedLogin(login string) string { return strings.ToLower(strings.TrimSpace(login)) }

// readPassword reads a new password: from the standard input, the first
// line (a pipe, a secret file) — or from the terminal, twice and with no
// echo, and two entries that differ leave nothing to check. A standard
// input that is not a terminal is refused with the way out; the terminal's
// own reason rides along and names no secret.
func readPassword(fromStdin bool) (string, error) {
	if fromStdin {
		line, err := bufio.NewReader(io.LimitReader(os.Stdin, maxPasswordRead)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("read the password: %w", err)
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	fd := int(os.Stdin.Fd())
	notTerminal := func(err error) error {
		return fmt.Errorf("the password cannot be read from the terminal (%w): run the command in a terminal, or pass --password-stdin", err)
	}
	fmt.Fprint(os.Stderr, "password: ")
	first, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", notTerminal(err)
	}
	fmt.Fprint(os.Stderr, "again: ")
	again, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", notTerminal(err)
	}
	if !bytes.Equal(first, again) {
		return "", errors.New("the two passwords differ; nothing was written")
	}
	return string(first), nil
}

// consoleAddress is where a browser on this machine reaches the console,
// from CAPSA_HTTP_ADDR: a wildcard bound is read as 127.0.0.1 — the console
// answers a loopback peer alone (P3e).
func consoleAddress(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = addr, ""
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = loopbackHost
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	}
	return "http://" + host + "/admin/"
}
