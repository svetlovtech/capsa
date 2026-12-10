package postgres

import "context"

// The grep: a literal lookup over a chunk's text, for `capsa eval` alone.

// EnsureSubstring answers nil and changes nothing. On the graph it built the engine's substring index; here the
// grep is one statement over the text, and no index is built for it: a trigram index is a third extension for an
// administrator to install. The method stays for its caller, which asks for the index before a grep.
func (s *Store) EnsureSubstring(context.Context) error { return nil }
