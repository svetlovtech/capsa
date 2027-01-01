package filestore

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/svetlovtech/capsa/internal/store"
)

// S3 is the Store of one bucket, content-addressed as Local is: an object under the key aa/bb/<sha256> — the
// same two hex directories, so one hash is one key everywhere. A store's protection is the bucket's policy
// (docs/hardening.md); the hash in a key proves the bytes, never who may read them.
type S3 struct {
	client *s3.Client
	bucket string
	max    int64
}

// ErrNoBucket marks a store asked without a bucket: CAPSA_S3_BUCKET names none.
var errNoBucket = errors.New("capsa: no bucket is named: CAPSA_S3_BUCKET")

// S3Options is what a bucket's store is opened with: the four settings as the configuration read them.
type S3Options struct {
	// Bucket is CAPSA_S3_BUCKET: the one bucket an installation writes to.
	Bucket string
	// Endpoint is CAPSA_S3_ENDPOINT: unset, the service's own; set, a stand-in or another host of the S3 API,
	// addressed with the bucket in the path.
	Endpoint string
	// Region is CAPSA_S3_REGION: the one the signature names.
	Region string
	// AccessKeyID and SecretAccessKey are CAPSA_S3_ACCESS_KEY_ID and CAPSA_S3_SECRET_ACCESS_KEY: the two
	// together or neither, and never in a listing, a log line, an error or an answer.
	AccessKeyID     string
	SecretAccessKey string
}

// NewS3 opens a bucket as a store, with the bound of a write in bytes (zero or below: defaultMax). Nothing is
// asked of the service here: the first call is the first request. A bucket, a region and both credentials are
// required by name; an endpoint is an http or https address with a host (validate).
func NewS3(o *S3Options, bound int64) (*S3, error) {
	if o.Bucket == "" {
		return nil, errNoBucket
	}
	if err := o.validate(); err != nil {
		return nil, err
	}
	if bound <= 0 {
		bound = defaultMax
	}
	opts := s3.Options{
		Region:      o.Region,
		Credentials: &staticCredentials{aws.Credentials{AccessKeyID: o.AccessKeyID, SecretAccessKey: o.SecretAccessKey, Source: "capsa: CAPSA_S3_ACCESS_KEY_ID"}},
		// A named endpoint is a stand-in or another host: the bucket goes in the path, as no virtual host
		// of theirs answers. Unset, the service's own way stands.
		UsePathStyle: o.Endpoint != "",
	}
	if o.Endpoint != "" {
		opts.BaseEndpoint = aws.String(o.Endpoint)
	}
	return &S3{client: s3.New(opts), bucket: o.Bucket, max: bound}, nil
}

// check is the rule of a bucket's settings: a region, both credentials — a bucket is never written
// anonymously, as a hub's server is never reached without its token —, and an endpoint that is an http or
// https address with a host and no user info: the credentials are the two settings, never the address.
// Every refusal names a setting and no value.
func (o *S3Options) validate() error {
	if o.Region == "" {
		return errors.New("capsa: a bucket is named and no region: CAPSA_S3_REGION is required beside CAPSA_S3_BUCKET")
	}
	if o.AccessKeyID == "" || o.SecretAccessKey == "" {
		return errors.New("capsa: CAPSA_S3_ACCESS_KEY_ID and CAPSA_S3_SECRET_ACCESS_KEY are required beside CAPSA_S3_BUCKET, together")
	}
	if o.Endpoint != "" {
		u, err := url.Parse(o.Endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("capsa: CAPSA_S3_ENDPOINT must be an http or https address with a host")
		}
		if u.User != nil {
			return errors.New("capsa: CAPSA_S3_ENDPOINT carries no user info — the credentials are CAPSA_S3_ACCESS_KEY_ID and CAPSA_S3_SECRET_ACCESS_KEY")
		}
	}
	return nil
}

// staticCredentials answers the two settings and nothing else: the store asks no chain of the SDK's — no
// profile, no role, no metadata service — so `capsa config check` names every source of a credential.
type staticCredentials struct{ c aws.Credentials }

func (s *staticCredentials) Retrieve(context.Context) (aws.Credentials, error) { return s.c, nil }

// Bucket is the bucket the store keeps, as it was named.
func (s *S3) Bucket() string { return s.bucket }

// Max is the bound of a write in bytes.
func (s *S3) Max() int64 { return s.max }

// keyOf is a well-formed hash's place in the bucket.
func keyOf(sum string) string { return pathOf(sum) }

// CallError says which call the service refused and by what status, and nothing else: the service's message
// never leaves the package. A status of zero is a call that did not reach the service.
type callError struct {
	Op     string
	Status int
}

func (e *callError) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("filestore: s3: %s: the call did not reach the service", e.Op)
	}
	return fmt.Sprintf("filestore: s3: %s: the service answered %d", e.Op, e.Status)
}

// callErr maps an SDK error to the package's own: an unknown object is store.ErrNotFound, a context that
// ended is itself, and the rest is a callError — the SDK's text dropped, with it whatever the service said.
func callErr(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("filestore: s3: %s: %w", op, err)
	}
	var re *awshttp.ResponseError
	if !errors.As(err, &re) {
		var sre *smithyhttp.ResponseError
		if !errors.As(err, &sre) {
			return &callError{Op: op}
		}
		re = &awshttp.ResponseError{ResponseError: sre}
	}
	if re.HTTPStatusCode() == http.StatusNotFound {
		return store.ErrNotFound
	}
	return &callError{Op: op, Status: re.HTTPStatusCode()}
}

// Put is Store.Put. The declared size is asked against the bound before a byte is read, and the stream is
// counted and hashed as it flows: one that ends before its size, gives more than it, or hashes to another
// name is refused whole — nothing is sent. The bytes reach the service only once they are their hash, and
// under that hash as their checksum too, so the service refuses what is not. A hash the bucket holds writes
// nothing and reads none of the stream; its time moves, so a blob a write may still be standing for is never
// taken for old.
func (s *S3) Put(ctx context.Context, sum string, size int64, r io.Reader) error {
	if !hashForm.MatchString(sum) || size < 0 {
		return store.ErrBlobInvalid
	}
	if size > s.max {
		return &store.BlobTooLargeError{Size: size, Max: s.max}
	}
	switch _, err := s.Stat(ctx, sum); {
	case err == nil:
		return s.touch(ctx, sum)
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	body, done, err := verified(sum, size, r)
	if err != nil {
		return err
	}
	defer done()
	digest, err := hex.DecodeString(sum)
	if err != nil {
		return store.ErrBlobInvalid
	}
	checksum := base64.StdEncoding.EncodeToString(digest)
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(keyOf(sum)), Body: body,
		ContentLength: aws.Int64(size), ChecksumSHA256: aws.String(checksum),
	})
	return callErr("put", err)
}

// touch moves a blob's time as a Put of a hash the bucket holds does: the object is copied onto itself — the
// one write that moves its time without the bytes again.
func (s *S3) touch(ctx context.Context, sum string) error {
	key := keyOf(sum)
	_, err := s.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(key), CopySource: aws.String("/" + s.bucket + "/" + key),
	})
	return callErr("copy", err)
}

// verified reads the stream once and answers a reader at its first byte once the bytes are their hash — the
// stream itself where it can seek, a private file otherwise (removed by done). The check is the local
// store's: exactly the declared count, no byte more, and the SHA-256 of it all is the name.
func verified(sum string, size int64, r io.Reader) (io.ReadSeeker, func(), error) {
	done := func() {}
	if rs, ok := r.(io.ReadSeeker); ok {
		if err := verify(rs, nil, sum, size); err != nil {
			return nil, done, err
		}
		if _, err := rs.Seek(-size, io.SeekCurrent); err != nil {
			return nil, done, fmt.Errorf("filestore: s3: rewind the stream: %w", err)
		}
		return rs, done, nil
	}
	f, err := os.CreateTemp("", "capsa-s3-")
	if err != nil {
		return nil, done, fmt.Errorf("filestore: s3: make the temporary file: %w", err)
	}
	done = func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}
	if err := verify(r, f, sum, size); err != nil {
		done()
		return nil, done, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		done()
		return nil, done, fmt.Errorf("filestore: s3: rewind the temporary file: %w", err)
	}
	return f, done, nil
}

// verify reads exactly size bytes of r — into w when one is given, and into the hash always — and checks
// them against the hash: exactly the declared count, no byte more, and the SHA-256 of it all is the name.
func verify(r io.Reader, w io.Writer, sum string, size int64) error {
	h := sha256.New()
	var dst io.Writer = h
	if w != nil {
		dst = io.MultiWriter(w, h)
	}
	n, err := io.CopyN(dst, r, size)
	if err != nil {
		return fmt.Errorf("%w: the stream gave %d bytes and declared %d", store.ErrBlobHash, n, size)
	}
	var one [1]byte
	if n, _ := io.ReadFull(r, one[:]); n > 0 {
		return fmt.Errorf("%w: the stream gave more than the %d bytes it declared", store.ErrBlobHash, size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%w: the bytes hash to %s", store.ErrBlobHash, got)
	}
	return nil
}

// Stat is Store.Stat: the size the service knows, from a HEAD.
func (s *S3) Stat(ctx context.Context, sum string) (int64, error) {
	if !hashForm.MatchString(sum) {
		return 0, store.ErrBlobInvalid
	}
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(keyOf(sum))})
	if err != nil {
		return 0, callErr("head", err)
	}
	if out.ContentLength == nil {
		return 0, &callError{Op: "head"}
	}
	return *out.ContentLength, nil
}

// ModTime is Store.ModTime: the time the service keeps of the object, from a HEAD.
func (s *S3) ModTime(ctx context.Context, sum string) (time.Time, error) {
	if !hashForm.MatchString(sum) {
		return time.Time{}, store.ErrBlobInvalid
	}
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(keyOf(sum))})
	if err != nil {
		return time.Time{}, callErr("head", err)
	}
	if out.LastModified == nil {
		return time.Time{}, &callError{Op: "head"}
	}
	return *out.LastModified, nil
}

// listPage is how many objects one page of a listing asks the service for.
const listPage = 1000

// List is Store.List: the bucket's objects page by page, in the order the service lists them. An object of a
// key that is not a blob's own is left out.
func (s *S3) List(ctx context.Context, visit func(Blob) error) error {
	pages := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket), MaxKeys: aws.Int32(listPage)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return callErr("list", err)
		}
		for _, o := range page.Contents {
			if o.Key == nil {
				continue
			}
			parts := strings.SplitN(*o.Key, "/", 3)
			if len(parts) != 3 || !hashForm.MatchString(parts[2]) || keyOf(parts[2]) != *o.Key {
				continue
			}
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("filestore: s3: list: %w", err)
			}
			b := Blob{SHA256: parts[2]}
			if o.Size != nil {
				b.Size = *o.Size
			}
			if o.LastModified != nil {
				b.ModTime = *o.LastModified
			}
			if err := visit(b); err != nil {
				return err
			}
		}
	}
	return nil
}

// Open is Store.Open: the whole object, as it was stored — the read door streams a blob whole and asks no
// part, so no ranged read is made; the caller closes the stream.
func (s *S3) Open(ctx context.Context, sum string) (io.ReadCloser, error) {
	if !hashForm.MatchString(sum) {
		return nil, store.ErrBlobInvalid
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(keyOf(sum))})
	if err != nil {
		return nil, callErr("get", err)
	}
	return out.Body, nil
}

// Delete is Store.Delete: the object goes. An unknown object is store.ErrNotFound, as in the local store —
// the service answers a delete of what it does not hold with success, so the object is asked first.
func (s *S3) Delete(ctx context.Context, sum string) error {
	if !hashForm.MatchString(sum) {
		return store.ErrBlobInvalid
	}
	if _, err := s.Stat(ctx, sum); err != nil {
		return err
	}
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(keyOf(sum))})
	return callErr("delete", err)
}
