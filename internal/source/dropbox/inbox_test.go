package dropbox

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/source/dropbox/dropboxtest"
)

const withAccount = `{"client_id":"app-1","client_secret":"s-1","refresh_token":"r-1","account_id":"dbid:AAH1"}`

func inboxOf(t *testing.T, secret string) source.Inbox {
	t.Helper()
	s, err := Build(source.Options{Root: "/notes", MaxBytes: 1 << 20}, []byte(secret))
	require.NoError(t, err)
	in, ok := s.(source.Inbox)
	require.True(t, ok, "the source is an Inbox")
	return in
}

func TestInboxNamesTheAccountTheSecretNames(t *testing.T) {
	assert.Equal(t, "dbid:AAH1", inboxOf(t, withAccount).Account())
	// No account named — the key absent, empty, or of another name — and no call names the connection.
	assert.Equal(t, "", inboxOf(t, secret).Account())
	assert.Equal(t, "", inboxOf(t, strings.Replace(withAccount, `"dbid:AAH1"`, `""`, 1)).Account())
	assert.Equal(t, "", inboxOf(t, `{"client_id":"i","client_secret":"s","refresh_token":"r","accountid":"dbid:AAH1"}`).Account())
	for name, sec := range map[string]string{
		"not an id":    strings.Replace(withAccount, `"dbid:AAH1"`, `"dbid:AA H1"`, 1),
		"a new line":   strings.Replace(withAccount, `"dbid:AAH1"`, `"dbid:AA\nH1"`, 1),
		"over the id":  strings.Replace(withAccount, `"dbid:AAH1"`, `"dbid:`+strings.Repeat("a", 256)+`"`, 1),
		"not a string": `{"client_id":"i","client_secret":"s","refresh_token":"r","account_id":7}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Build(source.Options{Root: "/notes"}, []byte(sec))
			assert.ErrorIs(t, err, source.ErrInvalidSecret, name)
		})
	}
}

func TestInboxVerifiesTheSignatureUnderTheAppSecret(t *testing.T) {
	in := inboxOf(t, withAccount)
	body := []byte(`{"list_folder":{"accounts":["dbid:AAH1"]}}`)
	assert.True(t, in.Verify(body, dropboxtest.Signature("s-1", body)))
	assert.False(t, in.Verify(body, dropboxtest.Signature("another", body)), "another application's secret")
	assert.False(t, in.Verify([]byte(`{"list_folder":{"accounts":["dbid:OTHER"]}}`), dropboxtest.Signature("s-1", body)),
		"a body changed by one byte")
	assert.False(t, in.Verify(body, "zz"+dropboxtest.Signature("s-1", body)[2:]), "not hex")
	assert.False(t, in.Verify(body, ""), "no signature")
}

func TestAccountsReadsTheAccountsAlone(t *testing.T) {
	accounts, ok := Accounts([]byte(`{"list_folder":{"accounts":["dbid:AAH1","dbid:BBH2","dbid:AAH1"]}}`))
	require.True(t, ok)
	assert.Equal(t, []string{"dbid:AAH1", "dbid:BBH2"}, accounts, "each once, in the body's order")

	accounts, ok = Accounts([]byte(`{"list_folder":{"accounts":["dbid:AAH1","not an id"]}}`))
	require.True(t, ok)
	assert.Equal(t, []string{"dbid:AAH1"}, accounts, "an entry that is not an id is no account")

	for name, body := range map[string][]byte{
		"over the bound":    []byte(`{"list_folder":{"accounts":["` + strings.Repeat("a", MaxNotificationBytes) + `"]}}`),
		"not JSON":          []byte(`accounts=dbid:AAH1`),
		"another shape":     []byte(`{"accounts":["dbid:AAH1"]}`),
		"no accounts":       []byte(`{"list_folder":{"accounts":[]}}`),
		"no list at all":    []byte(`{"list_folder":{}}`),
		"only a bad id":     []byte(`{"list_folder":{"accounts":[" "]}}`),
		"over the accounts": []byte(`{"list_folder":{"accounts":["a","b","c","d","e","f","g","h","i","j","k"]}}`),
	} {
		t.Run(name, func(t *testing.T) {
			_, ok := Accounts(body)
			assert.False(t, ok)
		})
	}
}
