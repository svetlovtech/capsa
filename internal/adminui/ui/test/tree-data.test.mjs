// The Tree screen's arithmetic, tried by `npm test`: what `tree-data.js` reads of an address, asks of the
// route, shapes of its answer and says of a size. Every slug and path below is invented for the test.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { DEPTH, MAX_DEPTH, filterOf, folderOf, nameOf, nextOf, rowsOf, screenURL, sizeOf, treeURL } from '../src/tree-data.js'

const answer = {
  bundle: 'kb',
  prefix: '',
  depth: 2,
  rows: [
    { prefix: '/', depth: 0, documents: 12, bytes: 9000 },
    { prefix: 'notes/', depth: 1, documents: 9, bytes: 6000 },
    { prefix: 'notes/deploy/', depth: 2, documents: 4, bytes: 4000 },
    { prefix: 'guides/', depth: 1, documents: 3, bytes: 3000 },
  ],
  truncated: false,
}

test('the address is the filter: a prefix with its slash there or not, and a depth from 1 to 8', () => {
  assert.deepEqual(filterOf(''), { prefix: '', depth: DEPTH, after: '' }, 'no query is the root at one level, its first page')
  assert.deepEqual(filterOf('?prefix=notes/deploy/&depth=3'), { prefix: 'notes/deploy', depth: 3, after: '' })
  assert.deepEqual(filterOf('?prefix=%2Fnotes'), { prefix: 'notes', depth: DEPTH, after: '' }, 'the slashes come off, the depth is the default')
  for (const asked of ['0', '-1', '9', 'x', '1.5', '']) {
    assert.equal(filterOf(`?depth=${asked}`).depth, DEPTH, `depth=${asked} is not one the route answers`)
  }
  assert.equal(filterOf(`?depth=${MAX_DEPTH}`).depth, MAX_DEPTH)
  assert.equal(folderOf('/notes/deploy/'), 'notes/deploy/')
  assert.equal(folderOf(undefined), '')
})

test('the cursor survives the address: the way to the rest of a cut page asks the page after it, and a reload keeps it', () => {
  assert.equal(filterOf('?after=guides%2F').after, 'guides/', 'a cursor is a folder path with its slash, as the route answers it')
  assert.equal(filterOf('?after=%2F').after, '/', "the root's row is a cursor like any other")
  assert.equal(filterOf('?prefix=notes&depth=3&after=notes%2Fdeploy%2F').after, 'notes/deploy/')
  for (const asked of ['guides', '%2Fguides%2F', 'guides%2F%2F']) {
    assert.equal(filterOf(`?after=${asked}`).after, '', `after=${decodeURIComponent(asked)} is not a prefix a page answers: the first page`)
  }
  const page = filterOf(screenURL('kb', { prefix: 'notes', depth: 2, after: 'notes/deploy/' }).split('?')[1])
  assert.deepEqual(page, { prefix: 'notes', depth: 2, after: 'notes/deploy/' }, 'a link to the rest of a cut page is read back whole')
  assert.equal(treeURL('kb', page), '/api/admin/bundles/kb/tree?prefix=notes&depth=2&after=notes%2Fdeploy%2F', 'and the read carries the cursor')
  const level = filterOf(screenURL('kb', { prefix: 'notes/deploy', depth: 2 }).split('?')[1])
  assert.equal(level.after, '', 'a row opening its level leaves the cursor out, as a depth does')
})

test('the route is asked with the depth always said; the console address leaves the default out', () => {
  assert.equal(treeURL('kb'), '/api/admin/bundles/kb/tree?depth=1')
  assert.equal(treeURL('kb', { prefix: 'notes/deploy', depth: 3 }), '/api/admin/bundles/kb/tree?prefix=notes%2Fdeploy&depth=3')
  assert.equal(treeURL('kb', { after: 'notes/' }), '/api/admin/bundles/kb/tree?depth=1&after=notes%2F', 'a page after one carries its cursor')
  assert.equal(treeURL('kb', { depth: 2, inspect: true }), '/api/admin/bundles/kb/tree?depth=2&inspect=true')
  assert.equal(treeURL('my kb'), '/api/admin/bundles/my%20kb/tree?depth=1', 'a slug is encoded as a segment')
  assert.equal(screenURL('kb'), '/tree/kb')
  assert.equal(screenURL('kb', { prefix: 'notes', depth: DEPTH }), '/tree/kb?prefix=notes')
  assert.equal(screenURL('kb', { prefix: 'notes', depth: 9 }), '/tree/kb?prefix=notes', 'a depth the route refuses is not carried')
  assert.equal(screenURL('kb', { after: 'guides/' }), '/tree/kb?after=guides%2F')
})

test('the rows keep the paths order and take their share among the rows of their level', () => {
  const rows = rowsOf(answer)
  assert.deepEqual(
    rows.map((r) => [r.prefix, r.depth, r.documents]),
    [
      ['/', 0, 12],
      ['notes/', 1, 9],
      ['notes/deploy/', 2, 4],
      ['guides/', 1, 3],
    ],
  )
  assert.equal(rows[0].share, 1, 'the root is alone at its level: its bar is whole')
  assert.equal(rows[1].share, 1, 'the larger of the first level')
  assert.ok(Math.abs(rows[3].share - 0.5) < 1e-12, 'half of the larger folder of its level')
  assert.equal(rows[2].share, 1, 'a level of one row is not compared with the level above')
  assert.equal(nameOf('/', 'kb'), 'kb', 'the root is named by the bundle')
  assert.equal(nameOf('notes/deploy/', 'kb'), 'deploy')
  assert.deepEqual(rowsOf(null), [], 'nothing answered is no row')
  assert.deepEqual(
    rowsOf({ rows: [null, { prefix: 'a/' }, { depth: 1 }, { prefix: 'b/', depth: 1, documents: '3' }] }).map((r) => [r.prefix, r.documents, r.bytes, r.share]),
    [
      ['a/', 0, 0, 0],
      ['b/', 0, 0, 0],
    ],
    'a row that is not a row is left out; a figure that is not a number is nought',
  )
})

test('a size is said in words by 1024, and the way to the rest stands on a cut page alone', () => {
  assert.equal(sizeOf(0), '0 B')
  assert.equal(sizeOf(1536), '1.5 KiB')
  assert.equal(sizeOf(3 * 1024 * 1024), '3.0 MiB')
  assert.equal(sizeOf(2.5 * 1024 ** 3), '2.5 GiB')
  assert.equal(sizeOf(300 * 1024), '300 KiB', 'no figure past a hundred of a step')
  assert.equal(sizeOf(1234567), '1.2 MiB')
  assert.equal(sizeOf(undefined), '0 B')
  assert.equal(nextOf(answer), null)
  assert.equal(nextOf({ ...answer, truncated: true }), null, 'a cut page names its cursor')
  assert.equal(nextOf({ ...answer, truncated: true, next_after: 'guides/' }), 'guides/')
})
