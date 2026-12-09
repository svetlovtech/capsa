package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// serverName is what a printed client configuration calls the server.
const serverName = "capsa"

// Transports of a client configuration: the server at a URL, or the server
// as a process the client starts (`capsa mcp`).
const (
	transportHTTP  = "http"
	transportStdio = "stdio"
)

// mcpCommand is the name of the stdio server command, `capsa mcp`: what a
// printed client configuration starts.
const mcpCommand = "mcp"

// The keys of a printed client configuration that read the same in every
// client: its transport, the headers a request carries, the command a client
// starts with its arguments, and the environment to set.
const (
	typeKey    = "type"
	urlKey     = "url"
	headersKey = "headers"
	commandKey = "command"
	argsKey    = "args"
	envKey     = "env"
)

// httpScheme is the scheme of an address served without TLS (a client's
// transport of the same name is transportHTTP).
const httpScheme = "http"

// loopbackHost is the IPv4 loopback address: what a wildcard bound reads as
// in an address handed out, and the host `capsa ready` and the console's
// address name.
const loopbackHost = "127.0.0.1"

// newTokenCmd is `capsa token create|list|revoke`.
func newTokenCmd(c *cli) *cobra.Command {
	var tokenName, tokenScopes, tokenBundles, tokenTools string
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Create, list and revoke bearer tokens",
		Args:  cobra.NoArgs,
	}
	var clientName, transport, mcpURL string
	var apply bool
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a token; the secret is shown once",
		Long: "With --client the answer also carries client_config: the entry that connects that client\n" +
			"with this token — over HTTP (--transport http, the default: --url, or\n" +
			"http://<host>:<port>/mcp from CAPSA_HTTP_ADDR), or as a process (--transport stdio:\n" +
			"`capsa mcp`, pointed at the env file in use through ENV_FILE, so no secret\n" +
			"of the configuration reaches the entry). With --apply the client's own command\n" +
			"adds the entry: the answer says what ran and how it ended.",
		Args: cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return c.tokenCreatePreRun(cmd, &clientName, &transport, mcpURL, tokenTools, apply)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			var entry *clientEntry
			if clientName != "" {
				// Everything that can fail is settled before the token is
				// minted: a token made for an entry that cannot be printed
				// would exist, and never be handed over.
				e, err := planClientEntry(clientName, transport, mcpURL, c)
				if err != nil {
					return fmt.Errorf("token create: %w", err)
				}
				entry = e
			}
			svc, err := c.service()
			if err != nil {
				return err
			}
			plaintext, tok, err := svc.CreateTokenWithGroups(cmd.Context(), "cli", tokenName, split(tokenScopes), split(tokenBundles), split(tokenTools))
			if err != nil {
				return fmt.Errorf("token create: %w", err)
			}
			// --apply runs the client's command after the token is made:
			// whatever it ends in, the entry is printed, to be added by
			// hand — through an interrupt too.
			var ap *applied
			var note string
			var applyErr error
			if apply {
				// The interrupt guard stands until this command returns: the
				// document is printed inside it, and a second interrupt ends
				// the process as before once it does.
				ctx, stop := applyContext(cmd.Context())
				defer stop()
				ap, note, applyErr = applyEntry(ctx, entry, plaintext)
			}
			printTokenCreated(entry, plaintext, tok, ap, note, apply)
			if applyErr != nil {
				return fmt.Errorf("token create: %w", applyErr)
			}
			return nil
		},
	}
	create.Flags().StringVarP(&tokenName, "name", "n", "", "token name (shown in logs)")
	create.Flags().StringVarP(&tokenScopes, "scopes", "s", "read", "comma-separated scopes: read,write,admin")
	create.Flags().StringVarP(&tokenBundles, "bundles", "b", "", "comma-separated bundle slugs the token may touch (empty = all)")
	create.Flags().StringVarP(&tokenTools, "tools", "g", "", "comma-separated tool groups of the token's own: "+strings.Join(service.TokenGroups, ", ")+
		" (core is the tools every agent needs; empty = the server's CAPSA_TOOLS)")
	create.Flags().StringVarP(&clientName, "client", "c", "", "also print the client's configuration for this token: "+strings.Join(clientNames(), ", "))
	create.Flags().StringVarP(&transport, "transport", "t", "", "http (the server at a URL) or stdio (the capsa mcp process); with --client")
	create.Flags().StringVarP(&mcpURL, "url", "u", "", "where a remote client reaches /mcp (default: from CAPSA_HTTP_ADDR); with --transport http")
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
			if err := svc.RevokeTokenByName(cmd.Context(), "cli", revokeName); err != nil {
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
			tokens, err := svc.ListTokens(cmd.Context())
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

// tokenLine is one token of `capsa token list`: the name it was called,
// live or revoked, and nothing of its secret — no hash, no prefix.
type tokenLine struct {
	Name       string     `json:"name"`
	ID         string     `json:"id"`
	Scopes     []string   `json:"scopes"`
	Bundles    any        `json:"bundles"` // the bundle ids, or "all"
	ToolGroups []string   `json:"tool_groups,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// allBundles is what an unrestricted token's `bundles` says in the listing.
const allBundles = "all"

func tokenLines(tokens []store.Token) []tokenLine {
	out := make([]tokenLine, len(tokens))
	for i := range tokens {
		t := &tokens[i]
		line := tokenLine{
			Name: t.DisplayName(), ID: t.ID, Scopes: t.Scopes, Bundles: t.BundleIDs, ToolGroups: t.ToolGroups,
			CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, RevokedAt: t.RevokedAt,
		}
		if t.AllBundles {
			line.Bundles = allBundles
		}
		out[i] = line
	}
	return out
}

// tokenCreatePreRun checks the flags of `capsa token create` — a mistake in
// invoking the command is answered before any configuration is read, the
// transport is resolved in place — and then loads the configuration.
func (c *cli) tokenCreatePreRun(cmd *cobra.Command, clientName, transport *string, mcpURL, tokenTools string, apply bool) error {
	if err := checkClientFlags(clientName, transport, mcpURL); err != nil {
		return err
	}
	if err := checkApplyFlag(apply, *clientName); err != nil {
		return err
	}
	if err := checkToolGroups(tokenTools); err != nil {
		return err
	}
	if *transport == transportStdio {
		if _, err := stdioEnvFile(); err != nil {
			return usagef("%v", err)
		}
	}
	return c.load(cmd.Name())
}

// printTokenCreated prints a minted token: its secret, shown once, the
// token, the client's entry when one was asked for, and what --apply ran —
// null when the client's command did not run, the note saying why.
func printTokenCreated(entry *clientEntry, plaintext string, tok *store.Token, ap *applied, note string, apply bool) {
	out := map[string]any{"token": plaintext, "note": strings.Join(nonEmpty("shown once; store it now", note), "; "),
		"id": tok.ID, "name": tok.Name, "scopes": tok.Scopes, "bundles": tok.BundleIDs}
	if tok.ToolGroups != nil {
		out["tools"] = tok.ToolGroups // absent: the token has the installation's groups
	}
	if entry != nil {
		out["client_config"] = entry.forToken(plaintext)
	}
	if apply {
		out["applied"] = ap // a nil *applied prints as null
	}
	printJSON(out)
}

// ---------------------------------------------------------------------------
// Client configurations
// ---------------------------------------------------------------------------

// client is one MCP client `--client` prints a configuration for. Every
// shape was read in the vendor's documentation on 2026-12-03, never
// recalled; the OpenCode ones were also run against OpenCode 2.4.1 that day
// (`opencode mcp add` wrote them, and the server connected). What --apply
// runs was read again on 2026-12-08: the commands of opencode and
// claude-code and the reference each takes in the place of the token, on the
// same two pages, and codex's command — which hands the token over by the
// name of a variable — on its CLI reference.
//
//	opencode       opencode.ai/docs/mcp-servers: mcp.servers.<name> in opencode.json
//	claude-code    code.claude.com/docs/en/mcp: `claude mcp add`; the entry is the one of .mcp.json
//	claude-desktop modelcontextprotocol.io, "Connect to local MCP servers" (2026-07-28):
//	               mcpServers.<name> in claude_desktop_config.json; a remote server is a
//	               connector added in its settings — no shape to print
//	cursor         cursor.com/docs/context/mcp: mcpServers.<name> in .cursor/mcp.json or ~/.cursor/mcp.json
//	codex          developers.openai.com/codex/mcp and /codex/cli/reference: config.toml, `codex mcp add`
type client struct {
	name      string
	stdioOnly bool // documents no remote shape
	// byEnvVar: the command takes the bearer by the name of a variable, so
	// the token is handed over as the environment to set.
	byEnvVar bool
	// place is where the entry goes.
	place string
	// command is the vendor's own command, where it documents one: its
	// arguments as they are run.
	command func(x clientArgs) []string
	// reference is what the vendor documents in the place the token goes —
	// a reference to an environment variable, read when the client runs —
	// where it documents one: --apply writes it, and the token stays out of
	// the command line and of the file.
	reference string
	// entry is the entry itself as JSON, where the vendor documents one.
	entry func(x clientArgs) any
	// toml is Codex's native form.
	toml func(x clientArgs) string
	// note is how that client keeps the token out of its file.
	note string
}

// clientArgs is what a shape is drawn from: the URL for a remote server, the
// binary and the environment for a process, and the token.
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
				// oauth: false is what the documentation says for a server
				// that takes a header credential only.
				return map[string]any{typeKey: "remote", urlKey: x.url, "oauth": false, headersKey: bearer(x.token)}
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
			// The name comes before --env: right after --env the CLI reads
			// the next word as another pair.
			return slices.Concat([]string{"claude", "mcp", "add", "--transport", transportStdio, serverName}, envArgs("--env", x.env), []string{"--", x.exe, mcpCommand})
		},
		entry: func(x clientArgs) any {
			if x.url != "" {
				return map[string]any{typeKey: transportHTTP, urlKey: x.url, headersKey: bearer(x.token)}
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
				return map[string]any{urlKey: x.url, headersKey: bearer(x.token)}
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
				// The token is handed over by the name of a variable:
				// over HTTP nothing of it is in the arguments.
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
			for _, k := range envOrder {
				fmt.Fprintf(&b, "%s = %q\n", k, x.env[k])
			}
			return b.String()
		},
	},
}

// envOrder is the order of a stdio entry's environment wherever it is
// listed: the file first, then the token.
var envOrder = []string{"ENV_FILE", tokenEnv}

// clientConfig is the `client_config` of `token create --client`: what to
// paste where, the vendor's own command where it has one, and the token in
// it — shown once, like the token.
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

// clientEntry is a client configuration settled before the token exists:
// everything in it that can fail is decided here, and forToken only draws
// the shapes with the token in them.
type clientEntry struct {
	client    client
	transport string
	url       string // http
	envFile   string // stdio: the env file the server is pointed at
	exe       string // stdio: the capsa binary, by path
}

// stdioNote says what a stdio entry depends on.
const stdioNote = "the entry hands the server its configuration by reference (ENV_FILE) so the client's file never holds a secret — the server's address, an API key: " +
	"that path, and the paths the file names, must exist on the machine where the client runs — mint the entry there"

// forToken is the client configuration with the token drawn into it.
func (e *clientEntry) forToken(token string) clientConfig {
	x := clientArgs{url: e.url, exe: e.exe, token: token}
	out := clientConfig{Client: e.client.name, Transport: e.transport, File: e.client.place, Note: e.client.note, URL: e.url}
	if e.transport == transportStdio {
		x.env = map[string]string{"ENV_FILE": e.envFile, tokenEnv: token}
		out.Note = strings.Join(nonEmpty(e.client.note, stdioNote), "; ")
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
		// The command takes the bearer by the name of a variable: the token
		// is handed over as the environment to set.
		out.Env = map[string]string{tokenEnv: token}
		out.Note = "`codex mcp add` reads the bearer from the CAPSA_TOKEN of Codex's environment; the toml carries it instead"
	}
	return out
}

// planClientEntry settles what the entry needs from this machine: the URL
// and what the operator should know about it, or the env file a stdio entry
// points at.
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
	envFile, err := stdioEnvFile()
	if err != nil {
		return nil, err
	}
	sets, err := envFileSetsToken(envFile)
	if err != nil {
		return nil, err
	}
	if sets {
		return nil, fmt.Errorf("%s sets CAPSA_TOKEN, and an env file wins over the environment: the server would run as that token, not this one — remove the line; the entry passes the token itself", envFile)
	}
	e.envFile, e.exe = envFile, capsaPath()
	return e, nil
}

// checkClientFlags refuses a client configuration that cannot be printed,
// as a usage error: an unknown client, a transport that is not one, --url
// without --client or on stdio, a client that documents no shape for the
// transport. The transport is resolved to what the entry will print.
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

// resolveTransport sets the transport a client's entry prints when the flag
// is absent: http, or stdio for a client that documents no remote shape.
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
		return usagef("--url must be an http(s) URL, got %q", mcpURL)
	}
	return nil
}

// checkApplyFlag refuses --apply without a client, and with a client that
// documents no command of its own: its entry goes into its file by hand.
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

// appliedNames is the clients --apply takes: those with a command of their
// own — opencode and claude-code behind a reference to the variable, codex by
// the variable's name on its command line.
func appliedNames() []string {
	var names []string
	for _, cl := range clients {
		if cl.command != nil {
			names = append(names, cl.name)
		}
	}
	return names
}

// checkToolGroups refuses a tool group that is no group's name as a usage
// error: before any configuration is read, and before a token is minted for
// a list the service would refuse.
func checkToolGroups(flag string) error {
	for _, name := range split(flag) {
		if !slices.Contains(service.TokenGroups, name) {
			return usagef("--tools is a comma-separated list of %s, got %q", strings.Join(service.TokenGroups, ", "), name)
		}
	}
	return nil
}

// clientByName is a client of the list by its name.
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
// http://<host>:<port>/mcp from CAPSA_HTTP_ADDR, a wildcard bound read as
// 127.0.0.1. The warnings say what the operator should know before the URL
// is handed out: a loopback address reaches this machine only, and plain
// http carries the bearer token in clear.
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
	case isLoopback(host):
		warnings = append(warnings, fmt.Sprintf("the server listens on %s: a client on another machine cannot reach it at this URL — pass --url with an address it can reach, behind TLS", addr))
	}
	return "http://" + target + "/mcp", warnings
}

// urlWarnings says what the operator should know about a --url: a plain
// http address carries the bearer token in clear.
func urlWarnings(flag string) []string {
	var warnings []string
	parsed, _ := url.Parse(flag) // checkClientFlags refused what does not parse
	if parsed.Scheme == httpScheme && !isLoopback(parsed.Hostname()) {
		warnings = append(warnings, fmt.Sprintf("the URL is not https: the bearer token travels to %s in clear — put TLS in front of /mcp", parsed.Host))
	}
	return warnings
}

func isLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == httpScheme || u.Scheme == "https") && u.Host != ""
}

// stdioEnvFile is the env file a stdio entry hands the server: the one this
// process loaded its configuration from, by absolute path — the client
// starts the server from its own working directory. The settings travel by
// reference so that no secret is printed into the client's file, and so
// that the entry never lists "what a stdio server needs" — a list that
// rots.
func stdioEnvFile() (string, error) {
	path := strings.TrimSpace(os.Getenv("ENV_FILE"))
	if path == "" {
		path = ".env"
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if _, err := os.Stat(abs); err != nil { // #nosec G703 -- the operator's env file, read-only
		return "", errors.New("a stdio entry points the server at the env file in use, and there is none (ENV_FILE, or .env here): " +
			"export the shared settings with `capsa config export --out FILE` and run again with ENV_FILE=FILE")
	}
	return abs, nil
}

// envFileSetsToken reports whether the env file sets CAPSA_TOKEN. The file
// wins over the environment, so the server would run as that token rather
// than the one the entry passes: the least privilege the entry was minted
// for would be undone.
func envFileSetsToken(path string) (bool, error) {
	raw, err := os.ReadFile(path) // #nosec G703 -- the operator's env file, read-only
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "export ")
		if strings.HasPrefix(line, "CAPSA_TOKEN=") || strings.HasPrefix(line, "CAPSA_TOKEN:") {
			return true, nil
		}
	}
	return false, nil
}

// capsaPath is where the capsa that runs now is. A client may start its
// servers with a bare PATH (a desktop app does), so a stdio entry names the
// binary by path, not as `capsa`.
func capsaPath() string {
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		return serverName
	}
	return exe
}

// bearer is the one header capsa takes.
func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// envArgs is a stdio entry's environment as repeated flag arguments.
func envArgs(flag string, env map[string]string) []string {
	out := make([]string, 0, 2*len(envOrder))
	for _, k := range envOrder {
		out = append(out, flag, k+"="+env[k])
	}
	return out
}

// shJoin is a command's arguments as the line that runs them.
func shJoin(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = shQuote(a)
	}
	return strings.Join(parts, " ")
}

// ---------------------------------------------------------------------------
// --apply: the client's own command
// ---------------------------------------------------------------------------

// applyEnvKeys is the whole environment a client's command runs with: PATH,
// to find what it starts, and HOME, for the file it writes — never capsa's
// own (a CAPSA_TOKEN of the shell, the keys of the configuration).
var applyEnvKeys = []string{"PATH", "HOME"}

// appliedLines is how many of the client's last lines a failed apply shows.
const appliedLines = 5

// maskedToken stands for the token where an applied command or a client's
// line is shown.
const maskedToken = "<token>"

// applied is what --apply ran for a token: the client's own command, as run
// (the token masked), how it ended, and what the entry still needs.
type applied struct {
	Command  string   `json:"command"`
	ExitCode int      `json:"exit_code"`
	Place    string   `json:"place"`
	Env      []string `json:"env,omitempty"` // the variables the entry reads from the client's environment
	Note     string   `json:"note,omitempty"`
	Output   string   `json:"output,omitempty"` // the client's last lines, when it failed: the token redacted
}

// applyContext is the context the wait on a client's command runs under —
// the house's pattern of `serve`: cancelled by SIGINT or SIGTERM, so an
// interrupt stops the command instead of ending capsa, and the token — shown
// once, and kept nowhere but as a hash — is printed before the command
// returns its error. The command defers the stop to its own return: the
// guard stands while the document is printed. A test replaces it with a
// context it cancels itself: no test sends a signal.
var applyContext = func(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
}

// applyWaitDelay bounds the wait for the client's output once its command has
// ended or been stopped: a child of the client's — a wrapper's — that holds
// the output open would hold the wait, and with it the print of the token,
// until it ended. A test shortens it.
var applyWaitDelay = 2 * time.Second

// applyEntry runs the client's own command for a minted token: the vendor's
// command with the reference it documents in the place of the token — the
// token is then in neither the command line nor the file — or with the token
// itself where it documents none. A client that is not on PATH, or that
// cannot start, runs nothing: the note says so, and the answer is nil. A
// client that exits non-zero, or is stopped by an interrupt, is an error
// after the fact: the answer says how it ended.
func applyEntry(ctx context.Context, e *clientEntry, plaintext string) (*applied, string, error) {
	x := clientArgs{url: e.url, exe: e.exe, token: plaintext}
	if e.client.reference != "" {
		x.token = e.client.reference
	}
	if e.transport == transportStdio {
		x.env = map[string]string{"ENV_FILE": e.envFile, tokenEnv: x.token}
	}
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
		// The client ended well, and a child of its held the output open past
		// the bound: the wait is over, and what was read is the answer.
		err = nil
	}
	_, exited := errors.AsType[*exec.ExitError](err)
	if err != nil && !exited {
		// Not an exit: the command was found and did not start — or the
		// wait was interrupted before it could.
		note := notRunNote(ctx, argv[0], err, plaintext)
		return nil, note, errors.New(note)
	}
	ap.ExitCode = exitStatus(err)
	if ap.ExitCode != exitOK {
		ap.Output = mask(lastLines(string(out)), plaintext)
	}
	switch {
	case ctx.Err() != nil:
		// The wait was interrupted: the command was stopped, or had just
		// ended. The answer says which, and the command fails either way.
		return ap, "", fmt.Errorf("interrupted while %s ran: the entry is in client_config — add it by hand", argv[0])
	case ap.ExitCode != exitOK:
		return ap, "", fmt.Errorf("%s exited %d: the entry is in client_config — add it by hand", argv[0], ap.ExitCode)
	}
	return ap, "", nil
}

// notRunNote says a command that was found did not run — why, with the
// token nowhere in it — and that the entry is to be added by hand.
func notRunNote(ctx context.Context, name string, err error, plaintext string) string {
	why := mask(err.Error(), plaintext)
	if ctx.Err() != nil {
		why = "interrupted before it started"
	}
	return fmt.Sprintf("%s did not run: %s — add the entry in client_config by hand", name, why)
}

// exitStatus is the exit status of a run command that ended: the code an
// ExitError carries — -1 when a signal stopped it — and 0 for one that ended
// well. It is read on the exit path alone: a command that did not start has
// no status, and is answered `applied: null`.
func exitStatus(err error) int {
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode()
	}
	return exitOK
}

// envOf is a child's environment: the named variables of capsa's own, set
// alone, and nothing else.
func envOf(keys []string) []string {
	var out []string
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// lastLines is the end of a client's output, trimmed: what explains a
// failure is at its end.
func lastLines(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > appliedLines {
		lines = lines[len(lines)-appliedLines:]
	}
	return strings.Join(lines, "\n")
}

// mask is s with the token's plaintext nowhere in it.
func mask(s, plaintext string) string {
	return strings.ReplaceAll(s, plaintext, maskedToken)
}

// nonEmpty keeps the notes that are set, for one sentence.
func nonEmpty(notes ...string) []string {
	var out []string
	for _, n := range notes {
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}

// shQuote quotes s for a POSIX shell when it holds a character the shell
// would read; a bare word stays bare.
func shQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n\"'`$\\|&;<>()*?[]{}#~!") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
