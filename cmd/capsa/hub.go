package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/mcp"
)

const (
	hubCommand = "hub"
	// serversFileEnv names the hub's file: the capsa servers `capsa hub` carries a client's stdio to.
	serversFileEnv = "CAPSA_SERVERS_FILE"
	// maxResultBytesEnv bounds the answer of a call asked of several servers, as it bounds a
	// server's own.
	maxResultBytesEnv = "CAPSA_MCP_MAX_RESULT_BYTES"
)

// hubDoor is the door of `capsa hub` as the environment and the files leave it.
type hubDoor struct {
	// file is the servers file: the environment's when the environment named it, else the one the
	// load read. Empty when none is named anywhere.
	file string
	// environment: the process's environment named the file. Its servers are the command's and no
	// file overrides the tokens the environment has.
	environment bool
	// before is the process's environment as it stood before any file was read.
	before map[string]string
}

// throughHub reads the door for `capsa hub` as the bridge reads its own (throughDoor): the
// environment before any file, else the env file the load reads. A database an env file names is
// no second door — the home's, the one ENV_FILE names, a .env alike: a file is the servers' own
// configuration on this machine. When the process's environment named the file, that value stands
// whatever a file does: it is the configuration's, the command's database is emptied when the
// environment names none, and the configuration is checked again — the load's own error is
// dropped, as the bridge drops its load's. Afterwards hubDoor.file names the file to read.
func (c *cli) throughHub(load func() error) (hubDoor, error) {
	file := strings.TrimSpace(os.Getenv(serversFileEnv))
	database := strings.TrimSpace(os.Getenv(databaseEnv))
	d := hubDoor{environment: file != "", file: file, before: environOf(os.Environ())}
	err := load()
	if !d.environment {
		// The file as the load left it: the env file's, or the environment's when no file names one.
		d.file = strings.TrimSpace(os.Getenv(serversFileEnv))
		return d, err
	}
	if err != nil {
		// The load's own error is dropped: the environment's file stands. The hub needs nothing of
		// the configuration but the file, a logger for its diagnostics and the byte budget of an
		// answer asked of several servers.
		c.cfg = capsa.Config{ServersFile: file, MaxResultBytes: hubBudget(d.lookup(maxResultBytesEnv))}
		c.logger = c.cfg.NewLogger()
		return d, nil //nolint:nilerr // the environment's file stands: the load's error is dropped
	}
	if database == "" {
		c.cfg.DatabaseURL = "" // the command opens none
	}
	c.cfg.ServersFile = file
	if err := c.cfg.Validate(); err != nil {
		return d, fmt.Errorf("configuration: %w", err)
	}
	return d, nil
}

// lookup answers a variable as the hub reads its settings: the environment's value before any file
// was read, else the process's as the load left it.
func (d hubDoor) lookup(name string) string {
	if v, ok := d.before[name]; ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return strings.TrimSpace(os.Getenv(name))
}

// leastBudget is the least byte budget the configuration admits (CAPSA_MCP_MAX_RESULT_BYTES, as
// Validate refuses what is under it): a value under it here is the default's too.
const leastBudget = 1 << 10

// hubBudget is the byte budget as a variable names it when no configuration stands: a number the
// configuration would admit, else 0 — the hub's default — for a value the load would have refused.
func hubBudget(value string) int {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < leastBudget {
		return 0
	}
	return n
}

// environOf is an environment as a table.
func environOf(list []string) map[string]string {
	table := make(map[string]string, len(list))
	for _, kv := range list {
		k, v, _ := strings.Cut(kv, "=")
		table[k] = v
	}
	return table
}

// newHubCmd is `capsa hub`: the door of several capsa servers — the stdio binding of this process,
// carried to the /mcp of every server CAPSA_SERVERS_FILE names. A call to a tool names its server as
// `server`. The command opens no database and takes no CAPSA_SERVER_URL: `capsa mcp` is the bridge
// of one server.
func newHubCmd(c *cli) *cobra.Command {
	var plan hubDoor
	var check bool
	cmd := &cobra.Command{
		Use:   hubCommand,
		Short: "Carry stdio MCP to every capsa server CAPSA_SERVERS_FILE names (a call names its server)",
		Long: "capsa hub is the door of several capsa servers: it speaks MCP over stdin and\n" +
			"stdout (newline-delimited JSON-RPC), carried to the /mcp of every server the JSON file\n" +
			"CAPSA_SERVERS_FILE names — {\"servers\": [{\"name\": \"work\", \"url\": \"https://capsa.example.com\",\n" +
			"\"token_env\": \"CAPSA_TOKEN_WORK\"}]} — each as the token of the variable it names: a token is\n" +
			"never in the file; mint one where each server runs with `capsa token create --name agent\n" +
			"--scopes read,write`. A call to a tool carries `server`, the name of one server of the file,\n" +
			"and reaches that server alone; its answer is written as the server sent it. tools/list is the\n" +
			"union of the servers' catalogs. The file is read from the process's environment first, else\n" +
			"from an env file, with the tokens beside it. The command opens no database. Only the\n" +
			"protocol reaches stdout; diagnostics go to stderr. It ends when the client closes the stream.\n" +
			"CAPSA_SESSION, CAPSA_HARNESS and CAPSA_MACHINE of the environment go along, as the headers\n" +
			"of who is working.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runHub(c, plan, check)
		},
		// The door is read as `capsa mcp` reads it: the environment before any file, and the answers
		// that need no file — nothing named, or a second door named — before the load's own error.
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			var err error
			plan, err = c.throughHub(func() error { return c.load() })
			if plan.file == "" {
				return usagef("%s is required: capsa hub is the door of several servers — a JSON file of {name, url, token_env} under its one key servers, read from the process's environment or an env file; `capsa mcp` is the bridge of one server (%s, %s)", serversFileEnv, serverEnv, tokenEnv)
			}
			// The environment's server stands whatever a file does, as the bridge reads its own door;
			// a file's beside the environment's servers file is one door too many alike.
			if strings.TrimSpace(plan.before[serverEnv]) != "" || os.Getenv(serverEnv) != "" {
				return usagef("%s and %s are both set: one door at a time — capsa mcp is the bridge of the one server, capsa hub the door of the file's; unset the one this machine does not use", serverEnv, serversFileEnv)
			}
			if strings.TrimSpace(plan.before[databaseEnv]) != "" {
				return usagef("%s and %s are both set: one door at a time — capsa hub opens no database, the servers hold it; unset the one this machine does not use", databaseEnv, serversFileEnv)
			}
			c.cfg.DatabaseURL = "" // the command opens none: a file's database is no second door
			return err
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "ask each server whether it is there and its token is active — one JSON object a server on stdout — and read no stdin; exit 1 when one did not answer or refused its token")
	return cmd
}

// runHub reads the file and carries the stdio binding to its servers; with --check it probes them
// and prints one line a server.
func runHub(c *cli, plan hubDoor, check bool) error {
	servers, err := mcp.ReadHubServers(plan.file, plan.lookup)
	if err != nil {
		return usagef("%s", err) // every defect of the file is a usage error naming the server and its field
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The setting bounds the one list of a search asked of several servers, as a server's own
	// bounds its answer; 0 there is the default.
	opts := mcp.HubOptions{Servers: servers, Logger: c.logger, Version: buildVersion(), MaxResultBytes: c.cfg.MaxResultBytes}
	if !check {
		if err := mcp.Hub(ctx, os.Stdin, os.Stdout, opts); err != nil {
			return fmt.Errorf("hub: %w", err)
		}
		return nil
	}
	rows, err := mcp.Check(ctx, opts)
	if err != nil {
		return fmt.Errorf("hub: %w", err)
	}
	enc := json.NewEncoder(os.Stdout)
	// A server that refused its token counts against the run as one that did not answer: every
	// call to it would fail.
	var away, cross []string
	for _, row := range rows {
		_ = enc.Encode(row)
		switch {
		case !row.Reached:
			away = append(away, row.Name)
		case row.Token == "refused":
			cross = append(cross, row.Name)
		}
	}
	if len(away) > 0 || len(cross) > 0 {
		return fmt.Errorf("%s: %s", serversFileEnv, strings.Join(checkFailures(away, cross), "; "))
	}
	return nil
}

// checkFailures words the servers --check counts against the run, each group by its word: those
// that did not answer and those that refused their token.
func checkFailures(away, cross []string) []string {
	var parts []string
	if len(away) > 0 {
		parts = append(parts, "server "+strings.Join(quotedNames(away), ", ")+" did not answer")
	}
	if len(cross) > 0 {
		parts = append(parts, "server "+strings.Join(quotedNames(cross), ", ")+" refused its token")
	}
	return parts
}

// quotedNames is a list of names as an error quotes them.
func quotedNames(names []string) []string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = fmt.Sprintf("%q", name)
	}
	return out
}
