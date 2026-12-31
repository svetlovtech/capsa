import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { LINE_FADE, lineEnds, lineFade } from '../../src/graph3d/engine.js'
import { tourOf } from '../../src/graph3d/tour.js'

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

test('two stars and one link: the tour says one link and the lines draw it — the last pair as the first', () => {
  const nodes = [star('p/0', 'One', 1), star('p/1', 'Two')]
  const pairs = [[0, 1]]
  assert.equal(tourOf(nodes, pairs, [])[0].line, '1 link')
  const positions = new Float32Array([1, 2, 3, -1, -2, -3])
  const ends = new Float32Array(6)
  assert.equal(lineEnds(pairs, positions, ends), ends)
  assert.deepEqual([...ends], [1, 2, 3, -1, -2, -3], 'the line runs from the first star to the second')
  assert.deepEqual([...lineEnds([], positions, new Float32Array(6))], [0, 0, 0, 0, 0, 0], 'no pair, no line: nothing is written into a fresh buffer')
  assert.deepEqual(
    [...lineEnds([[0, 1], [1, 2]], new Float32Array([1, 0, 0, 0, 1, 0, 0, 0, 1]), new Float32Array(12))],
    [1, 0, 0, 0, 1, 0, 0, 1, 0, 0, 0, 1],
    'the last of two is written as the first',
  )
  // The colours are written by a loop of the engine's own: neither writer stops a pair short.
  assert.doesNotMatch(readFileSync(new URL('../../src/graph3d/engine.js', import.meta.url), 'utf8'), /e \+ 1 < pairs\.length/)
})

function star(path, title, links) {
  return { path, title, type: 'Concept', links_in: links, links_out: 0 }
}

test('a line with an end the frame has not seen is drawn at nothing: the engine’s wires read the draw’s seen through lineOnStage, the still’s own answer', () => {
  const engine = readFileSync(new URL('../../src/graph3d/engine.js', import.meta.url), 'utf8')
  assert.match(engine, /import \{ lineOnStage \} from '\.\.\/replay-field\.js'/)
  assert.match(engine, /const seen = frameState && draw \? draw\.seen : null/)
  assert.match(engine, /\) \* lineOnStage\(seen, a, b\)\n/, 'every line’s alpha — the lit neighbourhood’s too — is multiplied by it')
  assert.match(engine, /c\[e \* 8 \+ 3\] = c\[e \* 8 \+ 7\] = k/)
})
