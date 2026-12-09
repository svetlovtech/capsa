// Package usage counts what capsa asks of the providers it speaks to: an embeddings endpoint and a reranker. A client
// reports one Call per HTTP exchange once it has returned, and nothing here estimates a token: a provider that reports
// no usage has its calls counted and its tokens not.
package usage

import "net/url"

// Role is the provider a call went to.
type Role string

const (
	// RoleEmbeddings is the embeddings endpoint.
	RoleEmbeddings Role = "embeddings"
	// RoleRerank is the reranker.
	RoleRerank Role = "rerank"
)

// Kind is what a call asked for.
type Kind string

const (
	// KindDocument is a batch of a concept's texts, sent to be embedded.
	KindDocument Kind = "document"
	// KindQuery is a query, sent to be embedded.
	KindQuery Kind = "query"
	// KindSearch is a search's candidates, sent to be reranked.
	KindSearch Kind = "search"
)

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
