import test from 'node:test'
import assert from 'node:assert/strict'
import { newLayout } from '../../src/graph3d/layout.js'

// A synthetic graph in the shape a bundle's takes: most lines scattered by
// arithmetic, a third to the low indexes, which makes hubs. No randomness.
const graph = (linked, lines) => {
  const pairs = []
  for (let k = 0; k < lines; k++) {
    const a = k % linked
    const b = k % 3 === 0 ? (k * k) % linked : (k * 7919 + 13) % linked
    if (a !== b) pairs.push(a, b)
  }
  return new Int32Array(pairs)
}
const settle = (n, pairs) => {
  const layout = newLayout(n, pairs)
  while (!layout.step());
  return layout
}
const length = (q, i) => Math.hypot(q[i * 3], q[i * 3 + 1], q[i * 3 + 2])

test('the same stars and lines give the same positions, to the bit', () => {
  for (const [n, m] of [[1, 0], [40, 90], [120, 250]]) {
    const pairs = graph(n, m)
    const a = settle(n + 7, pairs).positions()
    const b = settle(n + 7, pairs).positions()
    assert.equal(a.length, (n + 7) * 3)
    assert.deepEqual(new Uint32Array(a.buffer), new Uint32Array(b.buffer))
    // A graph that differs by one line is another graph: two of its islands, joined.
    const other = new Int32Array([...pairs, n, n + 1])
    assert.notDeepEqual(new Uint32Array(a.buffer), new Uint32Array(settle(n + 7, other).positions().buffer))
  }
})

test('an island stands on a thin shell round the linked stars, never among them', () => {
  const linked = 150
  const layout = settle(linked + 45, graph(linked, 400))
  const q = layout.positions()
  let mean = 0
  let far = 0
  let islands = 0
  let low = Infinity
  let high = 0
  for (let i = 0; i < layout.n; i++) {
    const d = length(q, i)
    if (!layout.islands[i]) {
      mean += d
      far = Math.max(far, d)
      continue
    }
    islands++
    low = Math.min(low, d)
    high = Math.max(high, d)
  }
  mean /= linked
  assert.equal(islands, 45)
  assert.ok(low > mean, `the nearest island (${low.toFixed(0)}) stands beyond the linked stars' mean (${mean.toFixed(0)})`)
  assert.ok(low > far, `the shell stands clear of the farthest linked star (${far.toFixed(0)})`)
  assert.ok(high - low < high * 0.2, `the shell is thin: ${low.toFixed(0)} to ${high.toFixed(0)}`)
  // A graph of islands alone is a ball of them: spread, none at the centre.
  const alone = settle(30, new Int32Array(0))
  const p = alone.positions()
  assert.equal(alone.islands.reduce((s, v) => s + v, 0), 30)
  for (let i = 0; i < 30; i++) assert.ok(length(p, i) > 12, 'no island at the centre')
})

test('rest comes after the ticks of the count alone, and nothing moves after it', () => {
  for (const [n, ticks] of [[0, 0], [1, 600], [1000, 600], [1300, 350], [3000, 200]]) {
    assert.equal(newLayout(n, new Int32Array(0)).ticks, ticks, `${n} stars`)
  }
  for (const n of [0, 1, 50]) {
    const layout = newLayout(n, n ? graph(n, 2 * n) : new Int32Array(0))
    let steps = 0
    while (layout.tick < layout.ticks) {
      layout.step()
      steps++
    }
    assert.equal(steps, layout.ticks)
    const atRest = layout.positions()
    assert.equal(layout.step(), true)
    assert.equal(layout.tick, layout.ticks)
    assert.deepEqual(new Uint32Array(atRest.buffer), new Uint32Array(layout.positions().buffer))
  }
  assert.deepEqual([...newLayout(0, new Int32Array(0)).positions()], [])
})

test('the seeds are spread and never in a plane', () => {
  const layout = newLayout(200, new Int32Array(0))
  const q = layout.positions()
  let least = Infinity
  let raised = false
  for (let i = 0; i < 200; i++) {
    raised = raised || Math.abs(q[i * 3 + 2]) > 1
    for (let j = 0; j < i; j++) {
      const d = Math.hypot(q[i * 3] - q[j * 3], q[i * 3 + 1] - q[j * 3 + 1], q[i * 3 + 2] - q[j * 3 + 2])
      least = Math.min(least, d)
    }
  }
  assert.ok(raised, 'a star is off the plane')
  assert.ok(least > 5, `two seeds never meet: the nearest are ${least.toFixed(1)} apart`)
})

// The time to rest is measured only when asked for — a slow machine must not
// fail a test, and a build's own run does not wait a minute for a figure.
// CAPSA_LAYOUT_TIME=1 npm test prints it: a tick's mean and the whole.
const timed = process.env.CAPSA_LAYOUT_TIME === '1'
test(
  'the time to rest, printed',
  { skip: !timed && 'set CAPSA_LAYOUT_TIME=1 to measure the layout' },
  () => {
    console.log(`node ${process.version}`)
    for (const [n, m] of [[2000, 6000], [5000, 15000]]) {
      const layout = newLayout(n, graph(n, m))
      const from = performance.now()
      while (!layout.step());
      const ms = performance.now() - from
      console.log(`layout ${n} stars ${m} lines: ${layout.ticks} ticks, a tick's mean ${((ms / layout.ticks) * 1000).toFixed(0)} us, the whole ${(ms / 1000).toFixed(2)} s`)
    }
  },
)
