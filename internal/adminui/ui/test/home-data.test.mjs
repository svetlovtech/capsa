// The figures of Today's summary — pure functions, run by `npm test` (node
// --test, no dependency). Every bundle below is fictional.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { conceptsOf, edgesOf, lineOf } from '../src/home-data.js'

const thousands = (n) => n.toLocaleString('en-US')

test('the summary\'s edges are the sum of the rows\' links', () => {
  const rows = [{ slug: 'notes', concepts: 3, links: 5 }, { slug: 'ops', concepts: 0, links: 0 }, { slug: 'gone', concepts: 7, links: 1200 }]
  assert.equal(edgesOf(rows), 1205)
  assert.equal(conceptsOf(rows), 10)
})

test('a row that carries no count of edges adds nothing, and none carrying it is zero', () => {
  assert.equal(edgesOf([]), 0, 'an empty list')
  assert.equal(conceptsOf([]), 0)
  const before = [{ slug: 'notes', concepts: 3, chunks: 9, indexed: 0 }, { slug: 'ops', concepts: 1 }]
  assert.equal(edgesOf(before), 0, 'a server whose listing answered no count')
  assert.equal(edgesOf([...before, { slug: 'ops', concepts: 1, links: 4 }]), 4, 'the rows that carry it are summed')
  assert.equal(edgesOf([{ slug: 'x', links: '7' }, { slug: 'y', links: null }]), 0, 'a figure is a number or nothing')
})

test('a base\'s line says its edges beside its concepts, and nothing of them without the count', () => {
  assert.equal(lineOf({ concepts: 3, links: 5 }), '3 concepts · 5 edges')
  assert.equal(lineOf({ concepts: 1, links: 1 }), '1 concept · 1 edge')
  assert.equal(lineOf({ concepts: 0, links: 0 }), '0 concepts · 0 edges')
  assert.equal(lineOf({ concepts: 2 }), '2 concepts', 'no count on the row: no word of edges')
  assert.equal(lineOf({ concepts: 1200, links: 3400 }, thousands), '1,200 concepts · 3,400 edges', 'the page\'s formatting')
})
