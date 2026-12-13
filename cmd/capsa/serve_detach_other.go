//go:build !unix

package main

import "errors"

// serveState is what became of a start; none here.
type serveState struct {
	rec     serveRecord
	running bool
	log     string
}

// errServeNotBuilt: a server started in a session of its own was not built for this system, and was not
// measured on it. The system's own means start `capsa serve` here.
var errServeNotBuilt = errors.New("a server started in a session of its own is not built for this system — start capsa serve by the system's own means, and end it there")

func startServer(*cli) (serveState, error) { return serveState{}, errServeNotBuilt }

func stopServer(*cli) error { return errServeNotBuilt }
