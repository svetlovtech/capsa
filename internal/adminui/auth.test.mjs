import assert from 'node:assert/strict'
import { afterEach, test } from 'node:test'
import { api, onUnauthorized, setBearer } from './ui/src/api.js'

afterEach(() => { setBearer(''); onUnauthorized(() => {}) })

test('a token being validated stays separate from the open session', async (t) => {
  const requests = []
  let expired = 0
  onUnauthorized(() => expired++)
  setBearer('current')
  t.mock.method(globalThis, 'fetch', (url, options) => {
    requests.push({ url, ...options })
    return Promise.resolve(new Response('{}', { status: options.headers.Authorization === 'Bearer candidate' ? 401 : 200 }))
  })
  await assert.rejects(api.get('/api/admin/bundles', { token: 'candidate', session: false }), { status: 401 })
  await api.get('/api/admin/bundles')
  await api.get('/healthz')
  setBearer('')
  await api.get('/api/admin/me')
  assert.deepEqual(requests.map(r => r.headers.Authorization), ['Bearer candidate', 'Bearer current', undefined, undefined])
  assert.ok(requests.every(r => r.credentials === 'same-origin'))
  assert.equal(expired, 0)
})

test('a late unauthorized response for the previous token leaves the new session open', async (t) => {
  let finish
  let expired = 0
  onUnauthorized(() => expired++)
  t.mock.method(globalThis, 'fetch', () => new Promise(resolve => { finish = resolve }))
  setBearer('previous')
  const previous = api.get('/api/admin/status')
  setBearer('current')
  finish(new Response('{}', { status: 401 }))
  await assert.rejects(previous, { status: 401 })
  assert.equal(expired, 0)

  const current = api.get('/api/admin/status')
  finish(new Response('{}', { status: 401 }))
  await assert.rejects(current, { status: 401 })
  assert.equal(expired, 1)
})
