package store

// Close releases the store's connections to the server: a process's end. A store built over no client has none.
func (r *Repo) Close() error {
	if r.client == nil {
		return nil
	}
	return r.client.Close() //nolint:wrapcheck // the client's own error is the connection's, and it is not a boundary of content
}
