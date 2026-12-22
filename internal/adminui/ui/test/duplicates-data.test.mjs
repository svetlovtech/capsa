// Hygiene's page of duplicates — its arithmetic, tried by `npm test`: the address the page asks, the rows and the
// figures it shapes of an answer, the words of its states, and its one write — the curator's spelling of a
// deprecation, the trash never taken. Every slug, path and figure below is invented for the test; no title and no
// line of a body is among them, for the route answers none.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  CHANGED,
  DEPRECATED,
  FAILED,
  HELP,
  MERGE,
  NO_EDGE,
  NO_IDENTITY,
  PAGE,
  REFUSED,
  WRITER,
  WRITTEN,
  deprecateDialog,
  deprecateOf,
  documentsOf,
  duplicatesURL,
  figuresOf,
  lineOf,
  mayRetire,
  mergePage,
  nextOf,
  outcomeOf,
  pageURL,
  readMore,
  rowsOf,
  weightOf,
} from '../src/duplicates-data.js'

// one is a pair as the route answers it: two paths, a weight and each document's version and status.
const one = (a, b, score, a_version = 1, a_status = 'stable', b_version = 1, b_status = 'stable') => ({ a, b, score, both: true, a_version, a_status, b_version, b_status })

const pair = {
  a: 'deploy/run',
  b: 'deploy/start',
  score: 0.9123456,
  both: true,
  a_version: 3,
  a_status: 'stable',
  b_version: 7,
  b_status: 'deprecated',
}

const answer = {
  bundle: 'kb',
  identity: true,
  total: 3,
  mutual: 2,
  pairs: [pair, { a: 'one', b: 'two', score: 0.5, both: false, a_version: 1, a_status: 'draft', b_version: 1, b_status: 'stable' }, { a: '', b: 'no path on one end' }, null],
  next_cursor: 'abc',
}

test('the address carries the route alone: the page’s bound, the cursor where one stands, inspected only while the switch is on', () => {
  assert.equal(PAGE, 100, 'a page of a hundred, as the console’s other pages')
  assert.equal(pageURL('kb'), '/hygiene/kb/duplicates')
  assert.equal(pageURL('a b'), '/hygiene/a%20b/duplicates', 'a slug is its own segment')
  assert.equal(duplicatesURL('kb'), '/api/admin/bundles/kb/hygiene/duplicates?limit=100')
  assert.equal(duplicatesURL('kb', { cursor: 'abc' }), '/api/admin/bundles/kb/hygiene/duplicates?limit=100&cursor=abc')
  assert.equal(duplicatesURL('kb', { cursor: 'a&b' }), '/api/admin/bundles/kb/hygiene/duplicates?limit=100&cursor=a%26b', 'a cursor is a parameter’s value')
  assert.equal(duplicatesURL('kb', { inspect: true }), '/api/admin/bundles/kb/hygiene/duplicates?limit=100&inspect=true')
  assert.equal(duplicatesURL('a/b'), '/api/admin/bundles/a%2Fb/hygiene/duplicates?limit=100')
  assert.equal(duplicatesURL('kb', { cursor: '' }), '/api/admin/bundles/kb/hygiene/duplicates?limit=100', 'an empty cursor is none')
})

test('the rows are identifiers and figures alone: two paths, the weight, the two ways, a version and a status a document', () => {
  const rows = rowsOf(answer)
  assert.equal(rows.length, 2, 'what is not a pair is left out')
  assert.deepEqual(rows[0], {
    key: '["deploy/run","deploy/start"]',
    a: 'deploy/run',
    b: 'deploy/start',
    score: 0.9123456,
    weight: '0.912',
    both: true,
    aVersion: 3,
    aStatus: 'stable',
    bVersion: 7,
    bStatus: 'deprecated',
  })
  assert.equal(rows[1].weight, '0.500')
  assert.equal(weightOf(Number.NaN), '—')
  for (const field of ['title', 'description', 'content']) assert.equal(field in rows[0], false, `${field} is never a row’s`)
  assert.deepEqual(rowsOf(null), [])
  assert.deepEqual(rowsOf({ pairs: null }), [])
  // The page's order is the route's: nothing is sorted here.
  assert.equal(rows[1].key, '["one","two"]')
})

test('a pair’s two documents each carry the other’s path, and only one not deprecated wears the button', () => {
  const [first, second] = documentsOf(rowsOf(answer)[0])
  assert.deepEqual(first, { path: 'deploy/run', version: 3, status: 'stable', other: 'deploy/start' })
  assert.deepEqual(second, { path: 'deploy/start', version: 7, status: 'deprecated', other: 'deploy/run' })
  assert.equal(mayRetire(first), true)
  assert.equal(mayRetire(second), false, 'a deprecated document stands as the other’s replacement')
  assert.equal(mayRetire({ ...first, version: 0 }), false, 'no version the page read: no request')
  assert.equal(mayRetire({ ...first, status: DEPRECATED }), false)
  assert.equal(mayRetire(null), false)
})

test('the figures: how many pairs stand, how many both ways, and whether an identity makes edges', () => {
  assert.deepEqual(figuresOf(answer), { total: 3, mutual: 2, identity: true })
  assert.deepEqual(figuresOf({ identity: false }), { total: 0, mutual: 0, identity: false })
  assert.deepEqual(figuresOf(null), { total: 0, mutual: 0, identity: false })
})

test('the one write is the curator’s deprecation: the standing DELETE route of a concept, superseded_by always present, the version the page read — never the trash', () => {
  const doc = documentsOf(rowsOf(answer)[0])[0]
  const req = deprecateOf('kb', doc)
  assert.equal(req.method, 'DELETE')
  assert.equal(req.url, '/api/admin/bundles/kb/concepts/deploy/run?superseded_by=deploy%2Fstart&expected_version=3')
  assert.equal(req.body, undefined, 'a deprecation carries no body')
  const url = new URL(req.url, 'http://console.example')
  assert.equal(url.searchParams.get('superseded_by'), 'deploy/start', 'the other is named: the document is kept readable')
  assert.equal(url.searchParams.get('expected_version'), '3')
  // The key is read back as it stands: one ending in `.md` is asked for by its file’s address, as Browse asks it.
  assert.equal(deprecateOf('kb', { ...doc, path: 'notes/one.md' }).url, '/api/admin/bundles/kb/concepts/notes/one.md.md?superseded_by=deploy%2Fstart&expected_version=3')
  assert.equal(deprecateOf('kb', { ...doc, path: 'notes/one' }).url, '/api/admin/bundles/kb/concepts/notes/one?superseded_by=deploy%2Fstart&expected_version=3')
  // A key carrying a `#`, a `?` or a `%` is the document the page shows: each segment of the addressed path is
  // encoded, as requestOf’s own default encodes it, and the request keeps both of its parameters. Unencoded,
  // `notes/old#copy` is a request for `notes/old` with nothing on it — the trash’s.
  for (const key of ['notes/old#copy', 'notes/old?copy', 'notes/old%20copy', 'notes/old copy&more']) {
    const r = deprecateOf('kb', { ...doc, path: key })
    const u = new URL(r.url, 'http://console.example')
    assert.equal(u.pathname, '/api/admin/bundles/kb/concepts/' + key.split('/').map(encodeURIComponent).join('/'), key)
    assert.equal(u.hash, '', `${key}: nothing of the key is the fragment`)
    assert.deepEqual([...u.searchParams.keys()], ['superseded_by', 'expected_version'], `${key}: both parameters stay on the request`)
    assert.equal(u.searchParams.get('superseded_by'), 'deploy/start')
    assert.equal(u.searchParams.get('expected_version'), '3')
    assert.equal(decodeURIComponent(u.pathname.slice('/api/admin/bundles/kb/concepts/'.length)), key, `${key}: the server reads the key back`)
  }
  // Each document’s deprecation carries its own version: the page shows both, and the pair’s two differ.
  const unequal = rowsOf({ pairs: [one('deploy/run', 'deploy/start', 0.9, 3, 'stable', 7, 'draft')] })[0]
  const [first, second] = documentsOf(unequal)
  assert.equal(new URL(deprecateOf('kb', first).url, 'http://console.example').searchParams.get('expected_version'), '3')
  assert.equal(new URL(deprecateOf('kb', second).url, 'http://console.example').searchParams.get('expected_version'), '7')
  assert.equal(new URL(deprecateOf('kb', second).url, 'http://console.example').searchParams.get('superseded_by'), 'deploy/run')
  // The replacement is named by its file’s address, as the server reads a key back: one ending in `.md` takes one
  // more, or the succession would resolve to the key without the suffix; an ordinary key is named as it stands.
  const by = (other) => new URL(deprecateOf('kb', { ...doc, other }).url, 'http://console.example').searchParams.get('superseded_by')
  assert.equal(by('notes/keep.md'), 'notes/keep.md.md')
  assert.equal(by('notes/keep'), 'notes/keep')
  // With no version the page read there is no request: the document is named as changed, never written.
  assert.equal(deprecateOf('kb', { ...doc, version: 0 }), null)
})

test('the dialog’s words are the page’s own: a deprecation, never a merge, and the trash named as never taken', () => {
  const { title, body, confirm } = deprecateDialog(documentsOf(rowsOf(answer)[0])[0])
  assert.equal(title, 'Deprecate deploy/run, superseded by deploy/start?')
  assert.match(body.join(' '), /deprecated and kept readable/)
  assert.match(body.join(' '), /Nothing is copied/)
  assert.match(body.join(' '), /trash is never taken/)
  assert.doesNotMatch(body.join(' '), /Merge|merge/, 'the page does not speak of a merge in its confirm')
  assert.equal(confirm, 'Deprecate, superseded by the other')
})

test('the line after a write: written, or changed — gone already or changed since the page was read; a refusal leaves the line to the dialog', () => {
  const doc = documentsOf(rowsOf(answer)[0])[0]
  assert.equal(lineOf(WRITTEN, doc), 'deploy/run is deprecated, superseded by deploy/start. The page is read again.')
  assert.match(lineOf(CHANGED, doc), /nothing was written\. The page is read again\./)
  assert.equal(lineOf(REFUSED, doc), null)
  assert.equal(lineOf(FAILED, doc), null)
  assert.deepEqual(
    [200, 409, 404, 403, 500, 0].map(outcomeOf),
    [WRITTEN, CHANGED, CHANGED, REFUSED, FAILED, FAILED],
  )
  assert.equal(outcomeOf(204), WRITTEN)
})

test('the pages follow by the cursor, once each by its key, and the last page names none', () => {
  const first = rowsOf(answer)
  const second = rowsOf({ pairs: [pair, one('x', 'y', 0.1, 1, 'stable', 1, 'stable')] })
  const both = mergePage(first, second)
  assert.deepEqual(
    both.map((r) => r.key),
    ['["deploy/run","deploy/start"]', '["one","two"]', '["x","y"]'],
  )
  assert.equal(nextOf(answer), 'abc')
  assert.equal(nextOf({ next_cursor: '' }), null)
  assert.equal(nextOf({}), null)
})

test('two pairs stay two where a path carries `|`: the key is the two paths as one text, and a page’s copy of a pair is the row’s once', () => {
  const bars = rowsOf({ pairs: [one('a', 'b|c', 0.9), one('a|b', 'c', 0.8)] })
  assert.equal(bars.length, 2)
  assert.notEqual(bars[0].key, bars[1].key, '(a, b|c) and (a|b, c) are two pairs')
  assert.deepEqual(bars.map((r) => r.key), ['["a","b|c"]', '["a|b","c"]'])
  const again = mergePage(bars, rowsOf({ pairs: [one('a|b', 'c', 0.8), one('d', 'e', 0.7)] }))
  assert.deepEqual(
    again.map((r) => r.key),
    ['["a","b|c"]', '["a|b","c"]', '["d","e"]'],
    'the copy is left out and the new pair stands: none is folded into another'
  )
})

test('the page that follows is taken only while the read it was asked under stands: after a reload nothing of it is shown — its failure as little as its answer', async () => {
  // call answers when the test lets it: every ask stands in the list until then.
  const asks = []
  const call = (url) => new Promise((resolve, reject) => asks.push({ url, resolve, reject }))
  const taken = []
  const take = (t) => taken.push(t)
  let generation = 1
  const shown = rowsOf(answer)
  // Under the read that stands, the page follows the rows shown, once each, and its cursor follows.
  const first = readMore(call, '/the/address?cursor=abc', { shown, current: () => generation === 1, take })
  assert.equal(asks[0].url, '/the/address?cursor=abc', 'the address is the page’s, as it was given')
  asks[0].resolve({ pairs: [one('x', 'y', 0.1)], next_cursor: 'def' })
  await first
  assert.equal(taken.length, 1)
  assert.deepEqual(taken[0].rows.map((r) => r.key), [...shown.map((r) => r.key), '["x","y"]'])
  assert.equal(taken[0].next, 'def')
  assert.equal(taken[0].error, undefined)

  // A write ends the dialog and the first page is read again while the next page is in flight: the answer that
  // comes back names a page no longer shown — it would put back the pair of the document just deprecated.
  const late = readMore(call, '/the/address?cursor=def', { shown: taken[0].rows, current: () => generation === 1, take })
  generation = 2
  asks[1].resolve({ pairs: [one('deploy/run', 'deploy/start', 0.9), one('q', 'r', 0.4)], next_cursor: 'zzz' })
  await late
  assert.equal(taken.length, 1, 'nothing is taken of a page asked for under the read before')
  // Its failure is told to nobody either: the reload has set the state of «More» anew.
  const failed = readMore(call, '/the/address?cursor=def', { shown: [], current: () => generation === 1, take })
  asks[2].reject({ status: 500 })
  await failed
  assert.equal(taken.length, 1)
  // A failure under the read that stands is taken.
  const standing = readMore(call, '/the/address?cursor=def', { shown: [], current: () => generation === 2, take })
  asks[3].reject({ status: 500 })
  await standing
  assert.equal(taken.length, 2)
  assert.deepEqual(Object.keys(taken[1]), ['error'])
  assert.equal(taken[1].error.status, 500)
})

test('the states say what a pair is, where a merge is made, who deprecates, and why no pair stands', () => {
  assert.match(HELP, /cosine between one document’s mean vector and the other’s nearest chunk/)
  assert.match(HELP, /a figure, never a verdict/)
  assert.match(HELP, /heaviest first/)
  assert.match(MERGE, /curator’s mode of Browse/)
  assert.match(MERGE, /memory_merge/)
  assert.match(MERGE, /not from this page/)
  assert.match(WRITER, /may write in this bundle, or by an administrator/)
  assert.match(NO_EDGE, /^No near edge yet — the pass makes them after the vectors/)
  assert.match(NO_EDGE, /capsa index/)
  assert.match(NO_IDENTITY, /^No near edge yet — the pass makes them after the vectors/)
  assert.match(NO_IDENTITY, /CAPSA_EMBEDDINGS_BASE_URL/)
})
