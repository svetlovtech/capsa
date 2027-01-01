// Package filestoretest is the test double of a bucket for a test outside the file store's package: the
// calls of the s3 API the store makes, in the service's own shape, over an httptest.Server of the test's own —
// the loopback alone, no credential and no bucket of a cloud.
package filestoretest

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/svetlovtech/capsa/internal/filestore"
)

// S3 is the fake of one bucket: what was put is held under its key, and every call is counted.
type s3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	times   map[string]time.Time
	calls   int
	copies  int
	srv     *httptest.Server
}

// NewS3 starts the fake; its end is the test's.
func NewS3(tb testing.TB) *s3 {
	tb.Helper()
	f := &s3{objects: map[string][]byte{}, times: map[string]time.Time{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	tb.Cleanup(f.srv.Close)
	return f
}

// Store opens the fake as the s3 store — the one a service takes by SetFileStore.
func (f *s3) Store(tb testing.TB) filestore.Store {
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
func (f *s3) Object(sum string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[keyOf(sum)]
	return b, ok
}

// Objects is the count of the bucket's objects.
func (f *s3) Objects() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.objects)
}

// Calls is how many calls the bucket had.
func (f *s3) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// Copies is how many times an object was copied onto itself — a Put of a hash the bucket holds, which moves
// the object's time and no byte.
func (f *s3) Copies() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.copies
}

// Age moves an object's time to at, as a day of the service's past would: the store takes no blob put a moment
// ago, and a test's was put one.
func (f *s3) Age(sum string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.objects[keyOf(sum)]; ok {
		f.times[keyOf(sum)] = at
	}
}

// serve answers HEAD, GET, PUT and DELETE of an object under its key — any other key is unknown —, the listing
// of the bucket, a copy (a PUT carrying a copy source), and refuses a checksum that is not the body's as the
// service does: 400, BadDigest.
func (f *s3) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if r.Method == http.MethodGet && strings.Trim(r.URL.Path, "/") == bucket {
		f.list(w)
		return
	}
	const prefix = "/" + bucket + "/"
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, prefix), "/", 3)
	if !strings.HasPrefix(r.URL.Path, prefix) || len(parts) != 3 || len(parts[2]) != 64 || strings.Trim(parts[2], "0123456789abcdef") != "" {
		http.NotFound(w, r)
		return
	}
	key := parts[0] + "/" + parts[1] + "/" + parts[2]
	b, held := f.objects[key]
	if r.Method == http.MethodPut && r.Header.Get("x-amz-copy-source") != "" {
		if source, err := url.PathUnescape(strings.TrimPrefix(r.Header.Get("x-amz-copy-source"), prefix)); err != nil || source != key || !held {
			http.NotFound(w, r)
			return
		}
		f.copies++
		f.times[key] = time.Now()
		w.WriteHeader(http.StatusOK)
		return
	}
	switch r.Method {
	case http.MethodHead:
		if !held {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Header().Set("Last-Modified", f.times[key].UTC().Format(http.TimeFormat))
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
		f.times[key] = time.Now()
	case http.MethodDelete:
		if !held {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.objects, key)
		delete(f.times, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// list answers the bucket's objects in the service's own document, one page: the caller holds the lock.
func (f *s3) list(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/xml")
	_, _ = fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
	for _, key := range slices.Sorted(maps.Keys(f.objects)) {
		_, _ = fmt.Fprintf(w, "<Contents><Key>%s</Key><LastModified>%s</LastModified><Size>%d</Size></Contents>",
			key, f.times[key].UTC().Format("2006-01-02T15:04:05.000Z"), len(f.objects[key]))
	}
	_, _ = fmt.Fprint(w, "<IsTruncated>false</IsTruncated></ListBucketResult>")
}
