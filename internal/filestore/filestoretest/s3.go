// Package filestoretest is the test double of a bucket for a test outside the file store's package: the
// four calls of the S3 API in the service's own shape, over an httptest.Server of the test's own — the
// loopback alone, no credential and no bucket of a cloud.
package filestoretest

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/svetlovtech/capsa/internal/filestore"
)

// S3 is the fake of one bucket: what was put is held under its key, and every call is counted.
type S3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	calls   int
	srv     *httptest.Server
}

// NewS3 starts the fake; its end is the test's.
func NewS3(tb testing.TB) *S3 {
	tb.Helper()
	f := &S3{objects: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	tb.Cleanup(f.srv.Close)
	return f
}

// Store opens the fake as the S3 store — the one a service takes by SetFileStore.
func (f *S3) Store(tb testing.TB) filestore.Store {
	tb.Helper()
	s, err := filestore.NewS3(&filestore.S3Options{Bucket: bucket, Endpoint: f.srv.URL, Region: "us-east-1",
		AccessKeyID: "the-id", SecretAccessKey: "the-secret"}, 0)
	if err != nil {
		tb.Fatalf("filestoretest: open the S3 store: %v", err)
	}
	return s
}

const bucket = "bucket"

// keyOf is a well-formed hash's place in the bucket.
func keyOf(sum string) string { return sum[:2] + "/" + sum[2:4] + "/" + sum }

// Object is what the bucket holds under a hash, and whether it holds it.
func (f *S3) Object(sum string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[keyOf(sum)]
	return b, ok
}

// Objects is the count of the bucket's objects.
func (f *S3) Objects() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.objects)
}

// Calls is how many calls the bucket had.
func (f *S3) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// serve answers HEAD, GET, PUT and DELETE of an object under its key — any other key is unknown — and
// refuses a checksum that is not the body's as the service does: 400, BadDigest.
func (f *S3) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	const prefix = "/" + bucket + "/"
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, prefix), "/", 3)
	if !strings.HasPrefix(r.URL.Path, prefix) || len(parts) != 3 || len(parts[2]) != 64 || strings.Trim(parts[2], "0123456789abcdef") != "" {
		http.NotFound(w, r)
		return
	}
	key := parts[0] + "/" + parts[1] + "/" + parts[2]
	b, held := f.objects[key]
	switch r.Method {
	case http.MethodHead:
		if !held {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	case http.MethodGet:
		if !held {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprint(w, `<?xml version="1.0"?><Error><Code>NoSuchKey</Code><Message>unknown</Message></Error>`)
			return
		}
		_, _ = w.Write(b)
	case http.MethodPut:
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256(body)
		if r.Header.Get("x-amz-checksum-sha256") != base64.StdEncoding.EncodeToString(sum[:]) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `<?xml version="1.0"?><Error><Code>BadDigest</Code><Message>not the body's</Message></Error>`)
			return
		}
		f.objects[key] = body
	case http.MethodDelete:
		if !held {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
