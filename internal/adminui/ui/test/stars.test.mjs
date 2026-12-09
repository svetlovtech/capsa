// The Map's near edges: what the canvas draws of them, what a star's list
// names and what the line under the canvas says.
import test from 'node:test'
import assert from 'node:assert/strict'

import { nearEnds, nearKept, nearScore, nearSaid, nearestOf } from '../src/stars.js'

const nodes = [{ path: 'notes/a' }, { path: 'notes/b' }, { path: 'notes/c' }]

test('nearEnds keeps an edge between two stars drawn, by their indexes', () => {
  const edges = [
    { from: 'notes/c', to: 'notes/a', score: 0.9 },
    { from: 'notes/a', to: 'notes/b', score: 0.8 },
    { from: 'notes/a', to: 'tasks/gone', score: 0.7 },
    { from: 'notes/b', to: 'notes/b', score: 1 },
    { from: 'notes/b', to: 'notes/a', score: 0.75 },
  ]
  assert.deepEqual(nearEnds(edges, nodes), [
    [2, 0],
    [0, 1],
    [1, 0],
  ])
  assert.deepEqual(nearEnds(null, nodes), [], 'no answer yet is no line')
  assert.deepEqual(nearEnds([], []), [])
})

test('nearKept leaves out an edge to a star the page does not draw, of a star\'s list too', () => {
  const edges = [
    { from: 'notes/a', to: 'notes/b', score: 0.9 },
    { from: 'notes/a', to: 'notes/new', score: 0.99 },
    { from: 'notes/a', to: 'notes/a', score: 1 },
  ]
  assert.deepEqual(nearKept(edges, nodes), [edges[0]])
  assert.deepEqual(nearestOf(nearKept(edges, nodes), 'notes/a'), [{ path: 'notes/b', score: 0.9 }])
  assert.deepEqual(nearKept(null, nodes), [], 'no answer yet is no edge')
})

test('nearScore prints a cosine with two decimals, never a negative zero', () => {
  assert.equal(nearScore(0.8234), '0.82')
  assert.equal(nearScore(1), '1.00')
  assert.equal(nearScore(-0.4), '-0.40')
  assert.equal(nearScore(-0.001), '0.00')
})

test('nearestOf names the edges that leave a star, the nearest first, three at most', () => {
  const edges = [
    { from: 'notes/a', to: 'notes/b', score: 0.5 },
    { from: 'notes/a', to: 'notes/c', score: 0.75 },
    { from: 'notes/b', to: 'notes/a', score: 0.99 },
    { from: 'notes/a', to: 'notes/a', score: 1 },
    { from: 'notes/a', to: 'notes/d', score: 0.5 },
    { from: 'notes/a', to: 'notes/e', score: 'x' },
    { from: 'notes/a', to: 'notes/f', score: 0.2 },
  ]
  assert.deepEqual(nearestOf(edges, 'notes/a'), [
    { path: 'notes/c', score: 0.75 },
    { path: 'notes/b', score: 0.5 },
    { path: 'notes/d', score: 0.5 },
  ])
  assert.deepEqual(nearestOf(edges, 'notes/z'), [], 'a star with no edge has an empty list')
  assert.deepEqual(nearestOf(null, 'notes/a'), [])
  assert.deepEqual(nearestOf([{ from: 'notes/a', to: 'notes/b', score: 0.9 }], 'notes/a', 1), [{ path: 'notes/b', score: 0.9 }])
})

test('nearSaid says what is not made, and how many stars wait, once each', () => {
  assert.equal(nearSaid(12, 0), '', 'nothing is said when no star waits')
  assert.equal(nearSaid(0, 3), 'the near edges are not made yet: the pass makes them after the vectors')
  assert.equal(nearSaid(9, 4), '4 stars wait for the pass — their near edges are not made yet')
  assert.equal(nearSaid(9, 1), '1 star waits for the pass — their near edges are not made yet')
  assert.equal(nearSaid(0, 0), '', 'a bundle with one concept and nothing near is not a wait')
})
