// The words of a token's webhook — run by `npm test` (node --test, no
// dependency). Every token and address below is invented for the test.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { REFUSED, maySetWebhook, mintWebhook, refusedWebhook, setBody, stateWords, webhookOf } from '../src/tokens-data.js'

// A token as GET /api/admin/tokens answers it, with its webhook.
const hooked = {
  id: 't1',
  name: 'agent',
  scopes: ['read'],
  bundle_ids: [],
  all_bundles: true,
  created_at: '2026-12-20T09:00:00Z',
  webhook: { host: 'hooks.example.com', secret: true, pending: 2, last_status: 0, given_up: 1 },
}

test('a token with no webhook reads null; a token with one reads the host alone and the counts — never a secret', () => {
  assert.equal(webhookOf({ id: 't0', name: 'plain', scopes: ['read'] }), null)
  assert.equal(webhookOf(null), null)
  assert.equal(webhookOf({ webhook: { secret: true } }), null, 'no host: no webhook to show')
  const w = webhookOf(hooked)
  assert.deepEqual(w, { host: 'hooks.example.com', secret: true, waiting: 2, status: 0, failingSince: null, givenUp: 1 })
  assert.equal('secret' in w && typeof w.secret, 'boolean')
  assert.equal(JSON.stringify(w).includes('sk-'), false)
})

test('a count that is not a non-negative number reads zero; a secret that is not true reads false', () => {
  const w = webhookOf({ webhook: { host: 'h.example', secret: 'yes', pending: -1, last_status: 'x', given_up: null } })
  assert.deepEqual(w, { host: 'h.example', secret: false, waiting: 0, status: 0, failingSince: null, givenUp: 0 })
})

test('the state words: failing with the receiver’s status, what waits, what was given up, and «quiet» at rest', () => {
  assert.equal(stateWords(null), '')
  assert.equal(stateWords({ failingSince: null, waiting: 0, status: 0, givenUp: 0 }), 'quiet')
  assert.equal(stateWords({ failingSince: null, waiting: 1, status: 0, givenUp: 0 }), '1 change waiting')
  assert.equal(stateWords({ failingSince: null, waiting: 3, status: 0, givenUp: 2 }), '3 changes waiting, 2 given up')
  assert.equal(
    stateWords({ failingSince: '2026-12-20T09:00:00Z', waiting: 5, status: 503, givenUp: 1 }),
    'failing — the receiver answered 503, 5 changes waiting, 1 given up',
  )
  assert.equal(stateWords({ failingSince: '2026-12-20T09:00:00Z', waiting: 1, status: 0, givenUp: 0 }), 'failing — no answer, 1 change waiting')
})

test('the mint carries the address trimmed and nothing for an empty field; the PUT takes {url} or {} to clear', () => {
  assert.deepEqual(mintWebhook('  https://hooks.example.com/incoming '), { webhook: 'https://hooks.example.com/incoming' })
  assert.deepEqual(mintWebhook('   '), {})
  assert.deepEqual(mintWebhook(undefined), {})
  assert.deepEqual(setBody(' https://hooks.example.com/incoming '), { url: 'https://hooks.example.com/incoming' })
  assert.deepEqual(setBody(''), {})
})

test('a 400 of the address’s rule is read from its first words; any other answer is the page’s own error', () => {
  assert.match('invalid webhook address: the scheme must be https', REFUSED)
  assert.equal(refusedWebhook({ status: 400, detail: 'invalid webhook address: the scheme must be https' }), 'invalid webhook address: the scheme must be https')
  assert.equal(refusedWebhook({ status: 400, detail: 'invalid tool group: nope' }), null)
  assert.equal(refusedWebhook({ status: 403, detail: 'invalid webhook address: …' }), null)
  assert.equal(refusedWebhook(null), null)
})

test('the control is an administrator’s alone', () => {
  assert.equal(maySetWebhook({ role: 'admin', login: 'root' }), true)
  assert.equal(maySetWebhook({ role: 'user', login: 'ada' }), false)
  assert.equal(maySetWebhook(null), false)
})
