// The words of a token's webhook as pure functions over what the token
// routes answer — tried by `npm test`. A token may name a webhook: an https
// address capsa posts each change of the bundles the token may read to —
// identifiers alone, signed with a secret shown once (SECURITY.md, «Tokens»).
// A listing shows the host alone and the delivery's state; the secret never
// reaches it.

// The rule of the address, as the form's help says it — the service refuses
// the rest by name and never by value.
export const WEBHOOK_HELP =
  'Optional. An https address capsa posts each change of the bundles this token may read to — identifiers alone, signed. Loopback and private addresses are refused; the secret is shown once.'

// The words of the one dialog that shows a webhook's secret — at a mint and
// at a change alike.
export const SECRET_HELP =
  'The webhook’s signing secret, shown once: the receiver verifies each post’s X-Capsa-Signature with it. capsa cannot display it again.'

// A 400 of the address's rule begins so (service.ErrInvalidWebhook): the form
// keeps what was typed and says the rule under its own field.
export const REFUSED = /^invalid webhook address/

// refusedWebhook is the server's reason when a 400 is the address's rule, and
// null for any other answer: the page's error stands for that one.
export function refusedWebhook(err) {
  return err?.status === 400 && REFUSED.test(err.detail ?? '') ? err.detail : null
}

// mintWebhook is what the mint's POST carries under `webhook`: the address
// trimmed, and nothing at all for an empty field — a token with no webhook.
export function mintWebhook(text) {
  if (typeof text !== 'string' || text.trim() === '') return {}
  return { webhook: text.trim() }
}

// setBody is what PUT /api/admin/tokens/{id}/webhook takes: {url} for an
// address, and {} for an empty field — the clear.
export function setBody(text) {
  if (typeof text !== 'string' || text.trim() === '') return {}
  return { url: text.trim() }
}

// nonNegative reads a count: zero for anything the answer did not carry as a
// non-negative number.
const nonNegative = (n) => (Number.isFinite(n) && n >= 0 ? n : 0)

// webhookOf reads a token's `webhook` as the listing answers it: the host
// alone, whether a secret stands, the changes waiting, the receiver's last
// status, since when it fails and how many were given up — null for a token
// that names none. The secret itself is never a field here.
export function webhookOf(token) {
  const w = token?.webhook
  if (!w || typeof w.host !== 'string' || w.host === '') return null
  return {
    host: w.host,
    secret: w.secret === true,
    waiting: nonNegative(w.pending),
    status: nonNegative(w.last_status),
    failingSince: typeof w.failing_since === 'string' && w.failing_since !== '' ? w.failing_since : null,
    givenUp: nonNegative(w.given_up),
  }
}

// stateWords is the delivery's state in the console's own words, from what the
// listing says: failing first — with the receiver's last status when it gave
// one — then what waits and what was given up; a webhook at rest reads
// «quiet». The stamp of a failure is When's to render, beside these words.
export function stateWords(w) {
  if (!w) return ''
  const parts = []
  if (w.failingSince) parts.push(w.status ? `failing — the receiver answered ${w.status}` : 'failing — no answer')
  if (w.waiting > 0) parts.push(w.waiting === 1 ? '1 change waiting' : `${w.waiting} changes waiting`)
  if (w.givenUp > 0) parts.push(w.givenUp === 1 ? '1 given up' : `${w.givenUp} given up`)
  return parts.length ? parts.join(', ') : 'quiet'
}

// maySetWebhook: whether the page shows the control — an administrator's
// alone, as the route rules it (403 to a member's session).
export function maySetWebhook(me) {
  return Boolean(me) && me.role === 'admin'
}
