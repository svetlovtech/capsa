package httpx

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
)

// An address is quoted with its user information — the user name and the password alike — under ***, and the rest
// as it was written. One without user information is quoted as it was, and a value that is not a URL with a host
// is not quoted at all.
func TestMaskUserInfo(t *testing.T) {
	for _, tc := range []struct {
		name    string
		address string
		shown   string
		changed bool
	}{
		{"a key as the user name", "https://key@gateway.example/v1", "https://***@gateway.example/v1", true},
		{"a user name and a password", "postgres://u:p@h:5432/db", "postgres://***@h:5432/db", true},
		{"a user name and an empty password", "http://u:@h/db", "http://***@h/db", true},
		{"an empty user information", "https://@h/", "https://***@h/", true},
		{"a password with a raw @", "http://u:a@b@h/x", "http://***@h/x", true},
		{"a user name with an escaped @", "http://u%40x:p@h", "http://***@h", true},
		{"an IPv6 host in brackets", "postgres://u:p@[::1]:5432/db", "postgres://***@[::1]:5432/db", true},
		{"a path, a query and a fragment", "https://u:p@h/a/b?x=1&y=%2A#f", "https://***@h/a/b?x=1&y=%2A#f", true},
		{"a query that holds *** escaped", "http://u:p@h/db?q=%2A%2A%2A", "http://***@h/db?q=%2A%2A%2A", true},
		{"no scheme", "//u:p@h/a://b", "//***@h/a://b", true},
		{"an uppercase scheme", "HTTPS://u:p@h", "HTTPS://***@h", true},
		{"no user information", "https://gateway.example/v1?a=b#c", "https://gateway.example/v1?a=b#c", false},
		{"empty", "", "", false},
		{"not a URL", "host=h password=secret", notURL, true},
		{"no host", "http://u:p@/", notURL, true},
		{"a port that does not parse", "http://u:p@h:port/x", notURL, true},
		{"a user information that does not parse", "http://u<p:p@h", notURL, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shown, changed := MaskUserInfo(tc.address, "***")
			assert.Equal(t, tc.shown, shown)
			assert.Equal(t, tc.changed, changed)
		})
	}
}

// The mark is the caller's — *** in what is shown, a placeholder in a redacted export — and is written as it is
// given, whatever its length and its characters.
func TestMaskUserInfoWritesTheMarkAsGiven(t *testing.T) {
	for _, tc := range []struct{ mark, want string }{
		{"***", "http://***@h:6969"},
		{"<password>", "http://<password>@h:6969"},
		{"*", "http://*@h:6969"},
		{"#####", "http://#####@h:6969"},
		{"•", "http://•@h:6969"},
		{"a b", "http://a b@h:6969"},
	} {
		t.Run(tc.mark, func(t *testing.T) {
			shown, changed := MaskUserInfo("http://u:sec%40ret@h:6969", tc.mark)
			assert.True(t, changed)
			assert.Equal(t, tc.want, shown)
		})
	}
}

// FuzzMaskUserInfo is any text an address may be. What the function promises on any of it: an address with a host
// and user information is answered by one that parses to the same scheme, host, path, query and fragment, with
// the mark alone as its user information; every other address is answered as it was written, or not quoted at all.
func FuzzMaskUserInfo(f *testing.F) {
	for _, seed := range []string{
		"https://key@gateway.example/v1",
		"postgres://u:p@h:5432/db?sslmode=verify-full",
		"//u:p@h/a://b",
		"http://u:a@b@h/x",
		"https://u:p@[::1]:8443/a/b?x=1&y=%2A#f",
		"https://gateway.example/v1",
		"",
		"host=h password=secret",
		"http://u:p@/",
		"HTTPS://u@h",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, address string) {
		const mark = "***"
		shown, changed := MaskUserInfo(address, mark)
		u, err := url.Parse(address)
		switch {
		case address == "":
			if shown != "" || changed {
				t.Fatalf("an empty address was answered as %q, %v", shown, changed)
			}
		case err != nil || u.Host == "":
			if shown != notURL || !changed {
				t.Fatalf("an address that is no URL with a host was answered as %q, %v", shown, changed)
			}
		case u.User == nil:
			if shown != address || changed {
				t.Fatalf("an address without user information was answered as %q, %v", shown, changed)
			}
		default:
			got, err := url.Parse(shown)
			if err != nil || !changed || got.User == nil {
				t.Fatalf("the masked address does not parse or was not changed: %q, %v, %v", shown, changed, err)
			}
			if _, has := got.User.Password(); has || got.User.Username() != mark {
				t.Fatalf("the user information of %q is not the mark alone: %q", address, got.User)
			}
			if got.Scheme != u.Scheme || got.Host != u.Host || got.Path != u.Path || got.RawQuery != u.RawQuery || got.Fragment != u.Fragment {
				t.Fatalf("the masked address %q is not %q with its user information under the mark", shown, address)
			}
		}
	})
}
