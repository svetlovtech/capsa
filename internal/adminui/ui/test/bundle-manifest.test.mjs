import assert from 'node:assert/strict'
import { test } from 'node:test'

import { isReadOnly, manifestOf, pairsOf } from '../src/bundle-manifest.js'

// bundle is a bundle as GET /api/admin/bundles answers it, its `settings` as
// stored: with a manifest, with null for one, or with the key absent.
const bundle = (settings) => ({ id: 'b1', slug: 'guide', settings })

test('a bundle with no manifest says nothing', () => {
  const none = [undefined, null, {}, { manifest: null }, { manifest: {} }, { embedding: { model: 'm' } }]
  for (const settings of none) {
    const m = manifestOf(bundle(settings))
    assert.equal(m.readOnly, false)
    assert.deepEqual(m.pairs, [])
    assert.equal(m.says, false)
  }
  assert.equal(manifestOf(undefined).says, false)
})

test('writable is the default, and a policy that is not read_only is writable', () => {
  for (const write of ['writable', 'READ_ONLY', 'read-only', '', true, null]) {
    const b = bundle({ manifest: { write } })
    assert.equal(isReadOnly(b), false)
    assert.equal(manifestOf(b).says, false)
  }
})

test('a read-only bundle is said in words and has no pair', () => {
  const m = manifestOf(bundle({ manifest: { write: 'read_only' } }))
  assert.equal(m.readOnly, true)
  assert.deepEqual(m.pairs, [])
  assert.equal(m.says, true)
})

test('the mapping is read whole, in the name order of its fields', () => {
  const m = manifestOf(bundle({ manifest: { links: { owner: 'owns', reviewed_by: 'reviewed_by', about: 'about' }, write: 'read_only' } }))
  assert.deepEqual(m.pairs, [
    ['about', 'about'],
    ['owner', 'owns'],
    ['reviewed_by', 'reviewed_by'],
  ])
  assert.equal(m.readOnly, true)
  assert.equal(manifestOf(bundle({ manifest: { links: { owner: 'owns' } } })).says, true)
})

test('a field without a kind is no pair, and a mapping that is not one is no mapping', () => {
  assert.deepEqual(pairsOf(bundle({ manifest: { links: { owner: 'owns', none: '', n: 3 } } })), [['owner', 'owns']])
  for (const links of ['owner', ['owner'], 3, null]) {
    assert.deepEqual(pairsOf(bundle({ manifest: { links } })), [])
  }
  assert.deepEqual(pairsOf(bundle({ manifest: ['owner'] })), [])
})
