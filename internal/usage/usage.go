// Package usage counts what capsa asks of the providers it speaks to: an embeddings endpoint and a reranker. A client
// reports one Call per HTTP exchange once it has returned, and nothing here estimates a token: a provider that reports
// no usage has its calls counted and its tokens not.
package usage

import "net/url"

// Role is the provider a call went to: a small value, because a Call travels by value.
type Role uint8

const (
	// RoleEmbeddings is the embeddings endpoint.
	RoleEmbeddings Role = iota + 1
	// RoleRerank is the reranker.
	RoleRerank
)

// String is the role's name; a value that is neither has none.
func (r Role) String() string {
	switch r {
	case RoleEmbeddings:
		return "embeddings"
	case RoleRerank:
		return "rerank"
	}
	return ""
}

// Kind is what a call asked for: a small value, like Role.
type Kind uint8

const (
	// KindDocument is a batch of a concept's texts, sent to be embedded.
	KindDocument Kind = iota + 1
	// KindQuery is a query, sent to be embedded.
	KindQuery
	// KindSearch is a search's candidates, sent to be reranked.
	KindSearch
)

// String is the kind's name; a value that is neither has none.
func (k Kind) String() string {
	switch k {
	case KindDocument:
		return "document"
	case KindQuery:
		return "query"
	case KindSearch:
		return "search"
	}
	return ""
}

// Call is one HTTP exchange with a provider, reported by the client that sent it once it has returned. It carries
// names and counts, never a text. Host is the endpoint's host alone, so that the user info of an address never
// travels with a call.
type Call struct {
	Role  Role
	Kind  Kind
	Model string
	Host  string
	// Texts is how many texts the request carried.
	Texts int
	// Failed says the exchange gave no usable answer.
	Failed bool
	// Tokens is what the answer reported.
	Tokens int64
	// NoUsage says the answer reported no tokens.
	NoUsage bool
}

// Reporter receives the calls of a client.
type Reporter interface {
	Report(Call)
}

// Read is one concept's use as a process counts it: the concept's id, how many times it stood in an answer of the
// search by meaning (Vector) and by words (Words), and how many times it was read directly (Direct). An id and
// counts, never a text.
type Read struct {
	ConceptID int64
	Vector    int64
	Words     int64
	Direct    int64
}

// UnwrittenError is a read sink's answer when it wrote a part of what it was given and no more: Err is why it wrote no
// more, Reads the ones it left. A meter holds those again and no more — a figure grown once is not sent again.
type UnwrittenError struct {
	Err   error
	Reads []Read
}

func (u *UnwrittenError) Error() string { return "usage: " + u.Err.Error() }
func (u *UnwrittenError) Unwrap() error { return u.Err }

// Send reports a call to a reporter, which may be nil: nobody is told.
func Send(r Reporter, c Call) {
	if r != nil {
		r.Report(c)
	}
}

// HostOf is the host of an endpoint's address: hostname and port, never the user info, the path or the query, which
// may carry a password. An address that does not parse has no host; the address itself is never given back.
func HostOf(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return u.Host
}
