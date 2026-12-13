package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/term"

	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// The defaults of the server that already exists, as a person is asked them.
const (
	initAskHost     = "127.0.0.1"
	initAskDatabase = "postgres"
	initAskLogin    = "postgres"

	// initFreePorts is how many ports, from the one that is taken, are tried for one that is free.
	initFreePorts = 20

	// initSSLVerify is what an address to another host carries, as the README says of a database there.
	initSSLVerify = "verify-full"
)

// The setup of a terminal. `capsa init` with no flag naming the database asks its way when the standard
// input is a terminal: the answers set what the flags would have set, and the flow after them is the
// same. Every text is ASCII, on stderr; stdout holds the document alone.

// initAsker is how the setup asks a person. `q`, the end of the input and an interrupt end the setup
// with an error that wraps errInitQuit.
type initAsker interface {
	// say prints a line that is no question.
	say(text string)
	// choose prints a question with numbered options and answers the index of the one chosen; an empty
	// line takes def, and a number outside the options asks again.
	choose(question string, options []string, def int) (int, error)
	// ask prints a question and answers the line typed, def on an empty one.
	ask(question, def string) (string, error)
	// secret prints a question and reads the answer with no echo: nothing of it is printed back.
	secret(question string) (string, error)
	// confirm prints a question answered by y or n; an empty line takes def.
	confirm(question string, def bool) (bool, error)
}

// errInitQuit ends the setup: nothing was written, and the two flags name a run without questions.
var errInitQuit = errors.New("nothing was written. To run without questions, pass --docker to start capsa and its " +
	"database here with Compose, or --database URL for a PostgreSQL server that already exists")

func initQuit(why string) error { return fmt.Errorf("%s: %w", why, errInitQuit) }

// initTerminal says whether the standard input is a terminal; a test replaces it.
var initTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// initInterrupt is the interrupt of a terminal while the setup asks: the channel it answers ends a
// question that waits, and stop returns the interrupt to the process's default. A test replaces it.
var initInterrupt = interruptFeed

func interruptFeed() (feed <-chan os.Signal, stop func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	return ch, func() { signal.Stop(ch) }
}

// initDockerOnPath says whether `docker` is on the PATH; a test replaces it.
var initDockerOnPath = func() bool {
	_, err := exec.LookPath(initDockerBinary)
	return err == nil
}

// initAsk makes the asker of the standard input under the interrupt feed; a test replaces it.
var initAsk = func(interrupt <-chan os.Signal) initAsker {
	return newLineAsker(os.Stdin, os.Stderr, readInitSecret, interrupt)
}

// asking says whether the setup runs: the standard input is a terminal and no flag names the database.
// With a flag, or without a terminal, no question is asked.
func (in *initOptions) asking() bool {
	return !in.docker && in.database == "" && initTerminal()
}

// setup asks the way of this home and sets what the flags would have set: --yes over a home that
// holds an env file, the port, --docker or --database, the embeddings and the reranker, and the clients found
// on this machine. It runs before
// anything is read of the home and written: a quit leaves nothing behind, and an address or a key built
// here is in memory alone.
func (in *initOptions) setup(ctx context.Context, r initRunner, envPath string, changed func(string) bool) error {
	feed, stop := initInterrupt()
	defer stop()
	ask := initAsk(feed)
	docker, offered := initDockerState(ctx, r)
	_, statErr := os.Stat(envPath)
	held := statErr == nil
	free := initPortFree(ctx, in.httpPort)
	ask.say("capsa init: the setup. Answer with a number or a line; Enter takes the default in brackets; q ends it.")
	ask.say("found: " + runtime.GOOS + "/" + runtime.GOARCH + "; docker: " + docker + "; the home holds an env file: " +
		initYesNo(held) + "; port " + in.httpPort + ": " + initFreeWord(free))
	if err := in.askAgain(ask, held, envPath); err != nil {
		return err
	}
	if !free && !changed("http-port") {
		if err := in.askPort(ctx, ask, held); err != nil {
			return err
		}
	}
	if err := in.askDatabase(ctx, r, ask, offered, held, filepath.Dir(envPath), changed); err != nil {
		return err
	}
	if err := in.askProviders(ctx, ask, envPath); err != nil {
		return err
	}
	return in.askClients(ask)
}

// askAgain asks over a home that holds an env file: a yes is --yes's rule, a no ends the setup.
func (in *initOptions) askAgain(ask initAsker, held bool, envPath string) error {
	if !held || in.yes {
		return nil
	}
	again, err := ask.confirm("the home holds an env file ("+envPath+"): write it again? the old one is kept as a backup, "+
		"and the login and the tokens that exist are kept; a compose file or a user unit changed by hand is written over", true)
	if err != nil {
		return err
	}
	if !again {
		return fmt.Errorf("the env file stands: %w, with --yes", errInitQuit)
	}
	in.yes = true
	return nil
}

// askPort asks the port capsa answers on when the one named is taken. A rerun most often meets capsa's
// own server there, so its port stays the default; a new home takes the first free one.
func (in *initOptions) askPort(ctx context.Context, ask initAsker, held bool) error {
	def := in.httpPort
	if !held {
		def = initFreePort(ctx, in.httpPort)
	}
	for {
		port, err := ask.ask("port "+in.httpPort+" is taken: the port capsa answers on, on "+loopbackHost, def)
		if err != nil {
			return err
		}
		if err := checkPorts(port, in.databasePort); err == nil {
			in.httpPort = port
			return nil
		}
		ask.say("a port is 1 to 65535, and not the one the database answers on")
	}
}

// askDatabase asks how the home gets its server, as the detection gives the ways: Compose when the
// daemon answers, a server that already exists, or not now.
func (in *initOptions) askDatabase(ctx context.Context, r initRunner, ask initAsker, offered, held bool, home string, changed func(string) bool) error {
	question := "How does this home get its database? (docker's daemon does not answer here: Compose is not offered)"
	existing := "A PostgreSQL server that already exists"
	ways := []string{existing}
	if offered {
		question = "How does this home get its database?"
		ways = append([]string{"Docker Compose here: two containers, capsa and its PostgreSQL from the repository's image, pinned by its digest"}, ways...)
	}
	ways = append(ways, "Not now")
	i, err := ask.choose(question, ways, 1)
	if err != nil {
		return err
	}
	switch ways[i] {
	case "Not now":
		return initQuit("not now")
	case existing:
		return in.askServer(ask)
	}
	in.docker = true
	return in.askDatabasePort(ctx, r, ask, held, home, changed)
}

// askDatabasePort asks the port the database is published on where another server holds the one named and no
// flag named it: `up -d` would stop on Docker's text with the home half made. A container of this home's
// project may hold it, as on a rerun. The default is proposed as the port capsa answers on is.
func (in *initOptions) askDatabasePort(ctx context.Context, r initRunner, ask initAsker, held bool, home string, changed func(string) bool) error {
	if initPortFree(ctx, in.databasePort) || changed("database-port") {
		return nil
	}
	ours, err := r.Holds(ctx, initProject(home), in.databasePort)
	if err != nil {
		return fmt.Errorf("ask Docker what holds port %s: %w", in.databasePort, err)
	}
	if ours {
		return nil
	}
	def := in.databasePort
	if !held {
		def = initFreePort(ctx, in.databasePort)
	}
	for {
		port, err := ask.ask("port "+in.databasePort+" is taken: the port the database is published on, on "+loopbackHost, def)
		if err != nil {
			return err
		}
		if checkPorts(in.httpPort, port) == nil && initPortFree(ctx, port) {
			in.databasePort = port
			return nil
		}
		ask.say("a port is 1 to 65535, free on " + loopbackHost + ", and not the one capsa answers on")
	}
}

// askServer asks the server that already exists and sets in.database from the answers: the address
// is built in memory, rides no flag, and reaches no output.
func (in *initOptions) askServer(ask initAsker) error {
	ask.say("The credentials are used once and kept nowhere: capsa makes its own role, capsa, with a generated password, " +
		"and the env file takes that role's address.")
	host, err := ask.ask("The host of the PostgreSQL server", initAskHost)
	if err != nil {
		return err
	}
	host = strings.Trim(host, "[]")
	if !initOnLoopback(host) {
		ask.say("The server is on another host: the connection verifies its certificate (" + initSSLVerify + "), as the README's " +
			"Security says of a database on another host.")
	}
	port, err := initAskPort(ask, "Its port", initDatabasePort)
	if err != nil {
		return err
	}
	database, err := ask.ask("The database to connect to", initAskDatabase)
	if err != nil {
		return err
	}
	login, err := ask.ask("The superuser's login", initAskLogin)
	if err != nil {
		return err
	}
	password, err := ask.secret("The superuser's password")
	if err != nil {
		return err
	}
	in.database, err = initAskAddress(host, port, database, login, password)
	return err
}

// initAskPort asks a port until it is one.
func initAskPort(ask initAsker, question, def string) (string, error) {
	for {
		port, err := ask.ask(question, def)
		if err != nil {
			return "", err
		}
		if n, perr := strconv.ParseUint(port, 10, 16); perr == nil && n > 0 {
			return port, nil
		}
		ask.say("a port is 1 to 65535")
	}
}

// initAskRestartNote is said when the run wrote the line the server's next start loads: the setup
// has no address to repeat, so the same answers are.
const initAskRestartNote = "database: start the server again, then run capsa init once more and answer the same"

// initDockerState is what the found line says of Docker: on the PATH, and whether its daemon answers.
func initDockerState(ctx context.Context, r initRunner) (state string, offered bool) {
	if !initDockerOnPath() {
		return "not on the PATH", false
	}
	if err := r.Available(ctx); err != nil {
		return "on the PATH, its daemon does not answer", false
	}
	return "on the PATH, its daemon answers", true
}

// initPortFree says whether a port is free on the loopback: something listens on it, and stops.
func initPortFree(ctx context.Context, port string) bool {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", net.JoinHostPort(loopbackHost, port))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}

// initFreePort is the first free port from the one named, among the next initFreePorts; the one
// named when none is.
func initFreePort(ctx context.Context, port string) string {
	n, err := strconv.Atoi(port)
	if err != nil {
		return port
	}
	for i := 1; i <= initFreePorts; i++ {
		if p := strconv.Itoa(n + i); initPortFree(ctx, p) {
			return p
		}
	}
	return port
}

func initYesNo(yes bool) string {
	if yes {
		return "yes"
	}
	return "no"
}

func initFreeWord(free bool) string {
	if free {
		return "free"
	}
	return "taken"
}

// initOnLoopback says whether a host is this machine's: a loopback address, or localhost.
func initOnLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}

// initAskAddress is the superuser's address, built in memory: the password is escaped as a URL
// escapes it, and the query is sslmode alone: disable on the loopback, where the database's port
// stays, and verify-full to another host. It is echoed nowhere.
func initAskAddress(host, port, database, login, password string) (string, error) {
	if host == "" || port == "" || database == "" || login == "" {
		return "", errors.New("the server's host, port, database and login are each one value")
	}
	mode := initSSLVerify
	if initOnLoopback(host) {
		mode = "disable"
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(login, password),
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + database,
		RawQuery: url.Values{"sslmode": {mode}}.Encode(),
	}
	if err := postgres.CheckURL(u.String()); err != nil {
		return "", fmt.Errorf("the address built from the answers %w", err)
	}
	return u.String(), nil
}

// readInitSecret reads a password from the terminal with no echo, once, as readPassword reads the
// console's twice.
func readInitSecret() (string, error) {
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	if err != nil {
		return "", fmt.Errorf("the password cannot be read from the terminal (%w)", err)
	}
	return string(password), nil
}

// lineAsker is the asker of a terminal: one line at a time from in, read no further than its end,
// so what follows in the input stands for the next reader; the questions on out; a secret through
// readSecret, with a newline after it as after readPassword's, since the terminal echoed nothing.
// interrupt, when not nil, is the interrupt of the terminal: one that comes while a question waits
// ends the setup.
type lineAsker struct {
	in         io.Reader
	out        io.Writer
	readSecret func() (string, error)
	interrupt  <-chan os.Signal
}

func newLineAsker(in io.Reader, out io.Writer, readSecret func() (string, error), interrupt <-chan os.Signal) *lineAsker {
	return &lineAsker{in: in, out: out, readSecret: readSecret, interrupt: interrupt}
}

func (a *lineAsker) say(text string) {
	_, _ = fmt.Fprintln(a.out, text)
}

func (a *lineAsker) choose(question string, options []string, def int) (int, error) {
	for {
		_, _ = fmt.Fprintf(a.out, "%s\n", question)
		for i, option := range options {
			_, _ = fmt.Fprintf(a.out, "  %d) %s\n", i+1, option)
		}
		_, _ = fmt.Fprintf(a.out, "Choose 1-%d [%d]: ", len(options), def)
		line, err := a.answer()
		if err != nil {
			return 0, err
		}
		if line == "" {
			return def - 1, nil
		}
		if line == "q" {
			return 0, initQuit("q")
		}
		if n, perr := strconv.Atoi(line); perr == nil && n >= 1 && n <= len(options) {
			return n - 1, nil
		}
		a.say("choose a number from 1 to " + strconv.Itoa(len(options)) + ", or press Enter")
	}
}

func (a *lineAsker) ask(question, def string) (string, error) {
	_, _ = fmt.Fprintf(a.out, "%s [%s]: ", question, def)
	line, err := a.answer()
	if err != nil {
		return "", err
	}
	if line == "" {
		return def, nil
	}
	if line == "q" {
		return "", initQuit("q")
	}
	return line, nil
}

func (a *lineAsker) secret(question string) (string, error) {
	_, _ = fmt.Fprintf(a.out, "%s: ", question)
	password, err := a.readSecret()
	_, _ = fmt.Fprintln(a.out)
	if err != nil {
		return "", err
	}
	// A hidden line cannot be watched while it is read: an interrupt that came then is taken here.
	select {
	case <-a.interrupt:
		return "", initQuit("interrupted")
	default:
	}
	return password, nil
}

func (a *lineAsker) confirm(question string, def bool) (bool, error) {
	for {
		hint := "y/N"
		if def {
			hint = "Y/n"
		}
		_, _ = fmt.Fprintf(a.out, "%s [%s]: ", question, hint)
		line, err := a.answer()
		if err != nil {
			return false, err
		}
		switch strings.ToLower(line) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		case "q":
			return false, initQuit("q")
		}
		a.say("answer y or n, or press Enter")
	}
}

// answer reads a line while the interrupt is watched. A read the interrupt leaves waits for the
// process's end, which follows: nothing else reads the input.
func (a *lineAsker) answer() (string, error) {
	type read struct {
		line string
		err  error
	}
	got := make(chan read, 1)
	go func() {
		line, err := a.line()
		got <- read{line, err}
	}()
	select {
	case <-a.interrupt:
		return "", initQuit("interrupted")
	case g := <-got:
		if errors.Is(g.err, io.EOF) {
			return "", initQuit("the input ended")
		}
		if g.err != nil {
			return "", fmt.Errorf("read the answer: %w", g.err)
		}
		return g.line, nil
	}
}

// line reads one line, its end left out: no byte beyond it is read.
func (a *lineAsker) line() (string, error) {
	var b []byte
	one := make([]byte, 1)
	for {
		n, err := a.in.Read(one)
		if n > 0 {
			if one[0] == '\n' {
				return strings.TrimSuffix(string(b), "\r"), nil
			}
			b = append(b, one[0])
		}
		if err != nil {
			if len(b) > 0 && errors.Is(err, io.EOF) {
				return string(b), nil
			}
			return "", fmt.Errorf("read a line: %w", err)
		}
	}
}
