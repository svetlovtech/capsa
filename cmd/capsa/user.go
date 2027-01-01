package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// cliUser is the audit actor: the command line holds no token of its own.
const cliUser = "cli:user"

// groupsNamed is what a grant's groups look like as a command gives them: `slug`, `slug:level` or
// `slug:level:groups`, the groups apart by commas.
const groupsNamed = 2 // the third field of a grant, after the slug and the level

// groupOrBase ends the refusal of a name that is no group's: a bare field after a grant naming its groups is
// read as one of its groups, so a base there is named with its level.
const groupOrBase = " — a base that follows a grant with its groups is written slug:level"

// maxPasswordRead bounds --password-stdin: a long line is refused by length, not by memory.
const maxPasswordRead = 4096

const loginKey = "login"

// userView is a printed user: a hash has no field here, whatever the service answers. A user's role is
// printed, and the bases they are given, each as `slug:level`, or `slug:level:groups` where the grant names
// some — empty under an admin that holds none.
type userView struct {
	Login      string     `json:"login"`
	Role       string     `json:"role"`
	Bundles    []string   `json:"bundles"`
	CreatedAt  time.Time  `json:"created_at"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
}

func viewOf(u *store.User) userView {
	v := userView{Login: u.Login, Role: u.Role, Bundles: []string{}, CreatedAt: u.CreatedAt, DisabledAt: u.DisabledAt}
	for _, g := range u.Bundles {
		v.Bundles = append(v.Bundles, service.Grant{Slug: g.Slug, Level: g.Level, Groups: g.Groups}.String())
	}
	return v
}

// grantList is a list of grants as a flag or a positional gives it, read as the listing prints it: apart by
// commas, trimmed, the empty ones left out — and the groups of a grant are apart by commas too, so a field
// with no colon that follows a grant naming its groups is one more group of that grant. A base that comes
// after such a grant is written `slug:level`. Never nil: an empty list prints as [], not null.
func grantList(list string) []string {
	out := []string{}
	for item := range strings.SplitSeq(list, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		if last := len(out) - 1; last >= 0 && !strings.Contains(item, ":") && namesGroups(out[last]) {
			out[last] += "," + item
			continue
		}
		out = append(out, item)
	}
	return out
}

// namesGroups says whether a grant, as a command gives it, carries its third field — the groups.
func namesGroups(grant string) bool {
	return len(strings.Split(grant, ":")) > groupsNamed
}

// newUserCmd is `capsa user`: the console's logins. The first user is made
// here, no route does it, and a password never rides a flag: it is typed twice
// at a terminal or read from the standard input. A user has a role — admin of
// the whole installation, or user of the bases they are given, each at a level.
func newUserCmd(c *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "user",
		Short: "The console's logins: add, list, passwd, role, bundles, disable, enable",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(newUserAddCmd(c), newUserListCmd(c), newUserPasswdCmd(c), newUserRoleCmd(c), newUserBundlesCmd(c),
		newUserDisableCmd(c), newUserEnableCmd(c))
	return cmd
}

func newUserAddCmd(c *cli) *cobra.Command {
	var login, role, bundles string
	var fromStdin bool
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Make a user of the console; the password is asked twice, or read with --password-stdin",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			// A wrong invocation is answered before any configuration is read.
			if login == "" {
				return usagef("user add needs --login")
			}
			if !service.ValidRole(role) {
				return usagef("user add takes --role admin or user, not %q", role)
			}
			if name, bad := refusedGroup(bundles); bad {
				return usagef("user add --bundles takes a tool group memory, tasks, lint, core or literal, not %q"+groupOrBase, name)
			}
			return c.load()
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			// The server is reached before the password is asked: nothing is typed for
			// a write that cannot land.
			before, err := svc.Console().ListUsers(cmd.Context())
			if err != nil {
				return fmt.Errorf("user add: %w", err)
			}
			password, err := readPassword(fromStdin)
			if err != nil {
				return fmt.Errorf("user add: %w", err)
			}
			grants := grantList(bundles)
			u, err := svc.Console().AddUserAs(cmd.Context(), cliUser, login, password, role, grants)
			if err != nil {
				return fmt.Errorf("user add: %w", err)
			}
			out := map[string]any{loginKey: u.Login, "role": u.Role, "bundles": grants, "created_at": u.CreatedAt}
			if len(u.Bundles) > 0 {
				out["bundles"] = viewOf(u).Bundles // as stored: in slug order
			}
			if len(before) == 0 {
				out["note"] = "the first user: the console is at " + consoleAddress(c.cfg.HTTPAddr) +
					" — sign in with this login; nobody without an account is shown it"
			}
			printJSON(out)
			return nil
		},
	}
	cmd.Flags().StringVarP(&login, "login", "l", "", "the login: 1 to 64 bytes of letters, digits, '.', '_', '@' and '-' (stored in lowercase)")
	cmd.Flags().StringVarP(&role, "role", "r", service.RoleAdmin, "admin: the whole installation (the default); user: the bundles they are given, and no route of the whole installation")
	cmd.Flags().StringVarP(&bundles, "bundles", "b", "", "the bases a user is given, apart by commas: a slug, or slug:level (read, write or owner — a bare slug is at write), and slug:level:groups where the groups — memory, tasks, lint, core, literal, apart by commas — are the tools they may use there (a bare slug or slug:level: every group; a base after a grant with its groups is written slug:level); a user needs at least one, an admin may hold them for later")
	cmd.Flags().BoolVarP(&fromStdin, "password-stdin", "p", false, "read the password from the first line of the standard input, not from a terminal")
	return cmd
}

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
			users, err := svc.Console().ListUsers(cmd.Context())
			if err != nil {
				return fmt.Errorf("user list: %w", err)
			}
			if len(users) == 0 {
				c.logger.Warn("no user yet: `capsa user add --login NAME` makes the first; the console is at " + consoleAddress(c.cfg.HTTPAddr))
			}
			out := make([]userView, 0, len(users))
			for i := range users {
				out = append(out, viewOf(&users[i]))
			}
			printJSON(out)
			return nil
		},
	}
}

// newUserPasswdCmd is `capsa user passwd LOGIN`. The user's sessions are ended with the password: one
// changed for fear of a leak closes what the old one opened. --keep-sessions keeps them, for a rotation
// by a script.
func newUserPasswdCmd(c *cli) *cobra.Command {
	var fromStdin, keepSessions bool
	cmd := &cobra.Command{
		Use:   "passwd LOGIN",
		Short: "Replace a user's password and end its sessions; --keep-sessions keeps them",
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
			n, err := svc.Console().SetUserPassword(cmd.Context(), cliUser, args[0], password, keepSessions)
			if err != nil {
				return fmt.Errorf("user passwd: %w", err)
			}
			printJSON(map[string]any{loginKey: typedLogin(args[0]), "password": "replaced", "sessions_ended": n})
			return nil
		},
	}
	cmd.Flags().BoolVarP(&fromStdin, "password-stdin", "p", false, "read the password from the first line of the standard input, not from a terminal")
	cmd.Flags().BoolVarP(&keepSessions, "keep-sessions", "k", false, "keep the user's sessions: they are ended with the password otherwise")
	return cmd
}

// newUserRoleCmd is `capsa user role LOGIN admin|user`: the last admin who can sign in is never demoted, and a
// user is made only where a bundle is given — both refused before anything is written.
func newUserRoleCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:       "role LOGIN admin|user",
		Short:     "Set a user's role: admin sees the whole installation, user works in the bundles they are given",
		ValidArgs: []string{service.RoleAdmin, service.RoleUser},
		Args:      cobra.MatchAll(cobra.ExactArgs(2), roleArg),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			if err := svc.Console().SetUserRole(cmd.Context(), cliUser, args[0], args[1]); err != nil {
				return fmt.Errorf("user role: %w", err)
			}
			printJSON(map[string]string{loginKey: typedLogin(args[0]), "role": args[1]})
			return nil
		},
	}
}

// roleArg refuses a second positional that is not one of the two roles, as a usage error. OnlyValidArgs is not
// it: that judges every positional, the login beside the role.
func roleArg(_ *cobra.Command, args []string) error {
	if !service.ValidRole(args[1]) {
		return usagef("user role takes admin or user, not %q", args[1])
	}
	return nil
}

// newUserBundlesCmd is `capsa user bundles LOGIN [a:level:groups,b]`: with a list, it replaces the bases a
// user is given — each a slug, `slug:level` or `slug:level:groups`; a bare slug is at write — and a live
// session of theirs sees it at its next request. The same list with the same levels and groups writes no row;
// a user keeps at least one base, and an empty list clears an admin's. Without a list, the bases are listed,
// each as a command writes it.
func newUserBundlesCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "bundles LOGIN [a:level:groups,b]",
		Short: "Set the bases a user is given, each at a level — read, write (a bare slug) or owner — and with the tool groups they may use there; without a list, list them",
		Args:  cobra.MatchAll(cobra.RangeArgs(1, 2), grantsArg),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			if len(args) == 2 {
				if err := svc.Console().SetUserBundles(cmd.Context(), cliUser, args[0], grantList(args[1])); err != nil {
					return fmt.Errorf("user bundles: %w", err)
				}
			}
			grants, err := svc.Console().UserGrants(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("user bundles: %w", err)
			}
			printJSON(map[string]any{loginKey: typedLogin(args[0]), "bundles": grantNames(grants)})
			return nil
		},
	}
}

// grantsArg refuses a second positional whose level is outside the three or whose tool group is outside the
// five, as a usage error, before any configuration is read — as roleArg does for a role.
func grantsArg(_ *cobra.Command, args []string) error {
	if len(args) < 2 {
		return nil // the list is absent: nothing to judge
	}
	for _, item := range grantList(args[1]) {
		if slug, rest, _ := strings.Cut(item, ":"); rest != "" {
			if level, _, _ := strings.Cut(rest, ":"); !service.ValidLevel(level) { // the groups follow the level
				return usagef("user bundles takes a level read, write or owner, not %q", slug+":"+level)
			}
		}
	}
	if name, bad := refusedGroup(args[1]); bad {
		return usagef("user bundles takes a tool group memory, tasks, lint, core or literal, not %q"+groupOrBase, name)
	}
	return nil
}

// refusedGroup is the first tool group of a list of grants that is no group's name, and whether there is one:
// the groups are the third field of a grant, apart by commas. A base written bare after a grant naming its
// groups is read as one more group, so it is refused here by its slug — the way out is in the message.
func refusedGroup(list string) (string, bool) {
	names := service.TokenGroups() // the registry's: a registered plugin's group is grantable as the built-ins'
	for _, item := range grantList(list) {
		if !namesGroups(item) {
			continue
		}
		// The groups are the whole third field, as the service reads them (parseGrants): a name with a
		// colon in it is no group's — the registry refuses one — and is refused here by its whole name.
		_, rest, _ := strings.Cut(item, ":")
		_, named, _ := strings.Cut(rest, ":")
		for name := range strings.SplitSeq(named, ",") {
			if name = strings.TrimSpace(name); name != "" && !slices.Contains(names, name) {
				return name, true
			}
		}
	}
	return "", false
}

// grantNames is a list of grants as a command prints it: each `slug:level` or `slug:level:groups`, never null.
func grantNames(grants []service.Grant) []string {
	out := make([]string, 0, len(grants))
	for _, g := range grants {
		out = append(out, g.String())
	}
	return out
}

// newUserDisableCmd is `capsa user disable`: the door of the last admin who can sign in is never closed —
// refused before anything is written.
func newUserDisableCmd(c *cli) *cobra.Command {
	return newUserSetCmd(c, true)
}

// newUserEnableCmd is `capsa user enable`.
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
			n, err := svc.Console().SetUserDisabled(cmd.Context(), cliUser, args[0], disabled)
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

// readPassword reads a new password from the standard input or, twice and with
// no echo, from a terminal. A reason that rides along names no secret.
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

// consoleAddress is where a browser on this machine reaches the console: a
// wildcard bind is read as the loopback, which alone the console answers.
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
