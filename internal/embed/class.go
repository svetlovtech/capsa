package embed

import (
	"context"
	"errors"
	"net/http"
)

// FailureClass names why an embeddings request failed, one of a fixed vocabulary of five; never a message, which can echo a key.
type FailureClass string

// The five classes; the first four are matched on what came back, everything else is ClassOther.
const (
	// ClassUnauthorized: the endpoint refused the key (401, 403).
	ClassUnauthorized FailureClass = "unauthorized"
	// ClassTimeout: a request ran out of its time — a deadline, the transport's own bound, a dial included — or
	// the endpoint's own word that it did (408, 504).
	ClassTimeout FailureClass = "timeout"
	// ClassUnreachable: the exchange did not complete and no time ran out: a connection refused, no route to
	// the address, an answer cut on its way back.
	ClassUnreachable FailureClass = "unreachable"
	// ClassRefused: a 4xx that is not the key's: a model it does not serve, a text it will not take.
	ClassRefused FailureClass = "refused"
	// ClassOther: anything else, a 5xx, an unusable answer, a caller that went away.
	ClassOther FailureClass = "other"
)

// Classes is the vocabulary, whole; "" is no failure and is not among them.
var Classes = []FailureClass{ClassUnauthorized, ClassTimeout, ClassUnreachable, ClassRefused, ClassOther}

// Classify names the class of an error from Embed and "" for none, by the kind of the error and never by its text.
// A cancellation is the caller's, not the provider's: ClassOther, as is an error Classify does not know.
func Classify(err error) FailureClass {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return ClassOther
	case errors.Is(err, context.DeadlineExceeded):
		return ClassTimeout
	}
	if failed, ok := errors.AsType[*ClassError](err); ok {
		return failed.Class
	}
	if se, ok := errors.AsType[*statusError](err); ok {
		switch {
		case se.status == http.StatusUnauthorized || se.status == http.StatusForbidden:
			return ClassUnauthorized
		case se.status == http.StatusRequestTimeout || se.status == http.StatusGatewayTimeout:
			return ClassTimeout
		case se.status >= 400 && se.status < 500:
			return ClassRefused
		}
		return ClassOther
	}
	if cut, ok := errors.AsType[*transportError](err); ok {
		if cut.timeout {
			return ClassTimeout
		}
		return ClassUnreachable
	}
	return ClassOther
}

// ClassError is an error that is a class and nothing else, so a test double cannot leak a message where a class is promised.
type ClassError struct {
	// Class is the failure's class.
	Class FailureClass
}

func (e *ClassError) Error() string { return "embed: provider failed: " + string(e.Class) }
