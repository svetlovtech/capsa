package store

import (
	"context"
	"errors"
)

// Close releases the store's connections to the server: a process's end. A store built over no client has none.
func (r *Repo) Close() error {
	if r.client == nil {
		return nil
	}
	return r.client.Close() //nolint:wrapcheck // the client's own error is the connection's, and it is not a boundary of content
}

// errNotReady is the probe's answer of a server that answers but is not open.
var errNotReady = errors.New("the server answers but is not ready")

// Ping asks the server whether it answers and its storage is open: the door's own probe.
func (r *Repo) Ping(ctx context.Context) error {
	h, err := r.client.Reach(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the client's own error is the connection's
	}
	if !h.Ready || h.Storage != "open" {
		return errNotReady
	}
	return nil
}
