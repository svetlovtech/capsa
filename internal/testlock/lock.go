// Package testlock makes a server shared by test binaries one test's alone. `go test` runs the packages in
// parallel, each binary a process: Hold locks a file that stands for the server, and holds it to the test's end.
package testlock

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var held = struct {
	sync.Mutex
	byURL map[string]bool
}{byURL: map[string]bool{}}

// Hold makes the server at url the test's alone among test binaries until the test's end. The lock is
// taken once a test: a test that asks again shares it, and never waits on itself.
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

// Path is the lock file of the server at url, in the user's cache directory.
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
