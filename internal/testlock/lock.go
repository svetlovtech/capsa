// Package testlock makes a server shared by test binaries one test's alone. `go test` runs the packages in
// parallel, each binary a process: Hold locks a file that stands for the server, and holds it to the test's end.
package testlock

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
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
	path, err := path(url)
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

// Path is the lock file of the server at url, in the user's cache directory. The name is the digest of the
// address, never the address: an adopted server's address may carry a password, and a file's name is read by
// a listing. The lock needs only a stable, distinct name for one server.
func path(url string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = "."
	}
	sum := sha256.Sum256([]byte(url))
	name := hex.EncodeToString(sum[:16])
	if err := os.MkdirAll(filepath.Join(dir, "capsa"), 0o750); err != nil {
		return "", fmt.Errorf("the cache directory: %w", err)
	}
	return filepath.Join(dir, "capsa", "server-"+name+".lock"), nil
}
