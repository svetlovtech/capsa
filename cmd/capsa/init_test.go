package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// A port that is free at the look before the write and taken by the time `up -d` binds it — a server that
// starts meanwhile — stops the run with the home half made. The end names the port with its flag and what
// stands, with the command that takes it back; the document's login is empty, as no login was made.
func TestInitStoppedAtComposeNamesThePortTakenSince(t *testing.T) {
	clearSettings(t)
	home := filepath.Join(t.TempDir(), "home")
	dbPort, httpPort := freePort(t), freePort(t)
	var held net.Listener
	t.Cleanup(func() {
		if held != nil {
			_ = held.Close()
		}
	})
	docker := &fakeDocker{foreign: true, upErr: errors.New("exit status 1: Bind for 127.0.0.1 failed: port is already allocated"),
		onUp: func() {
			var err error
			held, err = net.Listen("tcp", net.JoinHostPort(loopbackHost, dbPort))
			require.NoError(t, err)
		}}
	useDocker(t, docker)
	useDockerPath(t, true)

	code, out, doc := initRun(t, "init", "--home", home, "--docker", "--http-port", httpPort, "--database-port", dbPort)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Equal(t, "compose", doc.Stopped)
	assert.Empty(t, doc.Login, "no login was made")
	assert.Empty(t, doc.Tokens)
	assert.Contains(t, out.stderr, "console: http://127.0.0.1:"+httpPort+"/admin/ — no login was made: the run stopped before it — Compose runs capsa")
	assert.Contains(t, out.stderr, "stopped at compose: the env file stands, and the compose files in "+home+" with what Docker made — port "+
		dbPort+" is taken on 127.0.0.1 — the port the database is published on: name a free one with --database-port; then capsa init again\n"+
		"  to take back what stands: docker compose -p ")
	assert.Contains(t, out.stderr, "down -v (the database's volume goes with it), then the home's files; ")
	assert.Contains(t, out.stderr, " capsa doctor says what is missing\n")
	assert.FileExists(t, filepath.Join(home, initEnvName), "the env file stands: the end names it")
}

// fakeDocker is the Docker of a test; nothing runs.
type fakeDocker struct {
	available error
	upErr     error
	ups       []string
	// foreign says no container of the home publishes a port: a listener on one is another's. Otherwise the
	// fake's containers stand for the home's own server, and the host is not asked what listens.
	foreign bool
	// held are the asks: each the home's project and a port.
	held []string
	// onUp runs inside `up -d`, before its answer: a test holds a port there, as a server that starts meanwhile.
	onUp func()
}

func (f *fakeDocker) Available(context.Context) error { return f.available }

func (f *fakeDocker) Up(_ context.Context, dir, project string, files []string) error {
	f.ups = append(f.ups, "docker compose -p "+project+" -f "+strings.Join(files, " -f ")+" up -d (in "+dir+")")
	if f.onUp != nil {
		f.onUp()
	}
	return f.upErr
}

func (f *fakeDocker) Holds(_ context.Context, project, port string) (bool, error) {
	f.held = append(f.held, project+" "+port)
	return !f.foreign, nil
}

// useDocker points capsa init at a fake Docker for the test.
func useDocker(t *testing.T, f *fakeDocker) {
	t.Helper()
	prev := initDocker
	initDocker = f
	t.Cleanup(func() { initDocker = prev })
}

// fastClock: the wait for the server runs its two minutes without waiting.
func fastClock() (now func() time.Time, after func(time.Duration) <-chan time.Time) {
	clock := time.Unix(0, 0)
	now = func() time.Time {
		clock = clock.Add(initProbeEvery)
		return clock
	}
	after = func(time.Duration) <-chan time.Time {
		ch := make(chan time.Time)
		close(ch)
		return ch
	}
	return now, after
}

// useSystemd says for the test whether a systemd user instance answers here.
func useSystemd(t *testing.T, answers bool) {
	t.Helper()
	prev := initSystemd
	initSystemd = func(context.Context) bool { return answers }
	t.Cleanup(func() { initSystemd = prev })
}

// useProbe gives the command's wait for the server a probe of the test's own and the fast clock.
func useProbe(t *testing.T, probe func(string) error) {
	t.Helper()
	prevProbe, prevNow, prevAfter := initProbe, initNow, initAfter
	initProbe = probe
	initNow, initAfter = fastClock()
	t.Cleanup(func() { initProbe, initNow, initAfter = prevProbe, prevNow, prevAfter })
}

// initRun runs capsa init and reads its document.
func initRun(t *testing.T, args ...string) (int, captured, initDoc) {
	t.Helper()
	code, out := runArgs(t, args...)
	var doc initDoc
	if out.stdout != "" {
		require.NoError(t, json.Unmarshal([]byte(out.stdout), &doc), out.stdout)
	}
	return code, out, doc
}

func refused(string) error { return errors.New("connection refused") }

// A home without a server: the env file and the two compose files stand, and the document says where it stopped.
func TestInitDockerWritesTheHomeAndWaitsForTheServer(t *testing.T) {
	clearSettings(t)
	t.Setenv(envEmbeddingsAPIKey, "k")
	home := filepath.Join(t.TempDir(), "home")
	docker := &fakeDocker{}
	useDocker(t, docker)
	useProbe(t, refused)

	code, out, doc := initRun(t, "init", "--home", home, "--docker", "--local-embeddings")
	require.Equal(t, exitFail, code, out.stderr)
	assert.Equal(t, "ready", doc.Stopped)
	assert.Equal(t, initModeDocker, doc.Server.Mode)
	assert.Equal(t, "postgres://***@127.0.0.1:5432/capsa?sslmode=disable", doc.Server.URL)
	assert.Equal(t, "http://127.0.0.1:8116/admin/", doc.Server.ConsoleURL)
	sum := sha256.Sum256([]byte(home))
	assert.Equal(t, "home-"+hex.EncodeToString(sum[:4]), doc.Server.Project, "Compose's project: the home's name and its path's digest")
	assert.Equal(t, "local", doc.Embeddings)
	require.Len(t, docker.ups, 1, "one `up -d`, in the home")
	assert.Contains(t, docker.ups[0], "-p "+doc.Server.Project+" -f compose.yaml -f docker-compose.host.yml up -d")
	// Compose is run with a quiet pull: its progress is not printed before the home's own lines.
	assert.Equal(t, []string{"compose", "-p", doc.Server.Project, "-f", "compose.yaml", "-f", "docker-compose.host.yml", "up", "-d", "--quiet-pull"},
		composeUpArgs(doc.Server.Project, []string{"compose.yaml", "docker-compose.host.yml"}))
	assert.Contains(t, out.stderr, "waiting for capsa on 127.0.0.1:8116 (up to 2m0s)")
	assert.Contains(t, out.stderr, "still waiting for capsa on 127.0.0.1:8116: 10s")
	assert.Contains(t, out.stderr, "stopped at ready: the env file stands")
	// A stopped run made no login: the console's line says so, and the line under names why it stopped and
	// the command that takes back what stands.
	assert.Contains(t, out.stderr, "console: http://127.0.0.1:8116/admin/ — no login was made: the run stopped before it")
	assert.NotContains(t, out.stderr, "sign in as  —")
	assert.Contains(t, out.stderr, "stopped at ready: the env file stands, and the compose files in "+home+
		" with what Docker made — capsa did not answer in time; docker compose -p ")
	assert.Contains(t, out.stderr, "-f compose.yaml -f docker-compose.host.yml logs says what its containers print\n"+
		"  to take back what stands: docker compose -p ")
	assert.Contains(t, out.stderr, "-f compose.yaml -f docker-compose.host.yml down -v (the database's volume goes with it), "+
		"then the home's files; ENV_FILE=")
	assert.Contains(t, out.stderr, " capsa doctor says what is missing\n")

	// The env file carries the embeddings settings, a key among them, and the database of the compose way.
	raw, err := os.ReadFile(filepath.Join(home, initEnvName))
	require.NoError(t, err)
	info, err := os.Stat(filepath.Join(home, initEnvName))
	require.NoError(t, err)
	privateMode(t, "the env file is private", info)
	for _, line := range []string{
		"CAPSA_DATABASE_URL=postgres://capsa:", "CAPSA_HTTP_ADDR=127.0.0.1:8116",
		initKeyHTTPPort + "=8116", initKeyDatabasePort + "=5432", initKeyDatabasePassword + "=",
		initKeyProfiles + "=" + initLocalProfile,
		envEmbeddingsAPIKey + "=k",
	} {
		assert.Contains(t, string(raw), line)
	}

	// The two compose files are the binary's, and no data file: the named volume.
	for name, want := range map[string]string{initComposeName: capsa.ComposeYAML, initHostName: capsa.ComposeHostYAML} {
		got, err := os.ReadFile(filepath.Join(home, name))
		require.NoError(t, err)
		assert.Equal(t, want, string(got), name)
	}
	assert.NoFileExists(t, filepath.Join(home, initDataName))
	assert.NotContains(t, string(raw), initKeyDataDir)
}

// --data-dir: the data file beside the first two, the three values in the env
// file, Compose given the three files, and the summary's line about the disk.
func TestInitDataDir(t *testing.T) {
	clearSettings(t)
	home := filepath.Join(t.TempDir(), "home")
	data, err := dataDirFor(t.TempDir(), os.Getuid())
	require.NoError(t, err)
	fedDisk(t, fedRootEncrypted, nil)
	docker := &fakeDocker{}
	useDocker(t, docker)
	useProbe(t, refused)

	code, out, doc := initRun(t, "init", "--home", home, "--docker", "--data-dir", data)
	require.Equal(t, exitFail, code, out.stderr)
	assert.Equal(t, "ready", doc.Stopped)
	assert.Equal(t, data, doc.Server.DataDir)
	assert.Equal(t, diskYes, doc.Server.Encrypted)
	assert.Contains(t, out.stderr, "the server's data: "+data+" — on an encrypted filesystem: yes\n")
	require.Len(t, docker.ups, 1, "one `up -d`, with the data file")
	assert.Equal(t, "docker compose -p "+doc.Server.Project+" -f compose.yaml -f docker-compose.host.yml -f docker-compose.data.yml up -d (in "+home+")", docker.ups[0])

	raw, err := os.ReadFile(filepath.Join(home, initEnvName))
	require.NoError(t, err)
	// The directory as the env file holds it: quoted where the path holds a backslash.
	dataValue, err := envValue(initKeyDataDir, data)
	require.NoError(t, err)
	for _, line := range []string{
		"CAPSA_DATA_DIR=" + dataValue, "CAPSA_DATA_UID=" + strconv.Itoa(os.Getuid()), "CAPSA_DATA_GID=" + strconv.Itoa(os.Getgid()),
	} {
		assert.Contains(t, string(raw), line)
	}
	// The three compose files are the binary's.
	for name, want := range map[string]string{initComposeName: capsa.ComposeYAML, initHostName: capsa.ComposeHostYAML, initDataName: capsa.ComposeDataYAML} {
		got, err := os.ReadFile(filepath.Join(home, name))
		require.NoError(t, err)
		assert.Equal(t, want, string(got), name)
	}
}

// A rerun without --data-dir keeps the directory the env file names; another
// directory than the file's is refused, and one that is gone stops the rerun
// before anything is started.
func TestInitAgainKeepsTheDataDir(t *testing.T) {
	clearSettings(t)
	home := filepath.Join(t.TempDir(), "home")
	data, err := dataDirFor(t.TempDir(), os.Getuid())
	require.NoError(t, err)
	other, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	fedDisk(t, fedRootEncrypted, nil)
	docker := &fakeDocker{}
	useDocker(t, docker)
	useProbe(t, refused)
	_, _, _ = initRun(t, "init", "--home", home, "--docker", "--data-dir", data)

	_, _, doc := initRun(t, "init", "--home", home, "--docker", "--yes")
	assert.Equal(t, data, doc.Server.DataDir, "the rerun keeps the directory: the server starts on the data it has")
	require.Len(t, docker.ups, 2)
	assert.Contains(t, docker.ups[1], "-f docker-compose.data.yml up -d")

	code, out := runArgs(t, "init", "--home", home, "--docker", "--yes", "--data-dir", other)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "--data-dir names "+other+", and the home's env file names "+data)
	assert.Empty(t, out.stdout, "no document: nothing was written")
	assert.Len(t, docker.ups, 2, "nothing was started")

	require.NoError(t, os.RemoveAll(data))
	code, out = runArgs(t, "init", "--home", home, "--docker", "--yes")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "CAPSA_DATA_DIR in the env file: --data-dir must be a directory that exists")
	assert.Len(t, docker.ups, 2, "nothing was started")
}

// A wrong invocation is a usage error, before anything is written.
func TestInitUsageErrors(t *testing.T) {
	clearSettings(t)
	docker := &fakeDocker{available: errors.New("`docker` is not on the PATH")}
	useDocker(t, docker)
	home := filepath.Join(t.TempDir(), "home")
	server := "postgres://127.0.0.1:5432/capsa"
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"the flag of a store capsa no longer reads", []string{"--he" + "lix", server}, []string{"--he" + "lix is removed"}},
		{"two servers", []string{"--docker", "--database", server}, []string{"--docker and --database name two servers"}},
		{"no docker and no server", nil, []string{"--docker", "--database"}},
		{"apply without a client", []string{"--docker", "--apply"}, []string{"--apply goes with --client"}},
		{"a bundle without its slug", []string{"--docker", "--bundle", "dir"}, []string{"--bundle and --slug go together"}},
		{"one port for both", []string{"--docker", "--database-port", "8116"}, []string{"same port"}},
		{"a port that is not one", []string{"--docker", "--http-port", "http"}, []string{"1 to 65535"}},
		{"the profile with an existing server", []string{"--database", server, "--local-embeddings"}, []string{"goes with --docker"}},
		{"an address that is not PostgreSQL's", []string{"--database", "127.0.0.1:5432"}, []string{"URL form"}},
		{"a login that is not one", []string{"--docker", "--login", "a b"}, []string{"--login"}},
		{"the data directory with an existing server", []string{"--database", server, "--data-dir", home}, []string{"--data-dir", "goes with --docker"}},
		{"a data directory that is not there", []string{"--docker", "--data-dir", filepath.Join(home, "nowhere")}, []string{"--data-dir must be a directory that exists"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := runArgs(t, append([]string{"init", "--home", home}, tc.args...)...)
			require.Equal(t, exitUsage, code, out.stderr)
			assert.Empty(t, out.stdout, "no document: nothing was written")
			for _, want := range tc.want {
				assert.Contains(t, out.stderr, want)
			}
		})
	}
	assert.NoDirExists(t, home, "a wrong invocation writes nothing")
	assert.Empty(t, docker.ups)
}

// `capsa init --help` opens with «Usage»: the line and its flags first, the prose under them.
func TestInitHelpOpensWithUsage(t *testing.T) {
	code, out := runArgs(t, "init", "--help")
	require.Equal(t, exitOK, code, out.stderr)
	help := out.stdout + out.stderr
	require.True(t, strings.HasPrefix(help, "Usage:\n  capsa init [flags]\n"), help)
	usage, prose, found := strings.Cut(help, "\n\nThe home is ")
	require.True(t, found, "the prose follows the usage")
	assert.Contains(t, usage, "--database-port")
	assert.Contains(t, usage, "--http-port")
	assert.Contains(t, prose, "No key reaches a flag or the output.")
}

// heldPort is a port a listener of the test's own holds until the test ends: another server's, to capsa.
func heldPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort(loopbackHost, "0"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })
	_, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)
	return port
}

// A port another server holds is a usage error before anything is written: one line names the port and
// the flag that names another, no document is printed, and the home is not made.
func TestInitRefusesAPortAnotherServerHolds(t *testing.T) {
	clearSettings(t)
	for _, tc := range []struct{ name, flag, other string }{
		{"the database's", "--database-port", "--http-port"},
		{"capsa's own", "--http-port", "--database-port"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docker := &fakeDocker{foreign: true}
			useDocker(t, docker)
			home := filepath.Join(t.TempDir(), "home")
			port, other := heldPort(t), freePort(t)
			code, out := runArgs(t, "init", "--home", home, "--docker", tc.flag, port, tc.other, other)
			require.Equal(t, exitUsage, code, out.stderr)
			assert.Empty(t, out.stdout, "no document: nothing was written")
			assert.Contains(t, out.stderr, "port "+port+" is taken on 127.0.0.1")
			assert.Contains(t, out.stderr, "name a free one with "+tc.flag)
			assert.NoDirExists(t, home, "nothing of the home is left")
			assert.Empty(t, docker.ups, "nothing was started")
			assert.Equal(t, []string{initProject(home) + " " + port}, docker.held, "the daemon is asked of the home's project and the port")
		})
	}
}

// The daemon is asked by the label Compose gives a project's containers and by the published port. A
// filter written without its `label=` is refused («invalid filter»), and on a host where another
// server holds the port that error — not the line naming the flag — ended the run. The server's own
// container publishes nothing on Linux (the host's network): it is found by its network mode, or a
// rerun of a home that works ends on the port's usage error. The docker on the PATH is a script of
// the test's — the shell's builtins alone, as a test is promised no external command on its PATH: it
// writes down each call and answers what the case's next file says, each a printf of its own. Windows
// runs no such file: the test skips there and is counted.
func TestInitAsksTheDaemonByTheProjectLabel(t *testing.T) {
	skipShellClient(t)
	const project, port = "home-c-1a2b3c", "8116"
	label := "label=" + initComposeProjectLabel + "=" + project
	published := []string{"ps", "-q", "--filter", label, "--filter", "publish=" + port}
	anyOfProject := []string{"ps", "-q", "--filter", label}
	network := []string{"inspect", "--format", "{{.HostConfig.NetworkMode}}", "capsa-1"}
	for _, tc := range []struct {
		name    string
		answers []string // what the daemon answers, call by call
		calls   []string // every argument of every call, in the order the script wrote them
		ours    bool
	}{
		{"no container of the project", []string{"", ""}, append(slices.Clone(published), anyOfProject...), false},
		{"one publishes the port", []string{"capsa-1\n"}, published, true},
		{"one is on the host's network: the server, which binds the port as the host does", []string{"", "capsa-1\n", "host\n"},
			append(append(slices.Clone(published), anyOfProject...), network...), true},
		{"the project's containers are on a network of their own", []string{"", "capsa-1\n db-1\n", "home-c-1a2b3c_db\nbridge\n"},
			append(append(slices.Clone(published), anyOfProject...), "inspect", "--format", "{{.HostConfig.NetworkMode}}", "capsa-1", "db-1"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for i, answer := range tc.answers {
				file := ""
				if answer != "" {
					file = "printf '%s\\n' " + shQuote(answer) + "\n"
				}
				require.NoError(t, os.WriteFile(filepath.Join(dir, strconv.Itoa(i+1)), []byte(file), 0o644))
			}
			calls, count := filepath.Join(dir, "calls"), filepath.Join(dir, "count")
			d := shQuote(dir)
			script := "#!/bin/sh\nn=0\nprintf '%s\\n' \"$@\" >> " + shQuote(calls) + "\n{ read n < " + shQuote(count) +
				"; } 2>/dev/null\nn=$((n+1))\nprintf '%s\\n' \"$n\" > " + shQuote(count) + "\nif [ -f " + d + "/\"$n\" ]; then . " + d + "/\"$n\"; fi\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755))
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

			ours, err := dockerCLI{}.Holds(t.Context(), project, port)

			require.NoError(t, err)
			assert.Equal(t, tc.ours, ours)
			raw, err := os.ReadFile(calls)
			require.NoError(t, err)
			assert.Equal(t, tc.calls, strings.Fields(string(raw)), "the label names its key, as every filter does")
		})
	}
}

// A container of the home's own may hold a port — a rerun keeps its server — and a free one stops
// nothing: the run goes on as it did, to the first write and Compose.
func TestInitGoesPastAPortTheHomeHolds(t *testing.T) {
	clearSettings(t)
	home := filepath.Join(t.TempDir(), "home")
	docker := &fakeDocker{}
	useDocker(t, docker)
	useProbe(t, refused)
	held := heldPort(t)
	free := freePort(t)

	code, out, doc := initRun(t, "init", "--home", home, "--docker", "--database-port", held, "--http-port", free)
	require.Equal(t, exitFail, code, out.stderr)
	assert.Equal(t, "ready", doc.Stopped, "stopped where the server's wait ends, as with every port free")
	assert.NotContains(t, out.stderr, "is taken")
	assert.FileExists(t, filepath.Join(home, initEnvName))
	assert.Equal(t, []string{initProject(home) + " " + held}, docker.held, "the port nothing of the home holds was not asked of the daemon")
	require.Len(t, docker.ups, 1)
}

// A container is refused by its marker files, where the root says.
func TestInitRefusesAContainer(t *testing.T) {
	clearSettings(t)
	assert.False(t, inContainer(t.TempDir()))
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "run"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "run", ".containerenv"), nil, 0o600))
	assert.True(t, inContainer(root))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".dockerenv"), nil, 0o600))
	assert.True(t, inContainer(root))

	prev := initRoot
	initRoot = root
	t.Cleanup(func() { initRoot = prev })
	code, out := runArgs(t, "init", "--docker")
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "not in a container")
}

// A home that holds an env file is refused until --yes; with it the file is the backup and its own settings are written again.
func TestInitAgainKeepsTheEnvFile(t *testing.T) {
	clearSettings(t)
	home := t.TempDir()
	docker := &fakeDocker{}
	useDocker(t, docker)
	useProbe(t, refused)
	old := "CAPSA_DATABASE_URL=postgres://capsa:" + dsnPassword + "@127.0.0.1:1/capsa\nCAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:9/v1\n"
	require.NoError(t, os.WriteFile(filepath.Join(home, initEnvName), []byte(old), 0o600))

	code, out := runArgs(t, "init", "--home", home, "--docker")
	assert.Equal(t, exitFail, code, "a refusal, not a usage error")
	assert.Contains(t, out.stderr, "with --yes")
	assert.Empty(t, out.stdout, "no document: nothing was written")
	assert.Empty(t, docker.ups)
	kept, err := os.ReadFile(filepath.Join(home, initEnvName))
	require.NoError(t, err)
	assert.Equal(t, old, string(kept), "the refusal leaves the file as it stood")

	code, _, doc := initRun(t, "init", "--home", home, "--docker", "--yes")
	assert.Equal(t, exitFail, code, "the server never answers: the wait ends the command, the file standing")
	assert.NotEmpty(t, doc.Backup)
	assert.Equal(t, "set", doc.Embeddings, "the endpoint that stood in the file alone is the home's still")
	assert.NotContains(t, out.stderr, "search by meaning is off until then", "the way to an endpoint is said when none is set")
	got, err := os.ReadFile(doc.Backup)
	require.NoError(t, err)
	assert.Equal(t, old, string(got))
	assert.Contains(t, doc.Backup, initEnvName+".")
	assert.Contains(t, doc.Backup, initBackupSuffix)
	raw, err := os.ReadFile(filepath.Join(home, initEnvName))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "CAPSA_DATABASE_URL=postgres://capsa:")
	assert.Contains(t, string(raw), "CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:9/v1")
	assert.NoFileExists(t, filepath.Join(home, initEnvName+".tmp"), "the temporary file took the env file's name")
	entries, err := os.ReadDir(home)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.ElementsMatch(t, []string{initEnvName, filepath.Base(doc.Backup), initComposeName, initHostName}, names, "the env file, its backup, the two compose files — nothing else")
	require.Len(t, docker.ups, 1, "`up -d` runs again: nothing moves in a running installation")
}

// An address whose host cannot be read — not-a-url — leaves the provider view out of the document: the
// stopped diagnostic says the address stands and its host cannot be named, instead of stopping for a nil view.
// An address whose host cannot be read — not-a-url — leaves the provider view out of the document: the
// stopped diagnostic says the address stands and its host cannot be named, instead of stopping for a nil view.
func TestInitStoppedDocSurvivesAnAddressWithoutAHost(t *testing.T) {
	clearSettings(t)
	home := t.TempDir()
	docker := &fakeDocker{}
	useDocker(t, docker)
	useProbe(t, refused)
	require.NoError(t, os.WriteFile(filepath.Join(home, initEnvName), []byte("CAPSA_EMBEDDINGS_BASE_URL=not-a-url\n"), 0o600))

	code, out := runArgs(t, "init", "--home", home, "--docker", "--yes")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Contains(t, out.stderr, "init stopped at configuration", "the configuration refuses the address, and the stopped document stands")
	assert.Contains(t, out.stderr, "embeddings: a base URL is set — its host cannot be named; check its address in the env file")
}

// A compose file that is not the binary's is kept until --yes, the other one untouched.
func TestInitKeepsAComposeFileThatIsNotTheBinarys(t *testing.T) {
	clearSettings(t)
	home := filepath.Join(t.TempDir(), "home")
	docker := &fakeDocker{}
	useDocker(t, docker)
	useProbe(t, refused)
	custom := "services:\n  capsa:\n    environment:\n      CAPSA_LOG_LEVEL: debug\n"
	require.NoError(t, os.MkdirAll(home, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, initComposeName), []byte(custom), 0o644))

	code, _, doc := initRun(t, "init", "--home", home, "--docker")
	assert.Equal(t, exitFail, code)
	assert.Equal(t, []string{initComposeName}, doc.Server.Kept)
	got, err := os.ReadFile(filepath.Join(home, initComposeName))
	require.NoError(t, err)
	assert.Equal(t, custom, string(got), "kept as it stood: no env file in the home, and no --yes")
	got, err = os.ReadFile(filepath.Join(home, initHostName))
	require.NoError(t, err)
	assert.Equal(t, capsa.ComposeHostYAML, string(got))
	require.Len(t, docker.ups, 1, "the home's files are Compose's, kept or written")

	code, _, doc = initRun(t, "init", "--home", home, "--docker", "--yes")
	assert.Equal(t, exitFail, code)
	assert.Empty(t, doc.Server.Kept)
	got, err = os.ReadFile(filepath.Join(home, initComposeName))
	require.NoError(t, err)
	assert.Equal(t, capsa.ComposeYAML, string(got), "--yes writes the binary's over it")
}

// On a rerun the agent token is kept and the import goes on; the client's step is the one that stops.
func TestInitImportsBeforeTheClient(t *testing.T) {
	clearSettings(t)
	bundle, err := filepath.Abs(filepath.Join("..", "..", "testdata", "smoke"))
	require.NoError(t, err)
	dsn := roleDatabase(t)
	home := filepath.Join(t.TempDir(), "home")
	args := []string{"--home", home, "--database", dsn, "--login", "owner", "--bundle", bundle, "--slug", "smoke", "--client", "claude-desktop"}

	code, out, doc := initRun(t, append([]string{"init"}, args...)...)
	require.Equal(t, exitOK, code, out.stderr)
	require.Len(t, doc.Imports, 1)
	require.NotNil(t, doc.Client)
	assert.Nil(t, doc.Applied, "no --apply: the entry is printed, nothing runs")

	code, out, doc = initRun(t, append([]string{"init"}, append(args, "--yes")...)...)
	assert.Equal(t, exitFail, code)
	assert.Equal(t, "client", doc.Stopped)
	require.Len(t, doc.Imports, 1, "the import is reached before the client's step")
	assert.True(t, doc.Imports[0].Complete)
	assert.EqualValues(t, 3, doc.Imports[0].Stats.Unchanged)
	require.NotNil(t, doc.Client)
	assert.Contains(t, doc.Client.Note, "capsa token create --client")
	assert.Contains(t, out.stderr, "stopped at client")
}

// A revoked token's name is free again on a rerun: the token is made under it, its secret shown, the active one kept.
func TestInitMakesATokenAgainUnderARevokedName(t *testing.T) {
	clearSettings(t)
	dsn := roleDatabase(t)
	home := filepath.Join(t.TempDir(), "home")
	args := []string{"--home", home, "--database", dsn, "--login", "owner"}

	code, out, _ := initRun(t, append([]string{"init"}, args...)...)
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, "token", "revoke", "--name", initAgentToken)
	require.Equal(t, exitOK, code, out.stderr)

	code, out, doc := initRun(t, append([]string{"init"}, append(args, "--yes")...)...)
	require.Equal(t, exitOK, code, out.stderr)
	require.Len(t, doc.Tokens, 2)
	assert.Equal(t, initAdminToken, doc.Tokens[0].Name)
	assert.True(t, doc.Tokens[0].Kept, "the admin's stayed active: kept, no secret")
	assert.Empty(t, doc.Tokens[0].Token)
	assert.Equal(t, initAgentToken, doc.Tokens[1].Name)
	assert.False(t, doc.Tokens[1].Kept, "the agent's was revoked: made again under its name")
	assert.NotEmpty(t, doc.Tokens[1].Token, "shown once, at its making")
}

// An interrupt in a write through the service ends that step: the document is printed, with no secret.
func TestInitInterruptedAfterTheServerPrintsTheDocument(t *testing.T) {
	clearSettings(t)
	var interrupt func()
	armed := false
	prev := applyContext
	applyContext = func(parent context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(parent)
		interrupt = cancel
		if armed {
			cancel()
		}
		return ctx, cancel
	}
	t.Cleanup(func() { applyContext = prev })
	home := filepath.Join(t.TempDir(), "home")
	useDocker(t, &fakeDocker{})
	// The interrupt lands between the wait and the first write through the service.
	useProbe(t, func(string) error {
		armed = true
		return nil
	})

	code, out, doc := initRun(t, "init", "--home", home, "--docker", "--database-port", initDockerReady(t), "--login", "owner", "--client", "claude-desktop")
	assert.Equal(t, exitFail, code)
	assert.Equal(t, "login", doc.Stopped)
	assert.Empty(t, doc.Login, "no login was made under the interrupt")
	assert.Empty(t, doc.Tokens)
	assert.Empty(t, doc.Password)
	assert.Contains(t, out.stderr, "stopped at login")
	assert.Nil(t, doc.Client)
	require.NotNil(t, interrupt, "the guard stood over the writes")
}

// An import under an interrupt stops at once: nothing stored, the document printed.
func TestInitImportUnderAnInterruptPrintsTheDocument(t *testing.T) {
	c := loadedCLI(t)
	svc, err := c.service()
	require.NoError(t, err)
	bundle, err := filepath.Abs(filepath.Join("..", "..", "testdata", "smoke"))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	doc := &initDoc{Tokens: []initTokenView{}, Imports: []initImportView{}}

	err = initImport(ctx, &cobra.Command{}, &initOptions{bundle: bundle, slug: "kb"}, svc, doc)
	require.Error(t, err, "a cancelled import is an error, not a success")
	assert.Equal(t, "import", doc.Stopped)
	require.Len(t, doc.Imports, 1)
	assert.False(t, doc.Imports[0].Complete)
}

// The wait for the server: three calls and one line, two minutes, an interrupt.
func TestAwaitReady(t *testing.T) {
	now, after := fastClock()
	var out strings.Builder
	calls := 0
	err := awaitReady(context.Background(), &out, func(string) error {
		calls++
		if calls < 3 {
			return refused("")
		}
		return nil
	}, "127.0.0.1:1", now, after)
	require.NoError(t, err)
	assert.Equal(t, 3, calls)
	assert.Equal(t, "waiting for capsa on 127.0.0.1:1 (up to 2m0s)\n", out.String(), "the first line alone")

	out.Reset()
	now, after = fastClock()
	err = awaitReady(context.Background(), &out, func(string) error { return refused("") }, "127.0.0.1:1", now, after)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "capsa did not answer on 127.0.0.1:1 in 2m0s")
	assert.Contains(t, err.Error(), "connection refused", "the last probe's reason")
	assert.Equal(t, 11, strings.Count(out.String(), "still waiting"), "at 10 s, 20 s … 1m50s: %s", out.String())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out.Reset()
	now, after = fastClock()
	err = awaitReady(ctx, &out, func(string) error { return refused("") }, "127.0.0.1:1", now, after)
	require.ErrorIs(t, err, context.Canceled)
}

// A value is written as an env file reads it back; a quote or a newline is refused.
func TestEnvValueIsReadBackAsWritten(t *testing.T) {
	bare, err := envValue("CAPSA_A", "http://127.0.0.1:9/v1?a=b&c=d")
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:9/v1?a=b&c=d", bare)
	quoted, err := envValue("CAPSA_A", "a b#c=d$e\"f")
	require.NoError(t, err)
	assert.Equal(t, "'a b#c=d$e\"f'", quoted)
	_, err = envValue("CAPSA_A", "it's")
	require.Error(t, err)
	_, err = envValue("CAPSA_A", "a\nb")
	require.Error(t, err)

	text, err := renderInitEnv([]envLine{{"CAPSA_A", "word"}, {"CAPSA_B", "a b#c=d$e\"f"}, {"CAPSA_C", ""}, {"CAPSA_D", "CAPSA_B=a b"}}, false)
	require.NoError(t, err)
	got, err := godotenv.Parse(strings.NewReader(text))
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"CAPSA_A": "word", "CAPSA_B": "a b#c=d$e\"f", "CAPSA_C": "", "CAPSA_D": "CAPSA_B=a b"}, got)
}

// The header of the env file says how every later command reads it: with no ENV_FILE for the default
// home, and with ENV_FILE=<this file> for a home --home named.
func TestRenderInitEnvHeader(t *testing.T) {
	lines := []envLine{{"CAPSA_A", "word"}}
	for _, tt := range []struct {
		defaultHome bool
		want, not   string
	}{
		{true, "read when ENV_FILE names\n# no file and no .env stands in the working directory, and the environment wins over it.", "(ENV_FILE=<this file>)"},
		{false, "(ENV_FILE=<this file>), and — with the compose files beside it — of Compose.", "environment wins over it"},
	} {
		text, err := renderInitEnv(lines, tt.defaultHome)
		require.NoError(t, err)
		assert.Contains(t, text, tt.want)
		assert.NotContains(t, text, tt.not)
		assert.True(t, strings.HasPrefix(text, "# capsa: written by `capsa init`. The settings of every capsa command on this host"))
	}
}

// A home made with no --home is the default one, which no command needs ENV_FILE for: the last message
// says so, and the env file's header too. The home is the test's own.
func TestInitOnTheDefaultHomeNeedsNoEnvFile(t *testing.T) {
	clearSettings(t)
	home := t.TempDir()
	previous := capsa.SetHomeLookup(func() (string, error) { return home, nil })
	t.Cleanup(func() { capsa.SetHomeLookup(previous) })
	useDocker(t, &fakeDocker{})
	useProbe(t, func(string) error { return nil })
	port := initDockerReady(t)

	code, out, doc := initRun(t, "init", "--docker", "--database-port", port, "--client", "opencode", "--transport", transportStdio)
	require.Equal(t, exitOK, code, out.stderr)
	defaultHome, err := capsa.DefaultHome()
	require.NoError(t, err)
	assert.Equal(t, defaultHome, doc.Home)
	assert.Equal(t, filepath.Join(defaultHome, initEnvName), doc.EnvFile)
	assert.Contains(t, out.stderr, "home: "+defaultHome+" — the default home: every later capsa command on this host reads the env file there with no")
	assert.Contains(t, out.stderr, "next: capsa doctor\n")
	assert.NotContains(t, out.stderr, "ENV_FILE=")
	raw, err := os.ReadFile(doc.EnvFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "read when ENV_FILE names")
	assert.NotContains(t, string(raw), "(ENV_FILE=<this file>)")

	// The stdio entry is the bridge's: the server's address as the env file names it and the token, no ENV_FILE —
	// the entry of the direct database door is not written here.
	addr, err := godotenv.Unmarshal(string(raw))
	require.NoError(t, err)
	server := bridgeAddress(addr["CAPSA_HTTP_ADDR"])
	assertInitEntryIsTheBridges(t, &doc, server)
}

// assertInitEntryIsTheBridges pins a stdio entry of capsa init: its environment holds the server's address
// and the agent's token, no ENV_FILE, and the database empty.
func assertInitEntryIsTheBridges(t *testing.T, doc *initDoc, server string) {
	t.Helper()
	require.NotNil(t, doc.Client)
	entry, err := json.Marshal(doc.Client.Entry)
	require.NoError(t, err)
	assert.Contains(t, string(entry), doc.Tokens[1].Token, "the agent's token is handed over all the same")
	assert.Contains(t, string(entry), `"CAPSA_SERVER_URL":"`+server+`","CAPSA_TOKEN":"`+doc.Tokens[1].Token+`"`, "the environment is the bridge's two variables")
	assert.Contains(t, string(entry), `"CAPSA_DATABASE_URL":""`, "and the database, left empty: the home's env file names it")
	assert.NotContains(t, string(entry), "ENV_FILE")
	assert.Contains(t, doc.Client.Command, "--env CAPSA_SERVER_URL="+server)
	assert.Contains(t, doc.Client.Command, "--env CAPSA_DATABASE_URL= ")
	assert.Contains(t, doc.Client.Command, "--env CAPSA_TOKEN="+doc.Tokens[1].Token)
	assert.NotContains(t, doc.Client.Command, "ENV_FILE")
	assert.Contains(t, doc.Client.Note, "the entry runs `capsa mcp` as the bridge")
}

// bridgeAddress is the address of /mcp without its path: the base address a bridge's entry names.
func TestBridgeAddress(t *testing.T) {
	assert.Equal(t, "http://127.0.0.1:8116", bridgeAddress("127.0.0.1:8116"))
	assert.Equal(t, "http://127.0.0.1:8116", bridgeAddress("0.0.0.0:8116"), "a wildcard is reached on the loopback")
	_, err := (&clientEntry{client: clients[0], transport: transportStdio}).bridgedTo("127.0.0.1:8116/mcp")
	require.Error(t, err, "no scheme: not a server's base address")
}

// The end says how capsa runs on the system found: Compose's command for its service; a systemd user unit's
// commands where one is written; and one line where no systemd is — what became of the server that
// `capsa serve start` would start. No unit is written there.
func TestInitSaysHowTheServerRuns(t *testing.T) {
	clearSettings(t)
	cmd := &cobra.Command{Use: "init"}
	line := func(doc *initDoc) string {
		done := capsys(t)
		printInitDoc(cmd, doc)
		out := done()
		require.NotContains(t, out.stderr, "stopped at")
		for l := range strings.SplitSeq(out.stderr, "\n") {
			if strings.HasPrefix(l, "console:") {
				return l
			}
		}
		t.Fatal("no console line on stderr:\n" + out.stderr)
		return ""
	}
	home := t.TempDir()
	compose := &initDoc{Home: home, EnvFile: filepath.Join(home, initEnvName), defaultHome: true, Login: "owner",
		Server: initServerView{Mode: initModeDocker, ConsoleURL: "http://127.0.0.1:8116/admin/", Project: "h-1234abcd", compose: []string{"compose.yaml", "docker-compose.host.yml"}}}
	assert.Contains(t, line(compose), " — Compose runs capsa (the project h-1234abcd): in "+home+", docker compose -p h-1234abcd -f compose.yaml -f docker-compose.host.yml stop")
	assert.NotContains(t, line(compose), "systemctl")

	unit := &initDoc{Home: home, EnvFile: filepath.Join(home, initEnvName), Login: "owner",
		Server: initServerView{Mode: initModeDatabase, ConsoleURL: "http://127.0.0.1:8116/admin/", Unit: filepath.Join(home, initUnitName)}}
	assert.Contains(t, line(unit), "systemctl --user link "+shQuote(filepath.Join(home, initUnitName))+" && systemctl --user enable --now capsa")

	none := &initDoc{Home: home, EnvFile: filepath.Join(home, initEnvName), defaultHome: true, Login: "owner",
		Server: initServerView{Mode: initModeDatabase, ConsoleURL: "http://127.0.0.1:8116/admin/"}}
	got := line(none)
	assert.Contains(t, got, " (no systemd here: the server is not started — capsa serve start)")
	assert.NotContains(t, got, "systemctl")
	assert.NoFileExists(t, filepath.Join(home, initUnitName), "no systemd: no unit is written")
}

// The end of a stopped run names what stands — the login and the tokens the run made in the database among it —
// and how each is taken back: with Compose the database's volume goes with it; on a server that stays, each by
// its command. What an earlier run made and this one kept is not this run's to take back.
func TestInitStoppedEndNamesWhatTheRunMade(t *testing.T) {
	clearSettings(t)
	cmd := &cobra.Command{Use: "init"}
	home := t.TempDir()
	env := filepath.Join(home, initEnvName)
	prefix := "ENV_FILE=" + shQuote(env) + " "
	end := func(doc *initDoc) string {
		done := capsys(t)
		printInitDoc(cmd, doc)
		out := done()
		i := strings.Index(out.stderr, "stopped at ")
		require.NotEqual(t, -1, i, out.stderr)
		return out.stderr[i:]
	}
	made := []initTokenView{{Name: "admin", Token: "a-made-up-secret"}, {Name: "agent", Token: "another-made-up-secret"}}
	kept := []initTokenView{{Name: "admin", Kept: true}, {Name: "agent", Kept: true}}
	compose := initServerView{Mode: initModeDocker, Project: "h-1234abcd", compose: []string{"compose.yaml", "docker-compose.host.yml"}}
	existing := initServerView{Mode: initModeDatabase}
	down := "docker compose -p h-1234abcd -f compose.yaml -f docker-compose.host.yml"
	for _, tc := range []struct {
		name string
		doc  *initDoc
		want []string
		not  []string
	}{
		{"the stop came before the login", &initDoc{Home: home, EnvFile: env, Stopped: "ready", Server: compose},
			[]string{"stopped at ready: the env file stands, and the compose files in " + home + " with what Docker made — capsa did not answer in time",
				"to take back what stands: " + down + " down -v (the database's volume goes with it), then the home's files; " + prefix + "capsa doctor says what is missing\n"},
			[]string{"in the database", "token revoke"}},
		{"the login and the tokens made, Compose's way", &initDoc{Home: home, EnvFile: env, Stopped: "import", Server: compose, Login: "owner", Tokens: made},
			[]string{"stopped at import: the env file stands, and the compose files in " + home + " with what Docker made, and in the database the console's login owner with the tokens admin and agent — capsa's error line says why\n",
				"to take back what stands: " + down + " down -v (the database's volume goes with it), then the home's files; " + prefix + "capsa doctor says what is missing\n"},
			[]string{"token revoke"}},
		{"the login and the tokens made, on a server that stays", &initDoc{Home: home, EnvFile: env, Stopped: "import", Server: existing, Login: "owner", Tokens: made},
			[]string{"stopped at import: the env file stands, and in the database the console's login owner with the tokens admin and agent — capsa's error line says why\n" +
				"  to take back what stands: " + prefix + "capsa token revoke --name admin; " + prefix + "capsa token revoke --name agent; " + prefix +
				"capsa user disable owner, then the home's files; " + prefix + "capsa doctor says what is missing\n"},
			[]string{"docker compose"}},
		{"the admin token alone, the agent's refused, on the default home", &initDoc{Home: home, EnvFile: env, Stopped: "tokens", Server: existing, Login: "owner", Tokens: made[:1], defaultHome: true},
			[]string{"stopped at tokens: the env file stands, and in the database the console's login owner with the tokens admin — capsa's error line says why\n" +
				"  to take back what stands: capsa token revoke --name admin; capsa user disable owner, then the home's files; capsa doctor says what is missing\n"},
			[]string{"--name agent", "ENV_FILE="}},
		{"the login and the tokens kept from an earlier run", &initDoc{Home: home, EnvFile: env, Stopped: "import", Server: existing, Login: "owner", LoginKept: true, Tokens: kept},
			[]string{"stopped at import: the env file stands — capsa's error line says why; " + prefix + "capsa doctor says what is missing\n"},
			[]string{"in the database", "token revoke"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := end(tc.doc)
			for _, want := range tc.want {
				assert.Contains(t, got, want)
			}
			for _, not := range tc.not {
				assert.NotContains(t, got, not)
			}
		})
	}
}

// The user unit names the env file twice and the binary; a `%` is doubled.
func TestInitUnitText(t *testing.T) {
	unit, err := initUnit("/home/o/100%/.env", "/usr/bin/capsa")
	require.NoError(t, err)
	assert.Contains(t, unit, "Environment=ENV_FILE=/home/o/100%%/.env\nEnvironmentFile=/home/o/100%%/.env\nExecStart=/usr/bin/capsa serve\n")
	assert.Contains(t, unit, "WantedBy=default.target")
	_, err = initUnit("/home/a b/.env", "capsa")
	require.Error(t, err, "a unit's line is read as words")
}

// The settings of init's environment reach the env file as they were; on a rerun the environment's value stands over the old file's.
func TestInitEnvPassesTheEnvironment(t *testing.T) {
	in := &initOptions{httpPort: "8116", databasePort: "5432", databasePassword: "generated-" + "one"}
	environ := []string{"PATH=/bin", "CAPSA_EMBEDDINGS_MODEL=m", "CAPSA_EMBEDDINGS_BASE_URL=", initKeyImageTag + "=edge", "CAPSA_EMBEDDINGS_API_KEY=k", "CAPSA_EMBEDDINGS_RECIPE=v3"}
	docker := initEnv(in, initModeDocker, "postgres://capsa:generated-one@127.0.0.1:5432/capsa?sslmode=disable", environ, nil)
	assert.Equal(t, []envLine{
		{initKeyDatabaseURL, "postgres://capsa:generated-one@127.0.0.1:5432/capsa?sslmode=disable"}, {initKeyHTTPAddr, "127.0.0.1:8116"},
		{initKeyHTTPPort, "8116"}, {initKeyDatabasePort, "5432"}, {initKeyDatabasePassword, "generated-one"},
		{"CAPSA_EMBEDDINGS_API_KEY", "k"}, {"CAPSA_EMBEDDINGS_BASE_URL", ""}, {"CAPSA_EMBEDDINGS_MODEL", "m"},
		{"CAPSA_EMBEDDINGS_RECIPE", "v3"}, {initKeyImageTag, "edge"},
	}, docker)
	assert.Equal(t, "none", in.embeddings(docker), "no endpoint: search by words alone")
	standalone := initEnv(in, initModeDatabase, "postgres://capsa:pw@db.example:5432/capsa", environ, nil)
	assert.Equal(t, []envLine{
		{initKeyDatabaseURL, "postgres://capsa:pw@db.example:5432/capsa"}, {initKeyHTTPAddr, "127.0.0.1:8116"},
		{"CAPSA_EMBEDDINGS_API_KEY", "k"}, {"CAPSA_EMBEDDINGS_BASE_URL", ""}, {"CAPSA_EMBEDDINGS_MODEL", "m"},
		{"CAPSA_EMBEDDINGS_RECIPE", "v3"},
	}, standalone, "the image tag and the database's password are the compose way's")

	old := oldEnv([]byte("CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:9/v1\nCAPSA_EMBEDDINGS_MODEL=the-old-one\nCAPSA_DATABASE_PASSWORD=the-old-password\nCAPSA_IMAGE_TAG=0.3.0\nCAPSA_TOOLS=memory\n"))
	assert.Len(t, old, 5)
	again := initEnv(in, initModeDatabase, "postgres://capsa:pw@db.example:5432/capsa", environ, old)
	assert.Equal(t, []envLine{
		{initKeyDatabaseURL, "postgres://capsa:pw@db.example:5432/capsa"}, {initKeyHTTPAddr, "127.0.0.1:8116"},
		{"CAPSA_EMBEDDINGS_API_KEY", "k"}, {"CAPSA_EMBEDDINGS_BASE_URL", "http://127.0.0.1:9/v1"}, {"CAPSA_EMBEDDINGS_MODEL", "m"},
		{"CAPSA_EMBEDDINGS_RECIPE", "v3"},
	}, again, "the endpoint of the file alone comes back — the environment holds its key empty; the key and the model are the environment's; the tag and the password are the compose way's; CAPSA_TOOLS is nobody's")
	assert.Equal(t, "set", in.embeddings(again))
	assert.Empty(t, oldEnv(nil), "no file: nothing to write again")
}

// Compose's project is a home's own, and always a name Compose takes.
func TestInitProject(t *testing.T) {
	assert.Equal(t, initProject("/srv/a/capsa"), initProject("/srv/a/capsa"), "a rerun selects the same project")
	assert.NotEqual(t, initProject("/srv/a/capsa"), initProject("/srv/b/capsa"), "two homes of one name: two projects")
	assert.Regexp(t, `^[a-z0-9_-]+-[0-9a-f]{8}$`, initProject("/srv/a/capsa"))
	assert.Regexp(t, `^[a-z0-9_-]+-[0-9a-f]{8}$`, initProject("/srv/A/Capsa X"), "a name Compose would not take is kept to one it does")
}

// A server's address is shown without its user information: the user name as the password, since a key is
// written as the user name as often; a refused value is not echoed.
func TestInitShowsNoPasswordOfAServer(t *testing.T) {
	for _, tc := range []struct{ name, address, shown string }{
		{"a user name and a password", "http://u:secret-one@old.example:6969/v1", "http://***@old.example:6969/v1"},
		{"a key as the user name", "postgres://secret-two@db.example:5432/capsa", "postgres://***@db.example:5432/capsa"},
		{"no user information", "postgres://db.example:5432/capsa", "postgres://db.example:5432/capsa"},
		{"a scheme of neither", "ftp://u:secret-three@old.example", "(not a URL with a host)"},
		{"no host", "http://u:secret-four@", "(not a URL with a host)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.shown, initMaskURL(tc.address))
		})
	}

	clearSettings(t)
	docker := &fakeDocker{}
	useDocker(t, docker)
	home := filepath.Join(t.TempDir(), "home")
	code, out := runArgs(t, "init", "--home", home, "--database", "mysql://u:secret-five@db.example/capsa")
	assert.Equal(t, exitUsage, code)
	assert.Contains(t, out.stderr, "URL form")
	assert.NotContains(t, out.stderr, "secret-five")
	assert.NoDirExists(t, home)

	// An address that names no server: the run stops at the database, the
	// document prints, and nothing of the address is written anywhere.
	code, out, doc := initRun(t, "init", "--home", home, "--database", "postgres://u:secret-six@"+closedPort(t)+"/capsa")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Equal(t, "database", doc.Stopped)
	assert.Nil(t, doc.Database, "the server was never read")
	assert.Empty(t, doc.Server.URL)
	assert.NotContains(t, out.stdout+out.stderr, "secret-six")
	assert.NoFileExists(t, filepath.Join(home, initEnvName), "nothing was written")
}

// On a superuser's address, one run makes the role, the database and the schema, and the home, the login,
// the two tokens and the import stand on it; again with --yes, the installation and its password are kept.
func TestInitOnAnExistingServer(t *testing.T) {
	clearSettings(t)
	bundle, err := filepath.Abs(filepath.Join("..", "..", "testdata", "smoke"))
	require.NoError(t, err)
	p := testdb.NewPG(t)
	admin := p.DB(t)
	// The names are the run's own: whatever an earlier test's home left on them is dropped, so the run
	// meets a server that carries nothing of capsa's.
	// The names are the run's own: whatever an earlier test's home left on them is dropped, so the run
	// meets a server that carries nothing of capsa's — the template first: an init stands it as the role's.
	dropInitNames(t, admin)
	useSystemd(t, true)
	home := filepath.Join(t.TempDir(), "home")
	args := []string{"--home", home, "--database", p.URL, "--login", "owner", "--bundle", bundle, "--slug", "smoke"}

	// The environment names no setting: a base lives in a database of its own by default, and the init stands the
	// template itself — the role it made may make the database and is refused the extensions — so the import runs.
	code, out, doc := initRun(t, append([]string{"init"}, args...)...)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, initModeDatabase, doc.Server.Mode)
	require.NotNil(t, doc.Database)
	assert.Equal(t, initDatabaseMade, doc.Database.Status)
	assert.Equal(t, initTemplateMade, doc.Database.Template)
	var owner string
	require.NoError(t, admin.QueryRowContext(t.Context(),
		`SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = $1`, store.TemplateDatabase).Scan(&owner))
	assert.Equal(t, initDatabaseRole, owner, "the role owns the template, and copies it when a base is made")
	assert.NotEmpty(t, doc.Database.Password, "the role's password, shown once")
	assert.NotContains(t, out.stderr, doc.Database.Password, "a password is on stderr never")
	assert.Equal(t, "http://127.0.0.1:8116/admin/", doc.Server.ConsoleURL)
	assert.Equal(t, filepath.Join(home, initUnitName), doc.Server.Unit)
	assert.Equal(t, "owner", doc.Login)
	assert.False(t, doc.LoginKept)
	assert.Len(t, doc.Password, initPasswordLength, "no terminal: generated, and shown once")
	assert.Equal(t, "none", doc.Embeddings)
	// No endpoint: `next:` carries the way to one — two settings of the env file, a key among them on no flag —
	// and the command after it.
	assert.Contains(t, out.stderr, "next: ENV_FILE="+shQuote(filepath.Join(home, initEnvName))+" capsa doctor\n"+
		"      "+initKeyEmbedURL+" and "+initKeyEmbedModel+" in the env file ("+initKeyEmbedKey+" too, for a hosted one) — search by meaning is off until then\n"+
		"      then ENV_FILE="+shQuote(filepath.Join(home, initEnvName))+" capsa index — it embeds every pending chunk\n")
	require.Len(t, doc.Tokens, 2)
	assert.Equal(t, initAdminToken, doc.Tokens[0].Name)
	assert.Equal(t, []string{"admin"}, doc.Tokens[0].Scopes)
	assert.Equal(t, initAgentToken, doc.Tokens[1].Name)
	assert.Equal(t, []string{"read", "write"}, doc.Tokens[1].Scopes)
	for _, tok := range doc.Tokens {
		assert.NotEmpty(t, tok.Token, tok.Name)
		assert.False(t, tok.Kept)
		assert.NotContains(t, out.stderr, tok.Token, "a token is on stderr never")
	}
	require.Len(t, doc.Imports, 1)
	assert.True(t, doc.Imports[0].Complete)
	require.NotNil(t, doc.Imports[0].Stats)
	assert.EqualValues(t, 3, doc.Imports[0].Stats.Concepts)
	assert.NotContains(t, out.stderr, doc.Password, "the password is on stderr never")
	assert.Contains(t, out.stderr, "next: ENV_FILE="+shQuote(filepath.Join(home, initEnvName))+" capsa doctor")
	assert.Contains(t, out.stderr, "systemctl --user enable --now capsa")

	// The env file takes the role's address, with the password in its userinfo alone.
	got, err := godotenv.Read(filepath.Join(home, initEnvName))
	require.NoError(t, err)
	u, err := url.Parse(got[initKeyDatabaseURL])
	require.NoError(t, err)
	assert.Equal(t, "capsa", u.User.Username())
	filePassword, set := u.User.Password()
	require.True(t, set, "the address carries the role's password")
	assert.NotEmpty(t, filePassword)
	assert.Equal(t, "/capsa", u.Path)
	_, port, err := net.SplitHostPort(u.Host)
	require.NoError(t, err)
	parsed, err := url.Parse(p.URL)
	require.NoError(t, err)
	assert.Equal(t, parsed.Port(), port, "the role's database stands on the tests' server")
	assert.Equal(t, "postgres://***@"+u.Host+"/capsa?sslmode=disable", doc.Server.URL)
	unit, err := os.ReadFile(doc.Server.Unit)
	require.NoError(t, err)
	assert.Contains(t, string(unit), "EnvironmentFile="+filepath.Join(home, initEnvName)+"\n")
	assert.Contains(t, string(unit), " serve\n")

	code, out, doc = initRun(t, append([]string{"init"}, append(args, "--yes")...)...)
	require.Equal(t, exitOK, code, out.stderr)
	require.NotNil(t, doc.Database)
	assert.Equal(t, initDatabaseKept, doc.Database.Status, "the installation stood: nothing was made again")
	assert.Equal(t, initTemplateStood, doc.Database.Template, "the template stood: it is left alone")
	assert.Empty(t, doc.Database.Password, "the password is kept: there is none to show")
	assert.True(t, doc.LoginKept)
	assert.Empty(t, doc.Password, "the login is kept: there is no password to show")
	assert.NotEmpty(t, doc.Backup)
	require.Len(t, doc.Tokens, 2)
	for _, tok := range doc.Tokens {
		assert.True(t, tok.Kept, tok.Name)
		assert.Empty(t, tok.Token, "a kept token's secret was shown once, at its making")
	}
	assert.Contains(t, out.stderr, "those that existed are kept")
	require.Len(t, doc.Imports, 1, "the import goes on")
	assert.EqualValues(t, 3, doc.Imports[0].Stats.Unchanged)
}

// The import that made a bundle says, once, how many bundles a memory needs and
// where to read it; a rerun that stored nothing new does not say it again.
func TestInitSaysHowManyBundlesAfterTheFirstImport(t *testing.T) {
	clearSettings(t)
	bundle, err := filepath.Abs(filepath.Join("..", "..", "testdata", "smoke"))
	require.NoError(t, err)
	dsn := roleDatabase(t)
	home := filepath.Join(t.TempDir(), "home")
	args := []string{"--home", home, "--database", dsn, "--login", "owner", "--bundle", bundle, "--slug", "smoke"}

	code, out, doc := initRun(t, append([]string{"init"}, args...)...)
	require.Equal(t, exitOK, code, out.stderr)
	require.EqualValues(t, 3, doc.Imports[0].Stats.Created)
	assert.Contains(t, out.stderr, `bundles: one bundle is enough for one person's memory; a split is for an agent that must not read the other part (README, "How many bundles")`+"\n")
	assert.Equal(t, 1, strings.Count(out.stderr, "bundles: "), "one line")
	assert.Less(t, strings.Index(out.stderr, "bundles: "), strings.Index(out.stderr, "next: "), "before the next steps")

	// A rerun stores nothing new: the line is not said again.
	code, out, doc = initRun(t, append([]string{"init"}, append(args, "--yes")...)...)
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 3, doc.Imports[0].Stats.Unchanged)
	assert.NotContains(t, out.stderr, "bundles: ")
}

// Docker's mode with the database of the compose way on the tests' server: a stdio client's entry is the
// bridge's, to the server on the home's port — it names no env file.
func TestInitDockerModeOnTheTestServer(t *testing.T) {
	clearSettings(t)
	port := initDockerReady(t)
	home := filepath.Join(t.TempDir(), "home")
	docker := &fakeDocker{}
	useDocker(t, docker)
	useProbe(t, func(addr string) error {
		assert.Equal(t, "127.0.0.1:8116", addr, "`ready`'s own probe, on the home's port")
		return nil
	})

	code, out, doc := initRun(t, "init", "--home", home, "--docker", "--database-port", port, "--client", "claude-desktop")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, initModeDocker, doc.Server.Mode)
	assert.Contains(t, doc.Server.URL, "postgres://***@127.0.0.1:"+port+"/capsa", "the database of the compose way, masked")
	assert.Empty(t, doc.Server.Unit, "no unit: Compose runs the server")
	require.Len(t, doc.Tokens, 2)
	require.NotNil(t, doc.Client)
	assert.Equal(t, "claude-desktop", doc.Client.Client)
	assert.Equal(t, transportStdio, doc.Client.Transport)
	entry, err := json.Marshal(doc.Client.Entry)
	require.NoError(t, err)
	assert.Contains(t, string(entry), `"CAPSA_SERVER_URL":"http://127.0.0.1:8116"`, "the entry is the bridge's, to the server on the home's port")
	assert.NotContains(t, string(entry), filepath.Join(home, initEnvName), "no env file: the client's binary opens no database")
	assert.Contains(t, string(entry), doc.Tokens[1].Token, "the agent's token, not the admin's")
	assert.NotContains(t, string(entry), doc.Tokens[0].Token)
	require.Len(t, docker.ups, 1)
	assert.NoFileExists(t, filepath.Join(home, initUnitName))
}

// A refused import stops the command after everything else stands; each finding is on stderr, never a value.
func TestInitStopsAtARefusedImport(t *testing.T) {
	clearSettings(t)
	dsn := roleDatabase(t)
	root := t.TempDir()
	line := "ghp_" + "A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	generated := "generated: { by: human:a, at: \"2026-06-20T00:00:00Z\" }\n"
	body := "---\ntype: Note\ntitle: The leaky note\ndescription: Holds a line.\n" + generated + "---\n# Leaky\n\nThe key is " + line + ".\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "leaky.md"), []byte(body), 0o600))
	home := filepath.Join(t.TempDir(), "home")

	code, out, doc := initRun(t, "init", "--home", home, "--database", dsn, "--login", "owner", "--bundle", root, "--slug", "kb")
	assert.Equal(t, exitFail, code)
	assert.Equal(t, "import", doc.Stopped)
	assert.Equal(t, "owner", doc.Login, "the login stands")
	require.Len(t, doc.Imports, 1)
	assert.False(t, doc.Imports[0].Complete)
	assert.Nil(t, doc.Imports[0].Stats, "nothing was stored")
	require.Len(t, doc.Tokens, 2)
	for _, tok := range doc.Tokens {
		assert.NotEmpty(t, tok.Token, tok.Name)
	}
	assert.Contains(t, out.stderr, "leaky.md:9 (an API key)")
	assert.NotContains(t, out.stderr, "A1b2", "the value never reaches stderr")
	assert.Contains(t, out.stderr, "the way back in")
	assert.NotContains(t, out.stderr, "next: ENV_FILE=", "a stopped run names what stands, not what is next")
	// The end names the login and the tokens the run made in the database that stays, and the commands that take them back.
	prefix := "ENV_FILE=" + shQuote(filepath.Join(home, initEnvName)) + " "
	assert.Contains(t, out.stderr, "stopped at import: the env file stands, and in the database the console's login owner with the tokens admin and agent — capsa's error line says why\n"+
		"  to take back what stands: "+prefix+"capsa token revoke --name admin; "+prefix+"capsa token revoke --name agent; "+prefix+
		"capsa user disable owner, then the home's files; "+prefix+"capsa doctor says what is missing\n")
}

// A wrong --bundle, --slug or --exclude is answered before anything is made, as every wrong flag is (exit 2): the
// home is not written, Docker is asked nothing, and the database the compose way names holds no login and no
// token. The import refuses the same three before its first write.
func TestInitChecksTheBundleBeforeAnythingIsMade(t *testing.T) {
	clearSettings(t)
	root := t.TempDir()
	notes := filepath.Join(root, "notes")
	require.NoError(t, os.MkdirAll(notes, 0o700))
	missing := filepath.Join(root, "nowhere")
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"a directory that is not there", []string{"--bundle", missing, "--slug", "kb"}, []string{"--bundle " + missing}},
		{"a slug that is not one", []string{"--bundle", notes, "--slug", "KB"}, []string{"--slug", `"KB"`}},
		{"a pattern that cannot be read", []string{"--bundle", notes, "--slug", "kb", "--exclude", "drafts/**"}, []string{"--exclude", `drafts/**`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearSettings(t)
			port := initDockerReady(t)
			home := filepath.Join(t.TempDir(), "home")
			docker := &fakeDocker{}
			useDocker(t, docker)
			useProbe(t, func(string) error { return nil })
			code, out := runArgs(t, append([]string{"init", "--home", home, "--docker", "--database-port", port}, tc.args...)...)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Empty(t, out.stdout, "no document: nothing was made, so nothing is shown once")
			for _, want := range tc.want {
				assert.Contains(t, out.stderr, want)
			}
			assert.NoDirExists(t, home, "the home is not written: no env file, no compose file")
			assert.Empty(t, docker.ups, "Compose starts nothing")
			assert.Empty(t, docker.held, "Docker is asked nothing")
			assert.Zero(t, initSchemaTables(t), "the database the compose way names holds no table of the schema: no login and no token were made")
		})
	}
}

// initSchemaTables is how many of the schema's two tables — of an account and of a token — stand in the database
// of the compose way on the tests' server: zero where no run reached the database, as one refused a wrong flag.
func initSchemaTables(t *testing.T) int {
	t.Helper()
	dsn, err := initAddressAs(testdb.NewPG(t).URL, initDatabaseRole, initTestPassword, initDatabaseName)
	require.NoError(t, err)
	db, err := postgres.Open(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var n int
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM pg_class WHERE relkind = 'r' AND relname IN ('users', 'tokens')`).Scan(&n))
	return n
}

// initTestPassword is the password the replaced generator makes for the database of the compose way: a made-up
// one, for a server of the tests' own.
const initTestPassword = "compose-init-" + "db-password"

// initDockerReady points the compose way at the tests' server: the database its compose files name — the role
// and the database capsa — stands there fresh, on the password the replaced generator makes, both extensions in
// it, and the port it publishes is answered. Whatever stood on the name is dropped first: one test's home never
// holds another's.
func initDockerReady(t *testing.T) string {
	t.Helper()
	prev := initGeneratePassword
	initGeneratePassword = func() (string, error) { return initTestPassword, nil }
	t.Cleanup(func() { initGeneratePassword = prev })
	p := testdb.NewPG(t)
	admin := p.DB(t)
	// The template goes first: a template an init stood is the role's, and a role is dropped once nothing depends on it.
	dropInitNames(t, admin)
	_, err := admin.ExecContext(t.Context(), `CREATE ROLE capsa LOGIN PASSWORD '`+initTestPassword+`'`)
	require.NoError(t, err)
	_, err = admin.ExecContext(t.Context(), `CREATE DATABASE capsa OWNER capsa`)
	require.NoError(t, err)
	// The extensions are a superuser's act, in the database the role owns.
	adminDSN, err := initAddressAs(p.URL, "", "", "capsa")
	require.NoError(t, err)
	adb, err := postgres.Open(adminDSN)
	require.NoError(t, err)
	for _, extension := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		_, err := adb.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	require.NoError(t, adb.Close())
	parsed, err := url.Parse(p.URL)
	require.NoError(t, err)
	return parsed.Port()
}

// roleDatabase is a ready database as an administrator leaves it for capsa: both extensions and the ledger in
// it, owned by a LOGIN role that is not a superuser's and may make a database; and the template a base's own is
// made from, stood as the documents tell an administrator — its database as the role, which owns it then, the two
// extensions in it as the superuser. Its connection string is answered — `capsa init --database` reads it, writes
// nothing on the server, and goes on with the console's login and the tokens.
func roleDatabase(t *testing.T) string {
	t.Helper()
	p := testdb.NewPG(t)
	admin := p.DB(t)
	name := "cli_" + p.Name // a role is the server's; the database's name is this test's own
	dropInitNames(t, admin)
	t.Cleanup(func() { dropTemplate(t, admin) })
	_, err := admin.ExecContext(t.Context(),
		`CREATE ROLE `+name+` LOGIN NOSUPERUSER CREATEDB NOCREATEROLE PASSWORD '`+dsnPassword+`'`)
	require.NoError(t, err)
	_, err = admin.ExecContext(t.Context(), `CREATE DATABASE `+name+` OWNER `+name)
	require.NoError(t, err)
	// The extensions are a superuser's act, in the database the role owns — and in the template, which the role
	// makes and is refused the extensions in.
	adminDSN, err := initAddressAs(p.URL, "", "", name)
	require.NoError(t, err)
	adb, err := postgres.Open(adminDSN)
	require.NoError(t, err)
	for _, extension := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		_, err := adb.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	require.NoError(t, adb.Close())
	dsn, err := initAddressAs(p.URL, name, dsnPassword, name)
	require.NoError(t, err)
	db, err := postgres.Open(dsn)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `CREATE DATABASE `+store.TemplateDatabase+` TEMPLATE template0`)
	require.NoError(t, err)
	templateDSN, err := initAddressAs(p.URL, "", "", store.TemplateDatabase)
	require.NoError(t, err)
	tdb, err := postgres.Open(templateDSN)
	require.NoError(t, err)
	for _, extension := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		_, err := tdb.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	require.NoError(t, tdb.Close())
	schema, err := postgres.Schema()
	require.NoError(t, err)
	require.NoError(t, postgres.Apply(t.Context(), db, schema))
	require.NoError(t, db.Close())
	return dsn
}
