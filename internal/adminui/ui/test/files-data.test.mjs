// The Files screen's arithmetic, apart from its drawing — run by `npm test` (node --test, no dependency). The
// words below are invented.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import {
  ASSET_STATES,
  CONNECTION_STATES,
  PAGE,
  assetsOf,
  assetsURL,
  basesOf,
  connectionTitle,
  connectionURL,
  connectionsOf,
  connectionsURL,
  cursorWords,
  filterOf,
  filesTo,
  hasDocument,
  maxMBOf,
  mergePage,
  newSecretBody,
  mimeTypesOf,
  nextOf,
  pathSegments,
  providersOf,
  secretOf,
  sizeWords,
  syncURL,
  syncWords,
} from '../src/files-data.js'

const source = (file) => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')

test('the listing asks the admin API alone: the page, the filters, the cursor, inspected when the switch is on', () => {
  assert.equal(PAGE, 100)
  assert.equal(assetsURL('kb'), '/api/admin/bundles/kb/assets?limit=100')
  assert.equal(assetsURL('kb', { state: 'read', connection: 7 }), '/api/admin/bundles/kb/assets?limit=100&state=read&connection=7')
  assert.equal(assetsURL('kb', { cursor: 'eyJhIjoxfQ' }), '/api/admin/bundles/kb/assets?limit=100&cursor=eyJhIjoxfQ')
  assert.equal(assetsURL('kb', { inspect: true }), '/api/admin/bundles/kb/assets?limit=100&inspect=true')
  assert.equal(assetsURL('one/two'), '/api/admin/bundles/one%2Ftwo/assets?limit=100', 'a slug is encoded as one segment')
  assert.equal(connectionsURL('kb'), '/api/admin/bundles/kb/connections')
  assert.equal(connectionsURL('kb', { inspect: true }), '/api/admin/bundles/kb/connections?inspect=true')
  assert.equal(connectionURL('kb', 5), '/api/admin/bundles/kb/connections/5')
  assert.equal(syncURL('kb', 5), '/api/admin/bundles/kb/connections/5/sync')
})

test('no address of the module asks a byte of a file, a secret or the MCP door', () => {
  const text = source('files-data.js')
    .split('\n')
    .filter((line) => !line.trimStart().startsWith('//'))
    // The console's own address of the page (`/files/<slug>`, under /admin) is no address the page asks.
    .filter((line) => !line.includes('return `/files/'))
    .join('\n')
  assert.doesNotMatch(text, /content=1/)
  assert.doesNotMatch(text, /\/files\//)
  assert.doesNotMatch(text, /\/mcp/)
  assert.doesNotMatch(text, /https?:\/\//)
  assert.doesNotMatch(text, /secret=/)
})

test('the pages read so far are one list: the rows of every page once each by id, in the order they came', () => {
  const a = { id: 3, path: 'a' }
  const b = { id: 2, path: 'b' }
  assert.deepEqual(mergePage([], { assets: [a, b] }), [a, b])
  assert.deepEqual(mergePage([a], { assets: [b, a, { id: 9 }] }), [a, b, { id: 9 }])
  assert.deepEqual(mergePage(null, null), [])
  assert.deepEqual(assetsOf({ assets: [a] }), [a])
  assert.deepEqual(assetsOf({}), [])
  assert.equal(nextOf({ next_cursor: 'x' }), 'x')
  assert.equal(nextOf({ next_cursor: '' }), null)
  assert.equal(nextOf({}), null)
})

test('a file says which connection it came from: the title, else its kind, else that there is none', () => {
  const cs = [{ id: 7, title: 'Papers' }, { id: 8, title: '' }]
  assert.equal(connectionTitle({ connection_id: 7, kind: 'connection' }, cs), 'Papers')
  assert.equal(connectionTitle({ connection_id: 8, kind: 'connection' }, cs), 'connection', 'a connection without a title is named by its kind')
  assert.equal(connectionTitle({ connection_id: null, kind: 'upload' }, cs), 'upload')
  assert.equal(connectionTitle({ connection_id: null, kind: 'connection' }, cs), 'no connection', 'a forgotten one leaves the id empty')
  assert.equal(connectionTitle({ connection_id: 9, kind: 'connection' }, cs), 'a forgotten connection', 'an id no row answers is a forgotten one')
  assert.equal(connectionTitle({}, []), 'no connection')
})

test('the words: a size, a sync, a cursor — and a state is drawn as it came', () => {
  assert.deepEqual(ASSET_STATES, ['pending', 'read', 'embedded', 'failed', 'gone'])
  assert.deepEqual(CONNECTION_STATES, ['active', 'paused', 'refused'])
  assert.equal(sizeWords(12), '12 B')
  assert.equal(sizeWords(-1), '—')
  assert.equal(sizeWords(undefined), '—')
  assert.deepEqual(pathSegments('/papers/2026//one.pdf'), ['papers', '2026', 'one.pdf'])
  assert.equal(syncWords({ changes: 12, created: 3, updated: 9, gone: 0 }), '12 changes — 3 new, 9 changed, 0 gone')
  assert.equal(syncWords({ changes: 1, created: 1 }), '1 change — 1 new, 0 changed, 0 gone')
  assert.equal(cursorWords(null), 'No pass has kept a cursor yet')
  assert.equal(cursorWords('2026-12-21T09:00:00Z'), 'Cursor last moved 2026-12-21T09:00:00.000Z')
  assert.equal(cursorWords('not a time'), 'No pass has kept a cursor yet')
})

test('a file goes to its document by the concept’s path — never one the source lost', () => {
  assert.equal(hasDocument({ concept_path: 'files/one', state: 'read' }), true)
  assert.equal(hasDocument({ concept_path: 'files/one', state: 'gone' }), false)
  assert.equal(hasDocument({ concept_path: '', state: 'read' }), false)
  assert.equal(hasDocument({}), false)
})

test('the providers are the server’s list, never one written in the page; the bases are the session’s', () => {
  assert.deepEqual(providersOf({ providers: ['gdrive', 'dropbox'] }), ['gdrive', 'dropbox'])
  assert.deepEqual(providersOf({}), [])
  assert.deepEqual(connectionsOf({ connections: [{ id: 1 }] }), [{ id: 1 }])
  assert.deepEqual(connectionsOf({}), [])
  assert.deepEqual(
    basesOf([{ slug: 'b', title: 'Beta' }, { slug: 'a' }, { title: 'no slug' }]),
    [
      { slug: 'a', title: '' },
      { slug: 'b', title: 'Beta' },
    ],
  )
})

test('the filter is the address’s and the cursor never is: the console’s address under a filter, and what the page reads back from it', () => {
  assert.equal(filesTo('notes'), '/files/notes')
  assert.equal(filesTo('notes', { state: 'failed' }), '/files/notes?state=failed')
  assert.equal(filesTo('notes', { state: 'gone', connection: '7' }), '/files/notes?state=gone&connection=7')
  assert.equal(filesTo('a b'), '/files/a%20b')
  assert.deepEqual(filterOf(''), { state: '', connection: '' })
  assert.deepEqual(filterOf('?state=embedded&connection=12'), { state: 'embedded', connection: '12' })
  // What the route would refuse is dropped: the page asks nothing ill-formed.
  assert.deepEqual(filterOf('?state=read&state=nope&connection=0'), { state: 'read', connection: '' })
  assert.deepEqual(filterOf('?state=nope&connection=x'), { state: '', connection: '' })
})

test('the make’s fields as the door takes them: the mime types by commas and lines, the bound in whole megabytes, the secret as JSON or a problem', () => {
  assert.deepEqual(mimeTypesOf('application/pdf, text/markdown\nimage/png,'), ['application/pdf', 'text/markdown', 'image/png'])
  assert.deepEqual(mimeTypesOf(''), [])
  assert.equal(maxMBOf('12'), 12)
  assert.equal(maxMBOf(' 5 '), 5)
  assert.equal(maxMBOf('1.5'), 0)
  assert.equal(maxMBOf(''), 0)
  assert.deepEqual(secretOf('{"access_token": "invented"}'), { value: { access_token: 'invented' } })
  assert.match(secretOf('').problem, /due/)
  assert.match(secretOf('not json').problem, /not JSON/)
  assert.equal('value' in secretOf('not json'), false)
  // A refused row is made active by the same call: the body says so, or the row stays refused.
  assert.deepEqual(newSecretBody({ access_token: 'invented' }), { secret: { access_token: 'invented' }, state: 'active' })
  assert.deepEqual(newSecretBody(''), { secret: '', state: 'active' })
})

test('a file names its connection by the title of its row; the connections not read yet name none', () => {
  assert.equal(connectionTitle({ connection_id: 7, kind: 'connection' }, null), 'a connection')
  assert.equal(connectionTitle({ connection_id: null, kind: 'upload' }, null), 'upload')
})

test('Clear empties the filter by the page’s own write — never a link to the route it is on, which moves nothing', () => {
  const page = source('files.jsx')
  // The router pushes nothing for the route the console is on: a link to the page under no filter would keep
  // ?state= in the address, and the list filtered. The control is a button that writes the empty filter.
  assert.match(page, /<button type="button" className="btn btn-quiet" onClick=\{\(\) => onFilter\(\{ state: '', connection: '' \}\)\}>\s*Clear\s*<\/button>/)
  assert.doesNotMatch(page, /<Link[^>]*>\s*Clear\s*<\/Link>/)
  // The address after it is the page under no filter, and what the page reads back from it is every row.
  const address = page
    .split('\n')
    .filter((line) => !line.trimStart().startsWith('//'))
    .join('\n')
  assert.match(address, /if \(next\.state\) q\.set\('state', next\.state\)\s+if \(next\.connection\) q\.set\('connection', next\.connection\)/)
  assert.equal(filesTo('notes', { state: '', connection: '' }), '/files/notes')
  assert.deepEqual(filterOf(filesTo('notes', { state: '', connection: '' }).split('?')[1] || ''), { state: '', connection: '' })
})
