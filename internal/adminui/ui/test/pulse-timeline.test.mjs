// The timeline's number on the Pulse — run by `npm test`. The cells are the
// server's count whenever the audit listing cannot count the window, and the
// listing's rows alone when they are the window's whole. A baseline is known by
// its answer — no row and a next_cursor: over several logs, a base in a
// database of its own, the listing opens at the heads and counts nothing — and
// never by an error or by a length. These pin the decision of loadPulse and
// what the timeline draws of it: the route's cells, as the route counted them.
// The module is Vite’s own build of a virtual entry, as pulse-by-day.test.mjs
// builds the block; the API is a stand-in for fetch that answers by the path
// asked and keeps what was asked.
import assert from 'node:assert/strict'
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { build } from 'vite'

const ui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

const ENTRY = `
import { createElement } from 'react'
import { renderToString } from 'react-dom/server'
import { Timeline, loadPulse } from '../../src/pulse.jsx'
export { loadPulse }
export function timeline(counts) {
  return renderToString(createElement(Timeline, { counts, day: null, onDay() {} }))
}
`

async function built(t) {
  const dir = mkdtempSync(path.join(ui, 'node_modules', '.pulse-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  writeFileSync(path.join(dir, 'globals.mjs'), 'globalThis.window = { location: { search: "" }, addEventListener() {}, removeEventListener() {} }\n')
  writeFileSync(path.join(dir, 'entry.mjs'), ENTRY)
  const out = path.join(dir, 'out')
  await build({ configFile: path.join(ui, 'vite.config.js'), root: ui, logLevel: 'silent', build: { ssr: path.join(dir, 'entry.mjs'), outDir: out, emptyOutDir: true, minify: false } })
  const file = readdirSync(out).find((name) => name.endsWith('.js') || name.endsWith('.mjs'))
  return import(pathToFileURL(path.join(out, file)).href)
}

// Every day, actor and row below is invented for the test.
const KIND = 'concept.put'
// A window of seven days that ends on 2026-03-15, counted by a rule.
const routeDays = (rule) =>
  Array.from({ length: 7 }, (_, i) => {
    const at = Date.UTC(2026, 2, 15) - (6 - i) * 86400000
    const n = rule(i)
    return { day: new Date(at).toISOString().slice(0, 10), kinds: n ? { [KIND]: n } : {}, total: n }
  })
// The route's answer: the change feed counted by day — the server's count, over every log.
const route = (days = routeDays((i) => i * 5)) => {
  const changes = { from: days[0].day, days, kinds: [KIND], actors: [{ actor: 'writer', changes: days.reduce((s, d) => s + d.total, 0) }], rows: days.reduce((s, d) => s + d.total, 0), cut: false }
  return { changes, queries: { days: [], rows: 0, cut: false } }
}
// A row of the audit listing: a write a day before now, inside every window.
const row = (i, action = KIND) => ({ id: i, created_at: new Date(Date.now() - 86400000).toISOString(), action, actor: 'writer', path: 'notes/one.md' })
const listing = (audit) => ({ audit, next: 0, has_more: false })

// answer is fetch's stand-in: a body by the path asked, 403 to a path named in refused, and
// every URL asked kept in asked.
function answer(bodies, refused = []) {
  const asked = []
  globalThis.fetch = async (url) => {
    asked.push(url)
    const pathname = new URL(url, 'http://console').pathname
    const headers = { get: () => null }
    if (refused.includes(pathname)) return { ok: false, status: 403, headers, text: async () => '{"detail":"the administrator’s"}' }
    return { ok: true, status: 200, headers, text: async () => JSON.stringify(bodies[pathname]) }
  }
  return asked
}

test('a listing that opens at the heads of several logs — no row and a cursor — is counted by the server, and the timeline draws the route’s cells', async (t) => {
  const { loadPulse, timeline } = await built(t)
  const body = route()
  const asked = answer({ '/api/admin/audit': { audit: [], next_cursor: 'a-position-at-every-head', has_more: false }, '/api/admin/queries': { queries: [row(1, 'memory_search')], has_more: false }, '/api/admin/pulse': body })

  const d = await loadPulse(7)
  assert.equal(d.baseline, true, 'the answer says it: no row and a next_cursor')
  assert.equal(d.byServer, true, 'nothing in the listing counts the window')
  assert.equal(d.listingError, null, 'a baseline is no error')
  assert.deepEqual(d.audit, [], 'the rows are the listing’s, and there are none')
  assert.deepEqual(d.pulse, body, 'the counts are the route’s answer, as it came')
  assert.deepEqual(asked, ['/api/admin/audit?limit=1000', '/api/admin/queries?limit=1000', '/api/admin/pulse?days=7'])

  const html = timeline(d.pulse.changes)
  assert.match(html, /Changes a day over 7 days: 105 in all/)
  assert.match(html, /pulse-kind">concept\.put</, 'the lane is drawn')
  for (const day of body.changes.days) assert.ok(html.includes(`title="${day.day}: ${day.kinds[KIND] || 0} ${KIND}"`), `the cell of ${day.day} is the route's number`)
})

test('a listing that holds the window’s whole is counted on the page, as before, and the route is not asked', async (t) => {
  const { loadPulse } = await built(t)
  const asked = answer({ '/api/admin/audit': listing([row(3), row(2), row(1, 'a-kind-the-feed-does-not-stack')]), '/api/admin/queries': { queries: [], has_more: false } })

  const d = await loadPulse(7)
  assert.equal(d.baseline, false)
  assert.equal(d.byServer, false)
  assert.equal(d.pulse.changes.rows, 2, 'the feed’s kinds alone are counted')
  assert.equal(d.pulse.changes.days.reduce((sum, day) => sum + day.total, 0), 2)
  assert.deepEqual(d.pulse.changes.kinds, [KIND])
  assert.deepEqual(d.pulse.changes.actors, [{ actor: 'writer', changes: 2 }])
  assert.deepEqual(asked, ['/api/admin/audit?limit=1000', '/api/admin/queries?limit=1000'], 'no request beyond the two listings')
})

test('a listing cut at its limit is counted by the server', async (t) => {
  const { loadPulse } = await built(t)
  const body = route()
  const asked = answer({ '/api/admin/audit': listing(Array.from({ length: 1000 }, (_, i) => row(i))), '/api/admin/queries': { queries: [], has_more: false }, '/api/admin/pulse': body })

  const d = await loadPulse(7)
  assert.equal(d.baseline, false, 'a page of a thousand rows is a cut, not a baseline')
  assert.equal(d.byServer, true)
  assert.deepEqual(d.pulse, body)
  assert.ok(asked.includes('/api/admin/pulse?days=7'))
})

test('a listing the session may not read is counted by the server, and so is a session that is asked no listing', async (t) => {
  const { loadPulse } = await built(t)
  const body = route()
  answer({ '/api/admin/queries': { queries: [], has_more: false }, '/api/admin/pulse': body }, ['/api/admin/audit'])

  const refused = await loadPulse(7)
  assert.equal(refused.baseline, false)
  assert.equal(refused.byServer, true)
  assert.equal(refused.listingError.status, 403)
  assert.deepEqual(refused.pulse, body)

  const asked = answer({ '/api/admin/pulse': body })
  const session = await loadPulse(7, { listings: false })
  assert.equal(session.baseline, false)
  assert.equal(session.byServer, true)
  assert.deepEqual(session.pulse, body)
  assert.deepEqual(asked, ['/api/admin/pulse?days=7'], 'a session’s page asks the route alone')
})
