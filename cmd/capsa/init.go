package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The ports of a home capsa init makes, as the compose files publish them on
// loopback, and the bounds of its wait for the server.
const (
	initHTTPPort  = "8116"
	initHelixPort = "6969"

	// initReadyTimeout bounds how long capsa init waits for the HTTP server
	// after `up -d` — an image is pulled at the first start — and
	// initReadyEvery is how often it says so while it waits.
	initReadyTimeout = 2 * time.Minute
	initReadyEvery   = 10 * time.Second
	// initProbeEvery is how often readiness is probed between two lines: a
	// server that is up costs two requests.
	initProbeEvery = time.Second
)

// The modes of a home's server: `docker` — Compose starts capsa on a
// HelixDB server of its own — and `helix` — a server that already exists.
const (
	initModeDocker = "docker"
	initModeHelix  = "helix"
)

// The two tokens capsa init makes, and the audit actor of what it writes
// beside the login (the command line holds no token of its own).
const (
	initAdminToken = "admin"
	initAdminScope = "admin"
	initAgentToken = "agent"
	initAgentScope = "read,write"
	initActor      = "cli:init"
)

// The keys of the env file capsa init writes: the two addresses every later
// command needs, Compose's own (a project reads the .env of its directory),
// and — as they were in init's own environment — the settings a key may be
// among. No flag names a key, and no output shows one.
const (
	initKeyHTTPAddr  = "CAPSA_HTTP_ADDR"
	initKeyHelixURL  = "CAPSA_HELIX_URL"
	initKeyHelixKey  = "CAPSA_HELIX_API_KEY"
	initKeyHTTPPort  = "CAPSA_HTTP_PORT"
	initKeyHelixPort = "CAPSA_HELIX_PORT"
	initKeyImageTag  = "CAPSA_IMAGE_TAG"
	initKeyProfiles  = "COMPOSE_PROFILES"
	// initFromEnv is the prefix of the settings written from init's own
	// environment as they are: the embeddings ones.
	initFromEnv = "CAPSA_EMBEDDINGS_"
	// initLocalProfile is the Compose profile of the local embeddings model.
	initLocalProfile = "local-embeddings"
)

// The files of a home.
const (
	initEnvName      = ".env"
	initComposeName  = "compose.yaml"
	initHostName     = "docker-compose.host.yml"
	initUnitName     = "capsa.service"
	initBackupSuffix = ".bak"
	// initDefaultLogin is the console's login when the OS names no user.
	initDefaultLogin = "owner"
	// initPasswordLength is the length of a generated password.
	initPasswordLength = 24
)

// initDockerBinary is the Compose capsa init runs, and what its daemon is
// asked.
const (
	initDockerBinary = "docker"
	initServerInfo   = "{{.ServerVersion}}"
)

// newInitCmd is `capsa init`: one command from nothing to a working capsa —
// the home's env file, a server (Compose starts one, or a HelixDB server
// that exists is named) waited for, the console's login, two tokens, an
// import when a directory is given, and a client handed one of the tokens.
// It runs on a host, never in a container; it asks nothing but a password at
// a terminal, and generates one without a terminal.
func newInitCmd(c *cli) *cobra.Command {
	in := &initOptions{}
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Make a working capsa from nothing: the env file, a server, the console's login, two tokens, an import",
		Long: "The home is ~/.config/capsa (--home names another): the env file every later capsa command on this\n" +
			"host is given (ENV_FILE=<home>/.env); with --docker the two compose files too, and the server they\n" +
			"start; with --helix URL nothing is started, and a systemd user unit is written for capsa serve.\n" +
			"It makes the console's login — the password read with --password-stdin, or generated without a\n" +
			"terminal and shown once — and two tokens, admin and agent, shown once. A home that holds an env\n" +
			"file is written again with --yes alone. capsa stores plaintext: no key reaches a flag or the output.",
		Args: cobra.NoArgs,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			// The flags are parsed by now: a wrong invocation is answered
			// before anything is written or read — the configuration is the
			// home's own env file, read once it stands.
			return in.check()
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return c.init(cmd, in)
		},
	}
	cmd.Flags().StringVar(&in.home, "home", "", "the home of this installation: its env file (.env, mode 0600), the compose files, the user unit (default ~/.config/capsa)")
	cmd.Flags().BoolVar(&in.docker, "docker", false, "start capsa and a HelixDB server here with Docker Compose (the default when docker is on the PATH and its daemon answers)")
	cmd.Flags().StringVar(&in.helix, "helix", "", "a HelixDB server that already exists, as an http(s) URL: nothing is started, and a systemd user unit is written")
	cmd.Flags().StringVar(&in.httpPort, "http-port", initHTTPPort, "the port capsa answers on, on 127.0.0.1 (CAPSA_HTTP_PORT: the console and MCP at /mcp)")
	cmd.Flags().StringVar(&in.helixPort, "helix-port", initHelixPort, "the port the HelixDB server is published on, on 127.0.0.1 (CAPSA_HELIX_PORT; with --docker)")
	cmd.Flags().BoolVar(&in.localEmbeddings, "local-embeddings", false, "also start the local embeddings model (COMPOSE_PROFILES=local-embeddings: a 5 GB image is pulled at up)")
	cmd.Flags().StringVarP(&in.login, "login", "l", "", "the console's login (default: the OS user's name; none, "+initDefaultLogin+")")
	cmd.Flags().BoolVarP(&in.passwordStdin, "password-stdin", "p", false, "read the password from the first line of the standard input (default: a terminal asks twice; without one the password is generated and shown once)")
	cmd.Flags().StringVarP(&in.client, "client", "c", "", "also print the client's configuration for the agent token: "+strings.Join(clientNames(), ", "))
	cmd.Flags().StringVarP(&in.transport, "transport", "t", "", "http (the server at a URL) or stdio (the capsa mcp process); with --client")
	cmd.Flags().BoolVarP(&in.apply, "apply", "a", false, "run the client's own command to add the entry (with --client: "+strings.Join(appliedNames(), ", ")+")")
	cmd.Flags().StringVarP(&in.bundle, "bundle", "b", "", "also import this OKF bundle directory, as --slug")
	cmd.Flags().StringVarP(&in.slug, "slug", "s", "", "the slug of --bundle")
	cmd.Flags().StringArrayVarP(&in.exclude, "exclude", "e", nil, "with --bundle: leave what the pattern names out of the directory (repeatable)")
	cmd.Flags().BoolVarP(&in.wrap, "wrap", "w", false, "with --bundle: also import the plain markdown files as concepts with synthesized frontmatter")
	cmd.Flags().BoolVar(&in.allowSecrets, "allow-secrets", false, "with --bundle: store the directory although a line looks like a secret (the import refuses it otherwise)")
	cmd.Flags().BoolVarP(&in.yes, "yes", "y", false, "write the env file again when the home holds one: it is kept as a backup; the login and the tokens that exist are kept — and a compose file or a user unit that is not the binary's any more is written over (it is kept otherwise)")
	return cmd
}

// initOptions is what the flags of `capsa init` say.
type initOptions struct {
	home            string
	docker          bool
	helix           string
	httpPort        string
	helixPort       string
	localEmbeddings bool
	login           string
	passwordStdin   bool
	client          string
	transport       string
	apply           bool
	bundle          string
	slug            string
	exclude         []string
	wrap            bool
	allowSecrets    bool
	yes             bool
}

// check refuses a wrong invocation before anything is written or read: a
// container, two servers named, a port that is not one, a login that is not
// one, a bundle without its slug, and the client's flags as `token create`
// reads them.
func (in *initOptions) check() error {
	if inContainer(initRoot) {
		return usagef("capsa init runs on the host, not in a container")
	}
	if in.docker && in.helix != "" {
		return usagef("--docker and --helix name two servers: pass one")
	}
	if in.helix != "" && !httpURL(in.helix) {
		return usagef("--helix must be an http(s) URL with a host, got %q", initMaskURL(in.helix))
	}
	if in.localEmbeddings && in.helix != "" {
		return usagef("--local-embeddings starts a container with Compose: it goes with --docker")
	}
	if err := checkPorts(in.httpPort, in.helixPort); err != nil {
		return err
	}
	if in.login != "" && !service.ValidLogin(in.login) {
		return usagef("--login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-', got %q", in.login)
	}
	if (in.bundle == "") != (in.slug == "") {
		return usagef("--bundle and --slug go together")
	}
	if err := checkClientFlags(&in.client, &in.transport, ""); err != nil {
		return err
	}
	return checkApplyFlag(in.apply, in.client)
}

// checkPorts refuses a port that is not one, and one port for both servers:
// the compose files publish one on loopback, and the other binds loopback on
// the host's network.
func checkPorts(httpPort, helixPort string) error {
	for _, p := range []string{httpPort, helixPort} {
		if n, err := strconv.ParseUint(p, 10, 16); err != nil || n == 0 {
			return usagef("a port is 1 to 65535, got %q", p)
		}
	}
	if httpPort == helixPort {
		return usagef("--http-port and --helix-port are both %s: capsa and the HelixDB server would take the same port", httpPort)
	}
	return nil
}

// homePath is the home of this installation, absolute: --home's, or
// <the OS home>/.config/capsa.
func (in *initOptions) homePath() (string, error) {
	if in.home == "" {
		dir, err := os.UserHomeDir()
		if err != nil || dir == "" {
			return "", errors.New("the OS names no home directory: pass --home")
		}
		in.home = filepath.Join(dir, ".config", serverName)
	}
	abs, err := filepath.Abs(in.home)
	if err != nil {
		return "", fmt.Errorf("the home %s: %w", in.home, err)
	}
	return abs, nil
}

// initRoot is the filesystem capsa init looks for a container's markers
// under: the root. A test points it at a directory of its own.
var initRoot = "/"

// inContainer reports whether capsa runs in a container: Docker's and
// Podman's marker files under root, the one each keeps at its own root.
func inContainer(root string) bool {
	for _, marker := range []string{".dockerenv", "run/.containerenv"} {
		if _, err := os.Stat(filepath.Join(root, marker)); err == nil {
			return true
		}
	}
	return false
}

// serverMode is how this home gets its server: --docker's, --helix's, or —
// neither flag — Docker when its binary is on the PATH and its daemon
// answers. Neither possible is a usage error naming the two flags.
func (in *initOptions) serverMode(ctx context.Context, r initRunner) (string, error) {
	switch {
	case in.docker:
		return initModeDocker, nil
	case in.helix != "":
		return initModeHelix, nil
	}
	if err := r.Available(ctx); err != nil {
		return "", usagef("no server to work with: %v — pass --docker to start capsa and a HelixDB server here with Compose, "+
			"or --helix URL for a HelixDB server that already exists", err)
	}
	return initModeDocker, nil
}

// helixAddr is the HelixDB server of this home: the one Compose publishes on
// loopback, or the one --helix names, without a trailing slash.
func (in *initOptions) helixAddr() string {
	if in.helix != "" {
		return strings.TrimRight(in.helix, "/")
	}
	return "http://" + net.JoinHostPort(loopbackHost, in.helixPort)
}

// initProject is Compose's project of a home: the base name of its
// directory, and — as two homes may share one, and a project is its
// containers and volumes — eight hex digits of the absolute path's digest.
// A rerun of the same home selects the same project; another home never this
// one's. The name is kept to what Compose takes: lowercase letters, digits,
// `-` and `_`.
func initProject(home string) string {
	sum := sha256.Sum256([]byte(home))
	base := strings.ToLower(filepath.Base(home))
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, base) + "-" + hex.EncodeToString(sum[:4])
}

// initMaskURL is a server's address as capsa shows it — in a usage error and
// in the document: the password of a userinfo is ***, and a value that is
// not an http(s) URL with a host is not echoed at all. The env file alone
// holds the address as it was given.
func initMaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "(not an http(s) URL with a host)"
	}
	if _, ok := u.User.Password(); !ok {
		return raw
	}
	if i := strings.Index(raw, u.User.String()); i >= 0 {
		return raw[:i] + url.User(u.User.Username()).String() + ":***" + raw[i+len(u.User.String()):]
	}
	// The password was percent-encoded in the address: the masked form is
	// written as a URL encodes it, and still says nothing of the password.
	u.User = url.UserPassword(u.User.Username(), "***")
	return strings.Replace(u.String(), "%2A%2A%2A", "***", 1)
}

// initRunner is how capsa init reaches Docker: whether its daemon answers,
// and Compose run in the home, its output shown as it comes. A test records
// what was asked and answers what the test needs.
type initRunner interface {
	Available(ctx context.Context) error
	Up(ctx context.Context, dir, project string) error
}

// dockerCLI is the Docker of this machine.
type dockerCLI struct{}

// Available reports whether `docker` is on the PATH and its daemon answers.
func (dockerCLI) Available(ctx context.Context) error {
	path, err := exec.LookPath(initDockerBinary)
	if err != nil {
		return errors.New("`docker` is not on the PATH")
	}
	cmd := exec.CommandContext(ctx, path, "info", "--format", initServerInfo) // #nosec G204 -- `docker info`, arguments built here
	cmd.Env = dockerEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("`docker` is on the PATH but its daemon does not answer (%s)", lastLines(string(out)))
	}
	return nil
}

// Up runs `docker compose up -d` on the two files of the home, as the
// home's project (initProject): Compose reads the home's .env for its
// variables. What it prints goes to stderr as it comes.
func (dockerCLI) Up(ctx context.Context, dir, project string) error {
	path, err := exec.LookPath(initDockerBinary)
	if err != nil {
		return errors.New("`docker` is not on the PATH")
	}
	cmd := exec.CommandContext(ctx, path, "compose", "-p", project, "-f", initComposeName, "-f", initHostName, "up", "-d") // #nosec G204 -- Compose, arguments built here
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.Env = dockerEnv()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("docker compose up: %w", err)
	}
	return nil
}

// dockerEnv is the environment Docker runs under: the path, the home, a
// rootless daemon's runtime directory and Docker's own variables — nothing
// of capsa's, which the home's env file decides.
func dockerEnv() []string {
	out := envOf([]string{"PATH", "HOME", "XDG_RUNTIME_DIR"})
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "DOCKER_") {
			out = append(out, kv)
		}
	}
	return out
}

// envLine is one line of the env file: a key and its value as written.
type envLine struct{ key, value string }

// initEnv is the content of the env file: the two addresses every later
// command needs, Compose's variables — the ports, the profile, the image tag
// — and, as they were in init's own environment, the embeddings settings and
// the key of a server behind an authenticating proxy. No key is in it that
// was not in that environment — nor in the env file a rerun replaces (old):
// a setting that reached capsa by the file alone is written again, as the
// file held it. The environment's value stands over it when it has one: a
// key held empty is no value.
func initEnv(in *initOptions, mode, helixAddr string, environ []string, old []envLine) []envLine {
	lines := []envLine{{initKeyHelixURL, helixAddr}, {initKeyHTTPAddr, net.JoinHostPort(loopbackHost, in.httpPort)}}
	if mode == initModeDocker {
		lines = append(lines, envLine{initKeyHTTPPort, in.httpPort}, envLine{initKeyHelixPort, in.helixPort})
		if in.localEmbeddings {
			lines = append(lines, envLine{initKeyProfiles, initLocalProfile})
		}
	}
	var passed []envLine
	inEnv, empty := map[string]bool{}, map[string]bool{}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			inEnv[k], empty[k] = true, v == ""
		}
	}
	kept := map[string]envLine{}
	for _, l := range old {
		if initPassed(l.key, mode) && l.value != "" && (!inEnv[l.key] || empty[l.key]) {
			kept[l.key] = l
		}
	}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !initPassed(k, mode) {
			continue
		}
		if l, kept := kept[k]; kept && v == "" {
			v = l.value
		}
		passed = append(passed, envLine{k, v})
	}
	for k, l := range kept {
		if !inEnv[k] {
			passed = append(passed, l)
		}
	}
	slices.SortFunc(passed, func(a, b envLine) int { return strings.Compare(a.key, b.key) })
	return append(lines, passed...)
}

// initPassed is whether a setting reaches the env file as it was held — the
// embeddings ones in both modes, the image tag in Docker's, a server's key
// in the other.
func initPassed(key, mode string) bool {
	switch {
	case strings.HasPrefix(key, initFromEnv):
		return true
	case key == initKeyImageTag:
		return mode == initModeDocker
	case key == initKeyHelixKey:
		return mode == initModeHelix
	}
	return false
}

// oldEnv is the env file a rerun replaces, as it reads back, a line a key in
// key order. A file that does not parse answers nothing: none of it is
// written again.
func oldEnv(raw []byte) []envLine {
	m, err := godotenv.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	out := make([]envLine, 0, len(m))
	for k, v := range m {
		out = append(out, envLine{k, v})
	}
	slices.SortFunc(out, func(a, b envLine) int { return strings.Compare(a.key, b.key) })
	return out
}

// renderEnv is the env file's text: a comment saying what wrote it, then a
// line a key, each value bare or quoted as an env file reads it.
func renderInitEnv(lines []envLine) (string, error) {
	var b strings.Builder
	b.WriteString("# capsa: written by `capsa init`. The settings of every capsa command on this host\n" +
		"# (ENV_FILE=<this file>), and — with the compose files beside it — of Compose. capsa stores\n" +
		"# plaintext; the keys here are the ones the environment of capsa init held.\n")
	for _, l := range lines {
		v, err := envValue(l.key, l.value)
		if err != nil {
			return "", err
		}
		b.WriteString(l.key + "=" + v + "\n")
	}
	return b.String(), nil
}

// envValue is a value as an env file holds it: bare when it is a word an env
// file reads as itself, single-quoted otherwise. A value with a quote or a
// newline is refused: an env file is a line a key.
func envValue(key, v string) (string, error) {
	if strings.ContainsAny(v, "'\n\r") {
		return "", fmt.Errorf("%s cannot be written to the env file: a value with a quote or a newline is not an env file's line", key)
	}
	if v != "" && !strings.ContainsAny(v, " \t#\"$`\\") {
		return v, nil
	}
	return "'" + v + "'", nil
}

// initAgain is the rule of a home that holds an env file: refused (exit 1)
// unless --yes. It answers the file that stands — kept as
// .env.<the moment>.bak when the new one takes its place — for the settings
// a rerun writes again.
func initAgain(envPath string, yes bool) ([]byte, error) {
	raw, err := os.ReadFile(envPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // not there: written as new
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", envPath, err)
	}
	if !yes {
		return nil, fmt.Errorf("%s exists: a home that holds an env file is written again with --yes alone — the file is kept as a backup, the login and the tokens that exist are kept", envPath)
	}
	return raw, nil
}

// replaceEnvFile puts the env file in place, mode 0600 — it may hold a key.
// The new text is written whole to a temporary file first; then the file
// that stands, if one does, is kept as .env.<the moment>.bak and the
// temporary one takes its name — a write that fails leaves what stood. The
// backup's path is answered, empty when nothing stood.
func replaceEnvFile(path, text string, now func() time.Time) (backup string, err error) {
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	if err := writeNewFile(tmp, text, 0o600); err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err == nil {
		backup = path + "." + now().UTC().Format("20060102T150405Z") + initBackupSuffix
		if err := os.Rename(path, backup); err != nil {
			_ = os.Remove(tmp)
			return "", fmt.Errorf("keep %s as the backup: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		if backup != "" {
			return "", fmt.Errorf("write %s: %w — the file that stood is %s", path, err, backup)
		}
		return "", fmt.Errorf("write %s: %w", path, err)
	}
	return backup, nil
}

// writeNewFile writes a file that does not stand, with the mode given.
func writeNewFile(path, text string, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := f.WriteString(text); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// writeDefault puts a file of the binary's text in place: when one stands
// and differs from it, the file is kept — true is answered — unless yes.
func writeDefault(path, text string, yes bool) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && string(old) != text && !yes {
		return true, nil
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil { // #nosec G306 -- a compose file and the unit hold no secret
		return false, fmt.Errorf("write %s: %w", path, err)
	}
	return false, nil
}

// initComposeFiles is the two compose files of a home, out of the binary,
// in the order they are written.
var initComposeFiles = []struct{ name, text string }{
	{initComposeName, capsa.ComposeYAML},
	{initHostName, capsa.ComposeHostYAML},
}

// writeCompose writes the two compose files of a home, out of the binary. A
// file that stands and differs from the binary's is kept — its name is
// answered — unless yes: then it is written over. The env file decides
// whether the home was made before: without one, yes is what writes over.
func writeCompose(home string, yes bool) (kept []string, err error) {
	for _, f := range initComposeFiles {
		k, err := writeDefault(filepath.Join(home, f.name), f.text, yes)
		if err != nil {
			return kept, err
		}
		if k {
			kept = append(kept, f.name)
		}
	}
	return kept, nil
}

// writeUnit writes the systemd user unit of a home whose server is not
// Compose's: `capsa serve` — this binary, by its absolute path — under the
// home's env file. Enabled by nobody: the summary names the commands. A unit
// that stands and differs is kept unless yes, as the compose files are.
func writeUnit(path, envFile string, yes bool) (bool, error) {
	unit, err := initUnit(envFile, capsaPath())
	if err != nil {
		return false, err
	}
	return writeDefault(path, unit, yes)
}

// initUnit is the unit's text. A path with whitespace is refused: a unit's
// line is read as words. A `%` is doubled, as systemd reads it.
func initUnit(envFile, exe string) (string, error) {
	for _, p := range []string{envFile, exe} {
		if strings.ContainsAny(p, " \t\n\r") {
			return "", fmt.Errorf("a path with whitespace cannot be written to the user unit: %q — choose a home without", p)
		}
	}
	e, x := strings.ReplaceAll(envFile, "%", "%%"), strings.ReplaceAll(exe, "%", "%%")
	return "[Unit]\nDescription=capsa — a memory and knowledge base for AI agents (MCP at /mcp)\n" +
		"After=network-online.target\nWants=network-online.target\n\n" +
		"[Service]\nEnvironment=ENV_FILE=" + e + "\nEnvironmentFile=" + e + "\nExecStart=" + x + " serve\n" +
		"Restart=on-failure\nRestartSec=5\n\n[Install]\nWantedBy=default.target\n", nil
}

// initDocker is how capsa init reaches Docker; a test replaces it.
var initDocker initRunner = dockerCLI{}

// The readiness probe and the clock of the wait for the server; tests
// replace them — a probe that fails twice and answers, a clock that advances
// without waiting.
var (
	initProbe = readinessCheck
	initNow   = time.Now
	initAfter = time.After
)

// awaitReady waits for the HTTP server on addr — `ready`'s own probe — for
// at most initReadyTimeout: probed every initProbeEvery, a line on w when it
// starts to wait and one every initReadyEvery after. A server that never
// answers is an error naming the address and the last probe's reason.
func awaitReady(ctx context.Context, w io.Writer, probe func(string) error, addr string, now func() time.Time, after func(time.Duration) <-chan time.Time) error {
	_, _ = fmt.Fprintf(w, "waiting for capsa on %s (up to %s)\n", addr, initReadyTimeout)
	start := now()
	next := start.Add(initReadyEvery)
	for {
		err := probe(addr)
		if err == nil {
			return nil
		}
		t := now()
		if !t.Before(start.Add(initReadyTimeout)) {
			return fmt.Errorf("capsa did not answer on %s in %s — is the server running? (docker compose logs; or start the unit): %w", addr, initReadyTimeout, err)
		}
		if !t.Before(next) {
			_, _ = fmt.Fprintf(w, "still waiting for capsa on %s: %s\n", addr, t.Sub(start).Round(time.Second))
			next = next.Add(initReadyEvery)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("interrupted: %w", ctx.Err())
		case <-after(initProbeEvery):
		}
	}
}

// init is `capsa init`: the steps in their order, each leaving what stands
// when it fails. The document is printed whatever happens — with `stopped`,
// the step it stopped at — and the command exits 1.
func (c *cli) init(cmd *cobra.Command, in *initOptions) error {
	home, err := in.homePath()
	if err != nil {
		return err
	}
	envPath := filepath.Join(home, initEnvName)
	mode, err := in.serverMode(cmd.Context(), initDocker)
	if err != nil {
		return err
	}
	old, err := initAgain(envPath, in.yes)
	if err != nil {
		return err
	}
	helixAddr := in.helixAddr()
	lines := initEnv(in, mode, helixAddr, os.Environ(), oldEnv(old))
	text, err := renderInitEnv(lines)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("the home: %w", err)
	}
	// The env file stands from here: a step that fails leaves it.
	backup, err := replaceEnvFile(envPath, text, time.Now)
	if err != nil {
		return err
	}
	doc := &initDoc{Home: home, EnvFile: envPath, Backup: backup, Embeddings: in.embeddings(lines),
		Tokens: []initTokenView{}, Imports: []initImportView{}}
	stop := func(step string, err error) error {
		doc.Stopped = step
		printInitDoc(cmd, doc)
		return fmt.Errorf("init stopped at %s: %w", step, err)
	}
	httpAddr := net.JoinHostPort(loopbackHost, in.httpPort)
	doc.Server = initServerView{Mode: mode, URL: initMaskURL(helixAddr), ConsoleURL: consoleAddress(httpAddr)}
	if mode == initModeDocker {
		doc.Server.Project = initProject(home)
	}
	// The configuration is the file's, as every command's is.
	if err := os.Setenv("ENV_FILE", envPath); err != nil {
		return stop("configuration", err)
	}
	if err := c.load(cmd.Name()); err != nil {
		return stop("configuration", err)
	}
	switch mode {
	case initModeDocker:
		kept, err := writeCompose(home, in.yes)
		doc.Server.Kept = kept
		if err != nil {
			return stop("compose files", err)
		}
		if err := initDocker.Up(cmd.Context(), home, doc.Server.Project); err != nil {
			return stop("compose", err)
		}
		if err := awaitReady(cmd.Context(), cmd.ErrOrStderr(), initProbe, httpAddr, initNow, initAfter); err != nil {
			return stop("ready", err)
		}
	default:
		if err := c.awaitHelix(cmd, in, envPath, doc, stop); err != nil {
			return err
		}
	}
	svc, err := c.service()
	if err != nil {
		return stop("service", err)
	}
	return c.initWrites(cmd, in, svc, doc, stop)
}

// awaitHelix waits for the server --helix names — `serve`'s own wait, through
// the configuration's door — and writes the user unit of a home whose server
// runs on this host.
func (c *cli) awaitHelix(cmd *cobra.Command, in *initOptions, envPath string, doc *initDoc, stop func(string, error) error) error {
	doc.Server.Unit = filepath.Join(doc.Home, initUnitName)
	client, err := c.cfg.NewClient()
	if err != nil {
		return stop("server", err)
	}
	err = waitReady(cmd.Context(), client)
	_ = client.Close()
	if err != nil {
		return stop("ready", err)
	}
	kept, err := writeUnit(doc.Server.Unit, envPath, in.yes)
	if kept {
		doc.Server.Kept = []string{initUnitName}
	}
	if err != nil {
		return stop("unit", err)
	}
	return nil
}

// initWrites is what `capsa init` writes through the service: the console's
// login, the two tokens, the import, the client's entry — last, as the one
// step that can be done again with what the document shows. The interrupt
// guard stands from before the login is made until the document is printed,
// on every return path: an interrupt ends the step that runs, never the
// print of what is shown once.
func (c *cli) initWrites(cmd *cobra.Command, in *initOptions, svc *service.Service, doc *initDoc, stop func(string, error) error) error {
	ctx, stopGuard := applyContext(cmd.Context())
	defer stopGuard()
	users, err := svc.ListUsers(ctx)
	if err != nil {
		return stop("login", err)
	}
	if err := initLogin(ctx, svc, in, users, doc); err != nil {
		return stop("login", err)
	}
	tokens, err := svc.ListTokens(ctx)
	if err != nil {
		return stop("tokens", err)
	}
	agentToken, err := initTokens(ctx, svc, tokens, doc)
	if err != nil {
		return stop("tokens", err)
	}
	if in.bundle != "" {
		if err := initImport(ctx, cmd, in, svc, doc); err != nil {
			return err
		}
	}
	if in.client != "" {
		if err := c.initClient(ctx, in, agentToken, doc); err != nil {
			return stop("client", err)
		}
	}
	printInitDoc(cmd, doc)
	return nil
}

// initImport imports the directory through `capsa import`'s door. A refused
// import undoes nothing that stands: the document is printed — the tokens
// are in it, shown once — each finding on stderr, never a value, and the
// command exits 1.
func initImport(ctx context.Context, cmd *cobra.Command, in *initOptions, svc *service.Service, doc *initDoc) error {
	imp := initImportView{Slug: in.slug, Dir: in.bundle}
	st, err := svc.ImportBundleWith(ctx, initActor, in.bundle, in.slug, service.ImportOptions{Wrap: in.wrap, Exclude: in.exclude, AllowSecrets: in.allowSecrets})
	if st != nil {
		imp.Complete, imp.Stats = st.Complete, st
	}
	doc.Imports = append(doc.Imports, imp)
	if err != nil {
		doc.Stopped = "import"
		if gate, refused := errors.AsType[*service.SecretsError](err); refused {
			noteSecrets(cmd.ErrOrStderr(), gate)
		}
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "the way back in: --allow-secrets to store the directory as written, or `capsa import` on it")
		printInitDoc(cmd, doc)
		return fmt.Errorf("init stopped at import: %w", err)
	}
	noteLint(cmd.ErrOrStderr(), st.Lint)
	return nil
}

// initLogin makes the console's login unless it exists — kept, as on a rerun
// with --yes. The password is read as `user add` reads it, or generated
// without a terminal, and then shown once.
func initLogin(ctx context.Context, svc *service.Service, in *initOptions, users []store.User, doc *initDoc) error {
	login := in.login
	if login == "" {
		if u, err := user.Current(); err != nil || !service.ValidLogin(u.Username) {
			login = initDefaultLogin
		} else {
			login = u.Username
		}
	}
	if i := slices.IndexFunc(users, func(u store.User) bool { return u.Login == typedLogin(login) }); i >= 0 {
		doc.Login, doc.LoginKept = users[i].Login, true
		return nil
	}
	password, generated, err := initPassword(in.passwordStdin)
	if err != nil {
		return err
	}
	u, err := svc.AddUser(ctx, cliUser, login, password)
	if err != nil {
		return fmt.Errorf("user add: %w", err)
	}
	doc.Login = u.Login
	if generated {
		doc.Password = password
	}
	return nil
}

// initTokens makes the two tokens unless one of the name exists and is
// active — kept, its secret shown once at its making. A name that belongs
// to a revoked token is refused: capsa init makes no second token of that
// name, and the refusal names the way back in. The agent token's plaintext
// is answered for the client, empty when it was kept.
func initTokens(ctx context.Context, svc *service.Service, tokens []store.Token, doc *initDoc) (string, error) {
	var agent string
	for _, t := range []struct{ name, scopes string }{{initAdminToken, initAdminScope}, {initAgentToken, initAgentScope}} {
		i := slices.IndexFunc(tokens, func(x store.Token) bool { return x.Name == t.name })
		switch {
		case i >= 0 && tokens[i].Active():
			doc.Tokens = append(doc.Tokens, initTokenView{Name: tokens[i].Name, Scopes: tokens[i].Scopes, Kept: true})
			continue
		case i >= 0:
			return "", fmt.Errorf("the token %s exists and is revoked, and its name stays taken: `capsa token create --name <another name> --scopes %s` makes one to use", t.name, t.scopes)
		}
		plaintext, tok, err := svc.CreateTokenWithGroups(ctx, initActor, t.name, split(t.scopes), nil, nil)
		if err != nil {
			return "", fmt.Errorf("token create %s: %w", t.name, err)
		}
		doc.Tokens = append(doc.Tokens, initTokenView{Name: tok.Name, Scopes: tok.Scopes, Token: plaintext})
		if t.name == initAgentToken {
			agent = plaintext
		}
	}
	return agent, nil
}

// initClient hands the agent token to the client: the entry `token create
// --client` prints, applied with the client's own command under --apply —
// under the guard of the command (ctx), a guard of its own for the wait, so
// the interrupt that stops the client's command does not end capsa.
func (c *cli) initClient(ctx context.Context, in *initOptions, agentToken string, doc *initDoc) error {
	if agentToken == "" {
		doc.Client = &clientConfig{Client: in.client, Note: "the token agent exists and is kept: its secret was shown once, at its making — " +
			"`capsa token create --client …` makes one to hand over"}
		return errors.New("the agent token exists: nothing was handed to the client")
	}
	entry, err := planClientEntry(in.client, in.transport, "", c)
	if err != nil {
		return err
	}
	cfg := entry.forToken(agentToken)
	doc.Client = &cfg
	if !in.apply {
		return nil
	}
	ctx, stopGuard := applyContext(ctx)
	defer stopGuard()
	doc.Applied, _, err = applyEntry(ctx, entry, agentToken)
	return err
}

// initPassword is the password of the console's login: with
// --password-stdin the first line of the standard input, as `user add` reads
// it; at a terminal, typed twice; without a terminal and without the flag,
// generated — and then shown once, in the document.
func initPassword(fromStdin bool) (password string, generated bool, err error) {
	if fromStdin || term.IsTerminal(int(os.Stdin.Fd())) {
		password, err = readPassword(fromStdin)
		return password, false, err
	}
	if password, err = initGeneratePassword(); err != nil {
		return "", false, err
	}
	return password, true, nil
}

// initGeneratePassword makes a password: a test replaces it.
var initGeneratePassword = generatePassword

// generatePassword is initPasswordLength letters and digits of crypto/rand.
func generatePassword() (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	out := make([]byte, initPasswordLength)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", fmt.Errorf("generate the password: %w", err)
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out), nil
}

// embeddings says what the env file holds for the vectors: `set` — an
// endpoint of init's environment — `local` — the Compose profile — or
// `none`: search by words alone until an endpoint is added.
func (in *initOptions) embeddings(lines []envLine) string {
	for _, l := range lines {
		if l.key == initFromEnv+"BASE_URL" && l.value != "" {
			return "set"
		}
	}
	if in.localEmbeddings {
		return "local"
	}
	return "none"
}

// printInitDoc prints the document on stdout and, on stderr, what a person
// reads next: the home, where the console is, the login, what is not there
// yet, and the next command. No secret is on stderr: the password generated
// and the tokens are in the document, shown once.
func printInitDoc(cmd *cobra.Command, doc *initDoc) {
	printJSON(doc)
	w := cmd.ErrOrStderr()
	env := "ENV_FILE=" + shQuote(doc.EnvFile)
	_, _ = fmt.Fprintf(w, "home: %s — every later capsa command on this host: %s\n", doc.Home, env)
	_, _ = fmt.Fprintf(w, "console: %s — sign in as %s", doc.Server.ConsoleURL, doc.Login)
	if doc.Server.Mode == initModeHelix {
		_, _ = fmt.Fprintf(w, " (once the server runs: systemctl --user link %s && systemctl --user enable --now capsa)", shQuote(doc.Server.Unit))
	}
	_, _ = fmt.Fprintln(w)
	switch doc.Embeddings {
	case "none":
		_, _ = fmt.Fprintf(w, "embeddings: none set — search is by words alone until CAPSA_EMBEDDINGS_BASE_URL, CAPSA_EMBEDDINGS_MODEL "+
			"(and CAPSA_EMBEDDINGS_API_KEY, for a hosted one) are in %s; then %s capsa index\n", initEnvName, env)
	case "local":
		_, _ = fmt.Fprintf(w, "embeddings: the local model of the %s profile, for the server in the container — a CLI on this host embeds with it "+
			"once CAPSA_EMBEDDINGS_BASE_URL=http://%s:8081/v1 is in the env file\n", initLocalProfile, loopbackHost)
	}
	shown := "shown once, in the document"
	if slices.ContainsFunc(doc.Tokens, func(t initTokenView) bool { return t.Kept }) {
		shown = "those that existed are kept; the others shown once, in the document"
	}
	_, _ = fmt.Fprintf(w, "tokens: %s\n", shown)
	if doc.Stopped != "" {
		_, _ = fmt.Fprintf(w, "stopped at %s: the env file stands — %s capsa doctor says what is missing\n", doc.Stopped, env)
		return
	}
	_, _ = fmt.Fprintf(w, "next: %s capsa doctor\n", env)
}

// initDoc is the document `capsa init` prints: the home and its env file,
// the server, the console's login (the password when capsa generated it —
// shown once), the tokens (shown once), the client's entry when one was
// asked for, the import, and the step it stopped at, when one failed.
type initDoc struct {
	Home       string           `json:"home"`
	EnvFile    string           `json:"env_file"`
	Backup     string           `json:"backup,omitempty"`
	Server     initServerView   `json:"server"`
	Embeddings string           `json:"embeddings"`
	Login      string           `json:"login,omitempty"`
	LoginKept  bool             `json:"login_kept,omitempty"`
	Password   string           `json:"password,omitempty"`
	Tokens     []initTokenView  `json:"tokens"`
	Client     *clientConfig    `json:"client,omitempty"`
	Applied    *applied         `json:"applied,omitempty"`
	Imports    []initImportView `json:"imports"`
	Stopped    string           `json:"stopped,omitempty"`
}

// initServerView is the server of a home: how it runs, where the HelixDB
// server and the console are (the address without its password), and —
// Compose's project, or the user unit. Kept names the files of the home
// that stood and were not the binary's, and were left as they were.
type initServerView struct {
	Mode       string   `json:"mode"`
	URL        string   `json:"url"`
	ConsoleURL string   `json:"console_url"`
	Project    string   `json:"project,omitempty"`
	Unit       string   `json:"unit,omitempty"`
	Kept       []string `json:"kept,omitempty"`
}

// initTokenView is a token of the document: its secret when capsa made it —
// shown once — and `kept` when it existed.
type initTokenView struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
	Token  string   `json:"token,omitempty"`
	Kept   bool     `json:"kept,omitempty"`
}

// initImportView is the import of the document: the stats when something
// was stored, and false in `complete` when the run stopped.
type initImportView struct {
	Slug     string               `json:"slug"`
	Dir      string               `json:"dir"`
	Complete bool                 `json:"complete"`
	Stats    *service.ImportStats `json:"stats,omitempty"`
}
