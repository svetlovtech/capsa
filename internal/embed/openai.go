package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// OpenAIConfig configures an OpenAI-compatible /embeddings endpoint
// (OpenRouter, Ollama's OpenAI layer, vLLM, ...).
type OpenAIConfig struct {
	// BaseURL is the API base, e.g. https://openrouter.ai/api/v1.
	BaseURL string
	APIKey  string
	Model   string
	// Dim is the stored vector size; sent as `dimensions` (MRL models).
	Dim int
	// QueryPrefix and DocPrefix are put before every text of that kind:
	// Qwen3-Embedding expects an instruction before a query, e5 "query:" and
	// "passage:".
	QueryPrefix string
	DocPrefix   string
	// InputType sends input_type "query" / "document": Perplexity's
	// embeddings refuse to answer without it.
	InputType bool
	// DataCollection is OpenRouter's provider.data_collection: "deny" asks
	// that the text go only to providers that do not collect user data.
	// Empty sends nothing — other OpenAI-compatible endpoints may refuse a
	// field they do not know, so it is opt-in by setting, never by host. It
	// is a request to the providers, not a guarantee: OpenRouter says its
	// own data-policy tags are its best knowledge, not the providers' word.
	// (OpenRouter's embeddings page, read 2026-12-03.)
	DataCollection string
	// Batch is the number of texts per request (0 = 64).
	Batch int
	// Timeout is how long one request gets, the whole exchange from the
	// call to the last byte of the answer (0 = DefaultTimeout). A request
	// that runs out of it has its batch split in halves (embedBatch).
	Timeout time.Duration
	// Client overrides the HTTP client (nil = Timeout applied).
	Client *http.Client
	// Attempts is how many times a request that failed in a way that can
	// change is tried, with backoff, before its error is final (0 = 3). A
	// failover's second endpoint takes 1: it is the one more try.
	Attempts int
}

// OpenAI is a Provider over an OpenAI-compatible embeddings API.
type OpenAI struct {
	cfg    OpenAIConfig
	client *http.Client
	// backoff is the base wait between retries (tests shorten it).
	backoff time.Duration
	// attempts is OpenAIConfig.Attempts, the default applied.
	attempts int
}

const (
	defaultBatch = 64
	maxAttempts  = 3
)

// DefaultTimeout is how long one embeddings request gets when no setting
// names it: `CAPSA_EMBEDDINGS_TIMEOUT_SECONDS`, 30 by default.
const DefaultTimeout = 30 * time.Second

// NewOpenAI validates the configuration and returns the provider.
func NewOpenAI(cfg *OpenAIConfig) (*OpenAI, error) {
	cfg.BaseURL = strings.TrimSuffix(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.Model = strings.TrimSpace(cfg.Model)
	switch {
	case cfg.BaseURL == "":
		return nil, errors.New("embed: embeddings base URL is required")
	case cfg.Model == "":
		return nil, errors.New("embed: embeddings model is required")
	case cfg.Dim <= 0:
		return nil, errors.New("embed: embeddings dimension must be positive")
	case cfg.DataCollection != "" && cfg.DataCollection != DenyDataCollection:
		return nil, fmt.Errorf("embed: embeddings data collection must be %q or empty, got %q", DenyDataCollection, cfg.DataCollection)
	}
	if cfg.Batch <= 0 {
		cfg.Batch = defaultBatch
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: cfg.Timeout}
	}
	attempts := cfg.Attempts
	if attempts <= 0 {
		attempts = maxAttempts
	}
	return &OpenAI{cfg: *cfg, client: cfg.Client, backoff: time.Second, attempts: attempts}, nil
}

// Name identifies the provider by its model.
func (p *OpenAI) Name() string { return p.cfg.Model }

// Dim returns the stored vector size.
func (p *OpenAI) Dim() int { return p.cfg.Dim }

// Timeout is how long one of this provider's requests gets, the default
// applied.
func (p *OpenAI) Timeout() time.Duration { return p.cfg.Timeout }

// DenyDataCollection is the one value of DataCollection: OpenRouter's
// provider.data_collection "deny", the only routing preference capsa sends.
const DenyDataCollection = "deny"

type embeddingsRequest struct {
	Model      string        `json:"model"`
	Input      []string      `json:"input"`
	Dimensions int           `json:"dimensions"`
	InputType  *string       `json:"input_type,omitempty"`
	Provider   *providerPref `json:"provider,omitempty"`
}

// providerPref is OpenRouter's provider object, with the one preference
// capsa has a setting for.
type providerPref struct {
	DataCollection string `json:"data_collection"`
}

// embeddingItem is one vector of an embeddings answer.
type embeddingItem struct {
	Embedding []float32 `json:"embedding"`
	Index     int       `json:"index"`
}

type embeddingsResponse struct {
	Data  []embeddingItem `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Embed sends the texts in batches, with the kind's prefix, and returns one
// vector per text in order. A rate limit, a server error or an exchange that
// did not complete is retried with backoff; anything else is final and is
// returned at once — a client error (bad key, unknown model), or an answer
// that is not usable (a wrong dimension, a body that does not parse). A
// request that runs out of time has its batch split and is asked again in
// halves, down to one text (embedBatch).
func (p *OpenAI) Embed(ctx context.Context, texts []string, kind Kind) ([][]float32, error) {
	prefix, inputType := p.cfg.DocPrefix, "document"
	if kind == Query {
		prefix, inputType = p.cfg.QueryPrefix, "query"
	}
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += p.cfg.Batch {
		end := min(start+p.cfg.Batch, len(texts))
		batch := make([]string, 0, end-start)
		for _, t := range texts[start:end] {
			batch = append(batch, prefix+t)
		}
		vecs, err := p.embedBatch(ctx, batch, inputType)
		if err != nil {
			return nil, fmt.Errorf("embed %d..%d of %d with %s: %w", start, end, len(texts), p.cfg.Model, err)
		}
		out = append(out, vecs...)
	}
	return out, nil
}

// embedBatch embeds one batch within the time a request gets. A request that
// runs out of time is not asked again as it was — the same texts take the
// same time: the batch is split in halves and each half is asked on its own,
// down to one text. A local model on a CPU can answer a few chunks where it
// cannot answer sixty-four, and the smaller request fits the time. One text
// that still runs out of time keeps the retries of any exchange that did not
// complete; a caller whose own deadline has passed gets the error at once,
// since every smaller request would fail alike. Journal 022 is the record.
func (p *OpenAI) embedBatch(ctx context.Context, batch []string, inputType string) ([][]float32, error) {
	vecs, err := p.request(ctx, batch, inputType)
	if err == nil || !ranOutOfTime(ctx, err, len(batch)) {
		return vecs, err
	}
	half := len(batch) / 2
	first, err := p.embedBatch(ctx, batch[:half], inputType)
	if err != nil {
		return nil, err
	}
	second, err := p.embedBatch(ctx, batch[half:], inputType)
	if err != nil {
		return nil, err
	}
	return append(first, second...), nil
}

// ranOutOfTime says whether a failed request has its batch split: it ended
// with a timeout, the caller's context still lives, and there is more than
// one text to halve. Only a deadline counts — the client's own timeout, or
// a request's — not a dial or a handshake that timed out: an endpoint that
// cannot be reached is not answered faster by a smaller request, and it
// keeps the retries of an exchange that did not complete.
func ranOutOfTime(ctx context.Context, err error, size int) bool {
	return size > 1 && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded)
}

// request posts one batch and retries the failures worth retrying. A timeout
// the caller can split by halving the batch is returned at once: asking for
// the same texts again would run out of the same time.
func (p *OpenAI) request(ctx context.Context, batch []string, inputType string) ([][]float32, error) {
	body, err := p.requestBody(batch, inputType)
	if err != nil {
		return nil, err
	}
	return p.withRetries(ctx, body, len(batch))
}

// requestBody is the JSON of one batch: the model, the texts, the width, and
// the two fields the configuration asks for — input_type and, under the
// opt-in setting, the provider's data_collection.
func (p *OpenAI) requestBody(batch []string, inputType string) ([]byte, error) {
	req := embeddingsRequest{Model: p.cfg.Model, Input: batch, Dimensions: p.cfg.Dim}
	if p.cfg.InputType {
		req.InputType = &inputType
	}
	if p.cfg.DataCollection != "" {
		req.Provider = &providerPref{DataCollection: p.cfg.DataCollection}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("embeddings request: %w", err)
	}
	return body, nil
}

// withRetries asks the endpoint until the attempts run out, or until a
// failure comes back that asking again cannot change.
func (p *OpenAI) withRetries(ctx context.Context, body []byte, want int) ([][]float32, error) {
	var lastErr error
	for attempt := range p.attempts {
		if attempt > 0 {
			wait := retryWait(lastErr, p.backoff, attempt)
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("embeddings cancelled: %w", ctx.Err())
			case <-time.After(wait):
			}
		}
		vecs, err := p.post(ctx, body, want)
		if err == nil {
			return vecs, nil
		}
		lastErr = err
		if !Retryable(err) || ranOutOfTime(ctx, err, want) {
			return nil, err
		}
	}
	return nil, lastErr
}

// retryWait is how long the next attempt waits: the backoff doubled by the
// attempt, but never under a Retry-After the endpoint named (at most ten
// seconds of it).
func retryWait(lastErr error, backoff time.Duration, attempt int) time.Duration {
	wait := backoff * time.Duration(1<<(attempt-1))
	if re, ok := errors.AsType[*statusError](lastErr); ok && re.retryAfter > 0 {
		if ra := min(re.retryAfter, 10*time.Second); ra > wait {
			wait = ra
		}
	}
	return wait
}

// Retryable reports whether asking again can change the outcome: a rate
// limit,
// a server error, an answer with the wrong number of vectors, or an exchange
// that did not complete. Anything else is final — a client error, a wrong
// dimension, an index twice, a body that does not parse — and is returned at
// once: the same answer came back after every backoff.
func Retryable(err error) bool {
	if se, ok := errors.AsType[*statusError](err); ok {
		return se.retryable
	}
	_, cut := errors.AsType[*transportError](err)
	return cut
}

// statusError is an HTTP failure; retryable marks 429 and 5xx.
type statusError struct {
	status     int
	message    string
	retryAfter time.Duration
	retryable  bool
}

func (e *statusError) Error() string {
	if e.status == http.StatusOK {
		return "embeddings API: " + e.message
	}
	return fmt.Sprintf("embeddings API status %d: %s", e.status, e.message)
}

// transportError is an exchange that did not complete: the request never
// reached the provider, or the answer was cut on its way back. No answer was
// given, so the next attempt is worth making.
type transportError struct{ err error }

func (e *transportError) Error() string { return e.err.Error() }

func (e *transportError) Unwrap() error { return e.err }

func (p *OpenAI) post(ctx context.Context, body []byte, want int) ([][]float32, error) {
	// 64 vectors of 1024 floats come to about 1 MB of JSON text: a fixed
	// 1 MiB cap truncated the answer of a first import, the cut JSON did
	// not parse, and the client read that as "0 vectors". The cap follows
	// the request: every float gets 32 bytes, plus slack.
	limit := int64(want)*int64(p.cfg.Dim)*32 + 1<<16
	x, err := p.send(ctx, body, limit)
	if err != nil {
		return nil, err
	}
	return p.decode(x, want)
}

// exchange is what an exchange yields once it has been read: the body up to
// the cap, and the two things the judgement reads of the answer — the
// status and the headers, a Retry-After among them. The connection is
// closed before it is handed over.
type exchange struct {
	raw    []byte
	status int
	header http.Header
}

// send is the exchange: the request built and sent, the answer read up to
// the cap. Everything that went wrong before an answer could be judged — a
// request that could not be built, an exchange that did not complete, an
// answer cut on its way back — comes back as its own error, transport ones
// as a transportError: no answer was given, so the next attempt is worth
// making.
func (p *OpenAI) send(ctx context.Context, body []byte, limit int64) (*exchange, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.BaseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, &transportError{fmt.Errorf("call embeddings API: %w", err)}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, &transportError{fmt.Errorf("read embeddings response: %w", err)}
	}
	return &exchange{raw: raw, status: resp.StatusCode, header: resp.Header}, nil
}

// decode judges the answer: a status that is not 200 is the provider's
// error, a 200 that says error the same, a 200 with fewer vectors than
// texts a provider hiccup worth asking again, and a full 200 the vectors in
// the request's order.
func (p *OpenAI) decode(x *exchange, want int) ([][]float32, error) {
	var out embeddingsResponse
	if err := json.Unmarshal(x.raw, &out); err != nil && x.status == http.StatusOK {
		return nil, fmt.Errorf("embeddings API answer does not parse: %w", err)
	}
	if x.status != http.StatusOK {
		return nil, p.statusError(x, out)
	}
	if out.Error != nil {
		return nil, &statusError{status: x.status, message: truncate(out.Error.Message, 300)}
	}
	// A 200 with fewer vectors than texts is a provider hiccup, not an answer:
	// OpenRouter routes one model to several providers and one of them
	// sometimes answers an empty list. Retryable, so the next attempt lands
	// on another provider.
	if len(out.Data) != want {
		return nil, &statusError{status: x.status, retryable: true,
			message: fmt.Sprintf("embeddings API returned %d vectors for %d texts", len(out.Data), want)}
	}
	return p.vectors(out, want)
}

// statusError is the error of an answer whose status is not 200: the
// provider's message, or the body where it said nothing. 429 and 5xx come
// back retryable, 429 with the wait its header names.
func (p *OpenAI) statusError(x *exchange, out embeddingsResponse) error {
	message := ""
	if out.Error != nil {
		message = out.Error.Message
	}
	se := &statusError{status: x.status, message: truncate(message, 300)}
	switch {
	case x.status == http.StatusTooManyRequests:
		se.retryable = true
		if secs, perr := strconv.Atoi(x.header.Get("Retry-After")); perr == nil && secs > 0 {
			se.retryAfter = time.Duration(secs) * time.Second
		}
	case x.status >= 500:
		se.retryable = true
	}
	if se.message == "" {
		se.message = truncate(string(x.raw), 300)
	}
	return se
}

// vectors checks the answer's vectors: each index once, in the request's
// order, and each as wide as the model was asked for.
func (p *OpenAI) vectors(out embeddingsResponse, want int) ([][]float32, error) {
	slices.SortFunc(out.Data, func(a, b embeddingItem) int { return a.Index - b.Index })
	vecs := make([][]float32, want)
	for i, d := range out.Data {
		if i > 0 && d.Index == out.Data[i-1].Index {
			return nil, fmt.Errorf("embeddings API returned index %d twice", d.Index)
		}
		if len(d.Embedding) != p.cfg.Dim {
			return nil, fmt.Errorf("embeddings API returned %d dimensions, want %d (is `dimensions` supported by %s?)", len(d.Embedding), p.cfg.Dim, p.cfg.Model)
		}
		vecs[i] = d.Embedding
	}
	return vecs, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
