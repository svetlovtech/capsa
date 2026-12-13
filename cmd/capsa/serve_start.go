package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
)

// The files `capsa serve start` keeps in the home, and the bounds of its log and of its two waits.
const (
	servePIDName = "serve.pid"
	serveLogName = "serve.log"
	// serveLogOlder ends the name of the log's one before: serve.log.1.
	serveLogOlder = ".1"

	// serveLogMax bounds one log file. A file that would pass it is turned over first: serve.log.1 is the
	// one before, and nothing is older.
	serveLogMax = 4 << 20

	// serveStartTimeout bounds the wait for the server's answer. A server that cannot reach its database
	// ends by itself in half a minute; this waits for one that stands and says nothing.
	serveStartTimeout = time.Minute
	// serveStopTimeout bounds the wait for a stopped server's end: its own shutdown is bounded by ten seconds.
	serveStopTimeout = 20 * time.Second
	serveProbeEvery  = 250 * time.Millisecond
	serveWaitEvery   = 50 * time.Millisecond

	// serveDetachEnv names the log of a server `capsa serve start` started: the one mark by which the server
	// knows it is not at a terminal. Its parent sets it; no env file is meant to carry it.
	serveDetachEnv = "CAPSA_SERVE_LOG"
)

// serveRecord is what the pid file holds: the server's pid, and the moment its process started as the system
// counts it. A pid is given to another process again once the first is gone; the moment of the start is not.
type serveRecord struct {
	pid   int
	start int
}

// serveLog is the log of a server that is not at a terminal: one file, and one file before it.
type serveLog struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

// newServeStartCmd is `capsa serve start`: the server of this home in a session of its own.
func newServeStartCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "start",
		Short: "Start the server of this home in a session of its own, and wait until it answers",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return c.load(cmd.Name())
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			state, err := startServer(c)
			if err != nil {
				return err
			}
			what := "started"
			if state.running {
				what = "already running"
			}
			fmt.Println(serveStartedLine(what, state.rec, c.cfg.HTTPAddr, state.log))
			return nil
		},
	}
}

// newServeStopCmd is `capsa serve stop`: the server of the pid file ends in order.
func newServeStopCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the server of this home and wait for its end",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return c.load(cmd.Name())
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			return stopServer(c)
		},
	}
}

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

// kernProcStart reads the start out of the kernel's answer to a question about one process: the first
// eight bytes are the seconds of it, little-endian. An empty answer is a pid no process has — the kernel
// says no error for it — and a moment out of range is none either.
func kernProcStart(answer []byte) (int, error) {
	if len(answer) < 8 {
		return 0, errors.New("no process has it")
	}
	sec := binary.LittleEndian.Uint64(answer[:8])
	if sec == 0 || sec > math.MaxInt32 {
		return 0, errors.New("its start is out of range")
	}
	return int(sec), nil
}

// serveState is what became of a start: the server's record, whether it ran already, and its log.
type serveState struct {
	rec     serveRecord
	running bool
	log     string
}

// serveHome is the home of the pid file and the log: the directory of the env file the configuration was
// read from, else the default home.
func (c *cli) serveHome() (string, error) {
	if c.envFile.Path != "" {
		return filepath.Dir(c.envFile.Path), nil
	}
	home, err := capsa.DefaultHome()
	if err != nil {
		return "", fmt.Errorf("the home of the server's files: %w", err)
	}
	return home, nil
}

// toServeLog sends what the server prints to the home's log, bounded, when `capsa serve start` started
// it. The standard output and the standard error stay the files its parent opened: what the runtime
// itself prints at the end of a process — a panic — reaches them.
func (c *cli) toServeLog(path string) error {
	if path == "" {
		return nil
	}
	l, err := openServeLog(path)
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}
	c.logger = serveLogger(&c.cfg, l)
	return nil
}

// serveLogger is the configuration's logger, writing to w.
func serveLogger(cfg *capsa.Config, w io.Writer) *slog.Logger {
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

// openServeLog opens the log for writing, turning a full file over first.
func openServeLog(path string) (*serveLog, error) {
	if err := turnServeLog(path); err != nil {
		return nil, err
	}
	l := &serveLog{path: path}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

// turnServeLog makes the full file the one before: serve.log becomes serve.log.1, whatever stood there.
func turnServeLog(path string) error {
	info, err := os.Stat(path) // #nosec G703 -- the home's log, made of the home and its own name
	if errors.Is(err, fs.ErrNotExist) || (err == nil && info.Size() < serveLogMax) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the log %s: %w", path, err)
	}
	if err := os.Rename(path, path+serveLogOlder); err != nil { // #nosec G703 -- the same file and its one before
		return fmt.Errorf("the log %s: %w", path, err)
	}
	return nil
}

func (l *serveLog) open() error {
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("the log %s: %w", l.path, err)
	}
	l.f = f
	l.size = 0
	if info, err := f.Stat(); err == nil {
		l.size = info.Size()
	}
	return nil
}

// Write appends to the file, turning it over when the bound is at hand. One write longer than a file is
// cut to its end: what a line says last is what a person looks for.
func (l *serveLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size > 0 && l.size+int64(len(p)) > serveLogMax {
		if err := l.turn(); err != nil {
			return 0, err
		}
	}
	if len(p) > serveLogMax {
		p = p[len(p)-serveLogMax:]
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	if err != nil {
		return n, fmt.Errorf("the log %s: %w", l.path, err)
	}
	return n, nil
}

// Close closes the file; a writer of a test's closes it before its directory goes.
func (l *serveLog) Close() error {
	return l.f.Close() //nolint:wrapcheck // the file's own error, under the path's name
}

// turn closes the file and makes it the one before, whatever stood there.
func (l *serveLog) turn() error {
	_ = l.f.Close()
	if err := os.Rename(l.path, l.path+serveLogOlder); err != nil {
		return fmt.Errorf("the log %s: %w", l.path, err)
	}
	return l.open()
}
