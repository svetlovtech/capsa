package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// panicSink is a slog test handler: it keeps every record with its level and message.
type panicSink struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *panicSink) Enabled(context.Context, slog.Level) bool { return true }

func (h *panicSink) Handle(_ context.Context, r slog.Record) error { //nolint:gocritic // the slog.Handler signature
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r)
	return nil
}

func (h *panicSink) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *panicSink) WithGroup(string) slog.Handler      { return h }

func (h *panicSink) got() []slog.Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]slog.Record(nil), h.records...)
}

// The server's own error log goes through the command's slog logger: a panic in
// a handler, which net/http recovers per connection, arrives as one error
// record carrying the standard library's own words. The server is built by the
// same construction `capsa serve` runs, on the listener httptest made.
func TestServerErrorLogGoesThroughSlog(t *testing.T) {
	const panicText = "the test's own marker"
	sink := &panicSink{}
	c := &cli{}
	c.cfg.HTTPAddr = "127.0.0.1:0" // httptest listens on its own; the field stands where the serve's stands
	c.logger = slog.New(sink)

	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(panicText) })
	ts := httptest.NewUnstartedServer(handler)
	ts.Config = newHTTPServer(c, handler)
	ts.Start()
	defer ts.Close()

	// A panicking handler writes no response: net/http closes the connection, and the client
	// reads an error or a 500. The record the test asks of is the server's own.
	resp, err := ts.Client().Get(ts.URL)
	if err == nil {
		_ = resp.Body.Close()
	}

	records := sink.got()
	require.Len(t, records, 1, "the server's own log carries the panic's trace alone")
	assert.Equal(t, slog.LevelError, records[0].Level)
	assert.Contains(t, records[0].Message, "http: panic serving")
	assert.Contains(t, records[0].Message, panicText)
}
