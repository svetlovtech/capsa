package embed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dead is an exchange that ends without an answer: the transport returns the error and nothing else.
type dead struct{ err error }

func (d *dead) RoundTrip(*http.Request) (*http.Response, error) { return nil, d.err }

// kernelWordError is the kernel's refusal of a connection as a transport returns it, never a timeout.
type kernelWordError struct{ word string }

func (e *kernelWordError) Error() string   { return "dial tcp 10.0.0.1:443: connect: " + e.word }
func (e *kernelWordError) Timeout() bool   { return false }
func (e *kernelWordError) Temporary() bool { return false }

// The class is read off what came back through a real exchange, never off a message: a refused key, a request the
// endpoint would not take, a server error, an unusable answer, a closed port, an answer cut on its way back, a request out of time.
func TestClassNamesWhatCameBack(t *testing.T) {
	t.Run("the endpoint's answer", func(t *testing.T) {
		for status, class := range map[int]FailureClass{
			http.StatusUnauthorized: ClassUnauthorized, http.StatusForbidden: ClassUnauthorized,
			http.StatusBadRequest: ClassRefused, http.StatusNotFound: ClassRefused, http.StatusRequestEntityTooLarge: ClassRefused,
			http.StatusUnprocessableEntity: ClassRefused, http.StatusTooManyRequests: ClassRefused,
			http.StatusRequestTimeout: ClassTimeout, http.StatusGatewayTimeout: ClassTimeout,
			http.StatusInternalServerError: ClassOther, http.StatusServiceUnavailable: ClassOther,
		} {
			// Every attempt answers alike: what asking again can change is tried three times before its error is final.
			p, _, _ := api(t, map[int]int{1: status, 2: status, 3: status})
			_, err := p.Embed(t.Context(), []string{textOne}, Document)
			require.Error(t, err, "status %d", status)
			assert.Equal(t, class, Classify(err), "status %d", status)
		}
	})

	t.Run("an answer that is not usable", func(t *testing.T) {
		for name, body := range map[string]string{
			"a wrong dimension":            `{"data":[{"embedding":[1,0],"index":0}]}`,
			"a body that does not parse":   `{"data":[`,
			"a status 200 that says error": `{"error":{"message":"no model named m"}}`,
		} {
			p, _ := stub(t, body, 0)
			_, err := p.Embed(t.Context(), []string{textOne}, Document)
			require.Error(t, err, name)
			assert.Equal(t, ClassOther, Classify(err), name)
		}
	})

	t.Run("a closed port", func(t *testing.T) {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		url := "http://" + lis.Addr().String()
		require.NoError(t, lis.Close())
		p, err := NewOpenAI(&OpenAIConfig{BaseURL: url, Model: "m", Dim: 3, Attempts: 1})
		require.NoError(t, err)
		_, err = p.Embed(t.Context(), []string{textOne}, Document)
		require.Error(t, err)
		assert.Equal(t, ClassUnreachable, Classify(err))
	})

	t.Run("an exchange that did not complete", func(t *testing.T) {
		// The transport's own errors, as the client wraps them: an answer cut on its way back is not a deadline, and a
		// dial that ran out of its time is one.
		for name, tc := range map[string]struct {
			err   error
			class FailureClass
		}{
			"cut on its way back":    {io.ErrUnexpectedEOF, ClassUnreachable},
			"reset before an answer": {errors.New("read: connection reset by peer"), ClassUnreachable},
			"ran out of its time":    {context.DeadlineExceeded, ClassTimeout},
			"a dial out of its time": {&net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connect", Err: os.ErrDeadlineExceeded}}, ClassTimeout},
			"a connection refused":   {&net.OpError{Op: "dial", Net: "tcp", Err: &kernelWordError{word: "connection refused"}}, ClassUnreachable},
			"no route to the address": {&net.OpError{Op: "dial", Net: "tcp", Err: &kernelWordError{word: "no route to host"}},
				ClassUnreachable},
		} {
			_, err := stubbed(t, &dead{tc.err}, 2).Embed(t.Context(), []string{textOne}, Document)
			require.Error(t, err, name)
			assert.Equal(t, tc.class, Classify(err), name)
		}
	})

	t.Run("the caller, and what is not the provider's", func(t *testing.T) {
		assert.Equal(t, ClassOther, Classify(context.Canceled), "a cancellation is the caller's")
		assert.Equal(t, ClassTimeout, Classify(fmt.Errorf("embed pending chunks: %w", context.DeadlineExceeded)), "the caller's deadline is a request's time too")
		assert.Equal(t, ClassOther, Classify(errors.New("provider down")), "never a class guessed from a message")
		assert.Equal(t, FailureClass(""), Classify(nil))
	})

	t.Run("wrapped, as every caller wraps", func(t *testing.T) {
		p, _, _ := api(t, map[int]int{1: http.StatusUnauthorized})
		_, err := p.Embed(t.Context(), []string{textOne}, Document)
		require.Error(t, err)
		assert.Equal(t, ClassUnauthorized, Classify(fmt.Errorf("embed pending chunks: %w", err)))
	})
}

// The vocabulary is whole and closed: five classes, and every answer is one of them, so what a status answers of
// a failure is a class and can carry no message.
func TestClassIsOneOfFiveAndNeverAMessage(t *testing.T) {
	require.Len(t, Classes, 5)
	assert.ElementsMatch(t, []FailureClass{"unauthorized", "timeout", "unreachable", "refused", "other"}, Classes)
	for name, err := range map[string]error{
		"the key refused, its message echoing it": &statusError{status: http.StatusUnauthorized, message: "refused: sk-live-0123456789 is no key of ours"},
		"a closed port, its message naming it":    &transportError{err: errors.New(`dial tcp 10.0.0.1:443 (https://embeddings.internal/v1): connect: connection refused`)},
		"a server error":                          &statusError{status: http.StatusBadGateway, message: "upstream sk-live-0987654321 is down"},
		"a plain error":                           errors.New("anything at all"),
		"cancelled":                               context.Canceled,
	} {
		class := Classify(err)
		assert.Contains(t, Classes, class, name)
		for _, secret := range []string{"sk-live", "10.0.0.1", "secret", "user"} {
			assert.NotContains(t, string(class), secret, "%s: the class carries none of the message", name)
		}
	}
	assert.Equal(t, FailureClass(""), Classify(nil), "no failure is no class")
}

// A Fake with a class fails as the client would: the same class comes back, and it is one of the five.
func TestFakeAnswersAClass(t *testing.T) {
	for _, class := range Classes {
		f := NewFake(3)
		_, err := f.Embed(t.Context(), []string{textOne}, Document)
		require.NoError(t, err, class)
		f.Class = class
		_, err = f.Embed(t.Context(), []string{textOne}, Document)
		require.Error(t, err, class)
		assert.Equal(t, class, Classify(err))
	}
	f := NewFake(3)
	f.Class, f.Err = ClassTimeout, errors.New("the error comes first")
	_, err := f.Embed(t.Context(), []string{textOne}, Document)
	require.ErrorIs(t, err, f.Err)
}

// ClassError is a class and nothing else: Classify reads the class back.
func TestClassErrorIsAClassAndNothingElse(t *testing.T) {
	for _, class := range Classes {
		err := &ClassError{Class: class}
		require.Error(t, err, class)
		assert.Equal(t, class, Classify(err))
	}
}
