package postgres

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/testdb"
)

// What a start refuses, fact by fact: a missing extension first, in the order of the two, then a library not
// loaded. Each error names what an administrator does, and no address.
func TestFactsRequireNamesWhatIsMissing(t *testing.T) {
	both := map[string]string{VectorExt: "0.8.7", TextSearchExt: "1.6.1"}
	for _, tc := range []struct {
		name   string
		facts  Facts
		answer error
		quoted []string
	}{
		{"neither extension installed", Facts{}, &ExtensionMissingError{Name: VectorExt},
			[]string{"CREATE EXTENSION vector;"}},
		{"vector missing, pg_textsearch installed", Facts{Extensions: map[string]string{TextSearchExt: "1.6.1"}},
			&ExtensionMissingError{Name: VectorExt}, []string{"CREATE EXTENSION vector;"}},
		{"vector installed, pg_textsearch missing", Facts{Extensions: map[string]string{VectorExt: "0.8.7"}},
			&ExtensionMissingError{Name: TextSearchExt}, []string{"CREATE EXTENSION pg_textsearch;", PreloadLine, "restart"}},
		{"both installed, the library not loaded", Facts{Extensions: both}, &LibraryNotLoadedError{},
			[]string{PreloadLine, "restart"}},
		{"both installed, the library loaded", Facts{Extensions: both, Preloaded: true}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.facts.Require()
			if tc.answer == nil {
				require.NoError(t, err)
				return
			}
			// Each refusal has one message: the type is read in it.
			require.EqualError(t, err, tc.answer.Error())
			for _, quoted := range tc.quoted {
				require.Contains(t, err.Error(), quoted)
			}
		})
	}
}

// An extension's command is named for a superuser's role, since capsa never runs it.
func TestAMissingExtensionNamesItsCommand(t *testing.T) {
	for _, name := range neededExtensions {
		e := &ExtensionMissingError{Name: name}
		require.Equal(t, "CREATE EXTENSION "+name+";", e.Command())
		require.Contains(t, e.Error(), e.Command())
	}
	require.NotContains(t, (&ExtensionMissingError{Name: VectorExt}).Error(), PreloadLine,
		"vector needs no line on the server")
}

// A start reads what a database is and installs nothing: on a server whose role may create an extension, a missing
// one is refused with the administrator's command, and the catalogue stands as it was.
func TestAStartNamesAMissingExtensionAndInstallsNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		made    string
		missing string
	}{
		{"neither is installed", "", VectorExt},
		{"vector alone is", VectorExt, TextSearchExt},
		{"pg_textsearch alone is", TextSearchExt, VectorExt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A database from nothing: the stand's template stands both extensions in every copy, and this is about
			// what a start reads in one without them.
			db := testdb.BarePG(t).DB(t)
			if tc.made != "" {
				_, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+tc.made)
				require.NoError(t, err, "the role of the tests' server may create an extension")
			}
			var missing *ExtensionMissingError
			err := Require(t.Context(), db)
			require.ErrorAs(t, err, &missing)
			require.Equal(t, tc.missing, missing.Name)
			require.Contains(t, err.Error(), "CREATE EXTENSION "+tc.missing+";")
		})
	}
}

// CREATE EXTENSION is a superuser's, and capsa never runs it: on the tests' server, where the role may create an
// extension, a refused start leaves the catalogue as it was.
func TestARefusedStartInstallsNothingARoleMayCreate(t *testing.T) {
	// A database from nothing: the stand's template stands both extensions in every copy, and this is about
	// what a start reads in one without them.
	db := testdb.BarePG(t).DB(t)
	// The role is a superuser's on every server the tests take: it may run the command the refusal names.
	var may bool
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT rolsuper FROM pg_roles WHERE rolname = current_user`).Scan(&may))
	require.True(t, may)
	require.Error(t, Require(t.Context(), db))
	var installed int
	require.NoError(t, db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM pg_extension WHERE extname IN ('`+VectorExt+`', '`+TextSearchExt+`')`).Scan(&installed))
	require.Zero(t, installed)
}

// A database with both extensions answers what it is: the server's version and each extension's, and the library
// loaded on the tests' server. What a start asks of it is all there.
func TestAStartIsAnsweredByVersionAndExtensions(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	for _, name := range neededExtensions {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION `+name)
		require.NoError(t, err)
	}
	facts, err := Inspect(t.Context(), db)
	require.NoError(t, err)
	require.NotEmpty(t, facts.Version)
	for _, name := range neededExtensions {
		require.NotEmpty(t, facts.Extensions[name], name)
	}
	require.True(t, facts.Preloaded)
	require.NoError(t, facts.Require())
	require.NoError(t, Require(t.Context(), db))
}

// What a start refuses changes nothing in the ledger's table: the refusal comes before any migration, and none ran.
func TestARefusedStartWroteNoSchema(t *testing.T) {
	db := testdb.BarePG(t).DB(t)
	require.Error(t, Require(t.Context(), db))
	var has bool
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT to_regclass('schema_migrations') IS NOT NULL`).Scan(&has))
	require.False(t, has)
}

// A server that lost the line after the installation — a restart without it — is refused by name: what to put in
// the configuration and that the server restarts. The extensions stand: the refusal installs nothing and removes
// nothing.
func TestAStartNamesTheLineTheServerLost(t *testing.T) {
	db := testdb.PlainPG(t).DB(t)
	facts, err := Inspect(t.Context(), db)
	require.NoError(t, err)
	require.Len(t, facts.Extensions, len(neededExtensions))
	require.False(t, facts.Preloaded)
	var notLoaded *LibraryNotLoadedError
	require.ErrorAs(t, Require(t.Context(), db), &notLoaded)
	require.Contains(t, notLoaded.Error(), PreloadLine)
	require.Contains(t, notLoaded.Error(), "restart")
}
