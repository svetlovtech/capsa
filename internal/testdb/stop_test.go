package testdb

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The mounts' names of a container, as docker lists them: one anonymous volume for the image's data directory.
const mountNames = "{{range .Mounts}}{{.Name}} {{end}}"

// isChildOfTheInterruptTest says the binary was started by TestPGAnInterruptStopsTheServer to be sent the signal.
const isChildOfTheInterruptTest = "CAPSA_TESTDB_INTERRUPT_CHILD"

// isChildOfTheStoppedTest says the binary was started by TestPGNoServerStartsAfterTheStop to be refused.
const isChildOfTheStoppedTest = "CAPSA_TESTDB_STOPPED_CHILD"

// dockerPath is the docker on the PATH. The two tests that use it are skipped where there is none, or the image
// is not on the host: there the tests' server comes another way, and no container is the harness's to stop.
func dockerPath(t *testing.T) string {
	t.Helper()
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Skipf("testdb: no Docker on this host: %v", err)
	}
	if _, err := dockerCmd(t.Context(), docker, "image", "inspect", pgImage()); err != nil {
		t.Skipf("testdb: the image %s is not on this host", pgImage())
	}
	return docker
}

// dockerOut runs docker and fails the test on a refusal.
func dockerOut(tb testing.TB, docker string, args ...string) string {
	tb.Helper()
	out, err := dockerCmd(tb.Context(), docker, args...)
	require.NoError(tb, err, "docker %s: %s", strings.Join(args, " "), lastLine(out))
	return string(out)
}

// dockerLists says whether docker, asked and answering, lists a container or a volume by this name. Its error is a
// docker that did not answer — a daemon down, a permission, a timeout — which is no proof of absence. Every
// container is asked for, a stopped one too: gone means taken away, not stopped.
func dockerLists(ctx context.Context, docker, kind, name string) (bool, error) {
	args := []string{"volume", "ls", "--filter", "name=" + name, "--format", "{{.Name}}"}
	if kind == "container" {
		args = []string{"container", "ls", "--all", "--no-trunc", "--filter", "id=" + name, "--format", "{{.ID}}"}
	}
	out, err := dockerCmd(ctx, docker, args...)
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Fields(string(out)), name), nil
}

// gone says docker lists neither the container nor the volume by this name. A docker that does not answer fails the
// test: its silence would pass for a clean host.
func gone(tb testing.TB, docker, kind, name string) bool {
	tb.Helper()
	listed, err := dockerLists(tb.Context(), docker, kind, name)
	require.NoError(tb, err)
	return !listed
}

// Only a docker that answers, and lists nothing by the name, says gone: one that does not answer is an error. The
// docker here is a script that answers as its body says.
func TestPGGoneAsksAnAnsweringDocker(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skipf("testdb: no shell to stand for docker: %v", err)
	}
	script := func(body string) string {
		path := filepath.Join(t.TempDir(), "docker")
		require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700))
		return path
	}
	for _, kind := range []string{"container", "volume"} {
		_, err := dockerLists(t.Context(), script(`echo "Cannot connect to the Docker daemon" >&2; exit 1`), kind, "capsa-gone")
		require.Error(t, err, "%s: a docker that does not answer", kind)
		listed, err := dockerLists(t.Context(), script(""), kind, "capsa-gone")
		require.NoError(t, err)
		require.False(t, listed, "%s: a listing without the name", kind)
		listed, err = dockerLists(t.Context(), script("echo capsa-gone"), kind, "capsa-gone")
		require.NoError(t, err)
		require.True(t, listed, "%s: the name in the listing", kind)
	}
}

// A container the harness stops goes with its anonymous volumes: a test binary leaves no cluster on the host. The
// container is started without --rm, so what takes it away is the stop and no flag of its start; it is not waited
// for.
func TestPGAStoppedContainerGoesWithItsVolumes(t *testing.T) {
	docker := dockerPath(t)
	out, err := dockerCmd(t.Context(), docker, "run", "-d", "--name", fmt.Sprintf("capsa-pg-stop-%d", os.Getpid()),
		"-e", "POSTGRES_HOST_AUTH_METHOD=trust", pgImage(), "postgres")
	require.NoError(t, err, "docker run: %s", lastLine(out))
	container := strings.TrimSpace(string(out))
	t.Cleanup(func() { _, _ = dockerCmd(context.Background(), docker, "rm", "--force", "--volumes", container) })
	volumes := strings.Fields(dockerOut(t, docker, "inspect", container, "--format", mountNames))
	require.Len(t, volumes, 1, "the image's data directory is one anonymous volume")

	(&pgServer{container: container}).stop(t.Context())

	require.True(t, gone(t, docker, "container", container), "the container is gone")
	require.True(t, gone(t, docker, "volume", volumes[0]), "its anonymous volume is gone")
}

// An interrupt ends a test binary with the code a shell reports for a ^C, after its server was stopped. The
// binary is started again as a child and sent the signal: the child names its server's container and volumes
// first, and the parent counts what is left.
func TestPGAnInterruptStopsTheServer(t *testing.T) {
	if os.Getenv(isChildOfTheInterruptTest) != "" {
		beInterrupted()
		return
	}
	docker := dockerPath(t)
	child := exec.Command(os.Args[0], "-test.run=^TestPGAnInterruptStopsTheServer$")
	child.Env = append(os.Environ(), isChildOfTheInterruptTest+"=1")
	out, err := child.CombinedOutput()
	state := child.ProcessState
	require.NotNil(t, state, "the child did not start: %v\n%s", err, out)
	// A child whose interrupt stopped nothing leaves its server running: it goes by the name the harness gives it.
	t.Cleanup(func() {
		_, _ = dockerCmd(context.Background(), docker, "rm", "--force", "--volumes", fmt.Sprintf("capsa-pg-test-%d", child.Process.Pid))
	})
	code := state.ExitCode()
	if code == 4 {
		t.Skipf("testdb: the server of this binary is not a container, or the interrupt was not sent:\n%s", out)
	}
	// An ended child answers an *exec.ExitError: its code is what is asserted.
	require.Equal(t, 130, code, "the child's output:\n%s", out)
	container, volumes, found := strings.Cut(string(out), " volumes ")
	require.True(t, found, "the child named its server's container and volumes:\n%s", out)
	container = strings.TrimSpace(strings.TrimPrefix(container, "container "))

	volumes, _, _ = strings.Cut(volumes, "\n") // the binary's PASS follows
	names := strings.Fields(volumes)
	require.Len(t, names, 1, "the server's one anonymous volume is named:\n%s", out)

	require.True(t, gone(t, docker, "container", container), "the server's container is gone")
	require.True(t, gone(t, docker, "volume", names[0]), "its anonymous volume is gone")
}

// beInterrupted is the child's part: the binary's server is started, named, and the binary sends itself the
// interrupt, in the words of os: they build on every system, and a system that cannot send it answers an error.
// The handler in Main stops the server and ends the binary; one that does not lets this wait end.
func beInterrupted() {
	srv, err := sharedPG()
	if err != nil {
		fmt.Println(err)
		os.Exit(3) //nolint:revive // deep-exit: the parent reads the code, not a test's failure
	}
	if srv.container == "" {
		// The parent's skip takes a container away alone: a server that is not one is stopped here.
		stopPG(false)
		os.Exit(4) //nolint:revive // deep-exit: the parent skips on this code
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		os.Exit(5) //nolint:revive // deep-exit: the parent reads the code
	}
	mounts, err := dockerCmd(context.Background(), docker, "inspect", srv.container, "--format", mountNames)
	if err != nil || len(strings.Fields(string(mounts))) != 1 {
		// A volume the child could not name is checked by nobody: the parent reads a failure, never an empty list.
		fmt.Printf("the server's volumes: %v: %s", err, lastLine(mounts))
		stopPG(false)
		os.Exit(6) //nolint:revive // deep-exit: the parent reads the code, not a test's failure
	}
	fmt.Printf("container %s volumes %s", srv.container, mounts)
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		fmt.Println(err)
		os.Exit(4) //nolint:revive // deep-exit: the parent skips on this code
	}
	if err := self.Signal(os.Interrupt); err != nil {
		fmt.Println(err)
		os.Exit(4) //nolint:revive // deep-exit: the parent skips on this code
	}
	<-time.After(5 * time.Minute)
}

// After the stop no server is started. The stop of an interrupt takes the two servers it finds and ends them
// outside the lock; a test that asked in that moment for the one not started yet would leave a server behind
// that nobody stops. The binary is started again as a child, which stops first and asks for both after: each
// refuses, and no container carries the child's pid.
func TestPGNoServerStartsAfterTheStop(t *testing.T) {
	if os.Getenv(isChildOfTheStoppedTest) != "" {
		beStopped()
		return
	}
	child := exec.Command(os.Args[0], "-test.run=^TestPGNoServerStartsAfterTheStop$")
	child.Env = append(os.Environ(), isChildOfTheStoppedTest+"=1")
	out, err := child.CombinedOutput()
	state := child.ProcessState
	require.NotNil(t, state, "the child did not start: %v\n%s", err, out)
	// An ended child answers an *exec.ExitError: its code is what is asserted.
	require.Equal(t, 0, state.ExitCode(), "the child's output:\n%s", out)
	require.Contains(t, string(out), fmt.Sprintf("server %v | plain %v", errPGStopped, errPGStopped), "both asks were refused:\n%s", out)
	if docker, err := exec.LookPath("docker"); err == nil {
		names, _ := dockerCmd(context.Background(), docker, "ps", "-a", "--format", "{{.Names}}")
		require.NotContains(t, string(names), fmt.Sprintf("-%d", child.Process.Pid), "no container of the child's pid is left:\n%s", names)
	}
}

// beStopped is the child's part: the binary's servers are stopped before any was started, and both are asked for
// after. The refusals are printed for the parent to read.
func beStopped() {
	stopPG(false)
	_, err := sharedPG()
	fmt.Printf("server %v | ", err)
	_, err = plainServer()
	fmt.Printf("plain %v", err)
}
