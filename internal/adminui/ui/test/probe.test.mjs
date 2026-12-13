// api.js's probe — the one request the reader makes itself — run by `npm test`
// (node --test, no dependency): what it answers of a door's answer, what it
// keeps of the body and what it tells the session. The fetch is the test's.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiError, onForbidden, onUnauthorized, probe } from '../src/api.js'

// answer stands for a Response of fetch: its headers by name, its body with
// the two ways probe touches it — cancelled, or read as text.
const answer = (status, headers, body, log) => ({
  ok: status < 400,
  status,
  headers: { get: (name) => headers[name] ?? null },
  body: { cancel: async () => log.push('cancel') },
  text: async () => {
    log.push('text')
    return body
  },
})

test('probe answers a door’s headers and keeps no body of a file that answered', async (t) => {
  const log = []
  const told = []
  onUnauthorized(() => told.push('ended'))
  onForbidden((res) => told.push(res.status))
  t.after(() => {
    delete globalThis.fetch
    onUnauthorized(() => {})
    onForbidden(() => {})
  })
  let asked
  globalThis.fetch = async (url, options) => {
    asked = { url, options }
    return answer(200, { 'Content-Type': 'application/pdf', 'Content-Length': '526425' }, 'the bytes', log)
  }
  const res = await probe('/api/admin/bundles/notes/files/abc')
  // Same-origin, with the session's cookie, as every request of the console.
  assert.deepEqual(asked, { url: '/api/admin/bundles/notes/files/abc', options: { credentials: 'same-origin' } })
  assert.deepEqual(res, { ok: true, status: 200, type: 'application/pdf', length: '526425', error: null })
  assert.deepEqual(log, ['cancel'])
  assert.deepEqual(told, [])

  // A refusal is read for its detail, as an ApiError, and the session is told.
  for (const [status, body, detail, toldNow] of [
    [404, '{"detail":"No file answers this hash."}', 'No file answers this hash.', 404],
    [403, '{"detail":"Not yours."}', 'Not yours.', 403],
    [401, '', 'HTTP 401.', 'ended'],
    [429, 'not json', 'HTTP 429.', undefined],
  ]) {
    log.length = 0
    told.length = 0
    globalThis.fetch = async () => ({ ...answer(status, { 'Retry-After': '60' }, body, log), headers: { get: (name) => (name === 'Retry-After' ? '60' : null) } })
    const refused = await probe('/api/admin/bundles/notes/files/abc')
    assert.equal(refused.ok, false)
    assert.equal(refused.status, status)
    assert.equal(refused.error.retryAfter, '60')
    assert.ok(refused.error instanceof ApiError, String(status))
    assert.equal(refused.error.status, status)
    assert.equal(refused.error.detail, detail)
    assert.deepEqual(log, ['text'])
    assert.deepEqual(told, toldNow === undefined ? [] : [toldNow], String(status))
  }

  // A request that reached no server, or whose answer broke off, is the
  // request's own ApiError — in the words api.js gives it.
  globalThis.fetch = async () => {
    throw new TypeError('fetch failed')
  }
  await assert.rejects(probe('/api/admin/bundles/notes/files/abc'), (err) => err instanceof ApiError && err.status === 0 && err.detail === 'The server may be down, or the tunnel closed.')
  told.length = 0
  globalThis.fetch = async () => ({ ok: false, status: 502, headers: { get: () => null }, text: async () => {
    throw new TypeError('terminated')
  } })
  await assert.rejects(probe('/api/admin/bundles/notes/files/abc'), (err) => err instanceof ApiError && err.status === 0)
  assert.deepEqual(told, [])

  // A 401 whose answer broke off before its detail could be read is still the
  // end of the session; a 404 and a 403 that broke off still ask for the
  // session's read again — told before the body is read, never after it.
  for (const [status, toldNow] of [[401, 'ended'], [404, 404], [403, 403]]) {
    told.length = 0
    globalThis.fetch = async () => ({ ok: false, status, headers: { get: () => null }, text: async () => {
      throw new TypeError('terminated')
    } })
    await assert.rejects(probe('/api/admin/bundles/notes/files/abc'), (err) => err instanceof ApiError && err.status === 0, String(status))
    assert.deepEqual(told, [toldNow], String(status))
  }
})
