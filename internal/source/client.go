package source

import (
	"net/http"
	"time"
)

// responseHeaderTimeout is how long a source waits for a provider's answer to begin: the headers. The body
// is not bounded by it — a file's stream is bounded by its context and by the connection's byte bound alone —
// so a file that needs longer than this to read lands whole.
const responseHeaderTimeout = 30 * time.Second

// NewClient answers the client a source talks by when Options names none: the default transport's own clone,
// waiting responseHeaderTimeout for the headers, and with no Client.Timeout — that one covers the reading of
// the body too, and cut a file that needed over thirty seconds at the read door. The clone is the source's:
// a setting changed on it is not seen by http.DefaultTransport.
func NewClient() *http.Client {
	t := &http.Transport{}
	if d, ok := http.DefaultTransport.(*http.Transport); ok {
		t = d.Clone()
	}
	t.ResponseHeaderTimeout = responseHeaderTimeout
	return &http.Client{Transport: t}
}
