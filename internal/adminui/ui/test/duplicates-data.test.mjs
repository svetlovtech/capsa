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
  rowsOf,
  weightOf,
} from '../src/duplicates-data.js'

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
    key: 'deploy/run|deploy/start',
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
  assert.equal(rows[1].key, 'one|two')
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
  const second = rowsOf({ pairs: [pair, { a: 'x', b: 'y', score: 0.1, both: false, a_version: 1, a_status: 'stable', b_version: 1, b_status: 'stable' }] })
  const both = mergePage(first, second)
  assert.deepEqual(
    both.map((r) => r.key),
    ['deploy/run|deploy/start', 'one|two', 'x|y'],
  )
  assert.equal(nextOf(answer), 'abc')
  assert.equal(nextOf({ next_cursor: '' }), null)
  assert.equal(nextOf({}), null)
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
