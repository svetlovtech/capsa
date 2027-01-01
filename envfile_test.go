package capsa

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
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
		wantRule   envRule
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

// A file that stands and cannot be parsed is the error it always was, naming the file — the home's, a
// named one and the working directory's — and nothing of it is set.
func TestEnvFileThatDoesNotParse(t *testing.T) {
	for _, where := range []string{"ENV_FILE", "the default home", "the working directory"} {
		t.Run(where, func(t *testing.T) {
			clearEnv(t)
			defer clearEnv(t)
			home := osHome(t)
			path, named := filepath.Join(t.TempDir(), "named.env"), ""
			if where == "the default home" {
				path = filepath.Join(home, homeDirName, envFileName)
			} else if where == "the working directory" {
				work := t.TempDir()
				t.Chdir(work)
				path = envFileName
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

// LoadFetchAllowFrom reads CAPSA_FETCH_ALLOW by the order every load reads the files, and on its own: a setting
// of another kind that does not load is neither named nor allowed to hide it; a fault of the setting's own, and
// a file that does not parse, are the error, named as a load names them.
func TestLoadFetchAllowFrom(t *testing.T) {
	clearEnv(t)
	defer clearEnv(t) // what a file put into the environment does not outlive the test
	osHome(t)

	// No file and no setting: nobody is allowed, and the environment alone was read.
	allow, read, err := LoadFetchAllowFrom("")
	require.NoError(t, err)
	assert.False(t, allow.Trusted("127.0.0.1"))
	assert.Equal(t, EnvFile{Rule: EnvNone}, read)

	// An exported variable is read.
	t.Setenv("CAPSA_FETCH_ALLOW", "10.0.0.0/8")
	allow, _, err = LoadFetchAllowFrom("")
	require.NoError(t, err)
	assert.Equal(t, "10.0.0.0/8", allow.String())

	// The named file wins over the environment, and a setting of another kind in it that does not load — one a
	// whole load stops at before it reaches this one — neither is named nor hides the setting.
	named := filepath.Join(t.TempDir(), "fetch.env")
	writeEnvFile(t, named, "CAPSA_FETCH_ALLOW=192.168.0.0/16\nCAPSA_EMBEDDINGS_DIM=invalid\n")
	t.Setenv("ENV_FILE", named)
	allow, read, err = LoadFetchAllowFrom(named)
	require.NoError(t, err)
	assert.Equal(t, "192.168.0.0/16", allow.String())
	assert.False(t, allow.Trusted("10.1.2.3"), "the file wins over the environment")
	assert.Equal(t, EnvFile{Rule: EnvNamed, Path: named}, read)

	// A fault of the setting's own is the error, naming the setting.
	writeEnvFile(t, named, "CAPSA_FETCH_ALLOW=not-an-address\n")
	_, _, err = LoadFetchAllowFrom(named)
	require.ErrorContains(t, err, "CAPSA_FETCH_ALLOW: ")
	assert.ErrorContains(t, err, "not-an-address")

	// A file that does not parse is the error, naming the file.
	writeEnvFile(t, named, "CAPSA_FETCH_ALLOW\n")
	_, _, err = LoadFetchAllowFrom(named)
	require.ErrorContains(t, err, "env file "+named)
}

// The default home is the OS's home directory under .config/capsa, and its file is the home's .env.
func TestDefaultHome(t *testing.T) {
	home := osHome(t)
	want := filepath.Join(home, homeDirName)
	got, err := DefaultHome()
	require.NoError(t, err)
	assert.Equal(t, want, got)
	file, err := defaultEnvFile()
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
	_, err = defaultEnvFile()
	require.Error(t, err)
}

// A link in the working directory whose target is gone is a file the rule refused all the same: the
// notice is said for it as for one whose target stands, and the environment and the home's file stand.
func TestEnvFileDanglingLinkLeftUnread(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a link there is a privilege's own to make")
	}
	clearEnv(t)
	defer clearEnv(t)
	t.Setenv("ENV_FILE", "")
	home := osHome(t)
	homeFile := filepath.Join(home, homeDirName, envFileName)
	writeEnvFile(t, homeFile, "CAPSA_DATABASE_URL="+homeURL+"\n")
	work := t.TempDir()
	t.Chdir(work)
	require.NoError(t, os.Symlink(filepath.Join(work, "gone"), filepath.Join(work, envFileName)))
	t.Setenv(envDatabaseURL, exportedURL)
	prevNote := noteEnvUnread
	noteEnvUnread = sync.OnceFunc(noteUnreadEnv)
	t.Cleanup(func() { noteEnvUnread = prevNote })
	stderr := captureStderr(t)

	assert.Equal(t, EnvFile{Path: homeFile, Rule: EnvHome}, EnvFileOf(""), "the selection refuses the link and goes on to the home's")
	cfg, read, err := LoadConfigFrom("")
	require.NoError(t, err)
	assert.Equal(t, EnvFile{Path: homeFile, Rule: EnvHome}, read)
	assert.Equal(t, exportedURL, cfg.DatabaseURL, "the environment stands; the link names nothing")
	assert.Contains(t, stderr(), "left unread", "a link whose target is gone is refused where it is said")
	assert.Contains(t, stderr(), "or it is a link", "the notice names the link among the reasons: an operator checking ownership and the mode can read the cause")
}

// Where the working directory is the home's own, its .env IS the home's file: refused by the working
// directory's rule, it is read as the home's — the home's file is the operator's own whatever its mode —
// and the notice that says left unread is not said of a file the load reads.
func TestEnvFileTheWorkingDirectoryTheHomeOwn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file's mode there says nothing of who may write it")
	}
	clearEnv(t)
	defer clearEnv(t)
	t.Setenv("ENV_FILE", "")
	home := osHome(t)
	homeDir := filepath.Join(home, homeDirName)
	homeFile := filepath.Join(homeDir, envFileName)
	require.NoError(t, os.MkdirAll(homeDir, 0o700))
	require.NoError(t, os.WriteFile(homeFile, []byte("CAPSA_DATABASE_URL="+hereURL+"\nCAPSA_LOG_LEVEL=warn\n"), 0o600))
	require.NoError(t, os.Chmod(homeFile, 0o660)) // not the umask's: the group may write it on every system
	t.Chdir(homeDir)
	t.Setenv(envLogLevel, "debug")
	prevNote := noteEnvUnread
	noteEnvUnread = sync.OnceFunc(noteUnreadEnv)
	t.Cleanup(func() { noteEnvUnread = prevNote })
	stderr := captureStderr(t)

	cfg, read, err := LoadConfigFrom("")
	require.NoError(t, err)
	assert.Equal(t, EnvFile{Path: homeFile, Rule: EnvHome}, read, "the file is the home's, by the home's rule")
	assert.Equal(t, hereURL, cfg.DatabaseURL, "the refused-by-here file is read as the home's file it is")
	assert.Equal(t, "debug", cfg.LogLevel, "the environment wins over the home's file")
	assert.NotContains(t, stderr(), "left unread", "no notice for a file the load reads")
}

// The load asks the one file it opens what the selection asked of the name: a name swapped for a link
// between the two is refused at the open and the file behind it is not read, and the working directory's
// file is opened once — the parse reads the descriptor the checks passed, not a name again.
func TestEnvFileOpenedOnceAndCheckedAsOpened(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the refusal it pins is the unix open's own")
	}
	clearEnv(t)
	defer clearEnv(t)
	t.Setenv("ENV_FILE", "")
	home := osHome(t)
	homeFile := filepath.Join(home, homeDirName, envFileName)
	writeEnvFile(t, homeFile, "CAPSA_DATABASE_URL="+homeURL+"\n")
	work := t.TempDir()
	t.Chdir(work)
	dotEnv := filepath.Join(work, envFileName)
	good := filepath.Join(work, "good.env")
	require.NoError(t, os.WriteFile(good, []byte("CAPSA_DATABASE_URL="+hereURL+"\n"), 0o600))
	require.NoError(t, os.WriteFile(dotEnv, []byte("CAPSA_DATABASE_URL="+namedURL+"\n"), 0o600))
	prevNote := noteEnvUnread
	noteEnvUnread = sync.OnceFunc(noteUnreadEnv)
	t.Cleanup(func() { noteEnvUnread = prevNote })
	stderr := captureStderr(t)

	realOpen := openNoFollow
	t.Cleanup(func() { openNoFollow = realOpen })
	opens, swapped := 0, false
	openNoFollow = func(path string) (*os.File, error) {
		opens++
		if !swapped {
			// between the selection and the open, the accepted name is a link to a file of the user's
			// own: what the open finds is refused, not what the selection named
			swapped = true
			require.NoError(t, os.Remove(dotEnv))
			require.NoError(t, os.Symlink(good, dotEnv))
		}
		return realOpen(path)
	}
	cfg, read, err := LoadConfigFrom("")
	require.NoError(t, err)
	assert.Equal(t, 1, opens, "the working directory's file is opened once")
	assert.Equal(t, EnvFile{Path: homeFile, Rule: EnvHome}, read, "what the open refused is left unread: the home's file stands")
	assert.Equal(t, homeURL, cfg.DatabaseURL, "the file behind the link is not read")
	assert.Contains(t, stderr(), "left unread")

	// The file as the selection named it, no swap: read from the one open, and the home's file is not asked.
	require.NoError(t, os.Remove(dotEnv))
	require.NoError(t, os.WriteFile(dotEnv, []byte("CAPSA_DATABASE_URL="+hereURL+"\n"), 0o600))
	opens = 0
	noteEnvUnread = sync.OnceFunc(noteUnreadEnv)
	quiet := captureStderr(t)
	cfg, read, err = LoadConfigFrom("")
	require.NoError(t, err)
	assert.Equal(t, 1, opens, "the parse reads the descriptor the checks passed, not a name again")
	assert.Equal(t, EnvFile{Path: envFileName, Rule: EnvHere}, read)
	assert.Equal(t, hereURL, cfg.DatabaseURL)
	assert.NotContains(t, quiet(), "left unread")

	// The name replaced after the checked open — another file's inode at the path: what was read is
	// what the descriptor held, not what the path holds by the time the read is done.
	opens = 0
	openNoFollow = func(path string) (*os.File, error) {
		f, err := realOpen(path)
		if err == nil {
			opens++
			require.NoError(t, os.Remove(dotEnv))
			require.NoError(t, os.WriteFile(dotEnv, []byte("CAPSA_DATABASE_URL="+namedURL+"\n"), 0o600))
		}
		return f, err
	}
	third := captureStderr(t)
	cfg, read, err = LoadConfigFrom("")
	require.NoError(t, err)
	assert.Equal(t, 1, opens, "the working directory's file is opened once, and by the opener alone")
	assert.Equal(t, EnvFile{Path: envFileName, Rule: EnvHere}, read)
	assert.Equal(t, hereURL, cfg.DatabaseURL, "what was read is what the checked descriptor held, not what the path holds after the open")
	assert.NotContains(t, third(), "left unread")
}
