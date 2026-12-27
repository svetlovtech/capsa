package okf

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A lint's URL asks end with the caller's context: the ones in flight are cut, none is started after it, and the
// report says nothing of the rule. The server is the test's own, on the loopback: its handler holds every request
// until the client ends it. The interval the test bounds is under the ask's own timeout — ten seconds, which a
// cancelled lint must not wait for — with the margin a slow machine needs.
func TestLintURLsEndWithTheCallersContext(t *testing.T) {
	const margin = 5 * time.Second
	const asked = 3 * urlConcurrency // more URLs than seats: the rest wait for one
	arrived := make(chan struct{}, asked)
	ended := make(chan struct{}, asked)
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-stop:
		}
		ended <- struct{}{}
	}))
	t.Cleanup(func() { close(stop); srv.Close() })
	links := make([]string, 0, asked)
	for i := range asked {
		links = append(links, fmt.Sprintf("[x%d](%s/%d)", i, srv.URL, i))
	}
	b := &Bundle{Concepts: []*Concept{urlDoc(t, "concepts/held", "# Held\n\n"+strings.Join(links, " ")+"\n")}}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *LintReport, 1)
	go func() {
		rep, err := LintBundleWithContext(ctx, b, LintOptions{URLClient: srv.Client()})
		assert.NoError(t, err)
		done <- rep
	}()
	for range urlConcurrency {
		awaitSignal(t, arrived, margin, "an ask never reached the server")
	}
	cancel()
	select {
	case rep := <-done:
		require.NotNil(t, rep)
		for _, f := range rep.Findings {
			assert.NotEqual(t, RuleURL, f.Rule, "a URL is not cannot-be-reached because the lint stopped asking")
		}
	case <-time.After(margin):
		t.Fatal("the lint outlived its context: an ask waited for its own timeout")
	}
	for range urlConcurrency {
		awaitSignal(t, ended, margin, "an ask outlived the lint")
	}
	select {
	case <-arrived:
		t.Fatal("an ask was sent after the lint's context ended")
	default:
	}
}

// awaitSignal waits for one signal of a channel the test's server or the lint sends, and fails the test when
// none comes within the bound.
func awaitSignal(t *testing.T, ch <-chan struct{}, bound time.Duration, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(bound):
		t.Fatal(what)
	}
}
