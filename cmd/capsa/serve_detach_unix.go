//go:build unix

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// parseServeRecord reads the pid file. A file that names no pid and no start is not one this command wrote.
func parseServeRecord(raw []byte) (serveRecord, error) {
	var r serveRecord
	for line := range strings.SplitSeq(string(raw), "\n") {
		key, v, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return r, fmt.Errorf("its %s line is not a number", key)
		}
		switch key {
		case "pid":
			r.pid = n
		case "start":
			r.start = n
		}
	}
	if r.pid <= 0 || r.start <= 0 {
		return r, errors.New("it names no pid and no start")
	}
	return r, nil
}

// serveStartedLine is the start's one line: the pid, the address and the log.
func serveStartedLine(what string, rec serveRecord, addr, log string) string {
	line := fmt.Sprintf("server: %s on %s", what, addr)
	if rec.pid > 0 {
		line = fmt.Sprintf("server: %s — pid %d on %s", what, rec.pid, addr)
	}
	return line + " (log: " + log + ")"
}

// serveState is what became of a start: the server's record, whether it ran already, and its log.
type serveState struct {
	rec     serveRecord
	running bool
	log     string
}

// serveSpawn is the server's command line as `capsa serve start` runs it: the binary, and `serve` after it.
// A test puts a helper of its own there.
var serveSpawn = func() (exe string, args []string) { return capsaPath(), []string{"serve"} }

// startServer starts the server of this home in a session of its own and waits until it answers. The
// pid file is the server's lock: this process takes it, the child inherits it and holds it for its life,
// so a second start finds it taken. A server that ends before it answers, or one that never answers,
// leaves no pid file behind.
func startServer(c *cli) (serveState, error) {
	none := serveState{}
	home, err := c.serveHome()
	if err != nil {
		return none, fmt.Errorf("serve start: %w", err)
	}
	// The system must be able to tell the server from a process that has its pid after it.
	if _, err := procStart(os.Getpid()); err != nil {
		return none, fmt.Errorf("serve start: %w", err)
	}
	pidPath, logPath := filepath.Join(home, servePIDName), filepath.Join(home, serveLogName)
	if err := os.MkdirAll(home, 0o700); err != nil {
		return none, fmt.Errorf("serve start: the home: %w", err)
	}
	pidf, err := os.OpenFile(pidPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return none, fmt.Errorf("serve start: %w", err)
	}
	defer func() { _ = pidf.Close() }()
	if syscall.Flock(int(pidf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		raw, _ := io.ReadAll(pidf)
		rec, _ := parseServeRecord(raw) // a pid the file does not name is not said
		return serveState{rec: rec, running: true, log: logPath}, nil
	}
	child, err := spawnServer(pidf, logPath)
	if err != nil {
		takeAway(pidPath)
		return none, fmt.Errorf("serve start: %w", err)
	}
	rec := serveRecord{pid: child.Process.Pid}
	if start, err := procStart(rec.pid); err == nil {
		rec.start = start
		if err := writeServeRecord(pidf, rec); err != nil {
			endServer(child)
			takeAway(pidPath)
			return none, fmt.Errorf("serve start: %w", err)
		}
	}
	end := make(chan error, 1)
	go func() { end <- child.Wait() }()
	if err := awaitServer(c.cfg.HTTPAddr, c.envFile.Path, end); err != nil {
		endServer(child)
		takeAway(pidPath)
		return none, fmt.Errorf("serve start: %w", err)
	}
	return serveState{rec: rec, log: logPath}, nil
}

// spawnServer starts the server: in a session of its own, its standard input closed, its output to the
// log. The pid file is its third descriptor: the lock taken above is held through it for its whole life.
func spawnServer(pidf *os.File, logPath string) (*exec.Cmd, error) {
	if err := turnServeLog(logPath); err != nil {
		return nil, err
	}
	log, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("the log %s: %w", logPath, err)
	}
	defer func() { _ = log.Close() }()
	exe, args := serveSpawn()
	child := exec.Command(exe, args...) // #nosec G204 -- the binary that runs is this one, and its word `serve`
	child.Env = append(os.Environ(), serveDetachEnv+"="+logPath)
	child.Stdout, child.Stderr = log, log
	child.ExtraFiles = []*os.File{pidf}
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := child.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", exe, err)
	}
	return child, nil
}

// writeServeRecord writes the pid file's content: the offset is shared with the child, which reads nothing.
func writeServeRecord(f *os.File, rec serveRecord) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("the pid file: %w", err)
	}
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("the pid file: %w", err)
	}
	if _, err := fmt.Fprintf(f, "pid=%d\nstart=%d\n", rec.pid, rec.start); err != nil {
		return fmt.Errorf("the pid file: %w", err)
	}
	return nil
}

// awaitServer waits for the server's answer with `ready`'s own probe. A server that ends first says why:
// a port another process holds is named with the key that names another.
func awaitServer(addr, envFile string, end <-chan error) error {
	deadline := time.Now().Add(serveStartTimeout)
	for {
		if readinessCheck(addr) == nil {
			return nil
		}
		select {
		case err := <-end:
			if portHeld(addr) {
				_, port, _ := net.SplitHostPort(addr)
				return fmt.Errorf("port %s is taken on %s by another process — name a free one with %s in the env file%s",
					port, loopbackHost, initKeyHTTPPort, namedEnvFile(envFile))
			}
			return fmt.Errorf("the server ended before it answered on %s (%v) — its log says why", addr, err)
		case <-time.After(serveProbeEvery):
			if time.Now().After(deadline) {
				return fmt.Errorf("the server did not answer on %s in %s — its log says what it does", addr, serveStartTimeout)
			}
		}
	}
}

// namedEnvFile is the env file's path after a space, and nothing when the configuration read none.
func namedEnvFile(path string) string {
	if path == "" {
		return ""
	}
	return " " + path
}

// endServer asks a server this process started — the handle, never a pid — to end. Its own shutdown follows.
func endServer(child *exec.Cmd) {
	_ = child.Process.Signal(syscall.SIGTERM) // it may be over already; its end is not waited for
}

// takeAway removes the pid file; a file that is gone already is taken away.
func takeAway(path string) {
	_ = os.Remove(path)
}

// stopServer ends the server of the pid file and waits for its end, bounded. A pid that is not the
// server's is never signalled: the file is stale and is taken away.
func stopServer(c *cli) error {
	home, err := c.serveHome()
	if err != nil {
		return fmt.Errorf("serve stop: %w", err)
	}
	pidPath := filepath.Join(home, servePIDName)
	pidf, err := os.OpenFile(pidPath, os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Println("server: not running")
		return nil
	}
	if err != nil {
		return fmt.Errorf("serve stop: %w", err)
	}
	defer func() { _ = pidf.Close() }()
	fd := int(pidf.Fd())
	raw, _ := io.ReadAll(pidf)
	rec, parseErr := parseServeRecord(raw)
	// Held: a server of this home lives. The lock alone does not say which process it is: the file does,
	// and the system agrees, or the file is stale.
	if syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) == nil || (parseErr == nil && !isProcess(rec)) {
		takeAway(pidPath)
		fmt.Println("server: not running")
		return nil
	}
	if parseErr != nil {
		return fmt.Errorf("serve stop: %s is held by a process and %v — stop it by hand", servePIDName, parseErr)
	}
	if err := syscall.Kill(rec.pid, syscall.SIGTERM); err != nil {
		return fmt.Errorf("serve stop: signal pid %d: %w", rec.pid, err)
	}
	if err := awaitEnded(fd, rec); err != nil {
		return fmt.Errorf("serve stop: %w", err)
	}
	takeAway(pidPath)
	fmt.Printf("server: stopped — pid %d\n", rec.pid)
	return nil
}

// isProcess says whether the record's process stands now: the same pid, started at the same moment. A pid
// given to another process is not it.
func isProcess(rec serveRecord) bool {
	start, err := procStart(rec.pid)
	return err == nil && start == rec.start
}

// awaitEnded waits for the server's end: its lock goes when it ends, whoever reaps it.
func awaitEnded(fd int, rec serveRecord) error {
	deadline := time.Now().Add(serveStopTimeout)
	for syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) != nil && isProcess(rec) {
		if time.Now().After(deadline) {
			return fmt.Errorf("the server (pid %d) did not end in %s — its log says what it does", rec.pid, serveStopTimeout)
		}
		time.Sleep(serveWaitEvery)
	}
	return nil
}

// portHeld says whether another process holds the address: the question is asked by listening on it.
func portHeld(addr string) bool {
	l, err := net.Listen("tcp", addr)
	if err == nil {
		_ = l.Close()
		return false
	}
	return errors.Is(err, syscall.EADDRINUSE)
}

// procStart is the moment a process started, as the system counts it. A process that is gone is an error.
func procStart(pid int) (int, error) {
	start, err := systemStart(strconv.Itoa(pid))
	if err != nil {
		return 0, fmt.Errorf("serve start: %w", err)
	}
	return start, nil
}
