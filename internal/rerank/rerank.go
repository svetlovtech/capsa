// Package rerank scores search candidates with a cross-encoder: the second stage of retrieval, after the vector search and before the cut to the requested limit.
package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/usage"
)

// API is the request shape a provider expects.
type API string

const (
	// APIGeneric is `{model, query, documents, top_n}` with a bearer token: OpenRouter, Jina, vLLM, TEI.
	aPIGeneric API = "generic"
	// APIVoyage is `{model, query, documents, top_k, truncation}` with an x-api-key header.
	APIVoyage API = "voyage"
	// APICohere is `{model, query, documents:[{text}], top_n}` with a bearer token.
	APICohere API = "cohere"
)

// Score is one reranked candidate: its position in the input and its relevance (higher is better; the scale is the provider's).
type Score struct {
	Index int
	Value float32
}

// Provider reranks texts for a query and returns the scores of the ones the provider kept, in the provider's order.
type Provider interface {
	Name() string
	Rerank(ctx context.Context, query string, texts []string) ([]Score, error)
}

// Config is a rerank endpoint.
type Config struct {
	// BaseURL is the API base the rerank route hangs off; empty means no reranker.
	BaseURL string
	APIKey  string
	// Model is the provider's model name.
	Model string
	// API selects the request shape; "" means APIForHost of BaseURL.
	API API
	// Timeout bounds one call (DefaultTimeout when zero).
	Timeout time.Duration
	// Report receives one usage.Call per HTTP exchange, after it has returned — answered or failed; nil counts nothing.
	Report usage.Reporter
}

// DefaultTimeout is how long one reranker call gets when no setting names it (CAPSA_RERANK_TIMEOUT_SECONDS, 30 by default).
const DefaultTimeout = 30 * time.Second

// noRedirect makes a 3xx an answer like any other: the endpoint's Location is never followed.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

var providerDomains = map[API][]string{
	APIVoyage: {"voyageai.com"},
	APICohere: {"cohere.com", "cohere.ai"},
}

// APIForHost guesses the request shape from the endpoint's host: the host itself or a subdomain of a provider's
// domain, never a host that merely ends with the name.
func APIForHost(baseURL string) API {
	host := strings.ToLower(hostOf(baseURL))
	for api, domains := range providerDomains {
		if slices.ContainsFunc(domains, func(d string) bool { return host == d || strings.HasSuffix(host, "."+d) }) {
			return api
		}
	}
	return aPIGeneric
}

func hostOf(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// New builds the HTTP reranker of a configuration; nil (and no error) when no endpoint is configured.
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
		timeout = DefaultTimeout
	}
	return &httpProvider{
		base:     strings.TrimRight(u.String(), "/"),
		host:     u.Hostname(),
		key:      cfg.APIKey,
		model:    cfg.Model,
		api:      api,
		client:   &http.Client{Timeout: timeout, CheckRedirect: noRedirect},
		meter:    cfg.Report,
		hostPort: usage.HostOf(cfg.BaseURL),
	}, nil
}

func endpointOf(baseURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("rerank base URL must be an http(s) URL, got %q", maskAddress(baseURL))
	}
	return u, nil
}

// maskAddress is an address with its password replaced by ***: the error that quotes a refused one reaches an
// operator, and a key may sit in its user info. The rest is quoted as it was given. One that does not parse is not
// quoted at all.
func maskAddress(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "(not a URL)"
	}
	if _, set := u.User.Password(); !set {
		return raw
	}
	if i := strings.Index(raw, u.User.String()); i >= 0 {
		return raw[:i] + url.User(u.User.Username()).String() + ":***" + raw[i+len(u.User.String()):]
	}
	u.User = url.UserPassword(u.User.Username(), "***")
	return u.String()
}

// shapeOf is the request shape, the configured one or the one guessed from the host; a named shape needs a model.
func shapeOf(cfg *Config) (API, error) {
	api := cfg.API
	if api == "" {
		api = APIForHost(cfg.BaseURL)
	}
	switch api {
	case aPIGeneric, APIVoyage, APICohere:
	default:
		return "", fmt.Errorf("unknown rerank API %q (generic, voyage or cohere)", api)
	}
	if strings.TrimSpace(cfg.Model) == "" && api != aPIGeneric {
		return "", errors.New("rerank model is required")
	}
	return api, nil
}

type httpProvider struct {
	base  string
	host  string // the endpoint's host: the name of an endpoint that serves whatever it serves
	key   string
	model string
	api   API
	// client bounds one call.
	client *http.Client
	// meter receives one call per exchange; nil counts nothing.
	meter usage.Reporter
	// hostPort is the endpoint's host alone, hostname and port, reported with every call.
	hostPort string
}

// Name is the model, or the host of an endpoint that serves whatever it serves (TEI, vLLM).
func (h *httpProvider) Name() string {
	if h.model != "" {
		return "rerank:" + h.model
	}
	return "rerank:" + h.host
}

// Rerank posts the query and the texts and returns the provider's scores. The exchange is counted once it has
// returned, answered or failed.
func (h *httpProvider) Rerank(ctx context.Context, query string, texts []string) ([]Score, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	raw, err := h.exchange(ctx, query, texts)
	if err != nil {
		h.report(len(texts), nil, err)
		return nil, err
	}
	scores, err := parse(raw)
	if err != nil {
		h.report(len(texts), raw, err)
		return nil, fmt.Errorf("rerank: %w", err)
	}
	h.report(len(texts), raw, nil)
	return scores, nil
}

// exchange posts the query and the texts and returns the body of an answer whose status is 200.
func (h *httpProvider) exchange(ctx context.Context, query string, texts []string) ([]byte, error) {
	body, err := h.request(query, texts)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.base+"/rerank", body)
	if err != nil {
		return nil, errors.New("rerank request: the base URL is not a URL")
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
		return nil, &exchangeError{err: err, timeout: timedOut(err)}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, &exchangeError{err: err, timeout: timedOut(err)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &statusError{status: resp.StatusCode}
	}
	return raw, nil
}

// statusError is an HTTP failure of the rerank route; its text is the status alone — never a byte of the answer,
// which may echo the texts or the key it was sent.
type statusError struct{ status int }

func (e *statusError) Error() string { return fmt.Sprintf("rerank: status %d", e.status) }

// exchangeError is an exchange that did not complete. Its text is a class, since the error it wraps carries the
// address whole; Unwrap keeps the cause for errors.Is.
type exchangeError struct {
	err     error
	timeout bool
}

func (e *exchangeError) Error() string {
	if e.timeout {
		return "rerank: timeout"
	}
	return "rerank: transport error"
}

func (e *exchangeError) Unwrap() error { return e.err }

// IsDown reports whether a reranker's failure is one time can change: an exchange that ran out of its time or did not
// complete — a connection refused or dropped — or a server error, 5xx. A 4xx is not down: the same refusal comes
// back as long as the configuration stands. A caller's cancellation is neither, and an answer of 200 capsa cannot
// use is capsa's verdict, not the endpoint's failure.
func IsDown(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if se, ok := errors.AsType[*statusError](err); ok {
		return se.status >= http.StatusInternalServerError
	}
	if timedOut(err) {
		return true
	}
	_, cut := errors.AsType[*exchangeError](err)
	return cut
}

// timedOut says whether an exchange ran out of its time: the client's own bound or a deadline in the chain.
func timedOut(err error) bool {
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// report counts one exchange: the usage of an answer is read in the provider's shape, and an answer without it
// counts under NoUsage. Nothing of the query or the texts is in a call.
func (h *httpProvider) report(texts int, raw []byte, err error) {
	if h.meter == nil {
		return
	}
	tokens, ok := tokensIn(raw, h.api)
	usage.Send(h.meter, usage.Call{Role: usage.RoleRerank, Kind: usage.KindSearch, Model: h.modelName(), Host: h.hostPort,
		Texts: texts, Failed: err != nil, Tokens: tokens, NoUsage: !ok})
}

// modelName is the model an endpoint serves, or its host when it names none: what a call is reported with.
func (h *httpProvider) modelName() string {
	return strings.TrimPrefix(h.Name(), "rerank:")
}

// request builds the body in the provider's shape, from the generic one (Voyage's bound is `top_k`, not `top_n`).
func (h *httpProvider) request(query string, texts []string) (io.Reader, error) {
	payload := map[string]any{"model": h.model, "query": query, "documents": texts, "top_n": len(texts)}
	switch h.api {
	case aPIGeneric:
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

type item struct {
	Index          *float64 `json:"index"`
	RelevanceScore *float64 `json:"relevance_score"`
	Score          *float64 `json:"score"`
}

// parse reads the three shapes in use: {"data":[...]}, {"results":[...]} and a bare array; a score is `relevance_score` or `score`.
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
			return nil, errors.New("malformed response")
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

// tokensIn reads the usage of an answer in the provider's shape. A provider that reports none — the bare array of TEI
// and vLLM among the generic — is counted without tokens. The fields, looked up in the providers' documentation:
//   - voyage: usage.total_tokens, "the total number of tokens used for computing the reranking" (2026-12-09);
//   - cohere: meta.tokens.input_tokens and output_tokens, "the number of tokens used as input to the model" (2026-12-09);
//   - generic: usage.total_tokens, an endpoint's own.
func tokensIn(raw []byte, api API) (int64, bool) {
	var out struct {
		Usage *struct {
			TotalTokens *int64 `json:"total_tokens"`
		} `json:"usage"`
		Meta *struct {
			Tokens *struct {
				InputTokens  *int64 `json:"input_tokens"`
				OutputTokens *int64 `json:"output_tokens"`
			} `json:"tokens"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, false
	}
	if api != APICohere {
		if out.Usage == nil || out.Usage.TotalTokens == nil {
			return 0, false
		}
		return *out.Usage.TotalTokens, true
	}
	if out.Meta == nil || out.Meta.Tokens == nil {
		return 0, false
	}
	in, outp := out.Meta.Tokens.InputTokens, out.Meta.Tokens.OutputTokens
	if in == nil && outp == nil {
		return 0, false
	}
	return countOf(in) + countOf(outp), true
}

// countOf is a count an answer may leave out, zero then.
func countOf(n *int64) int64 {
	if n == nil {
		return 0
	}
	return *n
}

// Compile-time check of the provider interface.
var _ Provider = (*httpProvider)(nil)
