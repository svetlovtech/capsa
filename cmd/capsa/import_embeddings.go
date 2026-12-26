package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"strings"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/service"
)

// embeddingsServerNote is the `embeddings` note of an import that went to a server: the chunks are its
// worker's to embed, and the endpoint that takes them is the server's.
const embeddingsServerNote = "the chunks are the server's worker's to embed: the embeddings endpoint is the " +
	"server's, named in its log at its start"

// noteEmbeddings says on stderr, at an import's end, where the chunks' text went. With no endpoint the chunks
// wait — pending is how many — and `capsa stats` counts them: nothing left this host. With one away from the
// loopback and the private addresses, the provider that took the chunks is named by its host. The fallback
// (CAPSA_EMBEDDINGS_FALLBACK_URL) is asked for a batch the first address did not answer in a way that can
// change: when it was asked in this run and it is away too, its host stands beside the first's — alone, where
// the first is local. Asked, not answered: a text handed to the fallback left this host whatever came back. The
// count is the pass's, of every bundle's chunks it took. The hosts and the counts alone: never a key, never a
// userinfo, never a text.
func noteEmbeddings(w io.Writer, e service.EmbeddingsReport, raw, fallback string, fallbackAsked bool, pending int) {
	if e.Endpoint == nil {
		if e.Note == service.EmbeddingsNone {
			_, _ = fmt.Fprintf(w, "no embeddings endpoint configured (CAPSA_EMBEDDINGS_BASE_URL): %d chunks wait for a vector "+
				"and `capsa stats` counts them (pending_chunks); nothing left this host\n", pending)
		}
		return
	}
	if e.Sent == nil || *e.Sent == 0 {
		return
	}
	first, second := endpointIsLocal(raw), endpointIsLocal(fallback)
	switch {
	case fallbackAsked && !second && first:
		_, _ = fmt.Fprintf(w, "the text of some of %d chunks was sent to the fallback %s (CAPSA_EMBEDDINGS_FALLBACK_URL): "+
			"%s did not answer\n", *e.Sent, hostOf(fallback), hostOf(raw))
	case !first:
		_, _ = fmt.Fprintf(w, "the text of %d chunks was sent to %s (CAPSA_EMBEDDINGS_BASE_URL)", *e.Sent, hostOf(raw))
		if fallbackAsked && !second {
			_, _ = fmt.Fprintf(w, ", some of them to its fallback %s (CAPSA_EMBEDDINGS_FALLBACK_URL) where %s did not answer",
				hostOf(fallback), hostOf(raw))
		}
		_, _ = fmt.Fprintln(w)
	}
}

// hostOf is an address's host as a line names it: never its scheme, its path, its query or its userinfo, and
// "" for an address that does not parse.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// endpointIsLocal says whether an address is one nothing leaves the host by: a loopback or a private IP
// address, or a single-label service name — the doctor's rule of a local connection. A name with a dot is
// taken for one away from the host.
func endpointIsLocal(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(u.Hostname(), ".")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		return addr.IsLoopback() || addr.IsPrivate()
	}
	return !strings.Contains(host, ".")
}

// logEmbeddings says at a server's start where the chunks' text goes: the embeddings endpoint's scheme and
// host, and the model's name — or that none is set. Where a fallback (CAPSA_EMBEDDINGS_FALLBACK_URL) is set its
// scheme and host stand on the same line: the worker may send a batch there. One line at INFO, in the structured
// form of the server's start; the hosts and the name alone, never a key — a userinfo is ***.
func logEmbeddings(ctx context.Context, logger *slog.Logger, cfg *capsa.Config) {
	const setting = "CAPSA_EMBEDDINGS_BASE_URL"
	if cfg.EmbeddingsBaseURL == "" {
		logger.InfoContext(ctx, "capsa: no embeddings endpoint is set", "search", "by words alone", "setting", setting)
		return
	}
	shown, ok := service.ShowEndpoint(cfg.EmbeddingsBaseURL)
	if !ok {
		shown = "(not an http(s) URL with a host)"
	}
	attrs := []any{"endpoint", shown, "model", cfg.EmbeddingsModel, "setting", setting}
	if mirror, ok := service.ShowEndpoint(cfg.EmbeddingsFallbackURL); ok {
		attrs = append(attrs, "fallback", mirror, "fallback_setting", "CAPSA_EMBEDDINGS_FALLBACK_URL")
	}
	logger.InfoContext(ctx, "capsa: embeddings endpoint", attrs...)
}
