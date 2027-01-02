package service

import (
	"net/url"
	"strings"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// EmbeddingsNone is the note of an import's document when no embeddings endpoint is set.
const EmbeddingsNone = "none set - search is by words alone; nothing left this host"

// EmbeddingsReport is the `embeddings` object of an import's document: where the chunks' text went, and how
// many. With an endpoint its five keys stand, a zero counted, and `fallback` where the fallback answered; with
// none, `endpoint` is null and `note` says why.
type EmbeddingsReport struct {
	// Endpoint is the scheme and the host of the embeddings endpoint, "https://<host>": never its path, its
	// query or its key — the userinfo, where the address carries one, is ***. null when none is set.
	Endpoint *string `json:"endpoint"`
	// Fallback is the fallback's host (CAPSA_EMBEDDINGS_FALLBACK_URL) — a host alone: never its scheme, its path, its
	// query, its userinfo or its key. It stands when a fallback is set and this process counted its answer — a batch the
	// first address did not answer in a way that can change went to it and came back: the import's pass, or the server's
	// worker. Absent without a fallback, and until it answers one: asked and refused is asked, not answered.
	Fallback *string `json:"fallback,omitempty"`
	// Model is the embeddings model's name as the provider gives it (CAPSA_EMBEDDINGS_MODEL); absent without an endpoint.
	Model string `json:"model,omitempty"`
	// Sent is how many distinct chunks the run handed the provider — each once however many times a refused
	// batch asked for it alone: the vectors stored, the chunks it refused and the pictures sent among them,
	// and a chunk whose vector a later write set aside. Absent without an endpoint.
	Sent *int `json:"sent,omitempty"`
	// Failed is how many of the sent the provider refused: they stay pending.
	Failed *int `json:"failed,omitempty"`
	// Pending is how many chunks of the bundle still wait for a vector: the import's own count, -1 when it
	// could not be listed.
	Pending *int `json:"pending,omitempty"`
	// Note stands when no endpoint is named, and says why.
	Note string `json:"note,omitempty"`
}

// ShowEndpoint is an address as an answer names it: the scheme and the host, by the one rule of every door
// (httpx.MaskUserInfo) — the user information, where the address carries one, ***, and never the path or the query,
// where a key may travel. A value that is not an http(s) URL with a host is not echoed at all: ok is false and shown
// is "".
func ShowEndpoint(raw string) (shown string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	shown, _ = httpx.MaskUserInfo(raw, "***")
	return shown, true
}

// EmbeddingsOf is the `embeddings` object of a run of this service: the endpoint as an answer names it and
// the model's name, or the note that none is set. The counts are the caller's, each counted once: pass is
// the indexing pass's own — what it handed the provider and what was refused — and pending is the stats',
// how many chunks of the bundle still wait. The pass runs over every bundle's pending chunks, the imported
// one's among them: `sent` is the pass's figure, never one bundle's. pass is nil when no pass ran: nothing
// was sent.
func (s *Service) EmbeddingsOf(pass *IndexResult, pending int) EmbeddingsReport {
	if !s.HasEmbeddings() {
		return EmbeddingsReport{Note: EmbeddingsNone}
	}
	shown, ok := ShowEndpoint(s.cfg.EmbeddingsBaseURL)
	if !ok {
		return EmbeddingsReport{Note: "set, but its address is not an http(s) URL with a host: not shown"}
	}
	if pass == nil {
		pass = &IndexResult{}
	}
	sent, failed := pass.Sent, pass.Failed
	report := EmbeddingsReport{Endpoint: &shown, Model: s.embedName(), Sent: &sent, Failed: &failed, Pending: &pending}
	// The fallback is named from its answers, as the import's line names it from its asks: what the object says went
	// somewhere did go there. Its host is the provider's own, as the root built it.
	if fo := failoverOf(s.embed); fo != nil && s.FallbackAnswered() && bareHost(fo.Host) {
		host := fo.Host
		report.Fallback = &host
	}
	return report
}

// bareHost says whether a name is a host alone — a port and the brackets of an IPv6 address may stand in it — and
// never the rest of an address: no userinfo, no path, no query, no fragment.
func bareHost(host string) bool {
	return host != "" && !strings.ContainsAny(host, "@/?#")
}
