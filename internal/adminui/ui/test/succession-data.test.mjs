import test from 'node:test'
import assert from 'node:assert/strict'
import { NEAREST, asksSuccession, chainLine, successionURL, stopLine } from '../src/succession-data.js'

const walk = (steps, rest) => ({ bundle: 'ops', path: 'rules/old', status: 'deprecated', version: 2, steps, ...rest })

test('the route is asked for a deprecated concept alone, and a current one gains nothing', () => {
  assert.equal(asksSuccession({ status: 'deprecated' }), true)
  assert.equal(asksSuccession({ status: 'stable' }), false)
  assert.equal(asksSuccession({ status: 'draft' }), false)
})

test('the address escapes a segment of the path on its own: a slash stays a separator', () => {
  assert.equal(successionURL('ops', 'rules/old'), '/api/admin/bundles/ops/succession/rules/old')
  assert.equal(successionURL('my base', 'a b/c&d'), '/api/admin/bundles/my%20base/succession/a%20b/c%26d')
})

test('one step is no chain; a longer one names the concepts between, the nearest first', () => {
  assert.equal(chainLine(walk([{ path: 'rules/old', to: 'rules/current' }], { successor: { path: 'rules/current' } })), null)
  const two = walk(
    [
      { path: 'rules/old', to: 'rules/mid' },
      { path: 'rules/mid', to: 'rules/current' },
    ],
    { successor: { path: 'rules/current' } },
  )
  assert.deepEqual(chainLine(two), { via: ['rules/mid'], more: 0 })
  const long = walk(
    [
      { path: 'c0', to: 'c1' },
      { path: 'c1', to: 'c2' },
      { path: 'c2', to: 'c3' },
      { path: 'c3', to: 'c4' },
      { path: 'c4', to: 'c5' },
      { path: 'c5', to: 'rule' },
    ],
    { successor: { path: 'rule' } },
  )
  assert.equal(NEAREST, 3)
  assert.deepEqual(chainLine(long), { via: ['c1', 'c2', 'c3'], more: 2 })
})

test('a walk that reached its successor, or a current concept, has no sentence', () => {
  assert.equal(stopLine(walk([{ path: 'rules/old', to: 'rules/current' }], { successor: { path: 'rules/current' } })), null)
  assert.equal(stopLine(walk([], { stop: 'current' })), null)
})

test('the sentence of each stop says which and why, and names nothing of a concept the session is not given', () => {
  assert.deepEqual(stopLine(walk([], { stop: 'none' })), [{ text: 'It names no successor.' }])
  assert.deepEqual(stopLine(walk([{ path: 'rules/old', to: 'rules/mid' }], { stop: 'none' })), [
    { text: 'The chain ends at a concept that names no successor.' },
  ])
  assert.deepEqual(stopLine(walk([], { stop: 'restricted' })), [{ text: 'The replacement is a concept you are not given.' }])
  assert.deepEqual(stopLine(walk([{ path: 'rules/old', to: 'rules/gone' }], { stop: 'missing' })), [
    { text: 'The replacement ' },
    { path: 'rules/gone' },
    { text: ' is no longer in the base.' },
  ])
  // The cycle opens at the concept the chain repeats — here the concept read.
  assert.deepEqual(
    stopLine(
      walk(
        [
          { path: 'a', to: 'b' },
          { path: 'b', to: 'c' },
          { path: 'c', to: 'a' },
        ],
        { stop: 'cycle' },
      ),
    ),
    [{ text: 'The replacements form a cycle: ' }, { path: 'a' }, { text: ' → ' }, { path: 'b' }, { text: ' → ' }, { path: 'c' }, { text: ' → ' }, { path: 'a' }],
  )
  assert.deepEqual(stopLine(walk([], { stop: 'two_ways', ways: [{ path: 'rules/c' }, { path: 'rules/b' }] })), [
    { text: 'Two concepts replace ' },
    { text: 'it' },
    { text: ', and neither is named the successor: ' },
    { path: 'rules/c' },
    { text: ' or ' },
    { path: 'rules/b' },
  ])
  assert.deepEqual(stopLine(walk([{ path: 'rules/old', to: 'rules/archive' }], { stop: 'not_current' })), [
    { text: 'The replacement ' },
    { path: 'rules/archive' },
    { text: ' is not current knowledge, so no successor is named.' },
  ])
  // The limit is said whatever the walk read: it claims nothing of a chain it did not see.
  const limit = 'The walk reached its limit and could not tell a unique successor.'
  const eight = Array.from({ length: 8 }, (_, i) => ({ path: `c${i}`, to: `c${i + 1}` }))
  assert.deepEqual(stopLine(walk(eight, { stop: 'unbounded' })), [{ text: limit }])
  assert.deepEqual(stopLine(walk([], { stop: 'unbounded' })), [{ text: limit }])
  assert.deepEqual(stopLine(walk([{ path: 'c3' }], { stop: 'unbounded' })), [{ text: limit }])
  // A stop the reader does not know is said by no sentence it could get wrong.
  assert.equal(stopLine(walk([], { stop: 'tomorrow' })), null)
  // No part carries a title or a line of a body: a path or a sentence of the reader's own.
  for (const answer of [walk([], { stop: 'none' }), walk(eight, { stop: 'unbounded' })]) {
    for (const part of stopLine(answer)) assert.ok('text' in part || 'path' in part)
  }
})

test('the sentence of a cycle names the cycle alone, from the concept the chain repeats: the way into it is left out', () => {
  const cycle = (steps) => stopLine(walk(steps, { stop: 'cycle' }))
  // a → b → c → d → c: b only leads into the cycle of c and d.
  assert.deepEqual(
    cycle([
      { path: 'a', to: 'b' },
      { path: 'b', to: 'c' },
      { path: 'c', to: 'd' },
      { path: 'd', to: 'c' },
    ]),
    [{ text: 'The replacements form a cycle: ' }, { path: 'c' }, { text: ' → ' }, { path: 'd' }, { text: ' → ' }, { path: 'c' }],
  )
  // A long way in: the two concepts before the cycle are not named either.
  assert.deepEqual(
    cycle([
      { path: 'a', to: 'b' },
      { path: 'b', to: 'c' },
      { path: 'c', to: 'd' },
      { path: 'd', to: 'e' },
      { path: 'e', to: 'd' },
    ]),
    [{ text: 'The replacements form a cycle: ' }, { path: 'd' }, { text: ' → ' }, { path: 'e' }, { text: ' → ' }, { path: 'd' }],
  )
  // A self-reference is a cycle of one.
  assert.deepEqual(cycle([{ path: 'a', to: 'a' }]), [{ text: 'The replacements form a cycle: ' }, { path: 'a' }, { text: ' → ' }, { path: 'a' }])
})

test('two ways are alternatives — «or», never the arrow of a chain — and the concept that named them is named', () => {
  const two = (steps, ways) => stopLine(walk(steps, { stop: 'two_ways', ways }))
  const neither = { text: ', and neither is named the successor: ' }
  // At no step, the concept read named two.
  assert.deepEqual(two([], [{ path: 'c' }, { path: 'd' }]), [
    { text: 'Two concepts replace ' },
    { text: 'it' },
    neither,
    { path: 'c' },
    { text: ' or ' },
    { path: 'd' },
  ])
  // a names b, and b names two: the walk makes no step of b, and b is the target of the last step.
  assert.deepEqual(two([{ path: 'a', to: 'b' }], [{ path: 'c' }, { path: 'd' }]), [
    { text: 'Two concepts replace ' },
    { path: 'b' },
    neither,
    { path: 'c' },
    { text: ' or ' },
    { path: 'd' },
  ])
  // Three ways: a comma before the last two, «or» between them.
  assert.deepEqual(two([{ path: 'a', to: 'b' }, { path: 'b', to: 'c' }], [{ path: 'd' }, { path: 'e' }, { path: 'f' }]), [
    { text: 'Two concepts replace ' },
    { path: 'c' },
    neither,
    { path: 'd' },
    { text: ', ' },
    { path: 'e' },
    { text: ' or ' },
    { path: 'f' },
  ])
})
