package postgres

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

// files is a directory of migrations: each key is a file's name, each value its text.
func files(byName map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, text := range byName {
		fsys[name] = &fstest.MapFile{Data: []byte(text)}
	}
	return fsys
}

// serverError stands in for the driver's answer to a server's error: a code and a message.
type serverError struct{ code, message string }

func (e serverError) SQLState() string { return e.code }

func (e serverError) Error() string { return e.message }

func numbers(ms []Migration) []int {
	out := make([]int, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.Version)
	}
	return out
}

func names(ms []Migration) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.Name)
	}
	return out
}

// The files are read in the order of their numbers, whatever order the directory answers them in.
func TestLoadPutsTheMigrationsInTheOrderOfTheirNumbers(t *testing.T) {
	ms, err := Load(files(map[string]string{
		"0003_c.sql":   "SELECT 3",
		"0001_a.sql":   "SELECT 1",
		"0002_b_c.sql": "SELECT 2",
	}))
	require.NoError(t, err)
	require.Equal(t, []int{1, 2, 3}, numbers(ms))
	require.Equal(t, []string{"a", "b_c", "c"}, names(ms))
}

// A file that is not shaped as a migration is refused by its name.
func TestLoadRefusesAFileThatIsNotAMigration(t *testing.T) {
	for _, file := range []string{"1_a.sql", "0000_a.sql", "0001-a.sql", "0001.sql", "0001_a.txt", "0001_A.sql", "0001_a.SQL", "0001_.sql", "0001__a.sql", "0001_a_.sql"} {
		t.Run(file, func(t *testing.T) {
			_, err := Load(files(map[string]string{file: "SELECT 1", "0002_b.sql": "SELECT 2"}))
			require.ErrorContains(t, err, file)
		})
	}
}

// Two files of one number, and a directory with no migration, are refused: what a version means must stand still.
func TestLoadRefusesTwoFilesOfOneNumberAndNoFile(t *testing.T) {
	_, err := Load(files(map[string]string{"0001_a.sql": "SELECT 1", "0001_b.sql": "SELECT 'a text of a file'"}))
	require.EqualError(t, err, "the migrations: 0001_a and 0001_b have one number")
	_, err = Load(files(map[string]string{}))
	require.EqualError(t, err, "the migrations: no file to apply")
	// A message of the ledger never carries a file's text.
	require.NotContains(t, err.Error(), "a text of a file")
}

// A directory among the files is not a migration.
func TestLoadPassesOverADirectory(t *testing.T) {
	fsys := files(map[string]string{"0001_a.sql": "SELECT 1"})
	fsys["notes"] = &fstest.MapFile{Mode: fs.ModeDir}
	ms, err := Load(fsys)
	require.NoError(t, err)
	require.Equal(t, []int{1}, numbers(ms))
}

// The checksum is the SHA-256 of the file's bytes: a file edited after it was applied is told by it.
func TestChecksumIsOfTheFilesBytes(t *testing.T) {
	ms, err := Load(files(map[string]string{"0001_a.sql": "CREATE TABLE a (k text)"}))
	require.NoError(t, err)
	sum := sha256.Sum256([]byte("CREATE TABLE a (k text)"))
	require.Equal(t, hex.EncodeToString(sum[:]), ms[0].Checksum)
	edited, err := Load(files(map[string]string{"0001_a.sql": "CREATE TABLE a (k text)\n"}))
	require.NoError(t, err)
	require.NotEqual(t, ms[0].Checksum, edited[0].Checksum)
}

// A ledger past the binary names both versions and says what to do.
func TestLedgerAheadNamesTheVersionsAndSaysToUpgradeCapsa(t *testing.T) {
	ahead := &LedgerAheadError{Applied: 4, Known: 3}
	require.EqualError(t, ahead, "the schema ledger holds version 4 where this capsa carries version 3: the database was made by a newer capsa, so upgrade capsa")
	past := &LedgerAheadError{Applied: 4}
	require.EqualError(t, past, "the schema ledger holds version 4, past the last migration of this capsa: the database was made by a newer capsa, so upgrade capsa")
}

// A changed migration is named with its number and its name, and with what differs.
func TestMigrationChangedNamesTheMigrationAndWhatDiffers(t *testing.T) {
	changed := &MigrationChangedError{Version: 2, Name: "b", Detail: "another checksum"}
	require.EqualError(t, changed, "the applied migration 0002_b is not the file this capsa carries: another checksum")
}

// A refused migration is named with the server's code alone: its message may quote the file's text.
func TestAMigrationTheServerRefusedIsNamedWithItsCodeAlone(t *testing.T) {
	err := migrationFailed(Migration{Version: 2, Name: "b"}, serverError{code: "42601", message: `syntax error at or near "SELEC"`})
	var refused *MigrationFailedError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, &MigrationFailedError{Version: 2, Name: "b", SQLState: "42601"}, refused)
	require.EqualError(t, err, "the migration 0002_b failed (SQLSTATE 42601) and left nothing of itself; nothing after it was applied")
	// A failure the server gave no code for, and a message of the driver: neither reaches the error.
	err = migrationFailed(Migration{Version: 1, Name: "a"}, errors.New("the connection ended"))
	require.EqualError(t, err, "the migration 0001_a failed (SQLSTATE unknown) and left nothing of itself; nothing after it was applied")
}

// A row is judged by the file of its own number; what this binary carries and the ledger does not hold is pending,
// whatever number was applied last.
func TestTheLedgerIsJudgedByTheNumberOfEachRow(t *testing.T) {
	one := Migration{Version: 1, Name: "a", Checksum: "c1"}
	two := Migration{Version: 2, Name: "b", Checksum: "c2"}
	three := Migration{Version: 3, Name: "c", Checksum: "c3"}
	four := Migration{Version: 4, Name: "d", Checksum: "c4"}
	five := Migration{Version: 5, Name: "e", Checksum: "c5"}
	r1 := appliedRow{version: 1, name: "a", checksum: "c1"}
	r2 := appliedRow{version: 2, name: "b", checksum: "c2"}
	r3 := appliedRow{version: 3, name: "c", checksum: "c3"}
	for _, tc := range []struct {
		name     string
		applied  []appliedRow
		known    []Migration
		pending  []Migration
		refusal  error
		byNumber int
	}{
		{name: "an empty ledger", known: []Migration{one, two, three}, pending: []Migration{one, two, three}},
		{name: "everything applied", applied: []appliedRow{r1, r2, r3}, known: []Migration{one, two, three}},
		{name: "the beginning applied", applied: []appliedRow{r1}, known: []Migration{one, two, three}, pending: []Migration{two, three}},
		{name: "a later number applied first", applied: []appliedRow{r1, r3}, known: []Migration{one, two, three}, pending: []Migration{two}},
		{name: "two later numbers applied first", applied: []appliedRow{r1, r3, {version: 4, name: "d", checksum: "c4"}},
			known: []Migration{one, two, three, four, five}, pending: []Migration{two, five}},
		{name: "a ledger past the last migration", applied: []appliedRow{r1, r2, r3, {version: 4, name: "d", checksum: "c4"}},
			known: []Migration{one, two, three}, refusal: &LedgerAheadError{Applied: 4, Known: 3}, byNumber: 4},
		{name: "a ledger and no migration", applied: []appliedRow{r1}, refusal: &LedgerAheadError{Applied: 1}, byNumber: 1},
		{name: "a number this binary does not carry, below its last", applied: []appliedRow{r1, r2, r3},
			known: []Migration{one, two, four}, pending: []Migration{four}},
		{name: "a file renamed", applied: []appliedRow{r1, {version: 2, name: "other", checksum: "c2"}}, known: []Migration{one, two, three},
			refusal: &MigrationChangedError{Version: 2, Name: "other", Detail: "the file is named 0002_b"}, byNumber: 2},
		{name: "a file edited", applied: []appliedRow{r1, {version: 2, name: "b", checksum: "another"}},
			known:   []Migration{one, two, three, four, five},
			refusal: &MigrationChangedError{Version: 2, Name: "b", Detail: "another checksum"}, byNumber: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pending, err := pendingMigrations(tc.applied, tc.known)
			require.Equal(t, err, tc.refusal)
			if tc.refusal != nil {
				// Refused by its number: errors.As answers the typed error.
				var ahead *LedgerAheadError
				var changed *MigrationChangedError
				switch {
				case errors.As(err, &ahead):
					require.Equal(t, tc.byNumber, ahead.Applied)
				case errors.As(err, &changed):
					require.Equal(t, tc.byNumber, changed.Version)
				default:
					t.Fatalf("%v is neither refusal", err)
				}
			}
			require.Equal(t, tc.pending, pending)
		})
	}
}
