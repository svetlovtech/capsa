package capsa

import (
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/filestore"
)

// The choice of the file store is the settings': a bucket or a directory, one an installation; the bucket asks
// for its region and both credentials. Every refusal names the settings and no value.
func TestConfigS3IsAStoreByItsSettings(t *testing.T) {
	whole := map[string]string{"CAPSA_S3_BUCKET": "the-bucket", "CAPSA_S3_REGION": "the-region", "CAPSA_S3_ACCESS_KEY_ID": "the-id", "CAPSA_S3_SECRET_ACCESS_KEY": "a-value-no-error-may-quote"}
	cases := []struct {
		name   string
		env    map[string]string
		want   []string
		bucket string
		dir    string
		store  bool
	}{
		{"neither named is no store", map[string]string{}, nil, "", "", false},
		{"the bucket serves", whole, nil, "the-bucket", "", true},
		{"the directory serves", map[string]string{"CAPSA_FILES_DIR": "<tmp>"}, nil, "", "<tmp>", true},
		{"both named is refused, neither taken", func() map[string]string {
			m := map[string]string{"CAPSA_FILES_DIR": "<tmp>/files"}
			maps.Copy(m, whole)
			return m
		}(), []string{"CAPSA_S3_BUCKET", "CAPSA_FILES_DIR", "one"}, "", "", false},
		{"a bucket without a region", map[string]string{"CAPSA_S3_BUCKET": "the-bucket", "CAPSA_S3_ACCESS_KEY_ID": "the-id", "CAPSA_S3_SECRET_ACCESS_KEY": "a-value-no-error-may-quote"}, []string{"CAPSA_S3_REGION"}, "", "", false},
		{"a bucket without credentials", map[string]string{"CAPSA_S3_BUCKET": "the-bucket", "CAPSA_S3_REGION": "the-region"}, []string{"CAPSA_S3_ACCESS_KEY_ID", "CAPSA_S3_SECRET_ACCESS_KEY"}, "", "", false},
		{"the id alone", map[string]string{"CAPSA_S3_BUCKET": "the-bucket", "CAPSA_S3_REGION": "the-region", "CAPSA_S3_ACCESS_KEY_ID": "the-id"}, []string{"CAPSA_S3_ACCESS_KEY_ID", "CAPSA_S3_SECRET_ACCESS_KEY"}, "", "", false},
		{"an endpoint of another scheme", func() map[string]string {
			m := map[string]string{"CAPSA_S3_ENDPOINT": "ftp://example.com"}
			maps.Copy(m, whole)
			return m
		}(), []string{"CAPSA_S3_ENDPOINT"}, "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa")
			tmp := t.TempDir()
			for k, v := range c.env {
				t.Setenv(k, strings.ReplaceAll(v, "<tmp>", tmp))
			}
			dir := strings.ReplaceAll(c.dir, "<tmp>", tmp)
			cfg, _, err := LoadConfigFrom("")
			if len(c.want) > 0 {
				require.Error(t, err)
				for _, w := range c.want {
					assert.Contains(t, err.Error(), w)
				}
				assert.NotContains(t, err.Error(), "a-value-no-error-may-quote")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.bucket, cfg.S3Bucket)
			assert.Equal(t, dir, cfg.FilesDir)
			fs, err := filestore.Open(cfg.fileStoreOptions())
			require.NoError(t, err)
			if !c.store {
				assert.Nil(t, fs)
				return
			}
			require.NotNil(t, fs)
			_, isS3 := fs.(*filestore.S3)
			assert.Equal(t, c.bucket != "", isS3, "the bucket is the S3 store, the directory the local one")
			// The local store's root is closed before the test's directory goes: on Windows an open root keeps it.
			if l, ok := fs.(*filestore.Local); ok {
				t.Cleanup(func() { _ = l.Close() })
			}
		})
	}
	// The refusals of the store's own check are the same the configuration meets.
	require.ErrorIs(t, filestore.Check(&filestore.Options{Bucket: "b", Dir: "d"}), filestore.ErrTwoStores)
	assert.NotErrorIs(t, filestore.ErrTwoStores, filestore.ErrNoStore, "two stores named is not no store")
	_, err := filestore.Open(&filestore.Options{})
	require.NoError(t, err)
}
