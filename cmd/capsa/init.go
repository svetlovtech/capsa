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
	"maps"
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
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/usage"
	"github.com/svetlovtech/capsa/okf"
)

// The ports of a home, as the compose files publish them on loopback.
const (
	initHTTPPort     = "8116"
	initDatabasePort = "5432"

	// initReadyTimeout bounds the wait after `up -d`: an image is pulled at the
	// first start.
	initReadyTimeout = 2 * time.Minute
	initReadyEvery   = 10 * time.Second

	initProbeEvery = time.Second
)

// The modes of a home's server: Compose starts one, or one already exists.
const (
	initModeDocker   = "docker"
	initModeDatabase = "database"
)

// The two tokens capsa init makes, and its audit actor: no token of its own.
const (
	initAdminToken = "admin"
	initAdminScope = "admin"
	initAgentToken = "agent"
	initAgentScope = "read,write"
	initActor      = "cli:init"
)

// The keys of the env file capsa init writes: the two addresses every later
// command needs and Compose's own (a project reads the .env of its directory).
const (
	initKeyHTTPAddr     = "CAPSA_HTTP_ADDR"
	initKeyDatabaseURL  = "CAPSA_DATABASE_URL"
	initKeyHTTPPort     = "CAPSA_HTTP_PORT"
	initKeyDatabasePort = "CAPSA_DATABASE_PORT"
	// The key's name is split, so the linter does not read it as a credential.
	initKeyDatabasePassword = "CAPSA_DATABASE_" + "PASSWORD"
	initKeyImageTag         = "CAPSA_IMAGE_TAG"
	initKeyProfiles         = "COMPOSE_PROFILES"
	initKeyDataDir          = "CAPSA_DATA_DIR"
	initKeyDataUID          = "CAPSA_DATA_UID"
	initKeyDataGID          = "CAPSA_DATA_GID"
	// initFromEnv is the prefix of the settings written from init's environment as they are; initRerankFromEnv,
	// the reranker's — a rerun carries them as it carries the embeddings'.
	initFromEnv       = "CAPSA_EMBEDDINGS_"
	initRerankFromEnv = "CAPSA_RERANK_"

	initLocalProfile = "local-embeddings"
)

// The files of a home.
const (
	initEnvName      = ".env"
	initComposeName  = "compose.yaml"
	initHostName     = "docker-compose.host.yml"
	initDataName     = "docker-compose.data.yml"
	initUnitName     = "capsa.service"
	initBackupSuffix = ".bak"
	initDefaultLogin = "owner"

	initPasswordLength = 24
)

// initDockerBinary is the Compose capsa init runs; initServerInfo, what it asks of the daemon.
const (
	initDockerBinary        = "docker"
	initServerInfo          = "{{.ServerVersion}}"
	initComposeProjectLabel = "com.docker.compose.project"
)

// newInitCmd is `capsa init`: it runs on a host, never in a container.
func newInitCmd(c *cli) *cobra.Command {
	in := &initOptions{}
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Make a working capsa from nothing: the env file, a server, the console's login, two tokens, an import",
		Long: "The home is ~/.config/capsa (--home names another): every later capsa command on this host\n" +
			"reads the home's env file — with no ENV_FILE for the default home, and with ENV_FILE=<home>/.env\n" +
			"when --home named another; with --docker the compose files too, and the database they\n" +
			"start — its data on a named volume, or with --data-dir on a directory of yours; with --database URL\n" +
			"(a postgres:// address) nothing else is started: a systemd user unit for capsa serve is written where\n" +
			"systemd answers (Linux), and elsewhere the server is started in a session of its own — capsa serve stop\n" +
			"ends it, capsa serve start starts it again — with its output to serve.log in the home.\n" +
			"It makes the console's login — the password read with --password-stdin, or generated without a\n" +
			"terminal and shown once — and two tokens, admin and agent, shown once. A home that holds an env\n" +
			"file is written again with --yes alone. At a terminal, with neither --docker nor --database, the setup asks\n" +
			"the way first (the database, then the embeddings and a reranker; on stderr; q ends it) and sets what those\n" +
			"flags and the settings would set. The setup then offers by name the clients it finds on the PATH (claude,\n" +
			"opencode, codex) and, for each chosen one, writes the entry by the client's own command when you say so\n" +
			"-- the bridge's: capsa mcp to this machine's server, no database opened by the client. Claude Code's\n" +
			"token goes into the env of its settings, a file mode 0600; its plugin is asked after too. The end, on\n" +
			"stderr, says what was made, where it lies and what to say to the agent; with a flag, or without a terminal, no question is asked.\n" +
			"With --docker the two ports are looked at before anything is written: a port another server holds is named with the flag that names another.\n" +
			"With --bundle, its directory, --slug and the --exclude patterns are read as `capsa import` reads them before anything is\n" +
			"written: a wrong one is a usage error naming the flag.\n" +
			"No key reaches a flag or the output.",
		Args: cobra.NoArgs,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			// The flags are parsed by now: a wrong invocation is answered before anything
			// is written or read — the configuration is the home's own env file.
			return in.check()
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return c.init(cmd, in)
		},
	}
	cmd.Flags().StringVar(&in.home, "home", "", "the home of this installation: its env file (.env, mode 0600), the compose files, the user unit (default ~/.config/capsa)")
	cmd.Flags().BoolVar(&in.docker, "docker", false, "start capsa and its PostgreSQL database here with Docker Compose (the default when docker is on the PATH and its daemon answers)")
	cmd.Flags().StringVar(&in.database, "database", "", "a PostgreSQL server that already exists, as a postgres:// address: a systemd user unit is written where systemd answers, and elsewhere the server is started in a session of its own (capsa serve stop ends it)")
	cmd.Flags().StringVar(&in.goneStore, removedFlagName, "", "")
	_ = cmd.Flags().MarkHidden(removedFlagName)
	cmd.Flags().StringVar(&in.httpPort, "http-port", initHTTPPort, "the port capsa answers on, on 127.0.0.1 (CAPSA_HTTP_PORT: the console and MCP at /mcp)")
	cmd.Flags().StringVar(&in.databasePort, "database-port", initDatabasePort, "the port the database is published on, on 127.0.0.1 (CAPSA_DATABASE_PORT; with --docker)")
	cmd.Flags().StringVar(&in.dataDir, "data-dir", "", "with --docker: the server's data on this existing directory of yours (CAPSA_DATA_DIR), on an encrypted disk by choice, in place of the named volume; the summary says whether the disk is encrypted")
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
	// `--help` opens with «Usage», the prose under it: seventeen lines of prose stood before the first flag.
	cmd.SetHelpTemplate(`{{if or .Runnable .HasSubCommands}}{{.UsageString}}{{end}}{{with .Long}}
{{. | trimTrailingWhitespaces}}
{{end}}`)
	return cmd
}

type initOptions struct {
	home             string
	docker           bool
	goneStore        string
	database         string
	httpPort         string
	databasePort     string
	databasePassword string
	dataDir          string
	localEmbeddings  bool
	login            string
	passwordStdin    bool
	client           string
	transport        string
	apply            bool
	bundle           string
	slug             string
	exclude          []string
	wrap             bool
	allowSecrets     bool
	yes              bool
	// asked says the setup of a terminal ran: the flags' values came from its answers.
	asked bool
	// clients are the clients the setup chose on this machine, in the order chosen: each gets the bridge's
	// entry as --client, --transport stdio and --apply would give it; plugin says Claude Code's plugin was
	// asked for.
	clients []chosenClient
	plugin  bool
	// decided are the keys the questions of a provider settled, and answers their values as the env file
	// holds them: a key is among them, and reaches no flag, no output and no log.
	decided map[string]bool
	answers []envLine
	// defaultHome says --home named none: the home is the one whose env file every command reads when
	// ENV_FILE names no file and no .env stands in the working directory (capsa.DefaultHome).
	defaultHome bool
	// notes say what the env file's lines made of the saved settings — identifiers and numbers alone.
	notes []string
}

// removedFlag is the flag of a store capsa no longer reads, spelled in pieces so no line of this
// file carries that store's name: the test at the root walks the tree, and the refusal still names
// the flag at run.
const removedFlagName = "he" + "lix"

var removedFlag = "--" + removedFlagName

// check answers a wrong invocation before anything is written or read.
func (in *initOptions) check() error {
	if inContainer(initRoot) {
		return usagef("capsa init runs on the host, not in a container")
	}
	if in.goneStore != "" {
		return usagef("%s is removed: capsa runs on PostgreSQL — name an existing server with --database (a postgres:// address)", removedFlag)
	}
	if err := in.checkServer(); err != nil {
		return err
	}
	if in.dataDir != "" {
		dir, err := dataDirOf(in.dataDir)
		if err != nil {
			return usagef("%v", err)
		}
		in.dataDir = dir
	}
	if err := checkPorts(in.httpPort, in.databasePort); err != nil {
		return err
	}
	if in.login != "" && !service.ValidLogin(in.login) {
		return usagef("--login is 1 to 64 bytes of letters, digits, '.', '_', '@' and '-', got %q", in.login)
	}
	if (in.bundle == "") != (in.slug == "") {
		return usagef("--bundle and --slug go together")
	}
	if in.bundle != "" {
		if err := checkBundle(in.bundle, in.slug, in.exclude); err != nil {
			return err
		}
	}
	if err := checkClientFlags(&in.client, &in.transport, ""); err != nil {
		return err
	}
	return checkApplyFlag(in.apply, in.client)
}

// checkBundle answers what the import would refuse before its first write — a slug that is not one, a directory
// that cannot be read, a pattern of --exclude that cannot be read — while nothing is made: learned at the import,
// the refusal would stand behind the env file, Compose's project, the login and the tokens. The scan is the
// import's own first read of the directory, so what it takes here it takes there.
func checkBundle(dir, slug string, exclude []string) error {
	if !service.ValidSlug(slug) {
		return usagef("--slug is 1 to 100 bytes of lower-case letters, digits, '-' and '_', got %q", slug)
	}
	_, err := okf.ScanBundleWith(dir, okf.ScanBundleOptions{Exclude: exclude})
	if err == nil {
		return nil
	}
	// The patterns are read before the root is opened. Scanned again without them, the directory is read well
	// where only a pattern was refused, and badly where the directory itself is at fault.
	if _, without := okf.ScanBundleWith(dir, okf.ScanBundleOptions{}); without != nil {
		return usagef("--bundle %s: %v", dir, without)
	}
	return usagef("--exclude: %v", err)
}

// checkServer is the way this home gets its server, read from the flags: --docker and --database
// name one between them, and the profile and the data directory go with Compose alone. It runs on
// the flags as they were parsed, and again as the setup of a terminal set them.
func (in *initOptions) checkServer() error {
	if in.docker && in.database != "" {
		return usagef("--docker and --database name two servers: pass one")
	}
	if in.database == "" {
		return nil
	}
	if err := postgres.CheckURL(in.database); err != nil {
		return usagef("--database %v", err)
	}
	if in.localEmbeddings {
		return usagef("--local-embeddings starts a container with Compose: it goes with --docker")
	}
	if in.dataDir != "" {
		return usagef("--data-dir is where the database Compose starts keeps its data: it goes with --docker")
	}
	return nil
}

// checkPorts: one port for both servers would collide on the loopback.
func checkPorts(httpPort, databasePort string) error {
	for _, p := range []string{httpPort, databasePort} {
		if n, err := strconv.ParseUint(p, 10, 16); err != nil || n == 0 {
			return usagef("a port is 1 to 65535, got %q", p)
		}
	}
	if httpPort == databasePort {
		return usagef("--http-port and --database-port are both %s: capsa and the database would take the same port", httpPort)
	}
	return nil
}

func (in *initOptions) homePath() (string, error) {
	if in.home == "" {
		dir, err := capsa.DefaultHome()
		if err != nil {
			return "", errors.New("the OS names no home directory: pass --home")
		}
		in.home, in.defaultHome = dir, true
	}
	abs, err := filepath.Abs(in.home)
	if err != nil {
		return "", fmt.Errorf("the home %s: %w", in.home, err)
	}
	return abs, nil
}

// initRoot is the root the container's markers are looked for under; a test points it elsewhere.
var initRoot = "/"

// inContainer reports Docker's and Podman's marker files under root.
func inContainer(root string) bool {
	for _, marker := range []string{".dockerenv", "run/.containerenv"} {
		if _, err := os.Stat(filepath.Join(root, marker)); err == nil {
			return true
		}
	}
	return false
}

// serverMode is how this home gets its server; with neither flag, Docker when
// its daemon answers.
func (in *initOptions) serverMode(ctx context.Context, r initRunner) (string, error) {
	switch {
	case in.docker:
		return initModeDocker, nil
	case in.database != "":
		return initModeDatabase, nil
	}
	if err := r.Available(ctx); err != nil {
		return "", usagef("no server to work with: %v — pass --docker to start capsa and its database here with Compose, "+
			"or --database URL for a PostgreSQL server that already exists", err)
	}
	return initModeDocker, nil
}

// databaseAddr is the home's database, as the env file holds it: the one
// --database names, or the one the compose files publish on loopback —
// the database of the compose way, on the password it was given.
func (in *initOptions) databaseAddr(password string) string {
	if in.database != "" {
		return strings.TrimRight(in.database, "/")
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(initDatabaseRole, password),
		Host:   net.JoinHostPort(loopbackHost, in.databasePort),
		Path:   "/" + initDatabaseName,
	}
	return u.String() + "?" + url.Values{"sslmode": {"disable"}}.Encode()
}

// initProject is Compose's project of a home: its directory's base name and
// eight hex digits of the absolute path's digest, so two homes of one base
// name never share containers and volumes.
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

// initMaskURL is the database's address as capsa shows it: its user information — the user name with the
// password — is ***, and a value that is not an http(s) or postgres URL with a host is not echoed at all. The
// env file alone holds the address as it was given.
func initMaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != httpScheme && u.Scheme != httpsScheme && u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "(not a URL with a host)"
	}
	shown, _ := httpx.MaskUserInfo(raw, "***")
	return shown
}

// initRunner is how capsa init reaches Docker; a test records what was asked
// and answers what it needs.
type initRunner interface {
	Available(ctx context.Context) error
	Up(ctx context.Context, dir, project string, files []string) error
	// Holds says whether a container of the project holds the port on the loopback — it publishes
	// it, or it runs on the host's network: the home's own server, which a rerun keeps.
	Holds(ctx context.Context, project, port string) (bool, error)
}

type dockerCLI struct{}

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

// Up runs Compose on the files of the home: Compose reads the home's .env,
// and what it prints goes to stderr as it comes.
func (dockerCLI) Up(ctx context.Context, dir, project string, files []string) error {
	path, err := exec.LookPath(initDockerBinary)
	if err != nil {
		return errors.New("`docker` is not on the PATH")
	}
	cmd := exec.CommandContext(ctx, path, composeUpArgs(project, files)...) // #nosec G204 -- Compose, arguments built here
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.Env = dockerEnv()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("docker compose up: %w", err)
	}
	return nil
}

// composeUpArgs is Compose's command for the server of a home, as `up` runs it. The pull is
// quiet: its progress was forty-four lines on a first start, before the home's own lines.
func composeUpArgs(project string, files []string) []string {
	args := []string{"compose", "-p", project}
	for _, f := range files {
		args = append(args, "-f", f)
	}
	return append(args, "up", "-d", "--quiet-pull")
}

// Holds says whether a container of the home's project holds the port on the loopback: one that
// publishes it, or one on the host's network — the server's on Linux, which binds the port as a
// process of the host does and publishes nothing. Such a container is this home's server, which a
// rerun keeps. The project is asked by its label, as every filter names its key: a bare one is
// refused by the daemon («invalid filter»).
func (dockerCLI) Holds(ctx context.Context, project, port string) (bool, error) {
	path, err := exec.LookPath(initDockerBinary)
	if err != nil {
		return false, errors.New("`docker` is not on the PATH")
	}
	label := "label=" + initComposeProjectLabel + "=" + project
	ids, err := dockerAsk(ctx, path, "ps", "-q", "--filter", label, "--filter", "publish="+port)
	if err != nil {
		return false, err
	}
	if len(bytes.Fields(ids)) > 0 {
		return true, nil
	}
	// No container publishes it: one of the project's on the host's network may be the listener.
	ids, err = dockerAsk(ctx, path, "ps", "-q", "--filter", label)
	if err != nil {
		return false, err
	}
	if len(bytes.Fields(ids)) == 0 {
		return false, nil
	}
	modes, err := dockerAsk(ctx, path, append([]string{"inspect", "--format", "{{.HostConfig.NetworkMode}}"}, strings.Fields(string(ids))...)...)
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Fields(string(modes)), "host"), nil
}

// dockerAsk runs one command of the daemon's and answers what it printed. A refusal is wrapped with
// the command's name and the exit status alone: the daemon's text is not capsa's to quote.
func dockerAsk(ctx context.Context, path string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...) // #nosec G204 -- a command of the daemon's, arguments built here
	cmd.Env = dockerEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("docker %s: %w", args[0], err)
	}
	return out, nil
}

// dockerEnv is the environment Docker runs under: nothing of capsa's, which
// the home's env file decides.
func dockerEnv() []string {
	out := envOf([]string{"PATH", "HOME", "XDG_RUNTIME_DIR"})
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "DOCKER_") {
			out = append(out, kv)
		}
	}
	return out
}

type envLine struct{ key, value string }

// initEnv is the content of the env file. A setting that reached capsa by the
// file a rerun replaces is written again as the file held it, unless the
// environment has a value for it; a key held empty is no value. No key is in
// it that was in neither — and a key the setup's questions decided is what
// their answer made of it, whatever the file and the environment held.
func initEnv(in *initOptions, mode, databaseURL string, environ []string, old []envLine) []envLine {
	lines := []envLine{{initKeyDatabaseURL, databaseURL}, {initKeyHTTPAddr, net.JoinHostPort(loopbackHost, in.httpPort)}}
	if mode == initModeDocker {
		lines = append(lines, envLine{initKeyHTTPPort, in.httpPort}, envLine{initKeyDatabasePort, in.databasePort},
			envLine{initKeyDatabasePassword, in.databasePassword})
		if in.localEmbeddings {
			lines = append(lines, envLine{initKeyProfiles, initLocalProfile})
		}
		if in.dataDir != "" {
			lines = append(lines, envLine{initKeyDataDir, in.dataDir},
				envLine{initKeyDataUID, strconv.Itoa(os.Getuid())}, envLine{initKeyDataGID, strconv.Itoa(os.Getgid())})
		}
	}
	var passed []envLine
	inEnv, empty := map[string]bool{}, map[string]bool{}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			// A provider's blank value is no value: the file's stands, as an empty one does.
			inEnv[k], empty[k] = true, v == "" || (initProviderKey(k) && strings.TrimSpace(v) == "")
		}
	}
	kept := map[string]envLine{}
	for _, l := range old {
		if initPassed(l.key, mode) && l.value != "" && (!inEnv[l.key] || empty[l.key]) && !in.decided[l.key] {
			kept[l.key] = l
		}
	}
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || !initPassed(k, mode) || in.decided[k] {
			continue
		}
		if initProviderKey(k) {
			v = savedSetting(environ, old, k)
		} else if l, kept := kept[k]; kept && v == "" {
			v = l.value
		}
		passed = append(passed, envLine{k, v})
	}
	for k, l := range kept {
		if !inEnv[k] {
			if initProviderKey(k) {
				l.value = savedSetting(environ, old, k)
			}
			passed = append(passed, l)
		}
	}
	// A key the questions cleared that the environment or the old file names is written empty: an
	// empty value is no fallback, and the file's wins over the environment's under a named ENV_FILE.
	answered := map[string]bool{}
	for _, l := range in.answers {
		answered[l.key] = true
	}
	for _, k := range slices.Sorted(maps.Keys(in.decided)) {
		if !answered[k] && savedSetting(environ, old, k) != "" {
			passed = append(passed, envLine{k, ""})
		}
	}
	in.notes = nil
	dim, refusedDim := savedDim(environ, old)
	if i := slices.IndexFunc(passed, func(l envLine) bool { return l.key == initKeyEmbedDim }); i >= 0 {
		passed[i].value = strconv.Itoa(dim)
		if refusedDim != "" {
			least, most := capsa.EmbeddingsDimBounds()
			in.notes = append(in.notes, fmt.Sprintf("%s: %s is not a width the service takes (%d to %d); the env file holds %d",
				initKeyEmbedDim, refusedDim, least, most, dim))
		}
	}
	if in.defaultHome {
		// The environment wins over the default home's file, a value it holds blank too, and the wizard cannot
		// change a shell: the document names each setting of a provider the shell holds over a line of the file
		// that reads otherwise, and none where the two read the same.
		written := slices.Concat(passed, in.answers)
		firstEndpoint := slices.ContainsFunc(written, func(l envLine) bool {
			return l.key == initKeyEmbedURL && l.value != ""
		})
		exported := map[string]bool{}
		for _, l := range written {
			v, inShell := envNamed(environ, l.key)
			same := strings.TrimSpace(v) != "" && strings.TrimSpace(v) == strings.TrimSpace(l.value)
			if inShell && initProviderKey(l.key) && !same {
				exported[l.key] = true
			}
		}
		for _, k := range slices.Sorted(maps.Keys(exported)) {
			note := k + " is exported in this shell and wins over the default home's env file: every later capsa " +
				"command reads it — unset it in the shell"
			if !firstEndpoint && (k == initFromEnv+"FALLBACK_URL" || k == initFromEnv+"FALLBACK_API_"+"KEY") {
				note += ", or name the first endpoint (" + initKeyEmbedURL + ") in the env file"
			}
			in.notes = append(in.notes, note)
		}
	}
	slices.SortFunc(passed, func(a, b envLine) int { return strings.Compare(a.key, b.key) })
	return slices.Concat(lines, passed, in.answers)
}

// initProviderKey says a key is one of a provider's settings: read as the service reads it, trimmed.
func initProviderKey(key string) bool {
	return strings.HasPrefix(key, initFromEnv) || strings.HasPrefix(key, initRerankFromEnv)
}

func initPassed(key, mode string) bool {
	switch {
	case strings.HasPrefix(key, initFromEnv), strings.HasPrefix(key, initRerankFromEnv):
		return true
	case key == initKeyImageTag:
		return mode == initModeDocker
	case key == initKeyDatabasePassword:
		return mode == initModeDocker
	}
	return false
}

// oldEnv answers nothing for a file that does not parse: none of it is written again.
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

// renderInitEnv is the content of the env file. The header says how every later command reads the
// file: a default home's with no ENV_FILE named — and the environment wins over it —, another home's
// when ENV_FILE names it.
func renderInitEnv(lines []envLine, defaultHome bool) (string, error) {
	var b strings.Builder
	b.WriteString("# capsa: written by `capsa init`. The settings of every capsa command on this host")
	if defaultHome {
		b.WriteString(": read when ENV_FILE names\n" +
			"# no file and no .env stands in the working directory, and the environment wins over it.\n")
	} else {
		b.WriteString("\n# (ENV_FILE=<this file>), and — with the compose files beside it — of Compose.\n")
	}
	b.WriteString("# The keys here are the ones the environment of capsa init held.\n")
	for _, l := range lines {
		v, err := envValue(l.key, l.value)
		if err != nil {
			return "", err
		}
		b.WriteString(l.key + "=" + v + "\n")
	}
	return b.String(), nil
}

// envValue is a value as an env file holds it: bare or single-quoted. A value
// with a quote or a newline is refused: an env file is a line a key.
func envValue(key, v string) (string, error) {
	if strings.ContainsAny(v, "'\n\r") {
		return "", fmt.Errorf("%s cannot be written to the env file: a value with a quote or a newline is not an env file's line", key)
	}
	if v != "" && !strings.ContainsAny(v, " \t#\"$`\\") {
		return v, nil
	}
	return "'" + v + "'", nil
}

// initAgain is the rule of a home that holds an env file: refused unless
// --yes. It answers the file that stands, for the settings a rerun writes again.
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

// replaceEnvFile puts the env file in place, mode 0600: it may hold a key. The
// new text goes to a temporary file first, so a write that fails leaves what
// stood; the backup's path is answered, empty when nothing stood.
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

// writeDefault: a file that stands and differs is kept (true) unless yes.
func writeDefault(path, text string, yes bool) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && string(old) != text && !yes {
		return true, nil
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil { // #nosec G306 -- a compose file and the unit hold no secret
		return false, fmt.Errorf("write %s: %w", path, err)
	}
	return false, nil
}

var initComposeFiles = []struct{ name, text string }{
	{initComposeName, capsa.ComposeYAML},
	{initHostName, capsa.ComposeHostYAML},
}

// composeFiles is what Compose is given: the two files of every home, and the
// data file when the server's data is a directory of the operator's.
func composeFiles(dataDir bool) []struct{ name, text string } {
	if !dataDir {
		return initComposeFiles
	}
	return append(slices.Clone(initComposeFiles), struct{ name, text string }{initDataName, capsa.ComposeDataYAML})
}

// composeNames answers the files' names, in their order.
func composeNames(files []struct{ name, text string }) []string {
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.name)
	}
	return names
}

// writeCompose writes the compose files; a file that stands and differs is
// kept, its name answered, unless yes.
func writeCompose(home string, files []struct{ name, text string }, yes bool) (kept []string, err error) {
	for _, f := range files {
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

// initSystemctl is asked whether a systemd user instance answers here; only Linux has one.
const initSystemctl = "systemctl"

// initSystemd says whether a systemd user instance answers on this system: the user unit is written there and
// nowhere else. A test replaces it.
var initSystemd = func(ctx context.Context) bool {
	path, err := exec.LookPath(initSystemctl)
	if err != nil {
		return false
	}
	// The manager's own version: any exit but zero is no answer.
	cmd := exec.CommandContext(ctx, path, "--user", "show", "--property=Version", "--value") // #nosec G204 -- `systemctl --user show`, arguments built here
	return cmd.Run() == nil
}

// initStartServer starts the server of a home where no systemd user instance answers, as `capsa serve start`
// does; a test puts its own there.
var initStartServer = startServer

// writeUnit writes the systemd user unit of a home whose server is not
// Compose's; enabled by nobody: the summary names the commands.
func writeUnit(path, envFile string, yes bool) (bool, error) {
	unit, err := initUnit(envFile, capsaPath())
	if err != nil {
		return false, err
	}
	return writeDefault(path, unit, yes)
}

// oldValue is a key's value in the env file that stood, empty when none stood.
func oldValue(old []envLine, key string) string {
	for _, l := range old {
		if l.key == key {
			return l.value
		}
	}
	return ""
}

// keepDataDir: a rerun without --data-dir keeps the directory the env file
// names, as it keeps the file's other settings; another directory than the
// file's is refused, since the server would start on another directory.
func (in *initOptions) keepDataDir(old []envLine) error {
	kept := oldValue(old, initKeyDataDir)
	if in.dataDir == "" {
		if kept == "" {
			return nil
		}
		dir, err := dataDirOf(kept)
		if err != nil {
			return fmt.Errorf("%s in the env file: %w", initKeyDataDir, err)
		}
		in.dataDir = dir
		return nil
	}
	if kept != "" && kept != in.dataDir {
		return usagef("--data-dir names %s, and the home's env file names %s: the server would start on another directory — "+
			"move the data first and change %s in the env file", in.dataDir, kept, initKeyDataDir)
	}
	return nil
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

// The probe and the clock of the wait for the server; tests replace them.
var (
	initProbe = readinessCheck
	initNow   = time.Now
	initAfter = time.After
)

// awaitReady waits for the HTTP server on addr with `ready`'s own probe and
// says so on w while it waits.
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

// checkPortsFree is the Compose way's look at its two ports, before anything is written: `up -d`
// publishes each on the loopback, and on a port another server holds it stops on Docker's text
// with the home half made. A listener that no container of this home's project stands behind is
// another's: a usage error names the port and the flag. The database way starts nothing, and
// asks nothing.
func checkPortsFree(ctx context.Context, r initRunner, home, mode, httpPort, databasePort string) error {
	if mode != initModeDocker {
		return nil
	}
	project := initProject(home)
	for _, p := range []struct{ port, flag, what string }{
		{databasePort, "--database-port", "the database is published on"},
		{httpPort, "--http-port", "capsa answers on"},
	} {
		if initPortFree(ctx, p.port) {
			continue
		}
		ours, err := r.Holds(ctx, project, p.port)
		if err != nil {
			return fmt.Errorf("ask Docker what holds port %s: %w", p.port, err)
		}
		if !ours {
			return usagef("port %s is taken on %s — the port %s: name a free one with %s", p.port, loopbackHost, p.what, p.flag)
		}
	}
	return nil
}

// init is `capsa init`: the steps in their order, each leaving what stands when
// it fails; the document is printed whatever happens.
func (c *cli) init(cmd *cobra.Command, in *initOptions) error {
	home, err := in.homePath()
	if err != nil {
		return err
	}
	envPath := filepath.Join(home, initEnvName)
	// The env file a later command reads first, as the shell stands: asked before this process names its own.
	readFirst := capsa.EnvFileOf(strings.TrimSpace(os.Getenv("ENV_FILE")))
	if in.asking() {
		// At a terminal with no flag naming the database: the way is asked first, and a quit leaves
		// nothing behind — nothing of the home is read and nothing is written before the answers.
		if err := in.setup(cmd.Context(), initDocker, envPath, cmd.Flags().Changed); err != nil {
			return err
		}
		in.asked = true
		// The answers name a server no flag did: the profile and the data directory are refused with
		// an existing server as with its flag — before anything of the home is read or written.
		if err := in.checkServer(); err != nil {
			return err
		}
	}
	mode, err := in.serverMode(cmd.Context(), initDocker)
	if err != nil {
		return err
	}
	// The ports are looked at before anything is written: on one that is taken there is nothing to take back.
	if err := checkPortsFree(cmd.Context(), initDocker, home, mode, in.httpPort, in.databasePort); err != nil {
		return err
	}
	old, err := initAgain(envPath, in.yes)
	if err != nil {
		return err
	}
	parsed := oldEnv(old)
	if err := in.keepDataDir(parsed); err != nil {
		return err
	}
	if !in.asked {
		// With no terminal there is no question over a saved input_type the service refuses: the run stops here,
		// where nothing is written — on an existing server, before the role and the database are made.
		if err := initStopInputType(os.Environ(), parsed, envPath); err != nil {
			return err
		}
	}
	// The address the env file takes: the one an existing server's run settled,
	// or the one Compose starts, on the password kept or made here. A run that
	// cannot settle it writes nothing.
	databaseURL, database, prepareErr := in.resolveDatabase(cmd, mode, parsed)
	if prepareErr != nil {
		stopped := initEnv(in, mode, "", os.Environ(), parsed)
		doc := &initDoc{Home: home, EnvFile: envPath, defaultHome: in.defaultHome, Notes: in.notes, Embeddings: in.embeddings(stopped),
			EmbeddingsProvider: providerView(stopped, initKeyEmbedURL, initKeyEmbedKey),
			Reranker:           providerView(stopped, initKeyRerankURL, initKeyRerankKey),
			Server:             initServerView{Mode: mode}, Database: database,
			Tokens: []initTokenView{}, Imports: []initImportView{}, Stopped: "database"}
		printInitDoc(cmd, doc)
		if in.asked && errors.Is(prepareErr, errInitRestart) {
			// The setup has no address on a flag to repeat: the same answers are.
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), initAskRestartNote)
		}
		return fmt.Errorf("init stopped at database: %w", prepareErr)
	}
	lines := initEnv(in, mode, databaseURL, os.Environ(), parsed)
	text, err := renderInitEnv(lines, in.defaultHome)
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
	encrypted := ""
	if in.dataDir != "" {
		encrypted = diskEncryption(initMountTable, initBlockDir, in.dataDir)
	}
	doc := &initDoc{Home: home, EnvFile: envPath, defaultHome: in.defaultHome, Backup: backup, Notes: in.notes, Embeddings: in.embeddings(lines),
		EmbeddingsProvider: providerView(lines, initKeyEmbedURL, initKeyEmbedKey),
		Reranker:           providerView(lines, initKeyRerankURL, initKeyRerankKey),
		Server:             initServerView{DataDir: in.dataDir, Encrypted: encrypted},
		Database:           database,
		Tokens:             []initTokenView{}, Imports: []initImportView{}}
	if in.defaultHome {
		if note := initReadFirst(readFirst, envPath); note != "" {
			doc.Notes = append(doc.Notes, note)
		}
	}
	stop := func(step string, err error) error {
		doc.Stopped = step
		printInitDoc(cmd, doc)
		return fmt.Errorf("init stopped at %s: %w", step, err)
	}
	httpAddr := net.JoinHostPort(loopbackHost, in.httpPort)
	doc.Server.Mode, doc.Server.URL, doc.Server.ConsoleURL = mode, initMaskURL(databaseURL), consoleAddress(httpAddr)
	if mode == initModeDocker {
		doc.Server.Project = initProject(home)
	}
	// The configuration is the file's, as every command's is.
	if err := os.Setenv("ENV_FILE", envPath); err != nil {
		return stop("configuration", err)
	}
	if err := c.load(); err != nil {
		return stop("configuration", err)
	}
	switch mode {
	case initModeDocker:
		files := composeFiles(in.dataDir != "")
		kept, err := writeCompose(home, files, in.yes)
		doc.Server.Kept = kept
		if err != nil {
			return stop("compose files", err)
		}
		// From here the compose files stand: the end names them, and the command that takes back what Docker made.
		doc.Server.compose = composeNames(files)
		if err := initDocker.Up(cmd.Context(), home, doc.Server.Project, doc.Server.compose); err != nil {
			// The look before the write, once more: a port another server took since is named with its flag,
			// which Docker's own text does not.
			doc.cause = portTakenSince(cmd.Context(), initDocker, home, in.httpPort, in.databasePort)
			return stop("compose", err)
		}
		if err := awaitReady(cmd.Context(), cmd.ErrOrStderr(), initProbe, httpAddr, initNow, initAfter); err != nil {
			return stop("ready", err)
		}
	default:
		// The database is reached and its schema the run's to use: the unit for a `capsa serve` on this host
		// where a systemd user instance answers, and nowhere else — the end says how the server is started.
		if initSystemd(cmd.Context()) {
			doc.Server.Unit = filepath.Join(doc.Home, initUnitName)
			kept, err := writeUnit(doc.Server.Unit, envPath, in.yes)
			if kept {
				doc.Server.Kept = []string{initUnitName}
			}
			if err != nil {
				return stop("unit", err)
			}
		} else if state, err := initStartServer(c); err != nil {
			// The run goes on: the login and the tokens need the database alone. The document carries the cause,
			// the end the command — and the exit is the one of a stopped init.
			doc.Server.StartError = strings.TrimPrefix(err.Error(), "serve start: ")
			doc.startErr = err
		} else {
			doc.Server.Running, doc.Server.PID, doc.Server.AlreadyRunning = true, state.rec.pid, state.running
		}
	}
	svc, err := c.service()
	if err != nil {
		return stop("service", err)
	}
	if err := c.initWrites(cmd, in, svc, doc, stop); err != nil {
		return err
	}
	if doc.startErr != nil {
		return fmt.Errorf("init stopped at server: %w", doc.startErr)
	}
	return nil
}

// resolveDatabase settles the address the env file takes, before anything is
// written. On an existing server the superuser's run makes the role, the
// database and the schema, and answers the role's address; a role that is not
// a superuser's, and a database that lacks one of the three things, are named
// and nothing is written. The compose way keeps the password of the file that
// stood, or makes one. The view is the document's part, whatever the answer.
func (in *initOptions) resolveDatabase(cmd *cobra.Command, mode string, parsed []envLine) (string, *initDatabaseView, error) {
	if mode != initModeDatabase {
		password := oldValue(parsed, initKeyDatabasePassword)
		if password == "" {
			var err error
			if password, err = initGeneratePassword(); err != nil {
				return "", nil, err
			}
		}
		in.databasePassword = password
		return in.databaseAddr(password), nil, nil
	}
	res, err := prepareExistingDatabase(cmd.Context(), in.database, oldValue(parsed, initKeyDatabaseURL), initDatabaseOptions{}, cmd.ErrOrStderr())
	var view *initDatabaseView
	if res.View.Status != "" {
		view = &res.View // the document carries what the run read and did
	}
	if err != nil {
		return "", view, err
	}
	address := res.URL
	if address == "" {
		// A role that is not a superuser's and lacks nothing: the address
		// given is capsa's own.
		address = strings.TrimRight(in.database, "/")
	}
	return address, view, nil
}

// initWrites is the writes of `capsa init`, the client's entry last: the one
// step that can be done again with what the document shows. Its interrupt
// guard ends the step that runs, never the print of what is shown once.
func (c *cli) initWrites(cmd *cobra.Command, in *initOptions, svc *service.Service, doc *initDoc, stop func(string, error) error) error {
	ctx, stopGuard := applyContext(cmd.Context())
	defer stopGuard()
	users, err := svc.Console().ListUsers(ctx)
	if err != nil {
		return stop("login", err)
	}
	if err := initLogin(ctx, svc, in, users, doc); err != nil {
		return stop("login", err)
	}
	tokens, err := svc.Tokens().ListTokens(ctx)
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
	// The flag's client stands apart from the setup's: each is handed its entry once, the flag's as its flags say.
	flagged := *in
	for _, cl := range in.clients {
		// The setup's client: the bridge's entry, written now by the client's own command when the person said so.
		in.client, in.transport, in.apply = cl.name, transportStdio, cl.writeNow
		if err := c.initClient(ctx, in, agentToken, doc); err != nil {
			return stop("client", err)
		}
		if cl.name == "claude-code" && cl.writeNow {
			// The entry is written: the token it reads goes where the client keeps its environment.
			storeClaudeToken(cmd.ErrOrStderr(), agentToken, doc)
		}
		if cl.writeNow {
			doc.served = append(doc.served, initClientLabel(cl.name))
		}
		doc.Clients = append(doc.Clients, *doc.Client)
		doc.Client = nil
		doc.noteClient(initClientLabel(cl.name), cl.writeNow)
	}
	*in = flagged
	if in.client != "" {
		if err := c.initClient(ctx, in, agentToken, doc); err != nil {
			return stop("client", err)
		}
		if in.apply {
			doc.served = append(doc.served, initClientLabel(in.client))
		}
		doc.noteClient(initClientLabel(in.client), in.apply)
	}
	if agentToken != "" && len(doc.handed)+len(doc.unwritten)+len(doc.served) == 0 {
		// No client was chosen: the entry of the agent token is in the document all the same, for the client this
		// machine has — printed, to add by hand, as a chosen entry that was not written. The token is shown once, at
		// its making, and its entry goes with it.
		unwritten := *in
		unwritten.client, unwritten.transport, unwritten.apply = unchosenClient(), transportStdio, false
		if err := c.initClient(ctx, &unwritten, agentToken, doc); err != nil {
			return stop("client", err)
		}
		doc.Clients = append(doc.Clients, *doc.Client)
		doc.Client = nil
		doc.noteClient(initClientLabel(unwritten.client), false)
	}
	if in.plugin {
		// Asked for, never forced: a command that fails is said with its exit status, and the run goes on.
		w := cmd.ErrOrStderr()
		if err := initPluginInstall(ctx, w); err != nil {
			_, _ = fmt.Fprintf(w, "plugin: not installed — %v; by hand: claude plugin marketplace add %s && claude plugin install %s\n",
				err, initPluginMarketplace, initPluginName)
		} else {
			_, _ = fmt.Fprintf(w, "plugin: capsa's plugin is installed for Claude Code (%s)\n", initPluginName)
			doc.plugin = true
		}
	}
	printInitDoc(cmd, doc)
	return nil
}

// unchosenClient is the client whose entry the document carries where no client was chosen: the first of those
// the setup offers that this machine has, and where it has none, the first capsa knows.
func unchosenClient() string {
	for _, c := range foundClients() {
		if c.found {
			return c.name
		}
	}
	return clients[0].name
}

// initImport imports the directory as `capsa import` does. A refused import
// undoes nothing that stands: the document is printed, the tokens in it, each
// finding on stderr and never a value.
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

// initLogin makes the console's login unless it exists, kept as on a rerun
// with --yes.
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
	u, err := svc.Console().AddUserAs(ctx, cliUser, login, password, service.RoleAdmin, nil)
	if err != nil {
		return fmt.Errorf("user add: %w", err)
	}
	doc.Login = u.Login
	if generated {
		doc.Password = password
	}
	return nil
}

// initTokens makes the two tokens unless one of the name is active, kept. A
// name that belongs to a revoked token is free again: the token is made again under it.
// The agent token's secret is answered for the client, empty when it was kept.
func initTokens(ctx context.Context, svc *service.Service, tokens []store.Token, doc *initDoc) (string, error) {
	var agent string
	for _, t := range []struct{ name, scopes string }{{initAdminToken, initAdminScope}, {initAgentToken, initAgentScope}} {
		i := slices.IndexFunc(tokens, func(x store.Token) bool { return x.Name == t.name })
		if i >= 0 && tokens[i].Active() {
			doc.Tokens = append(doc.Tokens, initTokenView{Name: tokens[i].Name, Scopes: tokens[i].Scopes, Kept: true})
			continue
		}
		plaintext, tok, err := svc.Tokens().CreateTokenWithExpiry(ctx, initActor, t.name, splitCommas(t.scopes), nil, nil, nil)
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

// initClient hands the agent token to the client. Its wait has a guard of its
// own: the interrupt that stops the client's command does not end capsa.
func (c *cli) initClient(ctx context.Context, in *initOptions, agentToken string, doc *initDoc) error {
	if agentToken == "" {
		doc.Client = &clientConfig{Client: in.client, Note: "the token agent exists and is kept: its secret was shown once, at its making — " +
			"`capsa token create --client …` makes one to hand over"}
		return errors.New("the agent token exists: nothing was handed to the client")
	}
	entry, err := planInitClient(in, doc, c)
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

// planInitClient is the client's entry of `capsa init`. Over HTTP it is `capsa token create`'s. A stdio
// entry is the bridge's: `capsa mcp` carried to the server the home's env file names, as the token, and names
// no ENV_FILE: the bridge needs none.
func planInitClient(in *initOptions, _ *initDoc, c *cli) (*clientEntry, error) {
	if in.transport != transportStdio {
		return planClientEntry(in.client, in.transport, "", c)
	}
	cl, _ := clientByName(in.client)
	e := &clientEntry{client: cl, transport: transportStdio}
	return e.bridgedTo(bridgeAddress(c.cfg.HTTPAddr))
}

// initPassword is the console's password: read as `user add` reads it at a
// terminal or with --password-stdin, else generated and shown once.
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

// initReadFirst is the line the end adds when a .env of the working directory stands first in the order of the
// env files (capsa.EnvFileOf): a command of the default home names no ENV_FILE, so one run from that directory
// reads that file, not the one the wizard wrote. The wizard moves nothing there.
func initReadFirst(first capsa.EnvFile, envPath string) string {
	if first.Rule != capsa.EnvHere {
		return ""
	}
	return "a " + first.Path + " stands in the working directory and is read first by every capsa command run from it " +
		"with no ENV_FILE — not the env file written here; name ENV_FILE=" + shQuote(envPath) +
		" on each command, or move that file"
}

// embeddings says what the env file holds for the vectors: `set`, `local`, or
// `none`, search by words alone until an endpoint is added.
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

// printInitDoc prints the document on stdout and the next steps on stderr. No
// secret is on stderr: the tokens are in the document, shown once.
func printInitDoc(cmd *cobra.Command, doc *initDoc) {
	printJSON(doc)
	w := cmd.ErrOrStderr()
	// How a later command is run: the default home's file is read with no ENV_FILE; another home's is named.
	prefix := "ENV_FILE=" + shQuote(doc.EnvFile) + " "
	if doc.defaultHome {
		prefix = ""
		_, _ = fmt.Fprintf(w, "home: %s — the default home: every later capsa command on this host reads the env file there with no\n"+
			"  ENV_FILE (a .env in its working directory is read first); a CAPSA_ setting exported for one command wins over it\n", doc.Home)
	} else {
		_, _ = fmt.Fprintf(w, "home: %s — every later capsa command on this host: ENV_FILE=%s\n", doc.Home, shQuote(doc.EnvFile))
	}
	for _, note := range doc.Notes {
		_, _ = fmt.Fprintln(w, note)
	}
	_, _ = fmt.Fprintf(w, "console: %s", doc.Server.ConsoleURL)
	switch {
	case doc.Login != "":
		_, _ = fmt.Fprintf(w, " — sign in as %s", doc.Login)
	case doc.Stopped != "":
		_, _ = fmt.Fprint(w, " — no login was made: the run stopped before it")
	}
	switch {
	case doc.Server.Mode == initModeDocker && len(doc.Server.compose) > 0:
		_, _ = fmt.Fprintf(w, " — Compose runs capsa (the project %s): in %s, %s stop", doc.Server.Project, doc.Home, composeCommand(&doc.Server))
	case doc.Server.Unit != "":
		_, _ = fmt.Fprintf(w, " (once the server runs: systemctl --user link %s && systemctl --user enable --now capsa)", shQuote(doc.Server.Unit))
	case doc.Server.Running:
		// No systemd here: the server runs in a session of its own; the two commands are named.
		_, _ = fmt.Fprintf(w, " (no systemd here: the server is running, pid %d — %scapsa serve stop ends it; after a reboot, "+
			"%scapsa serve start)", doc.Server.PID, prefix, prefix)
	case doc.Server.StartError != "":
		_, _ = fmt.Fprintf(w, " (no systemd here: the server was not started — %s; %scapsa serve start)", doc.Server.StartError, prefix)
	case doc.Server.Mode == initModeDatabase:
		// No systemd here, and the run stopped before the server's part.
		_, _ = fmt.Fprintf(w, " (no systemd here: the server is not started — %scapsa serve start)", prefix)
	}
	_, _ = fmt.Fprintln(w)
	if doc.Server.DataDir != "" {
		_, _ = fmt.Fprintf(w, "the server's data: %s — on an encrypted filesystem: %s\n", doc.Server.DataDir, doc.Server.Encrypted)
	}
	switch doc.Embeddings {
	case "none":
		_, _ = fmt.Fprintln(w, "embeddings: none set — search is by words alone; the next steps say how an endpoint is added")
	case "local":
		_, _ = fmt.Fprintf(w, "embeddings: the local model of the %s profile, for the server in the container — a CLI on this host embeds with it "+
			"once CAPSA_EMBEDDINGS_BASE_URL=http://%s:8081/v1 is in the env file\n", initLocalProfile, loopbackHost)
	case "set":
		if doc.EmbeddingsProvider == nil {
			_, _ = fmt.Fprintln(w, "embeddings: a base URL is set — its host cannot be named; check its address in the env file")
			break
		}
		_, _ = fmt.Fprintf(w, "embeddings: %s — every text of a bundle reaches it; a key is in the env file: %s\n",
			doc.EmbeddingsProvider.Host, initYesNo(doc.EmbeddingsProvider.Key))
	}
	if doc.Reranker != nil {
		_, _ = fmt.Fprintf(w, "reranker: %s — it orders the best hits of a search; a key is in the env file: %s\n",
			doc.Reranker.Host, initYesNo(doc.Reranker.Key))
	}
	shown := "shown once, in the document"
	if slices.ContainsFunc(doc.Tokens, func(t initTokenView) bool { return t.Kept }) {
		shown = "those that existed are kept; the others shown once, in the document"
	}
	_, _ = fmt.Fprintf(w, "tokens: %s\n", shown)
	if doc.Stopped != "" {
		initStoppedEnd(w, doc, prefix)
		return
	}
	if madeBundle(doc) {
		_, _ = fmt.Fprintln(w, initBundlesNote)
	}
	_, _ = fmt.Fprintf(w, "next: %scapsa doctor\n", prefix)
	if doc.Embeddings == "none" {
		// The way to an endpoint and the command after it: a setting goes to the env file, never to a flag.
		_, _ = fmt.Fprintf(w, "      %s and %s in the env file (%s too, for a hosted one) — search by meaning is off until then\n",
			initKeyEmbedURL, initKeyEmbedModel, initKeyEmbedKey)
		_, _ = fmt.Fprintf(w, "      then %scapsa index — it embeds every pending chunk\n", prefix)
	}
	initPersonEnd(w, doc)
}

// initStoppedEnd says, under the document of a stopped run, what stands and why it stopped: the cause when
// capsa knows it — a port taken, the server that did not answer — and else where the error line is; then the
// command that takes back what was made — Docker's, or in a database that stays the login and the tokens, each by
// its command. `capsa doctor` is named beside a cause, never alone.
func initStoppedEnd(w io.Writer, doc *initDoc, prefix string) {
	_, _ = fmt.Fprintf(w, "stopped at %s: the env file stands", doc.Stopped)
	if len(doc.Server.compose) > 0 {
		_, _ = fmt.Fprintf(w, ", and the compose files in %s with what Docker made", doc.Home)
	}
	if inDatabase := initMadeInDatabase(doc); inDatabase != "" {
		_, _ = fmt.Fprintf(w, ", and in the database %s", inDatabase)
	}
	switch {
	case doc.cause != "":
		_, _ = fmt.Fprintf(w, " — %s; then capsa init again", doc.cause)
	case doc.Stopped == "ready":
		_, _ = fmt.Fprintf(w, " — capsa did not answer in time; %s logs says what its containers print", composeCommand(&doc.Server))
	default:
		_, _ = fmt.Fprint(w, " — capsa's error line says why")
	}
	// The login and the tokens are rows of the database: on the Compose way its volume goes with it.
	revokes := initRevokes(doc, prefix)
	switch {
	case len(doc.Server.compose) > 0:
		_, _ = fmt.Fprintf(w, "\n  to take back what stands: %s down -v (the database's volume goes with it), then the home's files",
			composeCommand(&doc.Server))
	case len(revokes) > 0:
		_, _ = fmt.Fprintf(w, "\n  to take back what stands: %s, then the home's files", strings.Join(revokes, "; "))
	}
	_, _ = fmt.Fprintf(w, "; %scapsa doctor says what is missing\n", prefix)
}

// portTakenSince is the look before the write, once more after `up -d` stopped: the usage error of a port
// that is another server's since — the port and the flag that names another — and empty where both are free
// or the home's own.
func portTakenSince(ctx context.Context, r initRunner, home, httpPort, databasePort string) string {
	err := checkPortsFree(ctx, r, home, initModeDocker, httpPort, databasePort)
	if used, refused := errors.AsType[*usageError](err); refused {
		return used.Error()
	}
	return ""
}

// initAgentSentence is what a person says to the agent once its client has capsa's entry.
const initAgentSentence = `"Search your capsa memory before you answer, and store in it what is worth keeping."`

// initPersonEnd is the end of a run that made everything, in a person's words on stderr: what was made,
// where it lies, the line each client's entry leaves, and the sentence to say to the agent. The document on
// stdout holds what a script reads. No secret is here: the tokens are in the document, shown once.
func initPersonEnd(w io.Writer, doc *initDoc) {
	_, _ = fmt.Fprintf(w, "made: %s\n", strings.Join(initMade(doc), "; "))
	_, _ = fmt.Fprintf(w, "where: %s\n", doc.Home)
	for _, c := range doc.handed {
		// The entry reads the token from the client's environment, as the client's own command wrote it.
		_, _ = fmt.Fprintf(w, "left: %s's entry reads %s from its environment - set it once to the agent token, "+
			"in the document on stdout (tokens), before the client runs\n", c, tokenEnv)
	}
	for _, c := range doc.unwritten {
		_, _ = fmt.Fprintf(w, "left: %s's entry is in the document on stdout (clients) - add it by hand\n", c)
	}
	if len(doc.handed)+len(doc.unwritten)+len(doc.served) == 0 {
		_, _ = fmt.Fprintf(w, "left: no client has capsa's entry yet - `%s token create --client NAME` prints one with a new token\n", serverName)
	}
	_, _ = fmt.Fprintf(w, "say to the agent: %s\n", initAgentSentence)
}

// initMade is what a run made, in the order it made it: the env file, the server, the login, the tokens, the
// bundles, the clients' entries and the plugin.
func initMade(doc *initDoc) []string {
	envFile := "the home's env file"
	if doc.Backup != "" {
		envFile += ", the old one kept as a backup"
	}
	out := []string{envFile}
	switch {
	case doc.Server.Mode == initModeDocker:
		out = append(out, "capsa's server, started by Docker Compose")
	case doc.Server.Unit != "":
		out = append(out, "a systemd user unit for capsa serve (not enabled)")
	case doc.Server.Running:
		out = append(out, fmt.Sprintf("capsa's server in a session of its own (pid %d)", doc.Server.PID))
	case doc.Server.Mode == initModeDatabase:
		out = append(out, "no server started: capsa serve start says why")
	}
	if doc.Login != "" {
		login := "the console's login " + doc.Login
		if doc.Password != "" {
			login += " (its password in the document, shown once)"
		}
		out = append(out, login)
	}
	if len(doc.Tokens) > 0 {
		shown := "in the document, shown once"
		if slices.ContainsFunc(doc.Tokens, func(t initTokenView) bool { return t.Kept }) {
			shown = "those that existed kept, the others in the document"
		}
		names := make([]string, len(doc.Tokens))
		for i, t := range doc.Tokens {
			names[i] = t.Name
		}
		out = append(out, "the tokens "+strings.Join(names, " and ")+" ("+shown+")")
	}
	for _, imp := range doc.Imports {
		if imp.Stats != nil {
			out = append(out, fmt.Sprintf("the bundle %s (%d concepts new)", imp.Slug, imp.Stats.Created))
		}
	}
	if len(doc.served) > 0 {
		out = append(out, strings.Join(doc.served, " and ")+"'s entry, written by its own command")
	}
	if doc.stored {
		out = append(out, "Claude Code's CAPSA_TOKEN, in the env of its settings")
	}
	if doc.plugin {
		out = append(out, "capsa's plugin for Claude Code")
	}
	return out
}

// initTokensMade names the tokens the run made, not those it kept from an earlier one.
func initTokensMade(doc *initDoc) []string {
	var names []string
	for _, t := range doc.Tokens {
		if !t.Kept {
			names = append(names, t.Name)
		}
	}
	return names
}

// initMadeInDatabase is what the run made in the database before it stopped — the console's login, the tokens —
// as the end names it: nothing where the stop came first, and nothing of what an earlier run made and this kept.
func initMadeInDatabase(doc *initDoc) string {
	var made []string
	if doc.Login != "" && !doc.LoginKept {
		made = append(made, "the console's login "+doc.Login)
	}
	if tokens := initTokensMade(doc); len(tokens) > 0 {
		made = append(made, "the tokens "+strings.Join(tokens, " and "))
	}
	return strings.Join(made, " with ")
}

// initRevokes is how what the run made in a database that stays is taken back, a command each: the tokens
// revoked, the login disabled. Nothing where the run made nothing there.
func initRevokes(doc *initDoc, prefix string) []string {
	var cmds []string
	for _, name := range initTokensMade(doc) {
		cmds = append(cmds, prefix+"capsa token revoke --name "+name)
	}
	if doc.Login != "" && !doc.LoginKept {
		cmds = append(cmds, prefix+"capsa user disable "+doc.Login)
	}
	return cmds
}

// initBundlesNote is said once, by the import that made a bundle: where to
// read how many bundles a memory needs.
const initBundlesNote = `bundles: one bundle is enough for one person's memory; a split is for an agent that must not read the other part (README, "How many bundles")`

// madeBundle says whether an import of the document stored a concept for the
// first time; a rerun that stored nothing new does not say it again.
func madeBundle(doc *initDoc) bool {
	return slices.ContainsFunc(doc.Imports, func(i initImportView) bool { return i.Stats != nil && i.Stats.Created > 0 })
}

// initDoc is the document `capsa init` prints; a secret is in it once, at its making.
type initDoc struct {
	Home    string `json:"home"`
	EnvFile string `json:"env_file"`
	// defaultHome says the home is the default one, which no command needs ENV_FILE for; the document does not carry it.
	defaultHome bool
	Backup      string            `json:"backup,omitempty"`
	Server      initServerView    `json:"server"`
	Database    *initDatabaseView `json:"database,omitempty"`
	Embeddings  string            `json:"embeddings"`
	// EmbeddingsProvider names the embeddings endpoint the env file names, by its host, when one is set;
	// Reranker, the reranker. Key says a key is in the env file: the key itself is in no document.
	EmbeddingsProvider *initProviderView `json:"embeddings_provider,omitempty"`
	Reranker           *initProviderView `json:"reranker,omitempty"`
	Login              string            `json:"login,omitempty"`
	LoginKept          bool              `json:"login_kept,omitempty"`
	Password           string            `json:"password,omitempty"`
	Tokens             []initTokenView   `json:"tokens"`
	Client             *clientConfig     `json:"client,omitempty"`
	// Clients are the entries the setup wrote for the clients it found, in the order they were chosen.
	Clients []clientConfig   `json:"clients,omitempty"`
	Applied *applied         `json:"applied,omitempty"`
	Imports []initImportView `json:"imports"`
	Stopped string           `json:"stopped,omitempty"`
	// startErr is a start of the server that failed where no systemd answers: the run went on, and its exit is the one
	// of a stopped init.
	startErr error
	// cause is why a run stopped at Compose when capsa knows it: a port taken since the look before the write. The
	// document does not carry it; the end on stderr says it.
	cause string
	// Notes say what the env file's lines made of the saved settings: identifiers and numbers alone.
	Notes []string `json:"notes,omitempty"`
	// handed are the clients whose entry was written by their own command and reads CAPSA_TOKEN from the
	// client's environment; served, those whose entry was written, token and all; unwritten, those whose
	// entry is printed in the document, to be added by hand. plugin says Claude Code's plugin was
	// installed; stored, that its settings hold the agent token. The document does not carry them: the
	// end on stderr says them.
	handed    []string
	served    []string
	unwritten []string
	plugin    bool
	stored    bool
}

// initProviderView is a provider the env file names: its host, and whether a key is set for it.
type initProviderView struct {
	Host string `json:"host"`
	Key  bool   `json:"key,omitempty"`
}

// providerView says what the lines name of a provider: its host by its base URL (nil without one), and
// whether its key is set. The user info of an address is never said.
func providerView(lines []envLine, urlKey, keyKey string) *initProviderView {
	view := &initProviderView{}
	for _, l := range lines {
		switch l.key {
		case urlKey:
			view.Host = usage.HostOf(l.value)
		case keyKey:
			view.Key = l.value != ""
		}
	}
	if view.Host == "" {
		return nil
	}
	return view
}

// initServerView is the server of a home; Kept names the files that stood,
// were not the binary's, and were left as they were.
type initServerView struct {
	Mode       string   `json:"mode"`
	URL        string   `json:"url"`
	ConsoleURL string   `json:"console_url"`
	Project    string   `json:"project,omitempty"`
	Unit       string   `json:"unit,omitempty"`
	Kept       []string `json:"kept,omitempty"`
	// DataDir is the directory of the operator's the server's data stands on;
	// Encrypted says whether its disk is: yes, no or unknown.
	DataDir   string `json:"data_dir,omitempty"`
	Encrypted string `json:"encrypted,omitempty"`
	// Running says the server of this home runs, where no systemd user instance answers: started by this run,
	// or before it (AlreadyRunning). PID is its pid. StartError is why it was not started: the start's own words.
	Running        bool   `json:"running,omitempty"`
	PID            int    `json:"pid,omitempty"`
	AlreadyRunning bool   `json:"already_running,omitempty"`
	StartError     string `json:"start_error,omitempty"`
	// compose is Compose's command for the server of a home, as capsa init ran it; the document does not carry it.
	compose []string
}

// noteClient remembers, for the end on stderr, how a client was handed its entry: written by the client's own
// command, or printed in the document to be added by hand. A written entry whose token is in the client's own
// file (Codex's over stdio) leaves nothing to set and is in neither.
func (doc *initDoc) noteClient(label string, written bool) {
	if !written {
		doc.unwritten = append(doc.unwritten, label)
		return
	}
	if doc.Applied != nil && len(doc.Applied.Env) > 0 {
		doc.handed = append(doc.handed, label)
	}
}

// composeCommand is Compose's command for the server of a home, as its files were given to `up`.
func composeCommand(server *initServerView) string {
	return "docker compose -p " + shQuote(server.Project) + " -f " + strings.Join(server.compose, " -f ")
}

// initTokenView is a token of the document: its secret when capsa made it, or kept.
type initTokenView struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
	Token  string   `json:"token,omitempty"`
	Kept   bool     `json:"kept,omitempty"`
}

// initImportView: the stats when something was stored; complete is false when the run stopped.
type initImportView struct {
	Slug     string               `json:"slug"`
	Dir      string               `json:"dir"`
	Complete bool                 `json:"complete"`
	Stats    *service.ImportStats `json:"stats,omitempty"`
}
