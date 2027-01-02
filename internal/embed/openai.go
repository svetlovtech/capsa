package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/usage"
)

// OpenAIConfig configures an OpenAI-compatible /embeddings endpoint (OpenRouter, Ollama's OpenAI layer, vLLM).
type OpenAIConfig struct {
	// BaseURL is the API base, e.g. https://openrouter.ai/api/v1.
	BaseURL string
	APIKey  string
	Model   string
	// Dim is the stored vector size; sent as `dimensions` (MRL models).
	Dim int
	// QueryPrefix and DocPrefix are put before every text of that kind: Qwen3-Embedding expects an instruction before a query.
	QueryPrefix string
	DocPrefix   string
	// InputType sends input_type "query" / "document": Perplexity's embeddings refuse to answer without it.
	InputType bool
	// DataCollection is OpenRouter's provider.data_collection: "deny" asks that the text go only to providers that do not
	// collect user data. Empty sends nothing, since another endpoint may refuse a field it does not know; it is a request, not a guarantee.
	DataCollection string
	// Batch is the number of texts per request (0 = 64).
	Batch int
	// Timeout is how long one request gets, the whole exchange (0 = DefaultTimeout); a request that runs out of it has its batch split (embedBatch).
	Timeout time.Duration
	// Client overrides the HTTP client (nil = Timeout applied).
	Client *http.Client
	// Attempts is how many times a request that failed in a way that can change is tried, with backoff, before its error is final (0 = 3); a failover's second endpoint takes 1.
	Attempts int
	// Report receives one usage.Call per HTTP exchange, after it has returned — answered or failed; nil counts nothing.
	Report usage.Reporter
}

// OpenAI is a Provider over an OpenAI-compatible embeddings API.
type OpenAI struct {
	cfg    OpenAIConfig
	client *http.Client
	// host is the endpoint's host alone, hostname and port, reported with every call.
	host string
	// backoff is the base wait between retries.
	backoff time.Duration
	// after is the timer the wait between two attempts goes by, time.After; a test of the package replaces it with a
	// clock of its own, as it does backoff.
	after func(time.Duration) <-chan time.Time
	// attempts is OpenAIConfig.Attempts, the default applied.
	attempts int
}

const (
	defaultBatch = 64
	maxAttempts  = 3
)

// DefaultTimeout is how long one embeddings request gets when no setting names it (CAPSA_EMBEDDINGS_TIMEOUT_SECONDS, 30 by default).
const DefaultTimeout = 30 * time.Second

// noRedirect makes a 3xx an answer like any other: the endpoint's Location is never followed.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// NewOpenAI validates the configuration and returns the provider.
func NewOpenAI(cfg *OpenAIConfig) (*OpenAI, error) {
	// The predicates read the address and the model as written - each trims once; the two lines after are that same trim,
	// kept on every path as it stood.
	base, model := cfg.BaseURL, cfg.Model
	cfg.BaseURL = strings.TrimSuffix(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.Model = strings.TrimSpace(cfg.Model)
	switch {
	case requireBaseURL(base) != nil:
		return nil, fmt.Errorf("embed: %w", errBaseURLRequired)
	case requireModel(model) != nil:
		return nil, fmt.Errorf("embed: %w", ErrModelRequired)
	case cfg.Dim <= 0:
		return nil, errors.New("embed: embeddings dimension must be positive")
	case requireDataCollection(cfg.DataCollection) != nil:
		return nil, fmt.Errorf("embed: %w, got %q", ErrDataCollection, cfg.DataCollection)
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
	// Whoever built the client, a redirect is not followed: the texts and the key reach the address named and no other.
	cfg.Client.CheckRedirect = noRedirect
	attempts := cfg.Attempts
	if attempts <= 0 {
		attempts = maxAttempts
	}
	return &OpenAI{cfg: *cfg, client: cfg.Client, backoff: time.Second, after: time.After, attempts: attempts, host: usage.HostOf(cfg.BaseURL)}, nil
}

// Name identifies the provider by its model.
func (p *OpenAI) Name() string { return p.cfg.Model }

// Dim returns the stored vector size.
func (p *OpenAI) Dim() int { return p.cfg.Dim }

// Timeout is how long one of this provider's requests gets, the default applied.
func (p *OpenAI) Timeout() time.Duration { return p.cfg.Timeout }

// DenyDataCollection is the one value of DataCollection: OpenRouter's provider.data_collection "deny".
const DenyDataCollection = "deny"

type embeddingsRequest struct {
	Model      string        `json:"model"`
	Input      []string      `json:"input"`
	Dimensions int           `json:"dimensions"`
	InputType  *string       `json:"input_type,omitempty"`
	Provider   *providerPref `json:"provider,omitempty"`
}

type providerPref struct {
	DataCollection string `json:"data_collection"`
}

type embeddingItem struct {
	Embedding []float32 `json:"embedding"`
	Index     int       `json:"index"`
}

type embeddingsResponse struct {
	Data  []embeddingItem `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	// Usage is the answer's, as OpenAI's CreateEmbeddingResponse names it: prompt_tokens and total_tokens, both required
	// (openai-openapi, looked up 2026-12-09).
	Usage *embeddingsUsage `json:"usage"`
}

// embeddingsUsage is what an embeddings answer reports of the tokens its texts took.
type embeddingsUsage struct {
	PromptTokens int64 `json:"prompt_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
}

// Embed sends the texts in batches, with the kind's prefix, and returns one vector per text in order. A rate
// limit, a server error or an exchange that did not complete is retried with backoff; anything else is final at
// once. A request that runs out of time has its batch split in halves, down to one text (embedBatch).
func (p *OpenAI) Embed(ctx context.Context, texts []string, kind Kind) ([][]float32, error) {
	prefix := p.cfg.DocPrefix
	if kind == Query {
		prefix = p.cfg.QueryPrefix
	}
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += p.cfg.Batch {
		end := min(start+p.cfg.Batch, len(texts))
		batch := make([]string, 0, end-start)
		for _, t := range texts[start:end] {
			batch = append(batch, prefix+t)
		}
		vecs, err := p.embedBatch(ctx, batch, kind)
		if err != nil {
			requests.With(outcomeFailed).Inc()
			return nil, fmt.Errorf("embed %d..%d of %d with %s: %w", start, end, len(texts), p.cfg.Model, err)
		}
		requests.With(outcomeStored).Inc()
		out = append(out, vecs...)
	}
	return out, nil
}

// embedBatch embeds one batch within the time a request gets: a request that runs out of time is not asked
// again as it was, since the same texts take the same time. The batch is split in halves, down to one text. A
// single text that still runs out of time keeps the retries of any exchange that did not complete; a caller whose
// own deadline has passed gets the error at once.
func (p *OpenAI) embedBatch(ctx context.Context, batch []string, kind Kind) ([][]float32, error) {
	vecs, err := p.request(ctx, batch, kind)
	if err == nil || !ranOutOfTime(ctx, err, len(batch)) {
		return vecs, err
	}
	half := len(batch) / 2
	requests.With(outcomeSplit).Inc()
	first, err := p.embedBatch(ctx, batch[:half], kind)
	if err != nil {
		return nil, err
	}
	second, err := p.embedBatch(ctx, batch[half:], kind)
	if err != nil {
		return nil, err
	}
	return append(first, second...), nil
}

// ranOutOfTime says whether a failed request has its batch split: a deadline, and not a dial or a handshake that
// timed out, which a smaller request would not fix.
func ranOutOfTime(ctx context.Context, err error, size int) bool {
	return size > 1 && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded)
}

// request posts one batch and retries what can change; a timeout is returned at once for embedBatch to split.
func (p *OpenAI) request(ctx context.Context, batch []string, kind Kind) ([][]float32, error) {
	inputType := "document"
	if kind == Query {
		inputType = "query"
	}
	body, err := p.requestBody(batch, inputType)
	if err != nil {
		return nil, err
	}
	return p.withRetries(ctx, len(batch), func() ([][]float32, error) { return p.post(ctx, body, len(batch), kind) })
}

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

// withRetries is the attempts of one request of either path: ask is the exchange — the text's or the pictures' —
// and want how many vectors it asked for. Under OneAttempt the request is asked once, whatever the configuration.
func (p *OpenAI) withRetries(ctx context.Context, want int, ask func() ([][]float32, error)) ([][]float32, error) {
	attempts := p.attempts
	if asksOnce(ctx) {
		attempts = 1
	}
	var lastErr error
	for attempt := range attempts {
		if attempt > 0 {
			wait := retryWait(lastErr, p.backoff, attempt)
			select {
			case <-ctx.Done():
				return nil, fmt.Errorf("embeddings cancelled: %w", ctx.Err())
			case <-p.after(wait):
			}
		}
		vecs, err := ask()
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

// retryWait is how long the next attempt waits: the backoff doubled by the attempt, never under a Retry-After the endpoint named (at most ten seconds of it).
func retryWait(lastErr error, backoff time.Duration, attempt int) time.Duration {
	wait := backoff * time.Duration(1<<(attempt-1))
	if re, ok := errors.AsType[*statusError](lastErr); ok && re.retryAfter > 0 {
		if ra := min(re.retryAfter, 10*time.Second); ra > wait {
			wait = ra
		}
	}
	return wait
}

// Retryable reports whether asking again can change the outcome: a rate limit, a server error, a wrong number of
// vectors, an exchange that did not complete. Anything else is final: the same answer came back after every backoff.
func Retryable(err error) bool {
	if se, ok := errors.AsType[*statusError](err); ok {
		return se.retryable
	}
	_, cut := errors.AsType[*transportError](err)
	return cut
}

// IsDown reports whether a provider's failure is one time can change: an exchange that ran out of its time or did
// not complete — a connection refused or dropped — or a server error, 5xx. A 4xx is not down: the same refusal
// comes back as long as the configuration stands. A caller's cancellation is neither.
func IsDown(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if se, ok := errors.AsType[*statusError](err); ok {
		return se.status >= 500
	}
	_, cut := errors.AsType[*transportError](err)
	return cut
}

// statusError is an HTTP failure; retryable marks 429 and 5xx. message is capsa's own sentence or none: no byte
// of the answer, which may echo the texts or the key it was sent.
type statusError struct {
	status     int
	message    string
	retryAfter time.Duration
	retryable  bool
}

func (e *statusError) Error() string {
	if e.message == "" || e.status != http.StatusOK {
		return fmt.Sprintf("embeddings API status %d", e.status)
	}
	return "embeddings API: " + e.message
}

// transportError is an exchange that did not complete: no answer was given, so the next attempt is worth making. Its
// text is a class, since the error it wraps carries the address whole; Unwrap keeps the cause for errors.Is.
type transportError struct {
	err     error
	timeout bool
}

func (e *transportError) Error() string {
	if e.timeout {
		return "embeddings API: timeout"
	}
	return "embeddings API: transport error"
}

func (e *transportError) Unwrap() error { return e.err }

// TimedOut marks a call that ran out of the time its caller gave it in the place of a request's — the provider
// had a request's time and answered nothing in it — so that it reads as a request's own timeout does: the class
// timeout, down as one, the cause in its chain. A caller gives it only while its own context stands: a call the
// caller's end cut is not the provider's failure.
func TimedOut(cause error) error { return &transportError{err: cause, timeout: true} }

// timedOut says whether an exchange ran out of its time: the client's own bound or a deadline in the chain.
func timedOut(err error) bool {
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// post is one exchange with the endpoint, counted once it has returned — answered or failed.
func (p *OpenAI) post(ctx context.Context, body []byte, want int, kind Kind) ([][]float32, error) {
	// The cap follows the request: 64 vectors of 1024 floats come to about 1 MB, and a fixed 1 MiB cap truncated an
	// answer, whose cut JSON did not parse. Every float gets 32 bytes, plus slack.
	limit := int64(want)*int64(p.cfg.Dim)*32 + 1<<16
	x, err := p.send(ctx, body, limit)
	if err != nil {
		p.report(kind, want, nil, err)
		return nil, err
	}
	var out embeddingsResponse
	parseErr := json.Unmarshal(x.raw, &out)
	vecs, err := p.judge(x, out, parseErr, want)
	p.report(kind, want, out.Usage, err)
	return vecs, err
}

// report counts one exchange: a call of the kind's, failed when the exchange gave no usable answer. An answer
// without usage counts under NoUsage and adds no tokens. Nothing of the texts is in a call.
func (p *OpenAI) report(kind Kind, texts int, u *embeddingsUsage, err error) {
	k := usage.KindDocument
	if kind == Query {
		k = usage.KindQuery
	}
	call := usage.Call{Role: usage.RoleEmbeddings, Kind: k, Model: p.cfg.Model, Host: p.host, Texts: texts,
		Failed: err != nil, NoUsage: true}
	if u != nil {
		call.Tokens, call.NoUsage = max(u.PromptTokens, u.TotalTokens), false
	}
	usage.Send(p.cfg.Report, call)
}

// exchange is an answer once read: the body up to the cap, the status and the headers (a Retry-After among them).
type exchange struct {
	raw    []byte
	status int
	header http.Header
}

// send is the exchange; everything that went wrong before an answer could be judged comes back as a transportError.
func (p *OpenAI) send(ctx context.Context, body []byte, limit int64) (*exchange, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.BaseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("build request: the base URL is not a URL")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, &transportError{err: err, timeout: timedOut(err)}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, &transportError{err: err, timeout: timedOut(err)}
	}
	return &exchange{raw: raw, status: resp.StatusCode, header: resp.Header}, nil
}

// judge reads an answer once parsed: out is what of it the JSON gave, and parseErr why it did not parse.
func (p *OpenAI) judge(x *exchange, out embeddingsResponse, parseErr error, want int) ([][]float32, error) {
	if parseErr != nil && x.status == http.StatusOK {
		return nil, errors.New("embeddings API answer does not parse")
	}
	if x.status != http.StatusOK {
		return nil, p.statusError(x)
	}
	if out.Error != nil {
		return nil, &statusError{status: x.status, message: "the answer carries an error"}
	}
	// A 200 with fewer vectors than texts is a provider hiccup, not an answer: retryable, so that the next attempt lands elsewhere.
	if len(out.Data) != want {
		return nil, &statusError{status: x.status, retryable: true,
			message: fmt.Sprintf("embeddings API returned %d vectors for %d texts", len(out.Data), want)}
	}
	return p.vectors(out, want)
}

// statusError is the error of an answer whose status is not 200 — a 3xx among them, which is not followed; 429 and
// 5xx come back retryable, 429 with the wait its header names. The error names the status: the answer's body is the
// provider's and may echo what was sent.
func (p *OpenAI) statusError(x *exchange) error {
	se := &statusError{status: x.status}
	switch {
	case x.status == http.StatusTooManyRequests:
		se.retryable = true
		if secs, perr := strconv.Atoi(x.header.Get("Retry-After")); perr == nil && secs > 0 {
			se.retryAfter = time.Duration(secs) * time.Second
		}
	case x.status >= 500:
		se.retryable = true
	}
	return se
}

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
