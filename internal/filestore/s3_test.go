package filestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// fakeS3 answers the four calls of the S3 API in the service's own shape over an httptest.Server: the
// bucket in the path, the object under its key, an XML error where the service answers one. The signature
// is checked by the access key's id alone — the secret is never on the wire as itself — and a checksum
// that is not the body's is refused as the service refuses it: 400, BadDigest.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	calls   []string
	auth    []string
	status  int // when not zero, every call answers it
	message string
	srv     *httptest.Server
}

func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()
	f := &fakeS3{objects: map[string][]byte{}, message: "a message only the service knows"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeS3) options() S3Options {
	return S3Options{Bucket: "bucket", Endpoint: f.srv.URL, Region: "us-east-1", AccessKeyID: "the-id", SecretAccessKey: "the-secret"}
}

func (f *fakeS3) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	if f.status != 0 {
		w.WriteHeader(f.status)
		if r.Method != http.MethodHead {
			fmt.Fprintf(w, "<?xml version=\"1.0\"?><Error><Code>AccessDenied</Code><Message>%s</Message></Error>", f.message)
		}
		return
	}
	const prefix = "/bucket/"
	key := strings.TrimPrefix(r.URL.Path, prefix)
	// The key is aa/bb/<sha256> and nothing else: any other is an unknown object.
	parts := strings.SplitN(strings.TrimPrefix(key, "/"), "/", 3)
	if !strings.HasPrefix(r.URL.Path, prefix) || len(parts) != 3 || !hashForm.MatchString(parts[2]) || key != pathOf(parts[2]) {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodHead:
		b, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		b, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, "<?xml version=\"1.0\"?><Error><Code>NoSuchKey</Code><Message>%s</Message></Error>", f.message)
			return
		}
		_, _ = w.Write(b)
	case http.MethodPut:
		b, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256(b)
		if r.Header.Get("x-amz-checksum-sha256") != base64.StdEncoding.EncodeToString(sum[:]) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, "<?xml version=\"1.0\"?><Error><Code>BadDigest</Code><Message>%s</Message></Error>", f.message)
			return
		}
		f.objects[key] = b
		w.WriteHeader(http.StatusOK)
	case http.MethodDelete:
		if _, ok := f.objects[key]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// signed says every call carried the access key's id in its signature.
func (f *fakeS3) signed(t *testing.T, id string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(t, f.calls)
	for _, a := range f.auth {
		assert.Contains(t, a, "Credential="+id+"/", "the access key's id signs the call")
		assert.NotContains(t, a, "the-secret", "the secret never travels as itself")
	}
}

func (f *fakeS3) count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, method+" ") {
			n++
		}
	}
	return n
}

func sumBytes(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// a stream that is no seeker: the store's Put takes an io.Reader.
type plainReader struct{ io.Reader }

func o(v S3Options) *S3Options { return &v }

func openS3(t *testing.T, o *S3Options, bound int64) *S3 {
	t.Helper()
	s, err := NewS3(o, bound)
	require.NoError(t, err)
	return s
}

func TestS3RoundTrip(t *testing.T) {
	f := newFakeS3(t)
	s := openS3(t, o(f.options()), 0)
	ctx := context.Background()
	for _, b := range [][]byte{[]byte("hello, bucket"), {}, bytes.Repeat([]byte("x"), 1<<16)} {
		sum := sumBytes(b)
		require.NoError(t, s.Put(ctx, sum, int64(len(b)), plainReader{bytes.NewReader(b)}))
		size, err := s.Stat(ctx, sum)
		require.NoError(t, err)
		assert.Equal(t, int64(len(b)), size)
		rc, err := s.Open(ctx, sum)
		require.NoError(t, err)
		got, err := io.ReadAll(rc)
		require.NoError(t, rc.Close())
		require.NoError(t, err)
		assert.Equal(t, b, got)
		assert.Equal(t, b, f.objects[sum[:2]+"/"+sum[2:4]+"/"+sum], "the key is aa/bb/<sha256>")
	}
	f.signed(t, "the-id")
	assert.Equal(t, int64(DefaultMax), s.Max())
	assert.Equal(t, "bucket", s.Bucket())
}

func TestS3AKnownHashWritesNothing(t *testing.T) {
	f := newFakeS3(t)
	s := openS3(t, o(f.options()), 0)
	b := []byte("once")
	sum := sumBytes(b)
	require.NoError(t, s.Put(context.Background(), sum, int64(len(b)), bytes.NewReader(b)))
	puts := f.count(http.MethodPut)
	// The second stream is refused by its own Read: a known hash reads none of it.
	err := s.Put(context.Background(), sum, int64(len(b)), plainReader{failingReader{}})
	require.NoError(t, err)
	assert.Equal(t, puts, f.count(http.MethodPut), "no second PUT")
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("read a stream that should not be read")
}

func TestS3PutRefusesWhatIsNotItsHash(t *testing.T) {
	b := []byte("four")
	sum := sumBytes(b)
	other := sumBytes([]byte("another"))
	cases := []struct {
		name  string
		sum   string
		size  int64
		give  io.Reader
		want  error
		sized bool
	}{
		{"a hash of another name", other, 4, bytes.NewReader(b), store.ErrBlobHash, false},
		{"a stream that ends before its size", sum, 5, bytes.NewReader(b), store.ErrBlobHash, false},
		{"a stream that gives more than it declared", sum, 3, bytes.NewReader(b), store.ErrBlobHash, false},
		{"a hash of another form", "ABC", 4, bytes.NewReader(b), store.ErrBlobInvalid, false},
		{"a negative size", sum, -1, bytes.NewReader(b), store.ErrBlobInvalid, false},
		{"a declared size over the bound", sum, 11, failingReader{}, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeS3(t)
			s := openS3(t, o(f.options()), 10)
			err := s.Put(context.Background(), c.sum, c.size, plainReader{c.give})
			require.Error(t, err)
			if c.sized {
				var too *store.BlobTooLargeError
				require.ErrorAs(t, err, &too)
				assert.Equal(t, int64(10), too.Max)
			} else {
				require.ErrorIs(t, err, c.want)
			}
			assert.Empty(t, f.objects, "nothing is stored")
			assert.Equal(t, 0, f.count(http.MethodPut), "nothing is sent")
		})
	}
}

func TestS3PutSpoolsAStreamThatCannotSeek(t *testing.T) {
	f := newFakeS3(t)
	s := openS3(t, o(f.options()), 0)
	b := []byte("spooled, then sent")
	sum := sumBytes(b)
	require.NoError(t, s.Put(context.Background(), sum, int64(len(b)), plainReader{io.LimitReader(bytes.NewReader(append(b, '!')), int64(len(b)))}))
	assert.Equal(t, b, f.objects[sum[:2]+"/"+sum[2:4]+"/"+sum])
}

func TestS3PutIsSentUnderItsChecksum(t *testing.T) {
	f := newFakeS3(t)
	var got string
	mux := http.NewServeMux()
	mux.HandleFunc("HEAD /bucket/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	mux.HandleFunc("PUT /bucket/", func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("x-amz-checksum-sha256")
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	o := f.options()
	o.Endpoint = srv.URL
	s := openS3(t, &o, 0)
	b := []byte("checked")
	sum := sumBytes(b)
	require.NoError(t, s.Put(context.Background(), sum, int64(len(b)), bytes.NewReader(b)))
	digest, err := hex.DecodeString(sum)
	require.NoError(t, err)
	assert.Equal(t, base64.StdEncoding.EncodeToString(digest), got, "the hash is sent as the service reads it: base64")
}

func TestS3Delete(t *testing.T) {
	f := newFakeS3(t)
	s := openS3(t, o(f.options()), 0)
	ctx := context.Background()
	b := []byte("gone")
	sum := sumBytes(b)
	require.NoError(t, s.Put(ctx, sum, int64(len(b)), bytes.NewReader(b)))
	require.NoError(t, s.Delete(ctx, sum))
	_, err := s.Stat(ctx, sum)
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = s.Open(ctx, sum)
	assert.ErrorIs(t, err, store.ErrNotFound)
	assert.ErrorIs(t, s.Delete(ctx, sum), store.ErrNotFound, "an unknown blob is not found, as in the local store")
	assert.ErrorIs(t, s.Delete(ctx, "short"), store.ErrBlobInvalid)
}

func TestS3OpenIsWhole(t *testing.T) {
	f := newFakeS3(t)
	var ranged string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /bucket/", func(w http.ResponseWriter, r *http.Request) {
		ranged = r.Header.Get("Range")
		_, _ = w.Write([]byte("whole"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	o := f.options()
	o.Endpoint = srv.URL
	s := openS3(t, &o, 0)
	sum := sumBytes([]byte("whole"))
	rc, err := s.Open(context.Background(), sum)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Empty(t, ranged, "the read door asks a blob whole; no ranged read is made")
}

func TestNewS3RefusesByName(t *testing.T) {
	f := newFakeS3(t)
	cases := []struct {
		name string
		fix  func(o *S3Options)
		want []string
	}{
		{"no bucket", func(o *S3Options) { o.Bucket = "" }, []string{"CAPSA_S3_BUCKET"}},
		{"no region", func(o *S3Options) { o.Region = "" }, []string{"CAPSA_S3_REGION"}},
		{"the id alone", func(o *S3Options) { o.SecretAccessKey = "" }, []string{"CAPSA_S3_ACCESS_KEY_ID", "CAPSA_S3_SECRET_ACCESS_KEY"}},
		{"the secret alone", func(o *S3Options) { o.AccessKeyID = "" }, []string{"CAPSA_S3_ACCESS_KEY_ID", "CAPSA_S3_SECRET_ACCESS_KEY"}},
		{"an endpoint of another scheme", func(o *S3Options) { o.Endpoint = "ftp://example.com" }, []string{"CAPSA_S3_ENDPOINT"}},
		{"an endpoint with no host", func(o *S3Options) { o.Endpoint = "https://" }, []string{"CAPSA_S3_ENDPOINT"}},
		{"an endpoint carrying a user", func(o *S3Options) {
			o.Endpoint = (&url.URL{Scheme: "https", Host: "example.com", User: url.UserPassword("a", "b")}).String()
		}, []string{"CAPSA_S3_ENDPOINT"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := f.options()
			c.fix(&o)
			s, err := NewS3(&o, 0)
			require.Nil(t, s)
			require.Error(t, err)
			for _, w := range c.want {
				assert.Contains(t, err.Error(), w)
			}
			assert.NotContains(t, err.Error(), "example.com", "a value never reaches an error")
			assert.NotContains(t, err.Error(), ":b@", "a password never reaches an error")
		})
	}
	s := openS3(t, o(f.options()), 7<<20)
	assert.Equal(t, int64(7<<20), s.Max())
	_, err := NewS3(&S3Options{}, 0)
	assert.ErrorIs(t, err, ErrNoBucket)
}

func TestS3MapsTheServiceAnswer(t *testing.T) {
	f := newFakeS3(t)
	s := openS3(t, o(f.options()), 0)
	ctx := context.Background()
	sum := sumBytes([]byte("none"))
	_, err := s.Stat(ctx, sum)
	require.ErrorIs(t, err, store.ErrNotFound, "an unknown object is the store's not found")
	rc, err := s.Open(ctx, sum)
	require.ErrorIs(t, err, store.ErrNotFound)
	assert.Nil(t, rc)

	f.mu.Lock()
	f.status = http.StatusForbidden
	f.mu.Unlock()
	var call *CallError
	err = s.Put(ctx, sum, 4, bytes.NewReader([]byte("four")))
	require.ErrorAs(t, err, &call)
	assert.Equal(t, "head", call.Op, "a put asks the bucket first, and the refusal is met there")
	assert.Equal(t, http.StatusForbidden, call.Status)
	_, statErr := s.Stat(ctx, sum)
	_, openErr := s.Open(ctx, sum)
	for _, err := range []error{statErr, openErr, s.Delete(ctx, sum)} {
		require.Error(t, err)
		var c *CallError
		require.ErrorAs(t, err, &c)
	}
	assert.NotContains(t, err.Error(), f.message, "the service's message never leaves the package")
	assert.NotContains(t, err.Error(), "the-secret")
	assert.NotContains(t, err.Error(), f.srv.URL)

	down := openS3(t, &S3Options{Bucket: "b", Region: "r", AccessKeyID: "i", SecretAccessKey: "s", Endpoint: "http://127.0.0.1:1"}, 0)
	_, err = down.Stat(ctx, sum)
	require.ErrorAs(t, err, &call)
	assert.Equal(t, 0, call.Status, "a call that did not reach the service")
	assert.Equal(t, "filestore: s3: head: the call did not reach the service", call.Error())
}

func TestS3ACallThatEnded(t *testing.T) {
	f := newFakeS3(t)
	s := openS3(t, o(f.options()), 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := s.Put(ctx, sumBytes([]byte("four")), 4, bytes.NewReader([]byte("four")))
	assert.ErrorIs(t, err, context.Canceled)
}
