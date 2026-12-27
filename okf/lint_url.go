package okf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// RuleURL names an external URL that does not answer. It is a warning (an error is non-conformance only), needs the
// network and so runs by the caller's word alone: LintOptions.URLClient, which `capsa lint --dir --check-urls`
// hands. Without a client the linter asks nothing. A finding names the URL without its query and without its
// fragment — a query may hold a token —, and never a response, a header or the error a request returned: the
// client's own error quotes the address it asked, query included.
const RuleURL = "CAPSA-W010"

// urlAskTimeout is how long one ask of a URL may take, whatever client the caller handed: a slower one is cut
// here, and a faster one — a test's — answers its own timeout first.
const urlAskTimeout = 10 * time.Second

// urlConcurrency is how many URLs are asked at a time.
const urlConcurrency = 8

// urlPlace is where an external URL is written: the file, its line, the field of the frontmatter it is the value
// of ("" for a link of the body), and the URL as a finding prints it — no fragment, no query. The query stands
// in key: two URLs that differ by it are two asks.
type urlPlace struct {
	path, field string
	line        int
	shown, key  string
}

// externalURL tells whether a value is a URL the rule asks: http or https, a host, and no credentials — such a
// URL is neither asked nor printed.
func externalURL(v string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(v))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil, false
	}
	return u, true
}

// urlOf makes a place of a value if it is an external URL: the key is the URL without its fragment, the shown
// form without its query too.
func urlOf(p, field string, line int, v string) (urlPlace, bool) {
	u, ok := externalURL(v)
	if !ok {
		return urlPlace{}, false
	}
	key := *u
	key.Fragment = ""
	shown := key
	shown.RawQuery, shown.ForceQuery = "", false
	return urlPlace{path: p, field: field, line: line, key: key.String(), shown: shown.String()}, true
}

// askURL queues an external URL for the check at the end of the lint. Nothing is collected without a client: the
// linter makes no network call and keeps no place.
func (f *fileLint) askURL(v, field string, line int) {
	if f.l.urlClient == nil {
		return
	}
	if p, ok := urlOf(f.p, field, line, v); ok {
		f.l.urls = append(f.l.urls, p)
	}
}

// urlVerdict is what one ask of a URL found; said is "" when the URL answers and the rule is silent.
type urlVerdict struct{ said string }

// checkURLs asks every external URL the concepts carry — once each, eight at a time — and reports, on every line
// a URL is written on, those that do not answer or answer 404, 410 or a 5xx. A 401, a 403, a 429 and a redirect
// that ends well are answers: the client follows a redirect itself, and what a URL redirects to is never written.
// The asks are under ctx: one that ends cancels every ask in flight, and none is started after it — the report then
// says nothing of the rule.
func (l *linter) checkURLs(ctx context.Context) {
	if len(l.urls) == 0 {
		return
	}
	keys := make([]string, 0, len(l.urls))
	at := make(map[string]int, len(l.urls))
	for _, p := range l.urls {
		if _, ok := at[p.key]; !ok {
			at[p.key] = len(keys)
			keys = append(keys, p.key)
		}
	}
	verdicts := make([]urlVerdict, len(keys))
	free := make(chan struct{}, urlConcurrency)
	var wg sync.WaitGroup
	for i, key := range keys {
		// An ask takes a seat, or is not made when the lint's context has ended while it waited for one.
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case free <- struct{}{}:
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-free }()
			verdicts[i] = askURL(ctx, l.urlClient, key)
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	for _, p := range l.urls {
		if v := verdicts[at[p.key]]; v.said != "" {
			what := "the link"
			if p.field != "" {
				what = "`" + p.field + "`"
			}
			l.emitf(RuleURL, p.path, p.line, "%s %s %s: a reader following it finds nothing", what, p.shown, v.said)
		}
	}
}

// askURL asks one URL, under ctx, by HEAD and, on 405 or 501, by GET. The error of a request is read by its
// class alone: a timeout, or anything else that keeps an answer from coming.
func askURL(ctx context.Context, c *http.Client, key string) urlVerdict {
	status, err := requestURL(ctx, c, http.MethodHead, key)
	if err == nil && (status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented) {
		status, err = requestURL(ctx, c, http.MethodGet, key)
	}
	if err != nil {
		if timedOut(err) {
			return urlVerdict{said: "did not answer in ten seconds"}
		}
		return urlVerdict{said: "cannot be reached"}
	}
	if status == http.StatusNotFound || status == http.StatusGone || status >= 500 {
		return urlVerdict{said: fmt.Sprintf("answers %d", status)}
	}
	return urlVerdict{}
}

// requestURL makes one request under the caller's context and the ask's own timeout. A body is dropped unread:
// nothing of an answer is kept.
func requestURL(ctx context.Context, c *http.Client, method, key string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, urlAskTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, key, http.NoBody)
	if err != nil {
		return 0, fmt.Errorf("okf: lint: url: %w", err)
	}
	req.Header.Set("User-Agent", "capsa-lint")
	resp, err := c.Do(req)
	if err != nil {
		return 0, fmt.Errorf("okf: lint: url: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// timedOut tells whether an error is a timeout: the deadline of the ask, or the client's own.
func timedOut(err error) bool {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}
