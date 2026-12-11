package capsa

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The values of the three files of the order, each named for the file that holds it.
const (
	homeURL, hereURL, namedURL = "postgres://home-file@db:5432/capsa", "postgres://here-file@db:5432/capsa", "postgres://named-file@db:5432/capsa"
	exportedURL                = "postgres://exported@db:5432/capsa"
	homePrefix                 = "the-prefix-of-the-home-file"
)

// osHome puts the OS's own lookup of the home back and points it at a directory of the test's, on every
// OS: HOME where os.UserHomeDir reads it on Unix and macOS, USERPROFILE where it reads it on Windows.
// The default home is that directory's, never the host's. It answers the home's directory.
func osHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(k, home)
	}
	previous := SetHomeLookup(os.UserHomeDir)
	t.Cleanup(func() { SetHomeLookup(previous) })
	return home
}

// writeEnvFile writes an env file, the directories above it made.
func writeEnvFile(t *testing.T, path, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
}

// TestEnvFileOrder pins the order of the env files (readEnvFile). Each case is one load: the files that
// stand, the variables that are exported, and what was read. A home made elsewhere stands in every case,
// and no load looks at it.
func TestEnvFileOrder(t *testing.T) {
	cases := []struct {
		name       string
		home, here bool   // the files that stand
		named      string // ENV_FILE, when a file is named
		env        map[string]string
		wantURL    string
		wantLevel  string
		wantPrefix string
		wantRule   EnvRule
	}{
		{name: "a home's file and an exported variable: the variable wins", home: true,
			env:     map[string]string{envDatabaseURL: exportedURL, envLogLevel: "debug"},
			wantURL: exportedURL, wantLevel: "debug", wantPrefix: homePrefix, wantRule: EnvHome},
		{name: "a home's file alone is read", home: true,
			wantURL: homeURL, wantLevel: "warn", wantPrefix: homePrefix, wantRule: EnvHome},
		{name: "an exported empty variable wins over the home's file", home: true,
			env:     map[string]string{envDatabaseURL: exportedURL, "CAPSA_EMBEDDINGS_DOC_PREFIX": ""},
			wantURL: exportedURL, wantLevel: "warn", wantPrefix: "", wantRule: EnvHome},
		{name: ".env of the working directory beside a home's file: .env wins", home: true, here: true,
			wantURL: hereURL, wantLevel: "error", wantRule: EnvHere},
		{name: ".env of the working directory wins over an exported variable", here: true,
			env:     map[string]string{envDatabaseURL: exportedURL, envLogLevel: "debug"},
			wantURL: hereURL, wantLevel: "error", wantRule: EnvHere},
		{name: "ENV_FILE naming a file: it wins over both and over the environment", home: true, here: true,
			named: "named", env: map[string]string{envDatabaseURL: exportedURL, envLogLevel: "info"},
			wantURL: namedURL, wantLevel: "debug", wantRule: EnvNamed},
		{name: "no file anywhere: the environment alone",
			env:     map[string]string{envDatabaseURL: exportedURL, envLogLevel: "debug"},
			wantURL: exportedURL, wantLevel: "debug", wantRule: EnvNone},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			defer clearEnv(t) // what a file put into the environment does not outlive the case
			home := osHome(t)
			homeFile := filepath.Join(home, homeDirName, envFileName)
			work := filepath.Join(t.TempDir(), "work")
			require.NoError(t, os.MkdirAll(work, 0o700))
			t.Chdir(work)
			if tt.home {
				writeEnvFile(t, homeFile, "CAPSA_DATABASE_URL="+homeURL+"\nCAPSA_LOG_LEVEL=warn\nCAPSA_EMBEDDINGS_DOC_PREFIX="+homePrefix+"\n")
			}
			if tt.here {
				writeEnvFile(t, filepath.Join(work, envFileName), "CAPSA_DATABASE_URL="+hereURL+"\nCAPSA_LOG_LEVEL=error\n")
			}
			if tt.named != "" {
				tt.named = filepath.Join(t.TempDir(), tt.named+".env")
				writeEnvFile(t, tt.named, "CAPSA_DATABASE_URL="+namedURL+"\nCAPSA_LOG_LEVEL=debug\n")
				t.Setenv("ENV_FILE", tt.named)
			}
			writeEnvFile(t, filepath.Join(t.TempDir(), "elsewhere", envFileName), "CAPSA_DATABASE_URL=postgres://elsewhere@db:5432/capsa\n")
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			cfg, read, err := LoadConfigFrom(tt.named)
			require.NoError(t, err)
			assert.Equal(t, tt.wantURL, cfg.DatabaseURL)
			assert.Equal(t, tt.wantLevel, cfg.LogLevel)
			assert.Equal(t, tt.wantPrefix, cfg.EmbeddingsDocPrefix)
			want := EnvFile{Rule: tt.wantRule, Path: tt.named}
			if tt.wantRule == EnvHere {
				want.Path = envFileName
			}
			if tt.wantRule == EnvHome {
				want.Path = homeFile
			}
			assert.Equal(t, want, read)
			assert.Contains(t, read.String(), want.Path)

			// LoadConfig reads the same, and a load through it says the same of the settings.
			again, err := LoadConfig(tt.named)
			require.NoError(t, err)
			assert.Equal(t, cfg, again)
		})
	}
}

// A file that stands and cannot be parsed is the error it always was, naming the file — the home's too —
// and nothing of it is set.
func TestEnvFileThatDoesNotParse(t *testing.T) {
	for _, where := range []string{"ENV_FILE", "the default home"} {
		t.Run(where, func(t *testing.T) {
			clearEnv(t)
			defer clearEnv(t)
			home := osHome(t)
			path, named := filepath.Join(t.TempDir(), "named.env"), ""
			if where == "the default home" {
				path = filepath.Join(home, homeDirName, envFileName)
			} else {
				named = path
				t.Setenv("ENV_FILE", path) // as a shell exports it: load is given what ENV_FILE holds
			}
			writeEnvFile(t, path, "CAPSA_DATABASE_URL="+homeURL+"\nCAPSA_LOG_LEVEL\n")
			cfg, read, err := LoadConfigFrom(named)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "env file "+path, "the file is named")
			assert.Equal(t, path, read.Path)
			assert.Equal(t, Config{}, cfg)
			_, set := os.LookupEnv(envDatabaseURL)
			assert.False(t, set, "nothing of the file is set")
		})
	}
}

// The default home is the OS's home directory under .config/capsa, and its file is the home's .env.
func TestDefaultHome(t *testing.T) {
	home := osHome(t)
	want := filepath.Join(home, homeDirName)
	got, err := DefaultHome()
	require.NoError(t, err)
	assert.Equal(t, want, got)
	file, err := DefaultEnvFile()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(want, envFileName), file)
}

// EnvFile.String names the file and its rule.
func TestEnvFileString(t *testing.T) {
	assert.Equal(t, "none — the environment alone", EnvFile{}.String())
	assert.Equal(t, "/x/.env — named by ENV_FILE: it wins over the environment", EnvFile{Path: "/x/.env", Rule: EnvNamed}.String())
	assert.Equal(t, ".env — .env of the working directory: it wins over the environment", EnvFile{Path: ".env", Rule: EnvHere}.String())
	assert.Equal(t, "/h/.env — the default home's: the environment wins over it", EnvFile{Path: "/h/.env", Rule: EnvHome}.String())
}

// When the OS names no home directory no home's file is looked for: the environment alone. Windows
// answers a platform default where Unix answers an error, so the case is asked of Unix alone.
func TestEnvFileNoHomeNamed(t *testing.T) {
	if runtime.GOOS == "windows" {
		return
	}
	clearEnv(t)
	defer clearEnv(t)
	osHome(t)
	for _, k := range []string{"HOME", "USERPROFILE"} {
		require.NoError(t, os.Unsetenv(k))
	}
	t.Setenv(envDatabaseURL, exportedURL)
	cfg, read, err := LoadConfigFrom("")
	require.NoError(t, err)
	assert.Equal(t, EnvFile{Rule: EnvNone}, read)
	assert.Equal(t, exportedURL, cfg.DatabaseURL)
	_, err = DefaultEnvFile()
	require.Error(t, err)
}
