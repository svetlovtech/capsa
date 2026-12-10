package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// The addresses are made up, on loopback.
const (
	initTestGiven = "postgres://root@127.0.0.1:5432/postgres?sslmode=disable"
	initTestWord  = "a-made-up-one"
)

func TestInitStoredPasswordIsTheFormTheServerKeeps(t *testing.T) {
	t.Run("scram", func(t *testing.T) {
		stored, err := initStoredPassword(initTestWord, "capsa", "scram-sha-256")
		require.NoError(t, err)
		parts := strings.Split(stored, "$")
		require.Len(t, parts, 3)
		require.Equal(t, "SCRAM-SHA-256", parts[0])
		require.Equal(t, "4096", strings.Split(parts[1], ":")[0])
		require.Len(t, strings.Split(parts[2], ":"), 2)
		require.NotContains(t, stored, initTestWord)
	})
	t.Run("md5", func(t *testing.T) {
		stored, err := initStoredPassword(initTestWord, "capsa", "md5")
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(stored, "md5"), stored)
		require.Len(t, stored, 35)
		require.NotContains(t, stored, initTestWord)
	})
	t.Run("the case of the setting is not read", func(t *testing.T) {
		stored, err := initStoredPassword(initTestWord, "capsa", "MD5")
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(stored, "md5"), stored)
	})
}

func TestInitServerFactsAbsentNamesWhatNoSQLCanInstall(t *testing.T) {
	f := initServerFacts{carried: map[string]bool{postgres.VectorExt: true}}
	require.Equal(t, []string{postgres.TextSearchExt}, f.absent())
	// Installed in the database although its files are gone: nothing is to be created.
	f.installed = map[string]string{postgres.TextSearchExt: "1.6.1"}
	require.Empty(t, f.absent())
	f.installed = nil
	f.carried = nil
	require.Equal(t, []string{postgres.VectorExt, postgres.TextSearchExt}, f.absent())
}

func TestInitServerFactsPreloadedReadsTheList(t *testing.T) {
	for _, c := range []struct {
		list string
		want bool
	}{
		{"", false},
		{"pg_stat_statements", false},
		{"pg_textsearch", true},
		{" pg_stat_statements , pg_textsearch", true},
		{"$libdir/pg_textsearch", true},
		{"$libdir/pg_stat_statements", false},
	} {
		f := initServerFacts{preload: initSplitPreload(c.list)}
		require.Equal(t, c.want, f.preloaded(), "%q", c.list)
	}
}

func TestInitServerFactsForeignStopsBeforeAnyWrite(t *testing.T) {
	opt := initDatabaseOptions{Role: initDatabaseRole, Database: initDatabaseName}
	ours := initServerFacts{role: true, roleOurs: true, database: true, databaseOurs: true, databaseOwner: initDatabaseRole}
	t.Run("the installation is capsa init's", func(t *testing.T) {
		require.NoError(t, ours.foreign(opt))
	})
	t.Run("the role is another's", func(t *testing.T) {
		f := ours
		f.roleOurs = false
		require.ErrorContains(t, f.foreign(opt), "the role capsa is on this server and capsa init did not make it: it is not adopted")
	})
	t.Run("the database is another's", func(t *testing.T) {
		f := ours
		f.databaseOurs = false
		require.ErrorContains(t, f.foreign(opt), "the database capsa is on this server and capsa init did not make it: it is not adopted")
	})
	t.Run("the database has another owner", func(t *testing.T) {
		f := ours
		f.databaseOwner = "postgres"
		require.ErrorContains(t, f.foreign(opt), "its owner is postgres, not the role capsa")
	})
	t.Run("both are named", func(t *testing.T) {
		f := ours
		f.roleOurs, f.databaseOurs = false, false
		err := f.foreign(opt)
		require.ErrorContains(t, err, "the role capsa")
		require.ErrorContains(t, err, "the database capsa")
	})
}

func TestInitPackagesNameTheServersMajor(t *testing.T) {
	require.Equal(t, []string{"postgresql-17-pgvector", "postgresql-17-pg-textsearch"}, initPackages("17.6 (Debian 17.6-1.pgdg13+1)"))
	err := &initPackagesError{Extensions: []string{postgres.VectorExt}, Version: "17.6"}
	require.ErrorContains(t, err, "no SQL can put them there: capsa wrote nothing")
	require.ErrorContains(t, err, "postgresql-17-pgvector and postgresql-17-pg-textsearch")
}

func TestInitAddressAsChangesTheRoleThePasswordAndTheDatabaseAlone(t *testing.T) {
	role, err := initAddressAs(initTestGiven, "capsa", initTestWord, "capsa")
	require.NoError(t, err)
	require.Equal(t, "postgres://capsa:"+initTestWord+"@127.0.0.1:5432/capsa?sslmode=disable", role)

	none, err := initAddressAs(initTestGiven, "", "", "capsa")
	require.NoError(t, err)
	require.Equal(t, "postgres://root@127.0.0.1:5432/capsa?sslmode=disable", none)

	bare, err := initAddressAs(initTestGiven, "capsa", "", "")
	require.NoError(t, err)
	require.Equal(t, "postgres://capsa@127.0.0.1:5432/postgres?sslmode=disable", bare)

	_, err = initAddressAs("host=127.0.0.1 user=root", "capsa", "", "capsa")
	require.ErrorIs(t, err, postgres.ErrNotURL)
}

func TestInitKeptPasswordIsReadFromTheRolesAddressOnThisServerAlone(t *testing.T) {
	for name, kept := range map[string]string{
		"nothing stands":           "",
		"another role":             "postgres://another:" + initTestWord + "@127.0.0.1:5432/capsa",
		"another server":           "postgres://capsa:" + initTestWord + "@127.0.0.2:5432/capsa",
		"the role has no password": "postgres://capsa@127.0.0.1:5432/capsa",
	} {
		t.Run(name, func(t *testing.T) {
			require.Empty(t, initKeptPassword(kept, initTestGiven, "capsa"))
		})
	}
	t.Run("the role on this server", func(t *testing.T) {
		kept := "postgres://capsa:" + initTestWord + "@127.0.0.1:5432/capsa"
		require.Equal(t, initTestWord, initKeptPassword(kept, initTestGiven, "capsa"))
	})
}

func TestInitRefusalKeepsTheCodeAndDropsTheMessage(t *testing.T) {
	require.NoError(t, initRefusal("make the role", nil))
	require.ErrorIs(t, initRefusal("make the role", context.Canceled), context.Canceled)

	refused := &pgconn.PgError{Code: "42501", Message: "password '" + initTestWord + "' is refused here"}
	err := initRefusal("make the role", refused)
	require.Equal(t, "the server refused to make the role and answered SQLSTATE 42501", err.Error())
	require.NotContains(t, err.Error(), initTestWord)
	code, ok := initRefusedCode(err)
	require.Equal(t, "42501", code)
	require.True(t, ok)

	silent := initRefusal("make the role", errors.New("dial tcp 127.0.0.1:5432: "+initTestWord))
	_, ok = initRefusedCode(silent)
	require.False(t, ok)
	require.Equal(t, "the server did not answer while capsa tried to make the role", silent.Error())
}

func TestInitNotSuperuserErrorNamesWhatRequireNames(t *testing.T) {
	err := &initNotSuperuserError{Missing: []error{&postgres.ExtensionMissingError{Name: postgres.VectorExt}}}
	require.ErrorContains(t, err, "the address names a role that is not a superuser's, so capsa writes nothing on this server")
	require.ErrorContains(t, err, (&postgres.ExtensionMissingError{Name: postgres.VectorExt}).Error())
	require.Len(t, err.Missing, 1)
}

func TestInitDatabaseViewCarriesNoAddress(t *testing.T) {
	v := initDatabaseView{Status: initDatabaseRestart, Role: initDatabaseRole, Database: initDatabaseName,
		Version: "17.6", PreloadValue: "pg_textsearch"}
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	require.JSONEq(t, `{"status":"restart","role":"capsa","database":"capsa","version":"17.6","preload_value":"pg_textsearch"}`, string(raw))
	require.NotContains(t, string(raw), "postgres://")
}

func TestInitDatabaseViewNoteNamesWhatAPersonDoesNext(t *testing.T) {
	var b strings.Builder
	v := initDatabaseView{Status: initDatabaseRestart}
	v.note(&b)
	require.Contains(t, b.String(), "run capsa init again with the same address")
	require.NotContains(t, b.String(), "ALTER SYSTEM")

	b.Reset()
	v = initDatabaseView{Status: initDatabaseConsole, PreloadValue: "pg_textsearch"}
	v.note(&b)
	require.Contains(t, b.String(), "set shared_preload_libraries = 'pg_textsearch' from its provider's console")

	b.Reset()
	v = initDatabaseView{Status: initDatabaseLine, PreloadValue: "pg_stat_statements, pg_textsearch"}
	v.note(&b)
	require.Contains(t, b.String(), "on its command line")

	for _, status := range []string{initDatabaseReady, initDatabaseMade, initDatabaseKept, ""} {
		b.Reset()
		v = initDatabaseView{Status: status}
		v.note(&b)
		require.Empty(t, b.String())
	}
}

func TestInitNameRefusesWhatCannotBeQuotedAsItIs(t *testing.T) {
	for _, good := range []string{"capsa", "a1_b", "_x", strings.Repeat("a", 63)} {
		require.NoError(t, initName(good))
	}
	for _, bad := range []string{"", "1abc", "Capsa", "a-b", "a b", "capsa;drop", strings.Repeat("a", 64)} {
		require.Error(t, initName(bad))
	}
}
