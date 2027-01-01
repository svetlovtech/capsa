package httpx

import (
	"net/url"
	"strings"
)

// A door that quotes an address — the configuration's show and export, the doctor's report, a refusal of the
// reranker's address, the installer's summary — quotes it by one function, kept in this leaf: the doors share
// nothing else, and none of them imports another for it.

// notURL is what MaskUserInfo answers for a value it does not quote.
const notURL = "(not a URL)"

// MaskUserInfo is an address as a door may quote it: its scheme and its host alone. The user information — the user
// name and the password, the whole of it — stands under mark where the address carried one: a user name goes as a
// password does, since a key is written as the user name (https://<key>@host) as often as the password, and nothing
// in an address tells a key from a role. A path, a query and a fragment are never quoted: a key travels in them as
// well, and no parameter's name tells it from a setting. changed says whether user information stood to put under the
// mark; the rest goes without a word. An empty address is nobody's. A URL with a host is the only form that is ever
// quoted: anything else may hold a secret in a form nothing here parses, and is answered as not a URL. The mark is
// the caller's — *** in what is shown, a placeholder in a redacted export — and is written as it is given, so every
// door quotes one address alike.
func MaskUserInfo(address, mark string) (shown string, changed bool) {
	if address == "" {
		return "", false
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return notURL, true
	}
	// The authority follows the scheme's ://, or // alone without a scheme, and ends at the path, the query or the
	// fragment, none of which is quoted. The parser splits it at its last @ — the user information before, the host
	// after — so an authority without one has none to mask.
	start := len(u.Scheme) + len("://")
	if u.Scheme == "" {
		start = len("//")
	}
	authority := address[start:]
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return address[:start] + authority, false
	}
	// The address is cut where the user information stood and is joined again around the mark: the host is not
	// encoded a second time, so it is quoted as it was written.
	return address[:start] + mark + authority[at:], true
}
