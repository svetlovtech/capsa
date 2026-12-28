//go:build unix

package capsa

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	entrypointPath = "docker/standalone-entrypoint.sh"
	minimumPath    = "docker/testdata/stop-in-a-word.sh"
)

// The bounds of the waits are wide on purpose. A wait ends on an event — a
// line a stand-in wrote — and never on a clock: a slow machine is waited for,
// and the bound only ends a run that hangs, as a failure.
const (
	eventBound = time.Minute
	exitBound  = 2 * time.Minute
	pollEvery  = 5 * time.Millisecond
)

// What a shell answers for a process that died of a signal.
const (
	diedOfTERM = 143
	diedOfKILL = 137
)

// windowRuns is how many times a case of a window runs. Held, the stop lands
// in the window every time; what is not one way in a tree where the window is
// open is the entrypoint's answer — of 40 stops at the top of `defaults`
// (2026-12-12) 23 ended 137, 16 ended 143 and 1 ended 0 — so one green run
// proves little, and forty in a row are not chance: one in forty, to the
// fortieth. A run that is not 0 ends the case at once.
const windowRuns = 40

// minimumRuns is how many times the minimum of a stop inside a word runs.
// Its stop is held into the window every time, and in a word of three
// substitutions the window answered one way: 6 runs of 6 ended 2
// (2026-12-12), with the line `trap: line 2: unexpected EOF while looking
// for matching ')'` and no word built. One run would show that again. Two
// hundred are asked because a run can end 0 for another reason than the
// shape — a hold the case missed, a stop the harness lost — and such a run
// is one of many, not the whole count: the shape is believed at two hundred
// ends of 0, each with its word built.
const minimumRuns = 200

// The bound of the copy's stop of the server. treeBound keeps the script's
// fifteen: no seam is made. A stop-path case is answered long before any
// bound — the server is asked and ends —, so its bound only ends a run that
// hung, and three seconds stand a runner's stall: a copy of one second ended
// 137 in CI once (2026-12-23) — the server asked four times and alive past
// each, the entrypoint answering as its text says. A server that ignores
// TERM waits its bound out: it keeps the second, and its case is over the
// sooner.
const (
	treeBound     = 0
	stopPathBound = 3
	ignoredBound  = 1
)

// bash4 answers the path of a bash of version 4 or newer, or skips the test.
// The entrypoint is written for that version (the image's is 5.2); a host may
// stand an older one or none — macOS ships 3.2, and Windows has no unix tag.
func bash4(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("bash")
	if err != nil {
		t.Skipf("no bash on PATH: %s needs one of version 4 or newer (the image's is 5.2)", entrypointPath)
	}
	version, err := exec.Command(path, "--version").Output()
	require.NoError(t, err)
	major, _, _ := strings.Cut(strings.TrimPrefix(strings.SplitN(string(version), "\n", 2)[0], "GNU bash, version "), ".")
	number, err := strconv.Atoi(major)
	require.NoError(t, err)
	if number < 4 {
		t.Skipf("bash %d on PATH is older than the 4 %s is written for (the image's is 5.2)", number, entrypointPath)
	}
	return path
}

// The stop paths of the all-in-one's entrypoint, on the script as the tree
// carries it. Its constants are absolute paths — `/capsa`, the PostgreSQL
// binaries — so the test runs a copy made at run time: the tree's text with
// its seams pointed at stand-ins under the test's own directory, and nothing
// else. No image is built and nothing is pulled; no variable of the image's
// environment reaches the seams, so a container runs what the tree says.
//
// The seams are the two paths (CAPSA, POSTGRES_ENTRYPOINT), the stop's bound
// (SERVER_BOUND: three seconds where a case that does not wait it out would
// otherwise wait the tree's fifteen, one for a server that ignores TERM and
// waits it), the signal PostgreSQL is stopped with
// (INT, which the image's entrypoint — a program of its own — answers; a
// stand-in of bash never can: the entrypoint starts it with `&` from a
// non-interactive shell, where INT is ignored on entry and cannot be trapped),
// — and three seams only: the rest of the script is the tree's, byte for byte.
// Three more seams hold the entrypoint where a stop was once not answered well,
// each asked for by name and made exactly once like the rest: a hold at the
// top of `defaults`, one between the launch and the line that takes the
// server's pid, and one right before the loop's wait. A stop is sent while
// the hold stands and the hold is released — the windows are cases, and the
// first two run windowRuns times. A case counts the stand-in's `serve term`
// as a floor: the entrypoint asks the server again while it lives, and how
// many times the stand-in answers before it ends is the runner's load.
func TestStandaloneEntrypointStopPaths(t *testing.T) {
	bash := bash4(t)

	t.Run("a stop while the extensions are made", func(t *testing.T) {
		s := newEntrypointStand(t, bash, treeBound)
		s.touch("hold-psql")
		s.start(t)
		s.waitLine(t, "psql")
		s.stop(t)
		s.touch("release-psql")

		require.Equal(t, 0, s.wait(t), "a stop is 0; stderr:\n%s", s.stderr())
		require.Contains(t, s.stderr(), "stopped before the server ran")
		require.NotContains(t, s.lines(), "serve", "the server was launched for a stop that came before it")
		require.Contains(t, s.lines(), "pg term", "PostgreSQL is stopped cleanly whatever way the entrypoint ends")
	})

	// The server is not launched for a stop: a TERM sent to a server in the
	// instant of its launch is lost by it or kills it before it listens.
	t.Run("a stop while the defaults are made", func(t *testing.T) {
		for range windowRuns {
			s := newEntrypointStand(t, bash, treeBound, "defaults")
			s.touch("hold-defaults")
			s.start(t)
			s.waitLine(t, "hold defaults")
			s.stop(t)
			s.release(t, "hold-defaults")

			require.Equal(t, 0, s.wait(t), "a stop is 0; stderr:\n%s", s.stderr())
			require.Contains(t, s.stderr(), "stopped before the server ran")
			require.NotContains(t, s.lines(), "serve", "the server was launched for a stop that came before it")
			require.Contains(t, s.lines(), "pg term", "PostgreSQL is stopped cleanly whatever way the entrypoint ends")
		}
	})

	// A stop between the launch and the pid: the server's first TERM is lost,
	// as one is that finds the shell forked for the launch before it execs
	// the server — the stand-in loses its first TERM and answers the second.
	// The entrypoint asks again while the server lives, and the server's code
	// is the container's. How many times it asks before the stand-in ends is
	// the runner's load — a stand-in slow to end is asked again, and answers
	// again — so two is the floor: one lost, one answered.
	t.Run("a stop right after the launch", func(t *testing.T) {
		for range windowRuns {
			s := newEntrypointStand(t, bash, stopPathBound, "launch")
			s.touch("hold-launch", "serve-traps-term", "serve-drops-first-term")
			s.start(t)
			s.waitLine(t, "serve")
			s.waitLine(t, "hold launch")
			s.stop(t)
			s.release(t, "hold-launch")

			require.Equal(t, 0, s.wait(t), "the server's code is the container's; stderr:\n%s", s.stderr())
			require.GreaterOrEqual(t, strings.Count(s.lines(), "serve term\n"), 2, "the server is asked again once its first TERM is lost")
			require.Contains(t, s.lines(), "pg term", "PostgreSQL is stopped cleanly whatever way the entrypoint ends")
		}
	})

	// A stop recorded between the making of the wait's sleeper and the wait,
	// and the sleeper gone before the wait began: the signal was handled
	// already, so it ends no wait. The stop is answered within seconds — the
	// copy's bound is three here, and the case does not wait it out — as any
	// other: the server is asked, and its code is the container's. The count
	// is a floor as in the stop right after the launch: a stand-in that lives
	// past the entrypoint's quarter second after its first TERM is asked
	// again, and answers twice.
	t.Run("a stop just before the wait", func(t *testing.T) {
		s := newEntrypointStand(t, bash, stopPathBound, "wait")
		s.touch("hold-wait", "serve-traps-term")
		s.write("serve-code", "7")
		s.start(t)
		s.waitLine(t, "serve")
		s.waitLine(t, "hold wait")
		s.stop(t)
		s.release(t, "hold-wait")

		require.Equal(t, 7, s.wait(t), "the server's code is the container's; stderr:\n%s", s.stderr())
		require.GreaterOrEqual(t, strings.Count(s.lines(), "serve term\n"), 1, "the server is asked at least once")
		require.Contains(t, s.lines(), "pg term", "PostgreSQL is stopped cleanly whatever way the entrypoint ends")
	})

	// Every wait makes a sleeper of its own. Hundreds of waits leave none
	// behind: at the 300th no child of the entrypoint is a zombie. The count
	// of `serve term` is a floor as in every case: the entrypoint asks again
	// while the server lives.
	t.Run("no sleeper is left behind", func(t *testing.T) {
		if _, err := os.Stat("/proc/self/stat"); err != nil {
			t.Skip("no /proc here: the children of a process are read there")
		}
		s := newEntrypointStand(t, bash, treeBound, "ticks")
		s.touch("hold-ticks", "serve-traps-term")
		s.start(t)
		s.waitLine(t, "hold ticks")
		require.Empty(t, s.zombies(), "a wait reaps the sleeper it made")

		s.stop(t)
		s.release(t, "hold-ticks")

		require.Equal(t, 0, s.wait(t), "a stop is 0; stderr:\n%s", s.stderr())
		require.GreaterOrEqual(t, strings.Count(s.lines(), "serve term\n"), 1, "the server is asked at least once")
		require.Contains(t, s.lines(), "pg term", "PostgreSQL is stopped cleanly whatever way the entrypoint ends")
	})

	// The same stop inside a piece of the database's address: the trap runs
	// while a command substitution is open, and the entrypoint goes on to
	// answer 0. Bash 5.2 ended 2 when the open word held two substitutions more.
	t.Run("a stop inside the encoding of the address", func(t *testing.T) {
		for range windowRuns {
			s := newEntrypointStand(t, bash, treeBound, "encode")
			s.touch("hold-encode")
			s.start(t)
			s.waitLine(t, "hold encode")
			s.stop(t)
			s.release(t, "hold-encode")

			require.Equal(t, 0, s.wait(t), "a stop is 0; stderr:\n%s", s.stderr())
			require.Contains(t, s.stderr(), "stopped before the server ran")
			require.NotContains(t, s.lines(), "serve", "the server was launched for a stop that came before it")
			require.Contains(t, s.lines(), "pg term", "PostgreSQL is stopped cleanly whatever way the entrypoint ends")
		}
	})

	for _, code := range []int{0, 7} {
		t.Run("two stops, the server's code is "+strconv.Itoa(code), func(t *testing.T) {
			s := newEntrypointStand(t, bash, treeBound)
			s.touch("serve-traps-term", "hold-serve")
			if code != 0 {
				s.write("serve-code", strconv.Itoa(code))
			}
			s.start(t)
			s.waitLine(t, "serve")
			s.stop(t)
			// The server was asked and holds: the second stop comes while it
			// lives, as two `docker stop` a fraction of a second apart.
			s.waitLine(t, "serve term")
			s.stop(t)
			s.touch("release-serve")

			require.Equal(t, code, s.wait(t), "the code is the server's own; stderr:\n%s", s.stderr())
			require.Contains(t, s.lines(), "pg term")
		})
	}

	t.Run("a server that ignores TERM", func(t *testing.T) {
		s := newEntrypointStand(t, bash, ignoredBound)
		s.touch("serve-ignores-term")
		s.start(t)
		s.waitLine(t, "serve")
		s.stop(t)

		require.Equal(t, diedOfKILL, s.wait(t), "the server is killed once the bound has run out; stderr:\n%s", s.stderr())
		require.Contains(t, s.stderr(), "the server did not stop in 1 seconds")
		require.Contains(t, s.lines(), "pg term")
	})
}

// The minimum of a stop that lands while a function makes a word of command
// substitutions, under the trap of a signal — the shape of the entrypoint's
// `defaults` and of its handler as the tree carries them: a handler that is
// one simple command and a word built one piece by one simple command. The
// file runs as it stands, with one hold: its first piece is held, the stop is
// sent there and the hold is released, and the minimum ends 0 with its word
// built. With three substitutions in one word bash 5.2 ended 2.
func TestStandaloneEntrypointStopInAWord(t *testing.T) {
	bash := bash4(t)
	raw, err := os.ReadFile(minimumPath)
	require.NoError(t, err)
	const at = "urlencode() {\n"
	require.Equal(t, 1, strings.Count(string(raw), at),
		"%s no longer carries the line this test makes its hold on (%q)", minimumPath, at)

	for range minimumRuns {
		dir := t.TempDir()
		s := &entrypointStand{
			bash:   bash,
			copy:   filepath.Join(dir, "minimum.sh"),
			bin:    dir,
			events: filepath.Join(dir, "events.log"),
		}
		require.NoError(t, os.WriteFile(s.copy, []byte(strings.Replace(string(raw), at, at+s.hold("piece", holdSeam{}), 1)), 0o755))
		s.touch("hold-piece")
		s.start(t)
		s.waitLine(t, "hold piece")
		s.stop(t)
		s.release(t, "hold-piece")

		require.Equal(t, 0, s.wait(t), "the minimum ends 0; stderr:\n%s", s.stderr())
		require.Empty(t, s.stderr(), "the shell's way of ending is said on stderr")
		require.Equal(t, "postgres://user:password@127.0.0.1:5432/database\nstopping=1\n", s.out.String())
	}
}

// The probe of the healthcheck and of `docker exec`: a wildcard bind is probed
// on the loopback, since `capsa ready` refuses one; any other address as
// written. The CLI path of the entrypoint is asked for the address it made,
// through the stand-in of the server. The CLI path's say line — which user
// it runs as — stands on stderr; the address is read from stdout alone.
func TestStandaloneEntrypointProbeHost(t *testing.T) {
	bash := bash4(t)
	s := newEntrypointStand(t, bash, treeBound)
	// The stand answers the root question from its own variable: the case
	// walks the same branch on a root host, where the tree's copy would
	// reach the image's absolute gosu and end 127 — and look at the host's
	// /home/capsa — without it.
	s.userSeams(t, false)

	for _, tt := range []struct{ name, addr, want string }{
		{"unset, the server's default", "", "http://127.0.0.1:8116/readyz"},
		{"all addresses", "0.0.0.0:8116", "http://127.0.0.1:8116/readyz"},
		{"no address", ":8116", "http://127.0.0.1:8116/readyz"},
		{"all addresses, IPv6", "[::]:8116", "http://127.0.0.1:8116/readyz"},
		{"the loopback", "127.0.0.1:8116", "http://127.0.0.1:8116/readyz"},
		{"the loopback, IPv6", "[::1]:8116", "http://[::1]:8116/readyz"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			cmd := exec.Command(bash, s.copy, "ready")
			cmd.Env = []string{"PATH=" + s.bin + string(os.PathListSeparator) + os.Getenv("PATH"), "CAPSA_HTTP_ADDR=" + tt.addr, "POSTGRES_PASSWORD=stand-in"}
			cmd.Stdout, cmd.Stderr = &out, &errOut
			require.NoError(t, cmd.Run(), "stderr:\n%s", errOut.String())
			require.Equal(t, tt.want, strings.TrimSpace(out.String()))
		})
	}
}

// The user the server runs as. The entrypoint's check of root is the copy's
// seam: the test's user is not root, and a root that runs the test changes
// nothing — the stand's variable says which way the copy answers. As root:
// the first line of the log names the user; what is root's under the home is
// made the user's before the launch (in the copy what is the test user's,
// and `chown` is a stand-in that records); and the server is started through
// gosu as the user — a stand-in that records and execs, as the base's does,
// so the pid is the server's and a stop is answered as in every case. Not
// root: the first line says the container's user, nothing is made the
// user's, gosu is not asked, and the server starts as the tree's line does.
func TestStandaloneEntrypointServerUser(t *testing.T) {
	bash := bash4(t)

	t.Run("root, through gosu as the image's user", func(t *testing.T) {
		s := newEntrypointStand(t, bash, treeBound)
		s.userSeams(t, true)
		s.touch("serve-traps-term")
		s.start(t)
		s.waitLine(t, "\nserve")
		s.stop(t)

		require.Equal(t, 0, s.wait(t), "a stop is 0; stderr:\n%s", s.stderr())
		require.True(t, strings.HasPrefix(s.stderr(), "capsa-standalone: the server runs as capsa\n"),
			"the first line names the user; stderr:\n%s", s.stderr())
		home := filepath.Join(filepath.Dir(s.bin), "home")
		lines := s.lines()
		made := strings.Index(lines, "chown -h capsa:capsa "+home+" ")
		via := strings.Index(lines, "gosu capsa "+filepath.Join(s.bin, "capsa")+" serve\n")
		up := strings.Index(lines, "\nserve\n")
		require.GreaterOrEqual(t, made, 0, "what is root's under the home is made the user's:\n%s", lines)
		require.GreaterOrEqual(t, via, 0, "the server is started through gosu as the user:\n%s", lines)
		require.Greater(t, via, made, "the home is the user's before the server is started:\n%s", lines)
		require.Greater(t, up, via, "the server the pid is taken for is the one gosu started:\n%s", lines)
		require.GreaterOrEqual(t, strings.Count(lines, "serve term\n"), 1, "the server is asked at least once")
		require.Contains(t, lines, "pg term", "PostgreSQL is stopped cleanly whatever way the entrypoint ends")
	})

	t.Run("not root, the container's user", func(t *testing.T) {
		s := newEntrypointStand(t, bash, treeBound)
		s.userSeams(t, false)
		s.touch("serve-traps-term")
		s.start(t)
		s.waitLine(t, "\nserve")
		s.stop(t)

		require.Equal(t, 0, s.wait(t), "a stop is 0; stderr:\n%s", s.stderr())
		require.True(t, strings.HasPrefix(s.stderr(), "capsa-standalone: the server runs as the container's user\n"),
			"the first line says the container's user; stderr:\n%s", s.stderr())
		require.NotContains(t, s.lines(), "gosu", "gosu is asked only as root")
		require.NotContains(t, s.lines(), "chown", "nothing is made the user's: the server is the container's user's")
		require.NotContains(t, s.stderr(), "left as it is", "the home is looked at only as root")
		require.Contains(t, s.lines(), "serve term", "the server is asked at least once")
		require.Contains(t, s.lines(), "pg term", "PostgreSQL is stopped cleanly whatever way the entrypoint ends")
	})
}

// own_home's walk, as the script's text carries it — the line is not run
// here: the stand-in cases above run the copy's server path, and the image's
// proof is the auditor's probe in a container. The find takes -xdev, so no
// mount under the home is walked into, and the chown takes -h: without it
// chown dereferences a link of root's and hands the ownership of its target —
// the server's binary, gosu, the configuration — to the capsa user.
func TestStandaloneEntrypointOwnHomeWalk(t *testing.T) {
	raw, err := os.ReadFile(entrypointPath)
	require.NoError(t, err)
	script := string(raw)

	const at = "own_home() {\n"
	require.Equal(t, 1, strings.Count(script, at),
		"%s no longer carries the marker this test reads own_home from (%q)", entrypointPath, at)
	_, body, found := strings.Cut(script, at)
	require.True(t, found, "%s no longer carries %q", entrypointPath, at)
	body, _, found = strings.Cut(body, "\n}")
	require.True(t, found, "own_home ends where its closing brace stands")

	path := strings.Index(body, `find "$CAPSA_USER_HOME"`)
	xdev := strings.Index(body, `-xdev`)
	owner := strings.Index(body, `-user 0`)
	link := strings.Index(body, `-exec chown -h`)
	made := strings.Index(body, `"$CAPSA_USER:$CAPSA_USER" {} +`)

	require.GreaterOrEqual(t, path, 0, "the walk is a find of the home")
	require.GreaterOrEqual(t, xdev, 0, "the find carries -xdev: a mount under the home is not walked into")
	require.GreaterOrEqual(t, owner, 0, "what is root's is found by -user 0")
	require.GreaterOrEqual(t, link, 0, "the chown carries -h: a link of root's is changed as a link, never its target")
	require.GreaterOrEqual(t, made, 0, "what is found is made the capsa user's")
	require.Greater(t, xdev, path, "-xdev stands first in the find's expression, beside the path")
	require.Greater(t, owner, xdev, "the test of the owner stands after -xdev")
	require.Greater(t, link, owner, "the chown with -h stands after the test of the owner")
	require.Greater(t, made, link, "the user and the files stand after the chown")
}

// The user the CLI of `docker exec` and of the healthcheck runs as. The
// test reads the script's text and holds the CLI block's lines — the block
// is not run here: the stand-in cases above run the copy's server path, and
// the image's proof on CI runs the block whole. Where the entrypoint runs
// as root the block says the user it runs as and makes the home the user's
// before the defaults, and execs through gosu once the defaults are made —
// the exported settings stand as they are when gosu execs; where it does
// not, it says the container's user and execs as it stands.
func TestStandaloneEntrypointCLIUser(t *testing.T) {
	raw, err := os.ReadFile(entrypointPath)
	require.NoError(t, err)
	script := string(raw)

	const at = "# The CLI, with the server's defaults"
	require.Equal(t, 1, strings.Count(script, at),
		"%s no longer carries the comment this test reads the CLI block from (%q)", entrypointPath, at)
	_, block, found := strings.Cut(script, at)
	require.True(t, found, "%s no longer carries %q", entrypointPath, at)
	block, _, found = strings.Cut(block, "\ntrap ")
	require.True(t, found, "the CLI block ends where the file's tail takes the EXIT trap")

	said := strings.Index(block, `say "the CLI runs as $CAPSA_USER"`)
	saidPlain := strings.Index(block, `say "the CLI runs as the container's user"`)
	home := strings.Index(block, "\t\town_home\n")
	made := strings.Index(block, "\tdefaults\n")
	via := strings.Index(block, `exec "$GOSU" "$CAPSA_USER" "$CAPSA" "$@"`)
	stood := strings.Index(block, "\t\texec \"$CAPSA\" \"$@\"\n")

	require.GreaterOrEqual(t, said, 0, "where the entrypoint runs as root the CLI says the user it runs as")
	require.GreaterOrEqual(t, saidPlain, 0, "where the entrypoint does not run as root the CLI says the container's user")
	require.GreaterOrEqual(t, home, 0, "the home is made the user's before the CLI runs")
	require.GreaterOrEqual(t, made, 0, "the defaults are made before the CLI runs")
	require.GreaterOrEqual(t, via, 0, "the CLI execs through gosu as the capsa user")
	require.GreaterOrEqual(t, stood, 0, "where the entrypoint does not run as root the exec is as it stands")
	require.Greater(t, home, said, "the say line stands before the home is made the user's")
	require.Greater(t, via, home, "the home is the user's before the exec through gosu")
	require.Greater(t, via, made, "the exec through gosu stands after the defaults: the exported settings stand as they are when gosu execs")
}

// entrypointStand is the entrypoint's copy and its stand-ins: the server
// (`capsa`), the PostgreSQL image's entrypoint, `pg_isready` and `psql` under
// bin, a file of events beside them, and the entrypoint started as `docker
// stop` finds it — PID 1 of its own process group, signalled alone.
type entrypointStand struct {
	bash   string
	copy   string
	bin    string
	events string
	// env is what a case adds to the copy's environment.
	env    []string
	cmd    *exec.Cmd
	done   chan struct{}
	waitEr error
	out    bytes.Buffer
	errOut bytes.Buffer
}

// newEntrypointStand makes a stand: the copy with its seams and the stand-ins
// beside it. serverBound is the seconds the copy gives the server to end —
// the tree's fifteen when it is treeBound.
func newEntrypointStand(t *testing.T, bash string, serverBound int, holds ...string) *entrypointStand {
	t.Helper()
	dir := t.TempDir()
	s := &entrypointStand{
		bash:   bash,
		copy:   filepath.Join(dir, "entrypoint.sh"),
		bin:    filepath.Join(dir, "bin"),
		events: filepath.Join(dir, "events.log"),
	}
	raw, err := os.ReadFile(entrypointPath)
	require.NoError(t, err)
	script := string(raw)

	seams := [][2]string{
		{`readonly CAPSA=/capsa`, `readonly CAPSA=` + filepath.Join(s.bin, "capsa")},
		{`readonly POSTGRES_ENTRYPOINT=/usr/local/bin/docker-entrypoint.sh`, `readonly POSTGRES_ENTRYPOINT=` + filepath.Join(s.bin, "docker-entrypoint.sh")},
		{"\tkill -INT \"$pg_pid\" 2> /dev/null || :", "\tkill -TERM \"$pg_pid\" 2> /dev/null || :"},
	}
	if serverBound != treeBound {
		seams = append(seams, [2]string{"readonly SERVER_BOUND=15", "readonly SERVER_BOUND=" + strconv.Itoa(serverBound)})
	}
	for _, seam := range seams {
		replaced(t, &script, seam[0], seam[1])
	}
	for _, name := range holds {
		seam, ok := holdSeams[name]
		require.True(t, ok, "no hold is named %q", name)
		if seam.tick != "" {
			replaced(t, &script, "readonly WAIT_TICK=1", "readonly WAIT_TICK="+seam.tick)
		}
		hold := s.hold(name, seam)
		if seam.before {
			replaced(t, &script, seam.at, hold+seam.at)
		} else {
			replaced(t, &script, seam.at, seam.at+hold)
		}
	}

	require.NoError(t, os.Mkdir(s.bin, 0o755))
	files := map[string]string{
		s.copy:                        script,
		filepath.Join(s.bin, "capsa"): standInCapsa,
		filepath.Join(s.bin, "docker-entrypoint.sh"): standInPostgres,
		filepath.Join(s.bin, "pg_isready"):           standInReady,
		filepath.Join(s.bin, "psql"):                 standInPsql,
	}
	for path, text := range files {
		require.NoError(t, os.WriteFile(path, []byte(text), 0o755))
	}
	return s
}

// replaced makes one seam in the copy: the tree's text must stand exactly
// once, or the test fails — a seam that moved is not found, never passed by.
func replaced(t *testing.T, script *string, old, instead string) {
	t.Helper()
	require.Equal(t, 1, strings.Count(*script, old),
		"%s no longer carries the line this test makes its seam on (%q): the test reads the tree's script, and moves with it", entrypointPath, old)
	*script = strings.Replace(*script, old, instead, 1)
}

// userSeams is the copy's way of answering who runs it: the entrypoint's
// check of root reads the stand's variable — set for root, absent otherwise
// — so the case decides, whatever user runs the test. The home and gosu are
// the stand's; and as root the copy takes root's way through the home: its
// owner reads as root's, and what it makes the user's is what is the test
// user's, since nothing of the stand is root's — `chown` is a stand-in that
// records. The copy is rewritten whole, so the seams are made after every
// other.
func (s *entrypointStand) userSeams(t *testing.T, root bool) {
	t.Helper()
	raw, err := os.ReadFile(s.copy)
	require.NoError(t, err)
	script := string(raw)
	home := filepath.Join(filepath.Dir(s.bin), "home")
	replaced(t, &script, `[ "$(id -u)" = 0 ]`, `[ "${ENTRYPOINT_STAND_ROOT:-}" = 1 ]`)
	replaced(t, &script, `readonly CAPSA_USER_HOME=/home/capsa`, `readonly CAPSA_USER_HOME=`+home)
	replaced(t, &script, `readonly GOSU=/usr/local/bin/gosu`, `readonly GOSU=`+filepath.Join(s.bin, "gosu"))
	if root {
		replaced(t, &script, `owner="$(stat -c %U "$CAPSA_USER_HOME" 2> /dev/null || printf '?')"`, `owner=root`)
		replaced(t, &script, `-user 0 -exec chown`, `-user "$(id -u)" -exec chown`)
		s.env = append(s.env, "ENTRYPOINT_STAND_ROOT=1")
	}
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".config", "capsa"), 0o700))
	files := map[string]string{
		s.copy:                        script,
		filepath.Join(s.bin, "gosu"):  standInGosu,
		filepath.Join(s.bin, "chown"): standInChown,
		filepath.Join(home, ".config", "capsa", ".env"): "# the server's env file, as an operator mounts one\n",
	}
	for path, text := range files {
		require.NoError(t, os.WriteFile(path, []byte(text), 0o755))
	}
}

// A hold a case asks for by name: the line of the tree's script it is put
// at, after the line unless `before` is set. `until` is what else the hold
// waits for, besides its knob: the seam is released only once that holds.
// `from` is the pass through the line the hold waits from — a line of a loop
// is passed many times — and such a hold runs the copy with a tick of
// `tick`: a second a wait would keep a case for minutes.
//
// `defaults` is the top of the function; `encode` the top of the encoding of
// one piece of the address, which runs in a command substitution; `launch`
// stands before the line that takes the server's pid, after the line that
// starts it; `wait` is the loop's wait itself, and its hold is released only
// once a stop is recorded and the sleeper made for that wait is gone — the
// wait began without it; `ticks` the wait as well, at its 300th pass.
type holdSeam struct {
	at     string
	before bool
	until  string
	from   int
	tick   string
}

var holdSeams = map[string]holdSeam{
	"defaults": {at: "defaults() {\n"},
	"encode":   {at: "urlencode() {\n"},
	"launch":   {at: "\tcap_pid=$!\n", before: true},
	"wait": {at: "\t\t{ wait -n; } 2> /dev/null || :\n", before: true,
		until: `[ "$stopping" = 1 ] && ! alive "$sleeper"`},
	"ticks": {at: "\t\t{ wait -n; } 2> /dev/null || :\n", from: 300, tick: "0.01"},
}

// hold is the line put at a seam: while the knob stands the entrypoint waits
// there, and it writes one line to the events file when it begins to — a
// case waits for that line before it sends the stop. The wait is bounded, two
// minutes, so a case that failed on its way ends by itself. A hold of a
// loop's line is asked for from the `from` pass, and once.
func (s *entrypointStand) hold(name string, seam holdSeam) string {
	knob := shellQuote(filepath.Join(filepath.Dir(s.bin), "hold-"+name))
	keep := "[ -e " + knob + " ]"
	count, once := "", ""
	if seam.until != "" {
		keep = "{ " + keep + " || ! { " + seam.until + "; }; }"
	}
	if seam.from > 0 {
		seen := shellQuote(filepath.Join(filepath.Dir(s.bin), "seen-"+name))
		count = "ticks=$((${ticks:-0} + 1)); "
		keep = "[ \"$ticks\" -ge " + strconv.Itoa(seam.from) + " ] && " + keep
		once = "[ ! -e " + seen + " ] && : > " + seen + " && "
	}
	return "\t" + count + "if " + keep + "; then " + once + "echo 'hold " + name + "' >> " + shellQuote(s.events) +
		"; for ((i = 0; i < 6000; i++)); do [ -e " + knob + " ] || break; sleep 0.02; done; fi\n"
}

// zombies answers the children of the entrypoint that ended and were not
// reaped — their state in /proc. A child that ended between the listing and
// the reading is gone, so it is none.
func (s *entrypointStand) zombies() []string {
	task := "/proc/" + strconv.Itoa(s.cmd.Process.Pid) + "/task/" + strconv.Itoa(s.cmd.Process.Pid)
	raw, err := os.ReadFile(task + "/children")
	if err != nil {
		return []string{"the children of the entrypoint are not read: " + err.Error()}
	}
	var found []string
	for pid := range strings.FieldsSeq(string(raw)) {
		stat, err := os.ReadFile("/proc/" + pid + "/stat")
		if err != nil {
			continue
		}
		// The state is the field after the name, which stands in parentheses.
		fields := strings.Fields(string(stat[strings.LastIndex(string(stat), ")")+1:]))
		if len(fields) > 1 && fields[1] == "Z" {
			found = append(found, pid)
		}
	}
	return found
}

// release ends a hold: the knob goes.
func (s *entrypointStand) release(t *testing.T, knob string) {
	t.Helper()
	require.NoError(t, os.Remove(filepath.Join(filepath.Dir(s.bin), knob)))
}

// shellQuote is one word for the shell, whatever it holds.
func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func (s *entrypointStand) touch(names ...string) {
	for _, name := range names {
		_ = os.WriteFile(filepath.Join(filepath.Dir(s.bin), name), nil, 0o644)
	}
}

func (s *entrypointStand) write(name, text string) {
	_ = os.WriteFile(filepath.Join(filepath.Dir(s.bin), name), []byte(text+"\n"), 0o644)
}

func (s *entrypointStand) start(t *testing.T) {
	t.Helper()
	s.cmd = exec.Command(s.bash, s.copy)
	s.cmd.Env = append([]string{"PATH=" + s.bin + string(os.PathListSeparator) + os.Getenv("PATH"), "POSTGRES_PASSWORD=stand-in"}, s.env...)
	s.cmd.Stdout, s.cmd.Stderr = &s.out, &s.errOut
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	require.NoError(t, s.cmd.Start())
	s.done = make(chan struct{})
	go func() {
		s.waitEr = s.cmd.Wait()
		close(s.done)
	}()
	// The group is the one this start made — the entrypoint and what it
	// started, a stand-in a failed case left behind with them; no other.
	t.Cleanup(func() { _ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL) })
}

// stop asks the entrypoint alone, as `docker stop` asks PID 1: nothing the
// entrypoint started is signalled by it.
func (s *entrypointStand) stop(t *testing.T) {
	t.Helper()
	require.NoError(t, syscall.Kill(s.cmd.Process.Pid, syscall.SIGTERM))
}

func (s *entrypointStand) waitLine(t *testing.T, line string) {
	t.Helper()
	for deadline := time.Now().Add(eventBound); ; time.Sleep(pollEvery) {
		if strings.Contains(s.lines(), line+"\n") {
			return
		}
		select {
		case <-s.done:
			t.Fatalf("the entrypoint ended (%v) before %q stood in the events file; stderr:\n%s", s.waitEr, line, s.stderr())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %q in the events file in %s: the bound ended a run that hung; stderr:\n%s", line, eventBound, s.stderr())
		}
	}
}

// wait answers the code the entrypoint ended with, and answers only once its
// pipes are at their EOF: cmd.Wait returns after the copies from the two
// pipes are over, and a pipe is at EOF only when every process that holds it
// is gone — the stand-ins and the sleepers with the entrypoint. So done
// closed means the events file and stderr hold all that was written: a line a
// stand-in prints late, after the entrypoint's last one, is waited for.
func (s *entrypointStand) wait(t *testing.T) int {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(exitBound):
		t.Fatalf("the entrypoint did not end in %s; stderr:\n%s", exitBound, s.stderr())
	}
	// Any code is the entrypoint's own — 137 and 143 among them, as a
	// container reports them; a death by a signal is not.
	if s.waitEr != nil {
		var exited *exec.ExitError
		require.ErrorAs(t, s.waitEr, &exited, "the entrypoint did not end with a code of its own; stderr:\n%s", s.stderr())
	}
	require.NotEqual(t, -1, s.cmd.ProcessState.ExitCode(), "the entrypoint died of a signal, not of a code; stderr:\n%s", s.stderr())
	return s.cmd.ProcessState.ExitCode()
}

func (s *entrypointStand) lines() string {
	raw, _ := os.ReadFile(s.events)
	return string(raw)
}

func (s *entrypointStand) stderr() string {
	select {
	case <-s.done:
	default:
		return "the entrypoint still runs"
	}
	return s.errOut.String()
}

// The stand-ins: each knows its directory from its own path and writes what
// happened to the events file beside it. Every wait of theirs is bounded —
// two minutes — so that a case that failed on its way ends by itself; the
// bound ends a hung run, never passes one.

// The server. Without `serve` it is the CLI: `ready` prints the address the
// entrypoint made, as the healthcheck asks for it. With `serve` it stays up
// until TERM ends it, two minutes at the most as every stand-in: a knob may
// make it ignore the signal, lose its first TERM — as the shell forked for
// the launch does before it execs the server — or answer it and hold until
// it is released, then end with a code of its own.
const standInCapsa = standInHead + `
if [ "${1:-}" != serve ]; then
	if [ "${1:-}" = ready ]; then printf '%s\n' "${READINESS_ADDR:-}"; fi
	exit 0
fi
if knob serve-ignores-term; then trap '' TERM; fi
on_term() {
	echo "serve term" >> "$here/events.log"
	if knob serve-drops-first-term && ! knob serve-asked; then : > "$here/serve-asked"; return 0; fi
	for ((i = 0; i < 6000; i++)); do
		knob hold-serve && ! knob release-serve || break
		sleep 0.02
	done
	exit "$(cat "$here/serve-code" 2> /dev/null || echo 0)"
}
if knob serve-traps-term; then trap on_term TERM; fi
echo serve >> "$here/events.log"
await_signal
`

// The PostgreSQL image's entrypoint: it stands for a postmaster that is up,
// ends on TERM and is never asked more. `pg-up` stands once its trap is set:
// the database answers ready only then, so the entrypoint's stop never reaches
// a stand-in still starting up — one without a trap ends of TERM's default
// action and writes no line. Its wait is the server's: it is woken by the
// signal.
const standInPostgres = standInHead + `
echo pg >> "$here/events.log"
trap 'echo "pg term" >> "$here/events.log"; exit 0' TERM
: > "$here/pg-up"
await_signal
`

// pg_isready answers when the database is up — when `pg-up` stands — and not
// before. In the image the server the entrypoint started is what answers on
// the loopback, so a stop after that reaches a process that takes it; a probe
// answering first opens a window where it reaches one still starting up.
const standInReady = standInHead + `
knob pg-up
`

// psql makes the extensions — holding while hold-psql stands, which is how a
// stop is made to come while they are made.
const standInPsql = standInHead + `
echo psql >> "$here/events.log"
if knob hold-psql; then
	mv "$here/hold-psql" "$here/held-psql"
	for ((i = 0; i < 6000; i++)); do
		knob release-psql && break
		sleep 0.02
	done
	echo "psql done" >> "$here/events.log"
fi
exit 0
`

// gosu stands for the base image's: it records the user and the command it
// was asked for, and execs the command as the user that runs it — the
// stand's, not root — as gosu execs, so the pid the entrypoint took is the
// server's.
const standInGosu = standInHead + `
echo "gosu $*" >> "$here/events.log"
shift
exec "$@"
`

// chown records what it was asked to make the user's: nothing of the stand
// can be chowned, as nothing of it is root's.
const standInChown = standInHead + `
echo "chown $*" >> "$here/events.log"
`

const standInHead = `#!/usr/bin/env bash
# A stand-in of the entrypoint's test.
here="$(cd "$(dirname "$0")/.." && pwd)"
knob() { [ -e "$here/$1" ]; }
# Sits until a trapped signal wakes it, two minutes at the most. The wait is
# on a sleeper and is not a poll: a stand-in polling a sleeper of its own
# answers a signal only once that sleeper has ended, and a stalled runner
# can keep that span past a bound — a copy of one second ended 137 in CI
# once (2026-12-23). Here the signal ends the wait itself:
# nothing of the stand-in's is waited for before its handler runs. The
# sleeper holds none of the pipes — a case's wait reads them to their end —
# and goes with the stand-in; a stand-in killed by a signal leaves it to the
# case's cleanup, which kills the group.
await_signal() {
	local sleeper
	sleep 120 > /dev/null 2>&1 &
	sleeper=$!
	trap "kill $sleeper 2> /dev/null" EXIT
	while kill -0 "$sleeper" 2> /dev/null; do wait "$sleeper"; done
}
`
