// Package testlock makes a server shared by test binaries one test's alone.
//
// A test harness that empties a server's graph before every test
// (internal/testdb with HELIX_URL; internal/helixdb's live tests) must be
// the only one on that server while a test runs — and `go test` runs the
// packages in parallel, each binary a process. Hold takes a lock on a file
// that stands for the server, and holds it to the test's end: binaries
// wait, and interleave test by test.
package testlock

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// held is the servers this test binary holds a test's lock on.
var held = struct {
	sync.Mutex
	byURL map[string]bool
}{byURL: map[string]bool{}}

// Hold makes the server at url the test's alone among test binaries: from
// here to the test's end no other binary's Hold on the same server returns.
// The lock is this test's once — a test that asks again shares it, and it
// is never a wait on itself. A server the binary started itself is
// contended by nobody: the lock costs nothing there.
func Hold(tb testing.TB, url string) {
	tb.Helper()
	held.Lock()
	_, already := held.byURL[url]
	held.Unlock()
	if already {
		return
	}
	path, err := Path(url)
	if err != nil {
		tb.Fatalf("the server's lock file: %v", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		tb.Fatalf("the server's lock file: %v", err)
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		tb.Fatalf("the server's lock: %v", err)
	}
	held.Lock()
	held.byURL[url] = true
	held.Unlock()
	tb.Cleanup(func() {
		_ = unlockFile(f)
		_ = f.Close()
		held.Lock()
		delete(held.byURL, url)
		held.Unlock()
	})
}

// Path is the lock file of the server at url, in the user's cache directory
// beside the copied server binary.
func Path(url string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = "."
	}
	name := strings.NewReplacer("://", "-", ":", "-", "/", "_", "?", "_", "&", "_", "#", "_").Replace(url)
	if err := os.MkdirAll(filepath.Join(dir, "capsa"), 0o750); err != nil {
		return "", fmt.Errorf("the cache directory: %w", err)
	}
	return filepath.Join(dir, "capsa", "server-"+name+".lock"), nil
}
