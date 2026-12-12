// The base at a glance over the rows the catalogue read — run by `npm test`.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { byStatus, byType, foldersOf } from '../src/glance-data.js'

// Every path and type below is invented for the test.
const rows = [
  { path: 'howto/deploy', type: 'How-to', status: 'stable' },
  { path: 'howto/run/fast', type: 'How-to', status: 'draft' },
  { path: 'decisions/first', type: 'Decision', status: 'stable' },
  { path: 'notes', status: 'draft' },
]

test('the counts by type and by status are the rows’ own: the many first, then by the name; a concept without a type is one under a dash', () => {
  assert.deepEqual(byType(rows), [
    { name: 'How-to', count: 2 },
    { name: 'Decision', count: 1 },
    { name: '—', count: 1 },
  ])
  // The word of a status is the caller's: a task's is its lifecycle.
  assert.deepEqual(byStatus(rows, (status, type) => `${type || 'none'}:${status}`), [
    { name: 'Decision:stable', count: 1 },
    { name: 'How-to:draft', count: 1 },
    { name: 'How-to:stable', count: 1 },
    { name: 'none:draft', count: 1 },
  ])
  assert.deepEqual(byType(null), [])
  assert.deepEqual(byStatus(undefined, (s) => s), [])
})

test('the folders are those directly under a prefix, a level at a time, in the order of their names: a row of a folder below is counted in the folder above it, a concept standing in the prefix makes no folder, and a row outside the prefix is not counted', () => {
  assert.deepEqual(foldersOf(rows), [
    { name: 'decisions', prefix: 'decisions/', count: 1 },
    { name: 'howto', prefix: 'howto/', count: 2 },
  ])
  // Under a folder: its own folders; a concept standing in the folder makes no line.
  assert.deepEqual(foldersOf(rows, 'howto/'), [{ name: 'run', prefix: 'howto/run/', count: 1 }])
  assert.deepEqual(foldersOf(rows, 'nothing/'), [])
  assert.deepEqual(foldersOf([]), [])
  assert.deepEqual(foldersOf('not a list'), [])
})
