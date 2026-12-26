// The Reads screen's arithmetic, tried by `npm test`: what `reads-data.js` reads of an address, asks of the
// route, shapes of its answer and says of an empty side. Every slug, path, id and figure below is invented for
// the test.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  BY_DOCUMENT,
  BY_TOKEN,
  EMPTY,
  NEVER_READ,
  PAGE,
  SIDES,
  browseURL,
  emptyOf,
  filterOf,
  ledeOf,
  mergePage,
  narrowed,
  nextOf,
  readsURL,
  rowsOf,
  screenURL,
} from '../src/reads-data.js'

const byToken = { by: BY_TOKEN, token: '', path: '' }
const byDocument = { by: BY_DOCUMENT, token: '', path: '' }

const readers = {
  bundle: 'kb',
  by: 'token',
  readers: [
    { token_id: 't1', actor: 'api:agent', documents: 3, reads: 9, last_read_at: '2026-12-20T10:00:00Z' },
    { actor: 'user:ada', documents: 1, reads: 2, last_read_at: '2026-12-19T10:00:00Z' },
    { token_id: 't2', actor: 'admin:ops', documents: 0, reads: 0 },
  ],
}
const documents = {
  bundle: 'kb',
  by: 'document',
  documents: [
    { path: 'deploy/run', bundle_id: 'b1', title: 'Run', version: 3, reads: { opened: 0, shown_vector: 0, shown_word: 0 }, readers: 0 },
    { path: 'howto/start.md', bundle_id: 'b1', title: 'Start', version: 1, reads: { opened: 4, shown_vector: 2, shown_word: 3, use: 4.5 }, readers: 2 },
  ],
  next_cursor: 'abc',
}

test('the address is the filter: the side, and the one narrowing the side takes', () => {
  assert.equal(PAGE, 100, 'a page of a hundred, as the console’s other pages')
  assert.deepEqual(SIDES, ['token', 'document'])
  assert.deepEqual(filterOf(''), byDocument, 'no query is the documents’ side, narrowed to nothing')
  assert.deepEqual(filterOf('?by=token'), byToken)
  assert.deepEqual(filterOf('?by=x&token=t1'), byDocument, 'a side that is neither is the default, and takes no token')
  assert.deepEqual(filterOf('?path=deploy'), { by: BY_DOCUMENT, token: '', path: 'deploy' }, 'the documents’ side takes a path and no token')
  assert.deepEqual(filterOf('?by=token&token=t1'), { by: BY_TOKEN, token: 't1', path: '' }, 'the token’s side takes a caller and no path')
  assert.deepEqual(filterOf('?by=token&token=%20t1%20&path=deploy'), { by: BY_TOKEN, token: 't1', path: '' })
  assert.deepEqual(filterOf('?by=document&path=deploy/run'), { by: BY_DOCUMENT, token: '', path: 'deploy/run' })
  assert.deepEqual(filterOf('?by=document&path=%2Fdeploy%2Frun%2F&token=t1'), { by: BY_DOCUMENT, token: '', path: 'deploy/run' }, 'the edge slashes come off, and no token')
  assert.equal(narrowed(byToken), false)
  assert.equal(narrowed(byDocument), false)
  assert.equal(narrowed(filterOf('?by=token&token=t1')), true)
  assert.equal(narrowed(filterOf('?path=deploy')), true)
})

test('the route is asked under the admin API alone, a page of a hundred, the listing by the last read', () => {
  const base = '/api/admin/bundles/kb/reads?'
  assert.equal(readsURL('kb', byToken), `${base}by=token&limit=100`)
  assert.equal(readsURL('kb', byDocument), `${base}by=document&sort=last_read&order=asc&limit=100`, 'the documents are the listing’s, a document never read first')
  assert.equal(readsURL('kb', filterOf('?by=token&token=t1')), `${base}by=token&token=t1&limit=100`, 'a narrowed page is the journal’s: no listing’s order')
  assert.equal(readsURL('kb', filterOf('?by=document&path=deploy/run')), `${base}by=document&path=deploy%2Frun&limit=100`)
  assert.equal(readsURL('kb', byToken, { cursor: 'abc' }), `${base}by=token&limit=100&cursor=abc`)
  assert.equal(readsURL('kb', byToken, { inspect: true }), `${base}by=token&limit=100&inspect=true`, 'inspected while the switch is on, as every read of the console')
  assert.equal(readsURL('kb', byToken, { inspect: false }), `${base}by=token&limit=100`, 'and never inspect=false')
  for (const bad of ['a/b', 'kb?', 'kb#x']) assert.ok(!readsURL(bad, byToken).includes(`/bundles/${bad}/`), `the slug ${bad} is encoded as one segment`)
  assert.equal(readsURL('a/b', byToken), '/api/admin/bundles/a%2Fb/reads?by=token&limit=100')
})

test('a view’s own address: the switch, a row’s narrowing and the way back — each survives a reload', () => {
  assert.equal(screenURL('kb', byToken), '/reads/kb?by=token')
  assert.equal(screenURL('kb', byDocument), '/reads/kb?by=document')
  assert.equal(screenURL('kb', filterOf('?by=token&token=t1')), '/reads/kb?by=token&token=t1')
  assert.equal(screenURL('kb', filterOf('?by=document&path=deploy/run')), '/reads/kb?by=document&path=deploy%2Frun')
  for (const search of ['?by=token', '?by=token&token=t1', '?by=document&path=deploy%2Frun']) {
    const again = screenURL('kb', filterOf(search))
    assert.equal(again, `/reads/kb${search}`, 'read back, the address is the same filter')
  }
  assert.equal(browseURL('kb', 'deploy/run'), '/browse/kb/deploy/run')
  assert.equal(browseURL('kb', 'howto/start.md'), '/browse/kb/howto/start.md.md', 'a key ending in .md goes as its file’s address')
  assert.equal(browseURL('kb', 'a b/c'), '/browse/kb/a%20b/c')
})

test('the rows of the callers: the journal’s spelling, the id, the documents and the reads — a session by its name alone', () => {
  const rows = rowsOf(readers, byToken)
  assert.deepEqual(rows, [
    { key: 't1', id: 't1', actor: 'api:agent', reads: 9, last_read_at: '2026-12-20T10:00:00Z', documents: 3 },
    { key: 'user:ada', id: '', actor: 'user:ada', reads: 2, last_read_at: '2026-12-19T10:00:00Z', documents: 1 },
    { key: 't2', id: 't2', actor: 'admin:ops', reads: 0, last_read_at: null, documents: 0 },
  ])
  assert.deepEqual(Object.keys(rows[0]).sort(), ['actor', 'documents', 'id', 'key', 'last_read_at', 'reads'], 'identifiers and figures alone: no prefix, no hash')
})

test('the rows of the documents: the listing’s own figures, shown as both legs, and the readers from the journal', () => {
  const rows = rowsOf(documents, byDocument)
  assert.deepEqual(rows, [
    { key: 'deploy/run', path: 'deploy/run', opened: 0, shown: 0, readers: 0 },
    { key: 'howto/start.md', path: 'howto/start.md', opened: 4, shown: 5, readers: 2 },
  ])
  assert.deepEqual(Object.keys(rows[1]).sort(), ['key', 'opened', 'path', 'readers', 'shown'], 'no title, no description and no body: a path and figures')
  assert.deepEqual(rowsOf(documents, byToken), [], 'the callers’ page reads no documents')
  assert.deepEqual(rowsOf(readers, byDocument), [], 'and the documents’ page reads no callers')
})

test('the flipped pages: one caller’s documents, and one document’s readers', () => {
  const mine = { bundle: 'kb', by: 'token', documents: [{ path: 'deploy/run', reads: 5, last_read_at: '2026-12-20T10:00:00Z' }, { path: 'howto/start.md', reads: 4 }], next_cursor: 'n' }
  assert.deepEqual(rowsOf(mine, { by: BY_TOKEN, token: 't1', path: '' }), [
    { key: 'deploy/run', path: 'deploy/run', reads: 5, last_read_at: '2026-12-20T10:00:00Z' },
    { key: 'howto/start.md', path: 'howto/start.md', reads: 4, last_read_at: null },
  ])
  const its = { bundle: 'kb', by: 'document', readers: [{ token_id: 't1', actor: 'api:agent', reads: 2, last_read_at: '2026-12-20T10:00:00Z' }, { actor: 'user:ada', reads: 1 }] }
  assert.deepEqual(rowsOf(its, { by: BY_DOCUMENT, token: '', path: 'deploy/run' }), [
    { key: 't1', id: 't1', actor: 'api:agent', reads: 2, last_read_at: '2026-12-20T10:00:00Z' },
    { key: 'user:ada', id: '', actor: 'user:ada', reads: 1, last_read_at: null },
  ])
})

test('an answer that is not one leaves no row and no cursor, and never a thrown figure', () => {
  for (const answer of [null, undefined, {}, { readers: 'x' }, { readers: [null, 7, {}] }, { documents: [{ path: 5 }] }]) {
    assert.deepEqual(rowsOf(answer, byToken), [])
    assert.deepEqual(rowsOf(answer, byDocument), [])
    assert.equal(nextOf(answer), null)
  }
  assert.deepEqual(rowsOf({ readers: [{ actor: 'a', documents: 'x', reads: null, last_read_at: 7 }] }, byToken), [{ key: 'a', id: '', actor: 'a', reads: 0, last_read_at: null, documents: 0 }])
  assert.equal(nextOf({ next_cursor: '' }), null)
  assert.equal(nextOf({ next_cursor: 5 }), null)
  assert.equal(nextOf(documents), 'abc')
})

test('the page that follows is put over the rows shown, once each by its key, in the route’s order', () => {
  const shown = rowsOf(documents, byDocument)
  const page = { documents: [{ path: 'howto/start.md', reads: { opened: 1 }, readers: 1 }, { path: 'guides/ops', reads: {}, readers: 3 }] }
  const rows = mergePage(shown, rowsOf(page, byDocument))
  assert.deepEqual(rows.map((r) => r.path), ['deploy/run', 'howto/start.md', 'guides/ops'])
  assert.equal(rows[1].opened, 4, 'a row shown stays as it came')
  assert.deepEqual(mergePage(null, null), [])
  assert.deepEqual(mergePage([{ key: 'a' }, null], [{ key: 'a' }, { key: 'b' }]), [{ key: 'a' }, { key: 'b' }])
})

test('the words: what a view is, and what an empty one says', () => {
  assert.match(ledeOf(byToken), /most reads first/)
  assert.match(ledeOf(byToken), /a token that read nothing of it stands last/)
  assert.match(ledeOf(filterOf('?by=token&token=t1')), /the caller t1/)
  assert.match(ledeOf(byDocument), /one nobody read is the oldest and stands first/)
  assert.match(ledeOf(filterOf('?by=document&path=deploy/run')), /read deploy\/run in this base/)
  assert.equal(emptyOf(byToken), 'No call has read a document of this base in the journal’s retention')
  assert.equal(emptyOf(byDocument), 'No document in this base yet')
  assert.equal(EMPTY.token, emptyOf(byToken))
  assert.equal(emptyOf(filterOf('?by=token&token=t1')), 'This caller read no document of this base in the journal’s retention')
  assert.equal(emptyOf(filterOf('?by=document&path=deploy/run')), NEVER_READ)
  assert.equal(NEVER_READ, 'never read by a named caller')
  for (const line of [EMPTY.token, EMPTY.document, EMPTY[`${BY_TOKEN}.one`], NEVER_READ, ledeOf(byToken), ledeOf(byDocument)])
    assert.doesNotMatch(line, /undefined|NaN|null/)
})
