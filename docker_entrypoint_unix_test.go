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

const entrypointPath = "docker/standalone-entrypoint.sh"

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
// (SERVER_BOUND, one second where a case runs it out — the tree's fifteen
// would only be the wait of that case), the signal PostgreSQL is stopped with
// (INT, which the image's entrypoint — a program of its own — answers; a
// stand-in of bash never can: the entrypoint starts it with `&` from a
// non-interactive shell, where INT is ignored on entry and cannot be trapped),
// — and three seams only: the rest of the script is the tree's, byte for byte.
// A stop that lands between the test of a stop and the launch (the forward)
// is not a case: the tree does not answer it the same way twice — the TERM
// the entrypoint sends the server in the instant of its launch is at times
// lost, and the server lives to the bound.
func TestStandaloneEntrypointStopPaths(t *testing.T) {
	bash := bash4(t)

	t.Run("a stop while the extensions are made", func(t *testing.T) {
		s := newEntrypointStand(t, bash, false)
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

	for _, code := range []int{0, 7} {
		t.Run("two stops, the server's code is "+strconv.Itoa(code), func(t *testing.T) {
			s := newEntrypointStand(t, bash, false)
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
		s := newEntrypointStand(t, bash, true)
		s.touch("serve-ignores-term")
		s.start(t)
		s.waitLine(t, "serve")
		s.stop(t)

		require.Equal(t, diedOfKILL, s.wait(t), "the server is killed once the bound has run out; stderr:\n%s", s.stderr())
		require.Contains(t, s.stderr(), "the server did not stop in 1 seconds")
		require.Contains(t, s.lines(), "pg term")
	})
}

// The probe of the healthcheck and of `docker exec`: a wildcard bind is probed
// on the loopback, since `capsa ready` refuses one; any other address as
// written. The CLI path of the entrypoint is asked for the address it made,
// through the stand-in of the server.
func TestStandaloneEntrypointProbeHost(t *testing.T) {
	bash := bash4(t)
	s := newEntrypointStand(t, bash, false)

	for _, tt := range []struct{ name, addr, want string }{
		{"unset, the server's default", "", "http://127.0.0.1:8116/readyz"},
		{"all addresses", "0.0.0.0:8116", "http://127.0.0.1:8116/readyz"},
		{"no address", ":8116", "http://127.0.0.1:8116/readyz"},
		{"all addresses, IPv6", "[::]:8116", "http://127.0.0.1:8116/readyz"},
		{"the loopback", "127.0.0.1:8116", "http://127.0.0.1:8116/readyz"},
		{"the loopback, IPv6", "[::1]:8116", "http://[::1]:8116/readyz"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command(bash, s.copy, "ready")
			cmd.Env = []string{"PATH=" + s.bin + string(os.PathListSeparator) + os.Getenv("PATH"), "CAPSA_HTTP_ADDR=" + tt.addr, "POSTGRES_PASSWORD=stand-in"}
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "stderr:\n%s", out)
			require.Equal(t, tt.want, strings.TrimSpace(string(out)))
		})
	}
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
	cmd    *exec.Cmd
	done   chan struct{}
	waitEr error
	out    bytes.Buffer
	errOut bytes.Buffer
}

func newEntrypointStand(t *testing.T, bash string, shortBound bool) *entrypointStand {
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
	if shortBound {
		seams = append(seams, [2]string{"readonly SERVER_BOUND=15", "readonly SERVER_BOUND=1"})
	}
	for _, seam := range seams {
		replaced(t, &script, seam[0], seam[1])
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
	s.cmd.Env = []string{"PATH=" + s.bin + string(os.PathListSeparator) + os.Getenv("PATH"), "POSTGRES_PASSWORD=stand-in"}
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

// wait answers the code the entrypoint ended with.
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
// entrypoint made, as the healthcheck asks for it. With `serve` it never ends
// on its own: TERM ends it unless a knob makes it ignore the signal, or
// answer it and hold until it is released, then end with the code of its own.
const standInCapsa = standInHead + `
if [ "${1:-}" != serve ]; then
	if [ "${1:-}" = ready ]; then printf '%s\n' "${READINESS_ADDR:-}"; fi
	exit 0
fi
if knob serve-ignores-term; then trap '' TERM; fi
on_term() {
	echo "serve term" >> "$here/events.log"
	for ((i = 0; i < 6000; i++)); do
		knob hold-serve && ! knob release-serve || break
		sleep 0.02
	done
	exit "$(cat "$here/serve-code" 2> /dev/null || echo 0)"
}
if knob serve-traps-term; then trap on_term TERM; fi
echo serve >> "$here/events.log"
while :; do sleep 0.05; done
`

// The PostgreSQL image's entrypoint: it stands for a postmaster that is up,
// ends on TERM and is never asked more.
const standInPostgres = standInHead + `
echo pg >> "$here/events.log"
trap 'echo "pg term" >> "$here/events.log"; exit 0' TERM
for ((i = 0; i < 2400; i++)); do sleep 0.05; done
`

const standInReady = `#!/usr/bin/env bash
# The database answers ready at once.
exit 0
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

const standInHead = `#!/usr/bin/env bash
# A stand-in of the entrypoint's test.
here="$(cd "$(dirname "$0")/.." && pwd)"
knob() { [ -e "$here/$1" ]; }
`
