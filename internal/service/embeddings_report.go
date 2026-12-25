package service

import "net/url"

// EmbeddingsNone is the note of an import's document when no embeddings endpoint is set.
const EmbeddingsNone = "none set - search is by words alone; nothing left this host"

// EmbeddingsReport is the `embeddings` object of an import's document: where the chunks' text went, and how
// many. With an endpoint its five keys stand, a zero counted; with none, `endpoint` is null and `note` says why.
type EmbeddingsReport struct {
	// Endpoint is the scheme and the host of the embeddings endpoint, "https://<host>": never its path, its
	// query or its key — the userinfo, where the address carries one, is ***. null when none is set.
	Endpoint *string `json:"endpoint"`
	// Model is the embeddings model's name as the provider gives it (CAPSA_EMBEDDINGS_MODEL); absent without an endpoint.
	Model string `json:"model,omitempty"`
	// Sent is how many chunks the run handed the provider: the vectors stored, the chunks it refused — each
	// tried alone — and the pictures stored. Absent without an endpoint.
	Sent *int `json:"sent,omitempty"`
	// Failed is how many of the sent the provider refused: they stay pending.
	Failed *int `json:"failed,omitempty"`
	// Pending is how many chunks of the bundle still wait for a vector: the import's own count, -1 when it
	// could not be listed.
	Pending *int `json:"pending,omitempty"`
	// Note stands when no endpoint is named, and says why.
	Note string `json:"note,omitempty"`
}

// ShowEndpoint is an address as an answer names it: the scheme and the host, the userinfo — where the
// address carries one — ***, and never the path or the query, where a key may travel. A value that is not an
// http(s) URL with a host is not echoed at all: ok is false and shown is "".
func ShowEndpoint(raw string) (shown string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	if u.User == nil {
		return u.Scheme + "://" + u.Host, true
	}
	return u.Scheme + "://***@" + u.Host, true
}

// EmbeddingsOf is the `embeddings` object of a run of this service: the endpoint as an answer names it and
// the model's name, or the note that none is set. The counts are the caller's, each counted once: pass is
// the indexing pass's own — what it handed the provider and what was refused — and pending is the stats',
// how many chunks of the bundle still wait. pass is nil when no pass ran: nothing was sent.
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
	sent, failed := pass.Embedded+pass.Failed+pass.Images, pass.Failed
	return EmbeddingsReport{Endpoint: &shown, Model: s.embedName(), Sent: &sent, Failed: &failed, Pending: &pending}
}
