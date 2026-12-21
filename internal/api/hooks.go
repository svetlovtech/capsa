package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/source/dropbox"
)

// Dropbox's webhook — the provider's own call into capsa, the first inbound one (docs/files.md §3). The two
// routes are the table's open class: no bearer, no session, not loopback-only, on /api/v1 alone. The credential
// is the signature — X-Dropbox-Signature, the HMAC-SHA256 of the raw body under the application's secret — which
// the handler hands, with the body as it came, to the service: each connection of the provider verifies it before
// the body is read for the accounts it names, and the ones named are made due at once. The verification echoes the
// challenge the provider sends. Nothing of a body reaches a log line, an error or an answer, and a wake is no
// audit row: it says that something changed and never what.

// hookChallengeDoc is what the document says of the verification's answer.
const hookChallengeDoc = "The challenge of the query as it came: the body is the challenge alone, under text/plain, with X-Content-Type-Options: nosniff"

// hookRefusesDoc is what the document says the two operations refuse: a line the provider calls has no token,
// no scope and no bundle, so its refusals are the signature's and the body's alone.
const hookRefusesDoc = "403 a signature no connection's secret made, or a body naming no connection's account; 413 a body over 4 KiB"

// hookSignatureDoc is what the document says of the notification's required header: the credential of the line.
const hookSignatureDoc = "Required: the hex HMAC-SHA256 of the raw body under the application's secret of a connection — the signature is made of the bytes as they came, before any reading of them"

// mimeTextPlain is the media type of the verification's answer: the challenge, echoed.
const mimeTextPlain = "text/plain"

// maxChallengeBytes bounds the challenge echoed: the provider's is short, and an open route reflects no more
// than this of what a caller sends.
const maxChallengeBytes = 512

// hookNotifyBody is the shape of a notification as the provider sends it: the accounts alone. The handler does
// not decode it — the service reads the accounts after a connection's secret verified the signature — and the
// document describes it by this type.
type hookNotifyBody struct {
	ListFolder struct {
		Accounts []string `json:"accounts"`
	} `json:"list_folder"`
}

// hookWakeView is the notification's answer: how many connections were made due at once.
type hookWakeView struct {
	Woken int `json:"woken"`
}

// dropboxChallenge is the verification of the webhook: the provider asks once with a challenge and reads it back.
// The handler's work is the echo alone.
func (h *Handler) dropboxChallenge(w http.ResponseWriter, r *http.Request) {
	challenge := r.URL.Query().Get("challenge")
	if len(challenge) > maxChallengeBytes {
		httpx.WriteError(w, http.StatusBadRequest, "the challenge is over its bound")
		return
	}
	w.Header().Set("Content-Type", mimeTextPlain+"; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	//nolint:gosec // G705: the challenge is echoed as text/plain under nosniff — the provider's own value, and no markup is interpreted
	_, _ = io.WriteString(w, challenge)
}

// dropboxNotify takes a notification: the body is bounded before it is read, then read whole — the signature is
// made of these bytes — and handed to the service with the header as it came. A notification nothing verified is
// 403 and nothing changed; a body over the bound is 413 and is not interpreted.
func (h *Handler) dropboxNotify(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, dropbox.MaxNotificationBytes))
	if err != nil {
		if _, over := errors.AsType[*http.MaxBytesError](err); over {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "the notification's body is over its bound")
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "the notification's body could not be read")
		return
	}
	woken, err := h.svc.WakeConnections(r.Context(), dropbox.Name, body, r.Header.Get("X-Dropbox-Signature"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, hookWakeView{Woken: woken})
}
