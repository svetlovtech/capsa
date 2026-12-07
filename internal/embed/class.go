package embed

// Why an embeddings request failed: a class, never a message.

import (
	"context"
	"errors"
	"net/http"
)

// FailureClass names why an embeddings request failed: one of five, a fixed
// vocabulary the status answers and the console reads. A class and never a
// message — a provider's message can echo a key, or an address with a token
// in it, and nothing of it reaches a status answer, a console or a log line
// (AGENTS.md §5, rule 1).
type FailureClass string

// The five classes. The first four are matched on what came back; everything
// else is ClassOther.
const (
	// ClassUnauthorized: the endpoint refused the key (401, 403).
	ClassUnauthorized FailureClass = "unauthorized"
	// ClassTimeout: a request ran out of its time — the time a request
	// gets, the caller's, or the endpoint's own word that it did (408,
	// 504).
	ClassTimeout FailureClass = "timeout"
	// ClassUnreachable: the exchange did not complete — nothing answered:
	// a refused connection, a name that does not resolve, an answer cut
	// on its way back. Not a deadline: that is ClassTimeout.
	ClassUnreachable FailureClass = "unreachable"
	// ClassRefused: the endpoint answered a request it would not take — a
	// 4xx that is not the key's: a model it does not serve, a text it will
	// not take.
	ClassRefused FailureClass = "refused"
	// ClassOther: anything else — a 5xx, an answer that is not usable (a
	// wrong dimension, a body that does not parse), a caller that went
	// away, an error that is not the provider's.
	ClassOther FailureClass = "other"
)

// Classes is the vocabulary, whole: every value Classify answers for a
// failure. "" is no failure and is not among them.
var Classes = []FailureClass{ClassUnauthorized, ClassTimeout, ClassUnreachable, ClassRefused, ClassOther}

// Classify names the class of an error from Embed — the provider's own or
// one wrapped around it — and "" for none. The client's two errors are read
// by their kind, not by their text: a status is the endpoint's answer, and a
// transport error without a deadline is an exchange that did not complete.
// A cancellation is the caller's, not the provider's: ClassOther. An error
// Classify does not know is ClassOther — never a class guessed from its
// message.
func Classify(err error) FailureClass {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return ClassOther
	case errors.Is(err, context.DeadlineExceeded):
		return ClassTimeout
	}
	if failed, ok := errors.AsType[*failure](err); ok {
		return failed.class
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
	if _, cut := errors.AsType[*transportError](err); cut {
		return ClassUnreachable
	}
	return ClassOther
}

// failure is an error that is a class and nothing else — what Fake answers
// when it imitates a provider's failure. No message rides on it, so a test
// double cannot leak one where a class is promised.
type failure struct{ class FailureClass }

func (e *failure) Error() string { return "embed: provider failed: " + string(e.class) }
