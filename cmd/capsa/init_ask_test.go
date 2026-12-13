package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/joho/godotenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// askSecret is the password the tests type: built in pieces, so no line reads as a credential.
var askSecret = strings.Join([]string{"ask-", "s@: ", "/%# ", "s", "\xe9"}, "")

// scripted is the reader over a script: every answer is a line of it, the hidden one too.
func scripted(script string, out io.Writer) initAsker {
	r := strings.NewReader(script)
	return newLineAsker(r, out, func() (string, error) { return readOneLine(r) }, nil)
}

// readOneLine is the hidden read of a script: the next line, whole.
func readOneLine(r io.Reader) (string, error) {
	var b []byte
	one := make([]byte, 1)
	for {
		n, err := r.Read(one)
		if n > 0 {
			if one[0] == '\n' {
				return string(b), nil
			}
			b = append(b, one[0])
		}
		if err != nil {
			return "", err
		}
	}
}

// stderrAt writes to the standard error as it stands when the line is written: a run replaces it.
type stderrAt struct{}

func (stderrAt) Write(p []byte) (int, error) { return os.Stderr.Write(p) }

// useAsk gives the setup a script for the standard input; the questions go to stderr as the run
// captures it, and no interrupt comes.
func useAsk(t *testing.T, script string) {
	t.Helper()
	// The clients the setup looks for are sought on a PATH of the test's own, never the host's.
	t.Setenv("PATH", clientsPath(t))
	prevAsk, prevFeed := initAsk, initInterrupt
	initInterrupt = func() (<-chan os.Signal, func()) { return nil, func() {} }
	initAsk = func(<-chan os.Signal) initAsker { return scripted(script, stderrAt{}) }
	t.Cleanup(func() { initAsk, initInterrupt = prevAsk, prevFeed })
}

// useTerminal says whether the standard input is a terminal for the test.
func useTerminal(t *testing.T, yes bool) {
	t.Helper()
	prev := initTerminal
	initTerminal = func() bool { return yes }
	t.Cleanup(func() { initTerminal = prev })
}

// useDockerPath says whether `docker` is on the PATH for the test.
func useDockerPath(t *testing.T, onPath bool) {
	t.Helper()
	prev := initDockerOnPath
	initDockerOnPath = func() bool { return onPath }
	t.Cleanup(func() { initDockerOnPath = prev })
}

// freePort is a port nothing listens on, as far as a probe says.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort(loopbackHost, "0"))
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(l.Addr().String())
	require.NoError(t, err)
	require.NoError(t, l.Close())
	return port
}

// The reader without a terminal: a number, an empty line, a wrong number asked again, y, n, q, the end of the
// input, an interrupt, and a secret that is written back by nothing.
func TestInitLineAskerReads(t *testing.T) {
	var out bytes.Buffer
	hidden := func() (string, error) { return askSecret, nil }
	ask := newLineAsker(strings.NewReader("2\n\n9\n1\nYES\nn\n"), &out, hidden, nil)

	i, err := ask.choose("Which?", []string{"one", "two"}, 1)
	require.NoError(t, err)
	assert.Equal(t, 1, i, "a number chooses its option")
	assert.Equal(t, "Which?\n  1) one\n  2) two\nChoose 1-2 [1]: ", out.String())

	i, err = ask.choose("Which?", []string{"one", "two"}, 2)
	require.NoError(t, err)
	assert.Equal(t, 1, i, "an empty line takes the default")

	out.Reset()
	i, err = ask.choose("Which?", []string{"one", "two"}, 1)
	require.NoError(t, err)
	assert.Equal(t, 0, i, "a wrong number asks again, and the next line answers")
	assert.Equal(t, 2, strings.Count(out.String(), "Choose 1-2 [1]: "))
	assert.Contains(t, out.String(), "choose a number from 1 to 2, or press Enter\n")

	yes, err := ask.confirm("Again?", false)
	require.NoError(t, err)
	assert.True(t, yes, "YES is a yes, in any case")
	assert.Contains(t, out.String(), "Again? [y/N]: ")

	yes, err = ask.confirm("Again?", true)
	require.NoError(t, err)
	assert.False(t, yes, "n is a no")

	_, err = ask.choose("Which?", []string{"one", "two"}, 1)
	require.ErrorIs(t, err, errInitQuit, "q ends the setup")
	assert.Contains(t, err.Error(), "--docker")
	assert.Contains(t, err.Error(), "--database")

	_, err = ask.ask("Anything", "x")
	require.ErrorIs(t, err, errInitQuit, "the end of the input ends the setup")
	assert.Contains(t, err.Error(), "the input ended")

	// A line is read to its end and no further: what follows is the next reader's.
	ask = newLineAsker(strings.NewReader("first\r\nsecond"), &out, hidden, nil)
	line, err := ask.ask("A line", "")
	require.NoError(t, err)
	assert.Equal(t, "first", line, "the end of a line of Windows is not part of it")
	line, err = ask.ask("A line", "")
	require.NoError(t, err, "a line the input ends without its end is a line")
	assert.Equal(t, "second", line)
	_, err = ask.ask("A line", "x")
	require.ErrorIs(t, err, errInitQuit)

	// A secret: the prompt, a newline, and none of it.
	out.Reset()
	ask = newLineAsker(strings.NewReader(""), &out, hidden, nil)
	got, err := ask.secret("The password")
	require.NoError(t, err)
	assert.Equal(t, askSecret, got, "as it was read: not trimmed, not changed")
	assert.Equal(t, "The password: \n", out.String())

	// An interrupt while a question waits.
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	feed := make(chan os.Signal)
	close(feed)
	ask = newLineAsker(r, &out, hidden, feed)
	_, err = ask.ask("Waiting", "")
	require.ErrorIs(t, err, errInitQuit, "an interrupt ends the setup")
	assert.Contains(t, err.Error(), "interrupted")
	_, err = ask.secret("The password")
	require.ErrorIs(t, err, errInitQuit, "an interrupt that came while a secret was read ends the setup too")
}

// The setup's texts are ASCII, and the questions come in their order. The test holds the port.
func TestInitSetupPrintsASCIIAndAsksInOrder(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	docker := &fakeDocker{}
	useDockerPath(t, true)
	// Port 8116 is taken: by this listener, or by whatever holds it on the host.
	if l, err := net.Listen("tcp", net.JoinHostPort(loopbackHost, initHTTPPort)); err == nil {
		t.Cleanup(func() { _ = l.Close() })
	}
	var out bytes.Buffer
	t.Setenv("PATH", clientsPath(t))
	ask := scripted("\n2\n\n\n\npostgres\n"+askSecret+"\n\n\n\n", &out)
	in := &initOptions{httpPort: initHTTPPort, databasePort: initDatabasePort}
	prev := initAsk
	initAsk = func(<-chan os.Signal) initAsker { return ask }
	t.Cleanup(func() { initAsk = prev })
	unchanged := func(string) bool { return false }

	require.NoError(t, in.setup(context.Background(), docker, filepath.Join(home, initEnvName), unchanged))
	for _, b := range out.Bytes() {
		require.Less(t, b, byte(0x80), "no byte beyond ASCII in what the setup prints: %q", out.String())
	}
	for _, want := range []string{
		"found: " + runtime.GOOS + "/" + runtime.GOARCH + "; docker: on the PATH, its daemon answers; the home holds an env file: no; port 8116: taken\n",
		"port 8116 is taken: the port capsa answers on, on 127.0.0.1 [" + initFreePort(t.Context(), initHTTPPort) + "]: ",
		"How does this home get its database?\n  1) Docker Compose here",
		"  2) A PostgreSQL server that already exists\n  3) Not now\nChoose 1-3 [1]: ",
		"The credentials are used once and kept nowhere",
		"The host of the PostgreSQL server [127.0.0.1]: ",
		"Its port [5432]: ",
		"The database to connect to [postgres]: The superuser's login [postgres]: The superuser's password: \n",
		"Which clients should reach capsa? (any number, like 1,3; Enter: none)\n" +
			"  1) Claude Code (claude): not found\n  2) OpenCode (opencode): not found\n  3) Codex (codex): not found\nChoose []: ",
	} {
		assert.Contains(t, out.String(), want)
	}
	assert.NotContains(t, out.String(), askSecret, "the password is printed by nothing")
	assert.NotContains(t, out.String(), initSSLVerify, "the loopback asks for no certificate")
	assert.False(t, in.docker)
	require.NotEmpty(t, in.database)
	u, err := url.Parse(in.database)
	require.NoError(t, err)
	password, set := u.User.Password()
	require.True(t, set)
	assert.Equal(t, askSecret, password, "as it was typed: escaped in the address and read back whole")
	assert.Equal(t, "postgres://postgres:***@127.0.0.1:5432/postgres?sslmode=disable", initMaskURL(in.database))
	assert.Equal(t, initFreePort(t.Context(), initHTTPPort), in.httpPort, "a new home takes the first free port after the one that is taken")
	assert.False(t, in.yes)
	assert.Empty(t, in.clients, "Enter: no client")

	// A port that is not one is refused, and asked again.
	in = &initOptions{httpPort: initHTTPPort, databasePort: initDatabasePort}
	out.Reset()
	ask = scripted("y\n8116\nq\n", &out)
	err = in.setup(context.Background(), docker, filepath.Join(home, initEnvName), unchanged)
	require.ErrorIs(t, err, errInitQuit)
	assert.Equal(t, "8116", in.httpPort, "a rerun may keep the port capsa itself answers on")
	assert.Contains(t, out.String(), "a port is 1 to 65535, and not the one the database answers on\n")

	// The end of the input, and q: an error that wraps errInitQuit, and nothing set.
	for _, script := range []string{"", "q\n", "\n3\n"} {
		in = &initOptions{httpPort: initHTTPPort, databasePort: initDatabasePort}
		out.Reset()
		ask = scripted(script, &out)
		err := in.setup(context.Background(), docker, filepath.Join(home, initEnvName), unchanged)
		require.ErrorIs(t, err, errInitQuit, "script %q", script)
		assert.Empty(t, in.database)
		assert.False(t, in.docker)
	}
}

// lowHeldPort is a port a listener of the test's own holds until the test ends, below where the systems'
// ephemeral ports begin, with a free one among the initFreePorts after it. A port taken on `:0` is never
// among those: where the OS hands its ephemeral ports out in order, it is the very one the setup proposes
// after a port taken the same way — and refused as the one capsa answers on.
func lowHeldPort(t *testing.T) string {
	t.Helper()
	for p := 20000; p < 20064; p++ {
		l, err := net.Listen("tcp", net.JoinHostPort(loopbackHost, strconv.Itoa(p)))
		if err != nil {
			continue // another server's on this host, or one the OS keeps
		}
		if initFreePort(t.Context(), strconv.Itoa(p)) == strconv.Itoa(p) {
			_ = l.Close()
			continue
		}
		t.Cleanup(func() { _ = l.Close() })
		return strconv.Itoa(p)
	}
	require.FailNow(t, "no port to hold", "each of the ports 20000 to 20063 is taken, or has none free after it")
	return ""
}

// The address is built in memory: the password is escaped as a URL escapes it and read back whole; to
// another host the connection verifies a certificate, and the loopback carries no such demand.
// Where Compose is the way, the port the database is published on is asked when another server holds it and
// no flag named it: the first free one is proposed, and the answer sets the port — before anything is written.
// A container of the home's own holds it on a rerun: nothing is asked. The test holds the port.
func TestInitSetupAsksTheDatabasePortAnotherServerHolds(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	taken := lowHeldPort(t)
	http := freePort(t)
	useDockerPath(t, true)
	t.Setenv("PATH", clientsPath(t))
	unchanged := func(string) bool { return false }
	proposed := initFreePort(t.Context(), taken)
	require.NotEqual(t, taken, proposed, "a port after the one that is taken is free")

	var ask initAsker
	prev := initAsk
	initAsk = func(<-chan os.Signal) initAsker { return ask }
	t.Cleanup(func() { initAsk = prev })

	// Another server holds the port.
	var out bytes.Buffer
	ask = scripted("\n"+proposed+"\n\n\n\n", &out)
	in := &initOptions{httpPort: http, databasePort: taken}
	require.NoError(t, in.setup(context.Background(), &fakeDocker{foreign: true}, filepath.Join(home, initEnvName), unchanged))
	assert.True(t, in.docker)
	assert.Equal(t, proposed, in.databasePort, "the answer sets the port the database is published on")
	assert.Equal(t, http, in.httpPort)
	assert.Contains(t, out.String(), "port "+taken+" is taken: the port the database is published on, on "+loopbackHost+" ["+proposed+"]: ")

	// The home's own container holds it: a rerun keeps its server, and nothing is asked.
	out.Reset()
	ask = scripted("\n\n\n\n", &out)
	in = &initOptions{httpPort: http, databasePort: taken}
	require.NoError(t, in.setup(context.Background(), &fakeDocker{}, filepath.Join(home, initEnvName), unchanged))
	assert.True(t, in.docker)
	assert.Equal(t, taken, in.databasePort)
	assert.NotContains(t, out.String(), "the database is published on")

	// An answer that is the port capsa answers on is refused, and asked again.
	out.Reset()
	ask = scripted("\n"+http+"\n"+proposed+"\n\n\n\n", &out)
	in = &initOptions{httpPort: http, databasePort: taken}
	require.NoError(t, in.setup(context.Background(), &fakeDocker{foreign: true}, filepath.Join(home, initEnvName), unchanged))
	assert.Equal(t, proposed, in.databasePort)
	assert.Contains(t, out.String(), "a port is 1 to 65535, free on "+loopbackHost+", and not the one capsa answers on\n")
}

func TestInitAskAddressIsBuiltInMemory(t *testing.T) {
	address, err := initAskAddress("127.0.0.1", "5432", "postgres", "postgres", askSecret)
	require.NoError(t, err)
	require.NoError(t, postgres.CheckURL(address))
	u, err := url.Parse(address)
	require.NoError(t, err)
	password, set := u.User.Password()
	require.True(t, set)
	assert.Equal(t, askSecret, password)
	assert.Equal(t, "sslmode=disable", u.RawQuery)
	assert.Equal(t, "127.0.0.1:5432", u.Host)
	assert.Equal(t, "/postgres", u.Path)

	address, err = initAskAddress("db.example.com", "6432", "my db?x#y", "ad min", askSecret)
	require.NoError(t, err)
	require.NoError(t, postgres.CheckURL(address))
	u, err = url.Parse(address)
	require.NoError(t, err)
	password, set = u.User.Password()
	require.True(t, set)
	assert.Equal(t, askSecret, password)
	assert.Equal(t, "sslmode=verify-full", u.RawQuery, "another host: the certificate is verified")
	assert.Equal(t, "ad min", u.User.Username())
	assert.Equal(t, "/my db?x#y", u.Path)
	assert.Equal(t, "db.example.com:6432", u.Host)

	address, err = initAskAddress("::1", "5432", "postgres", "postgres", "x")
	require.NoError(t, err)
	assert.Equal(t, "postgres://postgres:x@[::1]:5432/postgres?sslmode=disable", address, "IPv6's loopback")
	assert.True(t, initOnLoopback("LOCALHOST"))
	assert.False(t, initOnLoopback("localhost.example.com"))
	_, err = initAskAddress("127.0.0.1", "5432", "", "postgres", "x")
	require.Error(t, err, "each part is one value")
}

// A home that holds an env file: a yes is --yes's rule, a no ends the setup; --yes asks nothing; with no
// daemon on the PATH Compose is not offered.
func TestInitSetupAsksOverAnEnvFile(t *testing.T) {
	home := t.TempDir()
	envPath := filepath.Join(home, initEnvName)
	require.NoError(t, os.WriteFile(envPath, []byte("CAPSA_A=1\n"), 0o600))
	docker := &fakeDocker{}
	useDockerPath(t, false)
	t.Setenv("PATH", clientsPath(t)) // the clients are sought on a PATH of the test's own
	port := freePort(t)
	var out bytes.Buffer
	in := &initOptions{httpPort: port, databasePort: initDatabasePort}
	unchanged := func(string) bool { return false }
	prev := initAsk
	t.Cleanup(func() { initAsk = prev })

	initAsk = func(<-chan os.Signal) initAsker { return scripted("n\n", &out) }
	err := in.setup(context.Background(), docker, envPath, unchanged)
	require.ErrorIs(t, err, errInitQuit)
	assert.Contains(t, err.Error(), "--yes", "a run without questions needs the flag over a home that holds an env file")
	assert.False(t, in.yes)

	out.Reset()
	initAsk = func(<-chan os.Signal) initAsker { return scripted("\n1\n\n\n\n\n"+askSecret+"\n\n\n\n", &out) }
	err = in.setup(context.Background(), docker, envPath, unchanged)
	require.NoError(t, err, "Enter takes the default; with no daemon the server that exists is the first way")
	assert.True(t, in.yes)
	assert.Contains(t, out.String(), "the home holds an env file ("+envPath+"): write it again? the old one is kept as a backup, and the login and the tokens that exist are kept; "+
		"a compose file or a user unit changed by hand is written over [Y/n]: ")
	assert.Contains(t, out.String(), "docker: not on the PATH; the home holds an env file: yes; port "+port+": free\n")
	assert.Contains(t, out.String(), "(docker's daemon does not answer here: Compose is not offered)\n  1) A PostgreSQL server that already exists\n  2) Not now\n")
	assert.NotContains(t, out.String(), "Docker Compose here", "the way is not offered")
	assert.NotContains(t, out.String(), askSecret)
	assert.NotEmpty(t, in.database)

	out.Reset()
	initAsk = func(<-chan os.Signal) initAsker { return scripted("2\n", &out) }
	in = &initOptions{httpPort: port, databasePort: initDatabasePort, yes: true}
	err = in.setup(context.Background(), docker, envPath, unchanged)
	require.ErrorIs(t, err, errInitQuit, "not now")
	assert.NotContains(t, out.String(), "write it again", "--yes answered it")
}

// At the command: with no flag naming the database the setup runs at a terminal, and a quit leaves nothing
// behind (exit 1, the two flags named, nothing on stdout); a run that goes on keeps the document alone on
// stdout. With a flag, or without a terminal, no question is asked.
func TestInitSetupAtTheCommand(t *testing.T) {
	clearSettings(t)
	home := filepath.Join(t.TempDir(), "home")
	docker := &fakeDocker{}
	useDocker(t, docker)
	useDockerPath(t, true)
	useProbe(t, refused)
	port := freePort(t)
	useTerminal(t, true)

	useAsk(t, "q\n")
	code, out := runArgs(t, "init", "--home", home, "--http-port", port)
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "error: q: nothing was written")
	assert.Contains(t, out.stderr, "pass --docker")
	assert.Contains(t, out.stderr, "--database URL")
	assert.NoDirExists(t, home, "a quit writes nothing")

	useAsk(t, "1\n\n\n\n")
	code, out, doc := initRun(t, "init", "--home", home, "--http-port", port)
	assert.Equal(t, exitFail, code, out.stderr) // the server never answers: the wait ends the run
	assert.Equal(t, initModeDocker, doc.Server.Mode)
	assert.Contains(t, out.stderr, "Choose 1-3 [1]: ")
	assert.NotContains(t, out.stderr, "Choose 1-2 [1]: The credentials", "the daemon answers: Compose is offered")
	assert.True(t, strings.HasPrefix(out.stdout, "{\n  \"home\":"), "stdout is the document alone:\n%s", out.stdout)
	assert.True(t, strings.HasSuffix(out.stdout, "}\n"))
	assert.NotContains(t, out.stdout, "Choose")

	// With a flag naming the way: no question, though the input would end at one.
	useAsk(t, "")
	code, out, doc = initRun(t, "init", "--home", home, "--http-port", port, "--docker", "--yes")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Equal(t, initModeDocker, doc.Server.Mode)
	assert.NotContains(t, out.stderr, "capsa init: the setup", "the flag named the way")

	// Without a terminal: as before, and no question.
	useTerminal(t, false)
	docker.available = errors.New("`docker` is not on the PATH")
	useAsk(t, "")
	other := filepath.Join(t.TempDir(), "other")
	code, out = runArgs(t, "init", "--home", other, "--http-port", port)
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Contains(t, out.stderr, "pass --docker")
	assert.Empty(t, out.stdout)
	assert.NotContains(t, out.stderr, "capsa init: the setup")
	assert.NoDirExists(t, other)
}

// The flags that go with Compose are checked against the way the setup chose: an existing server is
// refused as its flag is — a usage error, and the home holds nothing — and Compose keeps the flag, as a
// run with --docker does.
func TestInitSetupChecksTheFlagsAgainstTheWay(t *testing.T) {
	clearSettings(t)
	useDocker(t, &fakeDocker{})
	useDockerPath(t, true)
	useProbe(t, refused)
	useTerminal(t, true)
	fedDisk(t, fedRootEncrypted, nil)
	data, err := dataDirFor(t.TempDir(), os.Getuid())
	require.NoError(t, err)
	dataLine, err := envValue(initKeyDataDir, data)
	require.NoError(t, err)
	// The existing server, among three ways: its host, port, database and login by Enter, a password; then no
	// embeddings and no reranker by Enter.
	existing := strings.Join([]string{"2", "", "", "", "", askSecret, "", "", "", ""}, "\n")

	for _, tc := range []struct {
		name string
		args []string
		want string
		line string
	}{
		{"the profile", []string{"--local-embeddings"}, "--local-embeddings starts a container with Compose: it goes with --docker", initKeyProfiles + "=" + initLocalProfile},
		{"the data directory", []string{"--data-dir", data}, "--data-dir is where the database Compose starts keeps its data: it goes with --docker", dataLine},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			port := freePort(t)
			args := append([]string{"init", "--home", home, "--http-port", port}, tc.args...)

			useAsk(t, existing)
			code, out := runArgs(t, args...)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Contains(t, out.stderr, "error: "+tc.want+"\n")
			assert.Empty(t, out.stdout, "no document: nothing was written")
			assert.NotContains(t, out.stderr, askSecret, "the password typed is on no output")
			assert.NoDirExists(t, home)

			useAsk(t, "1\n\n\n\n")
			code, out, doc := initRun(t, args...)
			assert.Equal(t, exitFail, code, out.stderr) // the server never answers: the wait ends the run
			assert.Equal(t, initModeDocker, doc.Server.Mode)
			raw, err := os.ReadFile(filepath.Join(home, initEnvName))
			require.NoError(t, err)
			assert.Contains(t, string(raw), tc.line, "the env file holds what the flag set")
		})
	}
}

// An existing server chosen through the setup ends as the flag's run ends: the role, the database and the
// ledger are capsa's, the env file holds the role's address, and the password typed reaches no output. The
// answers are the address the harness connected with, a server's own: an empty line where it has no password.
func TestInitSetupOnAnExistingServer(t *testing.T) {
	clearSettings(t)
	p := testdb.NewPG(t)
	admin := p.DB(t)
	_, err := admin.ExecContext(t.Context(), `DROP DATABASE IF EXISTS capsa WITH (FORCE)`)
	require.NoError(t, err)
	_, err = admin.ExecContext(t.Context(), `DROP ROLE IF EXISTS capsa`)
	require.NoError(t, err)
	parsed, err := url.Parse(p.URL)
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(parsed.Host)
	require.NoError(t, err)
	password, _ := parsed.User.Password()
	home := filepath.Join(t.TempDir(), "home")
	httpPort := freePort(t)
	useTerminal(t, true)
	useDockerPath(t, false)
	useAsk(t, strings.Join([]string{"1", parsed.Hostname(), port, strings.TrimPrefix(parsed.Path, "/"), parsed.User.Username(), password, "", "", "", ""}, "\n"))

	code, out, doc := initRun(t, "init", "--home", home, "--http-port", httpPort, "--login", "owner")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, initModeDatabase, doc.Server.Mode)
	require.NotNil(t, doc.Database)
	assert.Equal(t, initDatabaseMade, doc.Database.Status)
	assert.Equal(t, "owner", doc.Login)
	assert.Len(t, doc.Tokens, 2)
	assert.Contains(t, out.stderr, "found: "+runtime.GOOS+"/"+runtime.GOARCH+"; docker: not on the PATH; the home holds an env file: no; port "+httpPort+": free\n")
	assert.Contains(t, out.stderr, "The superuser's password: \n")
	if password != "" {
		assert.NotContains(t, out.stdout+out.stderr, password, "the password typed is on no output")
	}
	var again initDoc
	require.NoError(t, json.Unmarshal([]byte(out.stdout), &again), "stdout is the document alone")

	// The env file holds the role's address: its own login and its generated password, never the superuser's.
	got, err := godotenv.Read(filepath.Join(home, initEnvName))
	require.NoError(t, err)
	if password != "" {
		assert.NotContains(t, got[initKeyDatabaseURL], password)
	}
	u, err := url.Parse(got[initKeyDatabaseURL])
	require.NoError(t, err)
	assert.Equal(t, "capsa", u.User.Username())
	filePassword, set := u.User.Password()
	require.True(t, set)
	assert.NotEqual(t, password, filePassword)
	assert.Equal(t, port, u.Port(), "the port that was typed")
	var super bool
	require.NoError(t, admin.QueryRowContext(t.Context(), `SELECT rolsuper FROM pg_roles WHERE rolname = 'capsa'`).Scan(&super))
	assert.False(t, super, "the role is not a superuser's")
}
