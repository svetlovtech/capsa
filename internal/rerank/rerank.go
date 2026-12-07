// Package rerank scores search candidates with a cross-encoder: the second
// stage of retrieval, after the vector search has picked the candidates and
// before anything is truncated to the requested limit. Any hosted or local
// provider with an HTTP rerank endpoint works; the three request shapes in
// use are the API values below.
package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// API is the request shape a provider expects.
type API string

const (
	// APIGeneric is `{model, query, documents, top_n}` with a bearer token:
	// OpenRouter, Jina, vLLM, Text Embeddings Inference.
	APIGeneric API = "generic"
	// APIVoyage is `{model, query, documents, top_k, truncation}` with an
	// x-api-key header.
	APIVoyage API = "voyage"
	// APICohere is `{model, query, documents:[{text}], top_n}` with a bearer
	// token.
	APICohere API = "cohere"
)

// Score is one reranked candidate: its position in the input and its
// relevance (higher is better; the scale is the provider's).
type Score struct {
	Index int
	Value float32
}

// Provider reranks texts for a query and returns the scores of the ones the
// provider kept, in the provider's order.
type Provider interface {
	Name() string
	Rerank(ctx context.Context, query string, texts []string) ([]Score, error)
}

// Config is a rerank endpoint.
type Config struct {
	// BaseURL is the API base the rerank route hangs off; empty means no
	// reranker.
	BaseURL string
	APIKey  string
	// Model is the provider's model name.
	Model string
	// API selects the request shape; "" means APIForHost of BaseURL.
	API API
	// Timeout bounds one call (30 s when zero).
	Timeout time.Duration
}

// providerDomains maps a request shape to the domains it is spoken on.
var providerDomains = map[API][]string{
	APIVoyage: {"voyageai.com"},
	APICohere: {"cohere.com", "cohere.ai"},
}

// APIForHost guesses the request shape from the endpoint's host: a provider
// is recognised by its domain, which is the host itself or one of its
// subdomains — never a host that merely ends with the name (notvoyageai.com
// is somebody else, and must not be handed an x-api-key).
func APIForHost(baseURL string) API {
	host := strings.ToLower(hostOf(baseURL))
	for api, domains := range providerDomains {
		if slices.ContainsFunc(domains, func(d string) bool { return host == d || strings.HasSuffix(host, "."+d) }) {
			return api
		}
	}
	return APIGeneric
}

func hostOf(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// New builds the HTTP reranker of a configuration; nil (and no error) when
// no endpoint is configured.
func New(cfg *Config) (Provider, error) {
	if cfg == nil || strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, nil
	}
	u, err := endpointOf(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	api, err := shapeOf(cfg)
	if err != nil {
		return nil, err
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	return &httpProvider{
		base:   strings.TrimRight(u.String(), "/"),
		host:   u.Hostname(),
		key:    cfg.APIKey,
		model:  cfg.Model,
		api:    api,
		client: &http.Client{Timeout: timeout},
	}, nil
}

// endpointOf is the configured base URL, refused unless it is an http(s)
// URL with a host.
func endpointOf(baseURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("rerank base URL must be an http(s) URL, got %q", baseURL)
	}
	return u, nil
}

// shapeOf is the request shape: the configured one, else the one guessed
// from the endpoint's host; a named shape needs a model.
func shapeOf(cfg *Config) (API, error) {
	api := cfg.API
	if api == "" {
		api = APIForHost(cfg.BaseURL)
	}
	switch api {
	case APIGeneric, APIVoyage, APICohere:
	default:
		return "", fmt.Errorf("unknown rerank API %q (generic, voyage or cohere)", api)
	}
	if strings.TrimSpace(cfg.Model) == "" && api != APIGeneric {
		return "", errors.New("rerank model is required")
	}
	return api, nil
}

type httpProvider struct {
	base  string
	host  string // the endpoint's host, named in errors and, without a model, in Name
	key   string
	model string
	api   API
	// client bounds one call.
	client *http.Client
}

// Name is the model, or the host of an endpoint that serves whatever it
// serves (TEI, vLLM).
func (h *httpProvider) Name() string {
	if h.model != "" {
		return "rerank:" + h.model
	}
	return "rerank:" + h.host
}

// Rerank posts the query and the texts and returns the provider's scores.
func (h *httpProvider) Rerank(ctx context.Context, query string, texts []string) ([]Score, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	body, err := h.request(query, texts)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.base+"/rerank", body)
	if err != nil {
		return nil, fmt.Errorf("rerank request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if h.api == APIVoyage {
		req.Header.Set("x-api-key", h.key)
	} else if h.key != "" {
		req.Header.Set("Authorization", "Bearer "+h.key)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rerank %s: %w", h.host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("rerank response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rerank %s: status %d: %s", h.host, resp.StatusCode, snippet(raw))
	}
	scores, err := parse(raw)
	if err != nil {
		return nil, fmt.Errorf("rerank %s: %w", h.host, err)
	}
	return scores, nil
}

// request builds the body in the provider's shape: the generic one, with the
// keys a named shape replaces or adds (Voyage's bound is `top_k`, not `top_n`).
func (h *httpProvider) request(query string, texts []string) (io.Reader, error) {
	payload := map[string]any{"model": h.model, "query": query, "documents": texts, "top_n": len(texts)}
	switch h.api {
	case APIGeneric:
		// The payload as built: the generic shape is what the map already holds.
	case APIVoyage:
		delete(payload, "top_n")
		payload["top_k"] = len(texts)
		payload["truncation"] = true
	case APICohere:
		docs := make([]map[string]string, len(texts))
		for i, t := range texts {
			docs[i] = map[string]string{"text": t}
		}
		payload["documents"] = docs
		payload["return_documents"] = false
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("rerank body: %w", err)
	}
	return bytes.NewReader(b), nil
}

// item is one scored candidate in any of the response shapes.
type item struct {
	Index          *float64 `json:"index"`
	RelevanceScore *float64 `json:"relevance_score"`
	Score          *float64 `json:"score"`
}

// parse reads the three shapes in use: {"data":[...]}, {"results":[...]}
// and a bare array; a score is `relevance_score` or `score`.
func parse(raw []byte) ([]Score, error) {
	var envelope struct {
		Data    []item `json:"data"`
		Results []item `json:"results"`
	}
	envelopeErr := json.Unmarshal(raw, &envelope)
	items := envelope.Data
	if len(items) == 0 {
		items = envelope.Results
	}
	if len(items) == 0 && envelopeErr != nil {
		var arr []item
		if err := json.Unmarshal(raw, &arr); err != nil {
			return nil, fmt.Errorf("malformed response: %w", err)
		}
		items = arr
	}
	if len(items) == 0 {
		return nil, errors.New("no scores in the response")
	}
	out := make([]Score, 0, len(items))
	for _, it := range items {
		if s, ok := scoreOf(it); ok {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no scores in the response")
	}
	return out, nil
}

// scoreOf is one item's place and score; false when either is absent.
func scoreOf(it item) (Score, bool) {
	if it.Index == nil {
		return Score{}, false
	}
	v := it.RelevanceScore
	if v == nil {
		v = it.Score
	}
	if v == nil {
		return Score{}, false
	}
	return Score{Index: int(*it.Index), Value: float32(*v)}, true
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

// Compile-time check of the provider interface.
var _ Provider = (*httpProvider)(nil)
