package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The keys of a client configuration that read the same in every client.
const (
	typeKey    = "type"
	urlKey     = "url"
	headersKey = "headers"
	commandKey = "command"
	argsKey    = "args"
	envKey     = "env"
)

// newTokenCmd is `capsa token create|list|revoke`.
func newTokenCmd(c *cli) *cobra.Command {
	var tokenName, tokenScopes, tokenBundles, tokenTools, tokenExpires, tokenFor, tokenWebhook string
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Create, list and revoke bearer tokens",
		Args:  cobra.NoArgs,
	}
	var clientName, transport, mcpURL, hubName string
	var apply bool
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a token; the secret is shown once",
		Long: "With --client the answer also carries client_config: the entry that connects that client\n" +
			"with this token — over HTTP (--transport http, the default: --url, or\n" +
			"http://<host>:<port>/mcp from CAPSA_HTTP_ADDR), or as a process (--transport stdio:\n" +
			"`capsa mcp`, the bridge to this machine's server at its address from CAPSA_HTTP_ADDR, carrying\n" +
			"no secret of the configuration and naming no env file). With --apply the client's own command\n" +
			"adds the entry: the answer says what ran and how it ended.\n" +
			"With --hub NAME the answer carries hub instead: this server's line for the hub's file\n" +
			"(docs/hub.md) — the name, the address from --url or CAPSA_HTTP_ADDR without /mcp's path, and\n" +
			"the variable the token is set to before the line is pasted under servers.",
		Args: cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return c.tokenCreatePreRun(cmd, &clientName, &transport, mcpURL, tokenTools, tokenExpires, apply)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			var entry *clientEntry
			if clientName != "" {
				// A token is not minted for an entry that cannot be printed.
				e, err := planClientEntry(clientName, transport, mcpURL, c)
				if err != nil {
					return fmt.Errorf("token create: %w", err)
				}
				entry = e
			}
			var line *mcp.HubLine
			if cmd.Flags().Changed(hubFlag) {
				// Nor for a line the hub's file would refuse — a name supplied and empty among them.
				l, err := planHubLine(hubName, mcpURL, c)
				if err != nil {
					return fmt.Errorf("token create: %w", err)
				}
				line = l
			}
			svc, err := c.service()
			if err != nil {
				return err
			}
			var expiresAt *time.Time
			if life, err := tokenLife(tokenExpires); err != nil {
				return err
			} else if life > 0 {
				at := time.Now().Add(life).UTC()
				expiresAt = &at
			}
			plaintext, tok, err := svc.Tokens().MintToken(cmd.Context(), nil, "cli", &service.MintRequest{
				For: tokenFor, Name: tokenName, Scopes: splitCommas(tokenScopes), Bundles: splitCommas(tokenBundles), Tools: splitCommas(tokenTools), ExpiresAt: expiresAt,
				Webhook: tokenWebhook,
			})
			if err != nil {
				return fmt.Errorf("token create: %w", err)
			}
			// Whatever --apply ends in, the entry is printed, to be added by hand.
			var ap *applied
			var note string
			var applyErr error
			if apply {
				// The interrupt guard stands until this return, so the document is printed inside it.
				ctx, stop := applyContext(cmd.Context())
				defer stop()
				ap, note, applyErr = applyEntry(ctx, entry, plaintext)
			}
			printTokenCreated(entry, plaintext, tok, ap, note, apply, line)
			if applyErr != nil {
				return fmt.Errorf("token create: %w", applyErr)
			}
			return nil
		},
	}
	create.Flags().StringVarP(&tokenName, "name", "n", "", "token name (shown in logs)")
	create.Flags().StringVarP(&tokenScopes, "scopes", "s", "read", "comma-separated scopes: read,write,admin")
	create.Flags().StringVarP(&tokenBundles, "bundles", "b", "", "comma-separated bundle slugs the token may touch (empty = all)")
	create.Flags().StringVarP(&tokenTools, "tools", "g", "", "comma-separated tool groups of the token's own: "+strings.Join(service.TokenGroups(), ", ")+
		" (core is the tools every agent needs; empty = the server's CAPSA_TOOLS)")
	create.Flags().StringVarP(&tokenExpires, "expires", "e", "", "how long the token lives: a number and one of the clock's units — 30d, 12h, 90m (empty: until it is revoked)")
	create.Flags().StringVarP(&tokenFor, "for", "f", "", "make the token for this account, by its login: within what it holds, never admin, never for another administrator (empty: the installation's token)")
	create.Flags().StringVarP(&tokenWebhook, "webhook", "w", "", "the https address of a webhook: a change the token may read is posted to it, signed, identifiers alone — a public host, 443 or no port (SECURITY.md); its secret is shown once")
	create.Flags().StringVarP(&clientName, "client", "c", "", "also print the client's configuration for this token: "+strings.Join(clientNames(), ", "))
	create.Flags().StringVarP(&transport, "transport", "t", "", "http (the server at a URL) or stdio (the capsa mcp process); with --client")
	create.Flags().StringVarP(&mcpURL, "url", "u", "", "where a remote client reaches /mcp (default: from CAPSA_HTTP_ADDR); with --transport http, or with --hub: the server's address")
	create.Flags().StringVar(&hubName, "hub", "", "also print this server's line for the hub's file, under this name: its address and the variable to set the token to (docs/hub.md)")
	create.Flags().BoolVarP(&apply, "apply", "a", false, "run the client's own command to add the entry (with --client: "+strings.Join(appliedNames(), ", ")+")")

	var revokeName string
	revoke := &cobra.Command{
		Use:   "revoke",
		Short: "Revoke a token by name",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			if err := svc.Tokens().RevokeTokenByName(cmd.Context(), "cli", revokeName); err != nil {
				return fmt.Errorf("token revoke: %w", err)
			}
			printJSON(map[string]string{"revoked": revokeName})
			return nil
		},
	}
	revoke.Flags().StringVarP(&revokeName, "name", "n", "", "token name")

	list := &cobra.Command{
		Use:   "list",
		Short: "List the tokens, the revoked ones included",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			tokens, err := svc.Tokens().ListTokens(cmd.Context())
			if err != nil {
				return fmt.Errorf("token list: %w", err)
			}
			printJSON(tokenLines(tokens))
			return nil
		},
	}
	cmd.AddCommand(create, revoke, list)
	return cmd
}

// tokenLine is a token of `capsa token list`: a name, live or revoked, no part of its secret.
type tokenLine struct {
	Name       string     `json:"name"`
	ID         string     `json:"id"`
	Scopes     []string   `json:"scopes"`
	Bundles    any        `json:"bundles"` // the bundle ids, or "all"
	ToolGroups []string   `json:"tool_groups,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	// UserID and UserLogin name the account a token is made for; both are absent on the installation's.
	UserID    string `json:"user_id,omitempty"`
	UserLogin string `json:"user_login,omitempty"`
	// Webhook is the token's webhook — the host of its address alone and the delivery's state; absent on a token
	// that names none, and never the secret.
	Webhook *store.TokenWebhook `json:"webhook,omitempty"`
}

// allBundles is what an unrestricted token's `bundles` says in the listing.
const allBundles = "all"

func tokenLines(tokens []store.Token) []tokenLine {
	out := make([]tokenLine, len(tokens))
	for i := range tokens {
		t := &tokens[i]
		line := tokenLine{
			Name: t.DisplayName(), ID: t.ID, Scopes: t.Scopes, Bundles: t.BundleIDs, ToolGroups: t.ToolGroups,
			CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, RevokedAt: t.RevokedAt, ExpiresAt: t.ExpiresAt,
			UserID: t.UserID, UserLogin: t.UserLogin, Webhook: t.Webhook,
		}
		if t.AllBundles {
			line.Bundles = allBundles
		}
		out[i] = line
	}
	return out
}

// hubFlag is the flag that asks for a server's line for the hub's file. It is read by its presence:
// a name supplied and empty is the file's refusal, never an ordinary token.
const hubFlag = "hub"

// tokenCreatePreRun answers a mistake in the flags before any configuration is read. The two documents
// are asked apart: a client's entry (--client) and a server's line for the hub's file (--hub), whose
// --url is the server's address. --hub is asked by its presence: an empty name is no way to ask for an
// ordinary token.
func (c *cli) tokenCreatePreRun(cmd *cobra.Command, clientName, transport *string, mcpURL, tokenTools, tokenExpires string, apply bool) error {
	if !cmd.Flags().Changed(hubFlag) {
		if err := checkClientFlags(clientName, transport, mcpURL); err != nil {
			return err
		}
	} else if err := checkHubFlags(*clientName, *transport, mcpURL); err != nil {
		return err
	}
	if err := checkApplyFlag(apply, *clientName); err != nil {
		return err
	}
	if err := checkToolGroups(tokenTools); err != nil {
		return err
	}
	if _, err := tokenLife(tokenExpires); err != nil {
		return usagef("%v", err)
	}
	return c.load()
}

// printTokenCreated prints a minted token, its secret shown once, as one document. A client's entry
// (entry) and a server's line for the hub's file (line) are each printed beside the token when asked.
func printTokenCreated(entry *clientEntry, plaintext string, tok *store.Token, ap *applied, note string, apply bool, line *mcp.HubLine) {
	notes := nonEmpty("shown once; store it now", note)
	if line != nil {
		notes = append(notes, hubNote(*line)) // the variable the token goes into: the token itself stands in the document once
	}
	out := map[string]any{"token": plaintext, "note": strings.Join(notes, "; "),
		"id": tok.ID, "name": tok.Name, "scopes": tok.Scopes, "bundles": tok.BundleIDs}
	if tok.ToolGroups != nil {
		out["tools"] = tok.ToolGroups // absent: the token has the installation's groups
	}
	if tok.ExpiresAt != nil {
		out["expires_at"] = tok.ExpiresAt // absent: the token lives until it is revoked
	}
	if tok.WebhookSecret != "" {
		out["webhook"], out["webhook_secret"] = tok.Webhook, tok.WebhookSecret // the secret beside the value, the once
	}
	if tok.UserID != "" {
		out["user_id"], out["user_login"] = tok.UserID, tok.UserLogin // absent: the installation's token
	}
	if entry != nil {
		out["client_config"] = entry.forToken(plaintext)
	}
	if line != nil {
		out["hub"] = line
	}
	if apply {
		out["applied"] = ap // a nil *applied prints as null
	}
	printJSON(out)
}

// client is one MCP client `--client` prints a configuration for. A shape is
// looked up in the vendor's documentation the day it is written, never recalled:
// opencode.ai/docs/mcp-servers, code.claude.com/docs/en/mcp,
// modelcontextprotocol.io, cursor.com/docs/context/mcp, developers.openai.com/codex/mcp.
type client struct {
	name      string
	stdioOnly bool // documents no remote shape
	// byEnvVar: the command takes the token by the name of an environment variable.
	byEnvVar bool

	place string
	// command is the vendor's own command, where it documents one.
	command func(x clientArgs) []string
	// reference is the vendor's stand-in for the token, where it documents one: --apply writes it.
	reference string
	// entry is the entry itself as JSON, where the vendor documents one.
	entry func(x clientArgs) any
	// toml is Codex's native form.
	toml func(x clientArgs) string
	// note is how that client keeps the token out of its file.
	note string
}

type clientArgs struct {
	url   string
	exe   string
	env   map[string]string
	token string
}

var clients = []client{
	{
		name:      "opencode",
		place:     "mcp.servers." + serverName + " in opencode.json (the project's; `opencode mcp add --global` writes the global one)",
		reference: "{env:" + tokenEnv + "}",
		command: func(x clientArgs) []string {
			if x.url != "" {
				return []string{"opencode", "mcp", "add", serverName, "--url", x.url, "--header", "Authorization=Bearer " + x.token}
			}
			return slices.Concat([]string{"opencode", "mcp", "add", serverName}, envArgs("--env", x.env), []string{"--", x.exe, mcpCommand})
		},
		entry: func(x clientArgs) any {
			if x.url != "" {
				// oauth: false is what the documentation says for a server with a header credential.
				return map[string]any{typeKey: "remote", urlKey: x.url, "oauth": false, headersKey: bearerHeader(x.token)}
			}
			return map[string]any{typeKey: "local", commandKey: []string{x.exe, mcpCommand}, "environment": x.env}
		},
		note: `{env:CAPSA_TOKEN} in a header or an environment value keeps the token out of the file`,
	},
	{
		name:      "claude-code",
		place:     "mcpServers." + serverName + " in .mcp.json (the project's) or ~/.claude.json",
		reference: "${" + tokenEnv + "}",
		command: func(x clientArgs) []string {
			if x.url != "" {
				return []string{"claude", "mcp", "add", "--transport", transportHTTP, serverName, x.url, "--header", "Authorization: Bearer " + x.token}
			}
			// The name comes before --env: right after --env the CLI reads the next word as another pair.
			return slices.Concat([]string{"claude", "mcp", "add", "--transport", transportStdio, serverName}, envArgs("--env", x.env), []string{"--", x.exe, mcpCommand})
		},
		entry: func(x clientArgs) any {
			if x.url != "" {
				return map[string]any{typeKey: transportHTTP, urlKey: x.url, headersKey: bearerHeader(x.token)}
			}
			return map[string]any{typeKey: "stdio", commandKey: x.exe, argsKey: []string{mcpCommand}, envKey: x.env}
		},
		note: `${CAPSA_TOKEN} in a header or an environment value keeps the token out of the file`,
	},
	{
		name:      "claude-desktop",
		stdioOnly: true,
		place:     "mcpServers." + serverName + " in claude_desktop_config.json",
		entry: func(x clientArgs) any {
			return map[string]any{commandKey: x.exe, argsKey: []string{mcpCommand}, envKey: x.env}
		},
	},
	{
		name:  "cursor",
		place: "mcpServers." + serverName + " in .cursor/mcp.json (the project's) or ~/.cursor/mcp.json",
		entry: func(x clientArgs) any {
			if x.url != "" {
				return map[string]any{urlKey: x.url, headersKey: bearerHeader(x.token)}
			}
			return map[string]any{typeKey: "stdio", commandKey: x.exe, argsKey: []string{mcpCommand}, envKey: x.env}
		},
		note: `${env:CAPSA_TOKEN} in a header or an environment value keeps the token out of the file`,
	},
	{
		name:     "codex",
		byEnvVar: true,
		place:    "[mcp_servers." + serverName + "] in ~/.codex/config.toml",
		command: func(x clientArgs) []string {
			if x.url != "" {
				// Over HTTP the token is in no argument: the command takes a variable's name.
				return []string{"codex", "mcp", "add", serverName, "--url", x.url, "--bearer-token-env-var", tokenEnv}
			}
			return slices.Concat([]string{"codex", "mcp", "add", serverName}, envArgs("--env", x.env), []string{"--", x.exe, mcpCommand})
		},
		toml: func(x clientArgs) string {
			if x.url != "" {
				return fmt.Sprintf("[mcp_servers.%s]\nurl = %q\nhttp_headers = { \"Authorization\" = %q }\n", serverName, x.url, "Bearer "+x.token)
			}
			var b strings.Builder
			fmt.Fprintf(&b, "[mcp_servers.%s]\ncommand = %q\nargs = [\"mcp\"]\n\n[mcp_servers.%s.env]\n", serverName, x.exe, serverName)
			for _, kv := range entryEnv(x.env) {
				k, v, _ := strings.Cut(kv, "=")
				fmt.Fprintf(&b, "%s = %q\n", k, v)
			}
			return b.String()
		},
	},
}

// envOrder is the order every client reads a stdio entry's environment in: the server's address of the
// bridge, the token, the database left empty.
var envOrder = []string{serverEnv, tokenEnv, databaseEnv}

// clientConfig is the `client_config` of `token create --client`, shown once like the token.
type clientConfig struct {
	Client    string            `json:"client"`
	Transport string            `json:"transport"`
	URL       string            `json:"url,omitempty"`
	Command   string            `json:"command,omitempty"`
	File      string            `json:"file,omitempty"`
	Entry     any               `json:"entry,omitempty"`
	TOML      string            `json:"toml,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Note      string            `json:"note,omitempty"`
}

// clientEntry is settled before the token exists; forToken only draws the shapes with it.
type clientEntry struct {
	client    client
	transport string
	url       string // http
	// server is the base address of the capsa server a stdio entry is the bridge to (CAPSA_SERVER_URL):
	// the entry of the setup and of `token create`, whose client opens no database.
	server string
	exe    string // stdio: the capsa binary, by path
}

// bridgeNote is said of a stdio entry that is the bridge's.
const bridgeNote = "the entry runs `capsa mcp` as the bridge to the server at CAPSA_SERVER_URL, as the token in CAPSA_TOKEN, " +
	"and capsa must stand on the machine where the client runs; it carries the database empty, and a database that an env " +
	"file names is no second door: the bridge takes the entry's server and token; the token is in the client's own entry, " +
	"and over plain http it travels in the clear"

// envFor is the environment a stdio entry hands the bridge: the server's address, the token and the database
// left empty. The empty value stands over the default home's env file, which names the database beside
// `capsa init` and `capsa token create`; and a database that any env file names is no second door while
// the entry's environment names the server, wherever the client runs.
func (e *clientEntry) envFor(token string) map[string]string {
	if e.transport != transportStdio {
		return nil
	}
	return map[string]string{serverEnv: e.server, tokenEnv: token, databaseEnv: ""}
}

// bridgedTo is the stdio entry as the bridge's: `capsa mcp`, by path, carried to the server at the base
// address, as the token of the entry. No env file is named: the client's binary opens no database.
func (e *clientEntry) bridgedTo(server string) (*clientEntry, error) {
	if !httpURL(server) {
		return nil, errors.New("the server's address is not one with the scheme http or https and a host")
	}
	e.exe, e.server = capsaPath(), server
	return e, nil
}

// forToken is the client configuration with the token drawn into it.
func (e *clientEntry) forToken(token string) clientConfig {
	x := clientArgs{url: e.url, exe: e.exe, token: token}
	out := clientConfig{Client: e.client.name, Transport: e.transport, File: e.client.place, Note: e.client.note, URL: e.url}
	if e.transport == transportStdio {
		x.env = e.envFor(token)
		out.Note = strings.Join(nonEmpty(e.client.note, bridgeNote), "; ")
	}
	if e.client.command != nil {
		out.Command = shJoin(e.client.command(x))
	}
	if e.client.entry != nil {
		out.Entry = e.client.entry(x)
	}
	if e.client.toml != nil {
		out.TOML = e.client.toml(x)
	}
	if e.client.byEnvVar && e.transport == transportHTTP {
		// planClientEntry settles what the entry needs from this machine: the URL.
		out.Env = map[string]string{tokenEnv: token}
		out.Note = "`codex mcp add` reads the bearer from the CAPSA_TOKEN of Codex's environment; the toml carries it instead"
	}
	return out
}

// bridgeAddress is the base address of the server addr names, as CAPSA_HTTP_ADDR does: the address of /mcp
// without its path, which a stdio entry hands `capsa mcp` as CAPSA_SERVER_URL.
func bridgeAddress(addr string) string {
	u, _ := mcpAddress("", addr)
	return baseAddress(u)
}

// baseAddress is the address of /mcp without its path: the base address a server is named by — as a
// stdio entry hands it the bridge, and as the hub's file wants it. /mcp is taken off the path alone, so
// a host called mcp keeps its name; any other path stays, and an address that does not parse is given
// on as it came — the file's rules and the bridge's check refuse it there.
func baseAddress(u string) string {
	parsed, err := url.Parse(u)
	if err != nil {
		return u
	}
	if path := strings.TrimSuffix(parsed.Path, "/"); path == "/"+mcpCommand {
		parsed.Path, parsed.RawPath = "", ""
	}
	return parsed.String()
}

// hubNote is what the document's note says of a server's line: the variable to set the token to, and
// where the line goes.
func hubNote(line mcp.HubLine) string {
	return fmt.Sprintf("set %s to this token where the hub reads its settings, and paste hub under servers of the file %s names",
		line.TokenEnv, mcp.ServersFileEnv)
}

// planHubLine settles a server's line for the hub's file: the address is --url's, else this machine's
// server as CAPSA_HTTP_ADDR names it — warned of as a client's entry is — without /mcp's path, as the
// file wants it. The line is the hub's package's own, read back by the file's rules; one the file would
// refuse is a usage error, so no token is minted for it.
func planHubLine(name, flag string, c *cli) (*mcp.HubLine, error) {
	u, warnings := mcpAddress(flag, c.cfg.HTTPAddr)
	for _, w := range warnings {
		c.logger.Warn(w)
	}
	line, err := mcp.NewHubLine(name, baseAddress(u))
	if err != nil {
		return nil, usagef("--hub: the hub's file would refuse this line — %v", err)
	}
	return &line, nil
}

// checkHubFlags refuses the flags of a client's entry beside --hub — it is asked when --hub stands: a
// client's entry and a server's line for the hub's file are two documents, and a line is carried by no
// transport. --url is the line's address there, under the client's rule: an http(s) URL — a scheme, a
// host, a port that parses — so a malformed one is a usage error before it reaches a warning. The value
// is never quoted back, here or in clientFlagsUsage: an address may carry a password, and a usage error
// reaches stderr and every log that captures it.
func checkHubFlags(clientName, transport, mcpURL string) error {
	switch {
	case clientName != "":
		return usagef("--hub goes alone: a client's entry (--client) and a server's line for the hub's file are two documents")
	case transport != "":
		return usagef("--hub goes alone: --transport goes with --client")
	case mcpURL != "" && !httpURL(mcpURL):
		return usagef("--url must be an http(s) URL")
	}
	return nil
}

// planClientEntry settles what the entry needs from this machine: the URL over HTTP and what the
// operator should know about it; over stdio the bridge's entry, carried to this machine's server —
// the address CAPSA_HTTP_ADDR names — which asks nothing else of this machine.
func planClientEntry(clientName, transport, mcpURL string, c *cli) (*clientEntry, error) {
	cl, _ := clientByName(clientName)
	e := &clientEntry{client: cl, transport: transport}
	if transport == transportHTTP {
		var warnings []string
		e.url, warnings = mcpAddress(mcpURL, c.cfg.HTTPAddr)
		for _, w := range warnings {
			c.logger.Warn(w)
		}
		return e, nil
	}
	return e.bridgedTo(bridgeAddress(c.cfg.HTTPAddr))
}

// checkClientFlags refuses, as a usage error, a client configuration that cannot
// be printed, and resolves the transport to what the entry will print.
func checkClientFlags(clientName, transport *string, mcpURL string) error {
	if *transport != "" && *transport != transportHTTP && *transport != transportStdio {
		return usagef("--transport is http or stdio, got %q", *transport)
	}
	if *clientName == "" {
		if *transport != "" || mcpURL != "" {
			return usagef("--transport and --url go with --client")
		}
		return nil
	}
	cl, ok := clientByName(*clientName)
	if !ok {
		return usagef("--client is one of %s, got %q", strings.Join(clientNames(), ", "), *clientName)
	}
	resolveTransport(transport, &cl)
	return clientFlagsUsage(&cl, *transport, mcpURL)
}

// resolveTransport: http by default, or stdio for a client with no remote shape.
func resolveTransport(transport *string, cl *client) {
	if *transport != "" {
		return
	}
	*transport = transportHTTP
	if cl.stdioOnly {
		*transport = transportStdio
	}
}

// clientFlagsUsage refuses, for a named client, --url on stdio, a transport
// the client documents no shape for, and an --url that is not an http(s) URL.
func clientFlagsUsage(cl *client, transport, mcpURL string) error {
	switch {
	case transport == transportStdio && mcpURL != "":
		return usagef("--url is for --transport http: a stdio server is a process, not an address")
	case cl.stdioOnly && transport == transportHTTP:
		return usagef("%s runs stdio servers from its configuration file; a remote server is a connector added in its settings — pass --transport stdio", cl.name)
	case mcpURL != "" && !httpURL(mcpURL):
		return usagef("--url must be an http(s) URL")
	}
	return nil
}

// checkApplyFlag refuses --apply with a client that documents no command of its own.
func checkApplyFlag(apply bool, clientName string) error {
	if !apply {
		return nil
	}
	if clientName == "" {
		return usagef("--apply goes with --client")
	}
	cl, _ := clientByName(clientName)
	if cl.command == nil {
		return usagef("--apply takes a client whose own command adds the entry: %s — the entry of %s goes into its file by hand",
			strings.Join(appliedNames(), ", "), cl.name)
	}
	return nil
}

// appliedNames is the clients --apply takes: those with a command of their own.
func appliedNames() []string {
	var names []string
	for _, cl := range clients {
		if cl.command != nil {
			names = append(names, cl.name)
		}
	}
	return names
}

// errExpiryForm is --expires in a form the flag does not take.
var errExpiryForm = errors.New("--expires is a number and one of the clock's units — 30d, 12h, 90m — and more than zero")

// expiryUnits are the units --expires reads, each as long as it lasts: a day, an hour, a minute, a second.
var expiryUnits = map[byte]time.Duration{'d': 24 * time.Hour, 'h': time.Hour, 'm': time.Minute, 's': time.Second}

// tokenLife reads --expires: a number and one of the clock's units. Empty is no expiry. A wrong form, zero or
// less is the usage error, so nothing is minted under it.
func tokenLife(flag string) (time.Duration, error) {
	flag = strings.TrimSpace(flag)
	if flag == "" {
		return 0, nil
	}
	unit, ok := expiryUnits[flag[len(flag)-1]]
	if !ok {
		return 0, errExpiryForm
	}
	n, err := strconv.ParseFloat(strings.TrimSuffix(flag, flag[len(flag)-1:]), 64)
	if err != nil || n <= 0 || math.IsNaN(n) || math.IsInf(n, 0) || n*float64(unit) > float64(math.MaxInt64) {
		return 0, errExpiryForm
	}
	return time.Duration(n * float64(unit)), nil
}

// checkToolGroups refuses an unknown tool group as a usage error, before a token is minted.
func checkToolGroups(flag string) error {
	names := service.TokenGroups() // the registry's: a registered plugin's group is a token's too
	for _, name := range splitCommas(flag) {
		if !slices.Contains(names, name) {
			return usagef("--tools is a comma-separated list of %s, got %q", strings.Join(names, ", "), name)
		}
	}
	return nil
}

func clientByName(name string) (client, bool) {
	for _, cl := range clients {
		if cl.name == name {
			return cl, true
		}
	}
	return client{}, false
}

func clientNames() []string {
	names := make([]string, 0, len(clients))
	for _, cl := range clients {
		names = append(names, cl.name)
	}
	return names
}

// mcpAddress is the URL a remote client reaches the server on: --url, or
// http://<host>:<port>/mcp from CAPSA_HTTP_ADDR, a wildcard bound read as 127.0.0.1. The
// address built here is warned of as --url's is: a concrete host over plain http gets
// the cleartext line, and the token is minted as to-day — a wildcard bind and a loopback
// name are loopback, and keep their own warning alone.
func mcpAddress(flag, addr string) (u string, warnings []string) {
	if flag != "" {
		return flag, urlWarnings(flag)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = addr, ""
	}
	wildcard := host == "" || host == "0.0.0.0" || host == "::"
	if wildcard {
		host = loopbackHost
	}
	target := host
	if port != "" {
		target = net.JoinHostPort(host, port)
	}
	switch {
	case wildcard:
		warnings = append(warnings, fmt.Sprintf("CAPSA_HTTP_ADDR is %s — every interface: the client configuration uses 127.0.0.1; pass --url with the address other machines can reach, behind TLS", addr))
	case bearer.LoopbackName(host):
		warnings = append(warnings, fmt.Sprintf("the server listens on %s: a client on another machine cannot reach it at this URL — pass --url with an address it can reach, behind TLS", addr))
	}
	u = "http://" + target + "/mcp"
	return u, append(warnings, urlWarnings(u)...)
}

// urlWarnings warns of a plain http address to a host that is not loopback. An address that does not
// parse warns of nothing: both paths ask httpURL before it, and what reaches the hub's line from
// CAPSA_HTTP_ADDR is refused there by the file's rules — never a dereference of a nil URL.
func urlWarnings(flag string) []string {
	var warnings []string
	parsed, err := url.Parse(flag) // the client's and the hub's paths refused what does not parse
	if err != nil {
		return nil
	}
	if parsed.Scheme == httpScheme && !bearer.LoopbackName(parsed.Hostname()) {
		warnings = append(warnings, fmt.Sprintf("the URL is not https: the bearer token travels to %s in clear — put TLS in front of /mcp", parsed.Host))
	}
	return warnings
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == httpScheme || u.Scheme == httpsScheme) && u.Host != ""
}

// capsaPath is where the capsa that runs now is: a client may start its servers
// with a bare PATH, so a stdio entry names the binary by path, not as `capsa`.
func capsaPath() string {
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		return serverName
	}
	return exe
}

func bearerHeader(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// envArgs is the environment of a stdio entry as a client's command takes it, each pair behind the flag.
func envArgs(flag string, env map[string]string) []string {
	out := make([]string, 0, 2*len(envOrder))
	for _, kv := range entryEnv(env) {
		out = append(out, flag, kv)
	}
	return out
}

// entryEnv is the environment of a stdio entry as KEY=VALUE lines, in the order every client reads them.
func entryEnv(env map[string]string) []string {
	var out []string
	for _, k := range envOrder {
		if v, ok := env[k]; ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func shJoin(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = shQuote(a)
	}
	return strings.Join(parts, " ")
}

// applyEnvKeys is the whole environment a client's command runs with — never capsa's own.
var applyEnvKeys = []string{"PATH", "HOME"}

// appliedLines is how many of the client's last lines a failed apply shows.
const appliedLines = 5

// maskedToken stands for the token where a command or a client's line is shown.
const maskedToken = "<token>"

// applied is what --apply ran: the command, how it ended, and what the entry still needs.
type applied struct {
	Command  string   `json:"command"`
	ExitCode int      `json:"exit_code"`
	Place    string   `json:"place"`
	Env      []string `json:"env,omitempty"` // the variables the entry reads from the client's environment
	Note     string   `json:"note,omitempty"`
	Output   string   `json:"output,omitempty"` // the client's last lines, when it failed: the token redacted
}

// applyContext is the context the wait on a client's command runs under, cancelled
// by SIGINT or SIGTERM: an interrupt stops the command instead of ending capsa, and
// the token is printed first. A variable, because no test sends a signal.
var applyContext = func(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
}

// applyWaitDelay bounds the wait for the client's output once its command has
// ended: a child holding the output open would hold the print of the token.
var applyWaitDelay = 2 * time.Second

// applyEntry runs the client's own command with the reference it documents in
// the place of the token, or with the token itself where it documents none. A client
// that cannot start runs nothing; one that fails is an error that says how it ended.
func applyEntry(ctx context.Context, e *clientEntry, plaintext string) (*applied, string, error) {
	x := clientArgs{url: e.url, exe: e.exe, token: plaintext}
	if e.client.reference != "" {
		x.token = e.client.reference
	}
	x.env = e.envFor(x.token)
	argv := e.client.command(x)
	path, err := exec.LookPath(argv[0])
	if err != nil {
		note := argv[0] + " is not on PATH: nothing ran — add the entry in client_config by hand"
		return nil, note, fmt.Errorf("%s", note)
	}
	ap := &applied{Command: mask(shJoin(argv), plaintext), ExitCode: exitOK, Place: e.client.place}
	if slices.ContainsFunc(argv, func(a string) bool { return strings.Contains(a, plaintext) }) {
		// Codex over stdio: `CAPSA_TOKEN=<token>` is one argument.
		ap.Note = "the token is in the command's arguments, and so in the client's file"
	} else {
		ap.Env, ap.Note = []string{tokenEnv}, fmt.Sprintf("the entry reads %s from the client's environment: set it to this token before the client runs", tokenEnv)
	}
	cmd := exec.CommandContext(ctx, path, argv[1:]...) // #nosec G204 -- the vendor's documented command; every argument is built here
	cmd.Env = envOf(applyEnvKeys)
	cmd.WaitDelay = applyWaitDelay
	out, err := cmd.CombinedOutput()
	if errors.Is(err, exec.ErrWaitDelay) {
		// The client ended well; a child's output held open past the bound is not waited for.
		err = nil
	}
	_, exited := errors.AsType[*exec.ExitError](err)
	if err != nil && !exited {
		// Not an exit: the command was found and did not start.
		note := notRunNote(ctx, argv[0], err, plaintext)
		return nil, note, errors.New(note)
	}
	ap.ExitCode = exitStatus(err)
	if ap.ExitCode != exitOK {
		ap.Output = mask(lastLines(string(out)), plaintext)
	}
	switch {
	case ctx.Err() != nil:
		// The wait was interrupted: the command was stopped or had just ended; it fails either way.
		return ap, "", fmt.Errorf("interrupted while %s ran: the entry is in client_config — add it by hand", argv[0])
	case ap.ExitCode != exitOK:
		return ap, "", fmt.Errorf("%s exited %d: the entry is in client_config — add it by hand", argv[0], ap.ExitCode)
	}
	return ap, "", nil
}

// notRunNote says a command that was found did not run — why, with the token nowhere in it.
func notRunNote(ctx context.Context, name string, err error, plaintext string) string {
	why := mask(err.Error(), plaintext)
	if ctx.Err() != nil {
		why = "interrupted before it started"
	}
	return fmt.Sprintf("%s did not run: %s — add the entry in client_config by hand", name, why)
}

// exitStatus is -1 when a signal stopped the command and 0 when it ended well.
func exitStatus(err error) int {
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode()
	}
	return exitOK
}

// envOf is a child's environment: the named variables of capsa's own, and nothing else.
func envOf(keys []string) []string {
	var out []string
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// lastLines is the end of a client's output, trimmed: what explains a failure is at its end.
func lastLines(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > appliedLines {
		lines = lines[len(lines)-appliedLines:]
	}
	return strings.Join(lines, "\n")
}

// mask is s with the token nowhere in it.
func mask(s, plaintext string) string {
	return strings.ReplaceAll(s, plaintext, maskedToken)
}

func nonEmpty(notes ...string) []string {
	var out []string
	for _, n := range notes {
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}

// shQuote quotes s for a POSIX shell; a bare word stays bare.
func shQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n\"'`$\\|&;<>()*?[]{}#~!") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
