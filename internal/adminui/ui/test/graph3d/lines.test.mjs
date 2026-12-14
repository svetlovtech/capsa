import test from 'node:test'
import assert from 'node:assert/strict'
import { LINE_FADE, lineFade } from '../../src/graph3d/engine.js'

// A line's alpha falls with its length against the graph's spread: pure, so
// the engine's import of three is beside it.

test('a short line is whole, a long one a fifth, and none is lost', () => {
  const spread = 500
  assert.equal(lineFade(0, spread), 1)
  assert.equal(lineFade(LINE_FADE.from * spread, spread), 1, 'whole up to a tenth of the spread')
  assert.ok(Math.abs(lineFade(spread, spread) - LINE_FADE.to) < 1e-12, 'a fifth at the spread')
  assert.equal(lineFade(4 * spread, spread), LINE_FADE.to, 'no lower beyond it')
  assert.equal(lineFade(40, 0), 1, 'a graph without a spread fades nothing')
  assert.equal(lineFade(40, NaN), 1)
})

test('the fall is in order: a longer line is never the brighter', () => {
  let last = Infinity
  for (let len = 0; len <= 1200; len += 7) {
    const k = lineFade(len, 400)
    assert.ok(k <= last + 1e-12, `${len}: ${k} after ${last}`)
    assert.ok(k >= LINE_FADE.to - 1e-12 && k <= 1)
    last = k
  }
  // The half of the way from the knee to the spread is the half of the fall.
  const at = LINE_FADE.from + (1 - LINE_FADE.from) / 2
  assert.ok(Math.abs(lineFade(at * 400, 400) - (1 + LINE_FADE.to) / 2) < 1e-12)
})
