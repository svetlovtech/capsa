import test from 'node:test'
import assert from 'node:assert/strict'
import { newLayout } from '../../src/graph3d/layout.js'
import { chains, chance, communities, GRAPHS, hubs } from './graphs.js'
import { figures, islandsApart, lineRatio, purity, volume } from './measures.js'

// The figures are tried first on hand-made positions: a tight cluster, a
// scattered one, a plane. places writes x, y and z a star from its index.
const places = (n, at) => {
  const q = new Float32Array(n * 3)
  for (let i = 0; i < n; i++) q.set(at(i), i * 3)
  return q
}
// ball is a spread over a ball of the radius: the golden-angle spiral, the
// height advancing evenly — the layout's own seed, at any size.
const ball = (i, n, R) => {
  const u = 1 - (2 * (i + 0.5)) / n
  const r = R * Math.sqrt(1 - u * u)
  const golden = Math.PI * (3 - Math.sqrt(5))
  return [r * Math.cos(i * golden), r * Math.sin(i * golden), R * u]
}
const ring = (n, of = 0, size = n) =>
  Int32Array.from(Array.from({ length: size }, (_, k) => [of + k, of + ((k + 1) % size)]).flat())

test('the line ratio: a tight cluster is under a third, a scattered one is not', () => {
  const n = 120
  const pairs = ring(60)
  const tight = places(n, (i) => ball(i % 60, 60, i < 60 ? 5 : 200))
  const scattered = places(n, (i) => ball(i, n, 200))
  assert.ok(lineRatio(tight, n, pairs) < 0.35, `${lineRatio(tight, n, pairs)}`)
  assert.ok(lineRatio(scattered, n, pairs) > 0.6, `${lineRatio(scattered, n, pairs)}`)
  // A graph with no line has no ratio.
  assert.ok(Number.isNaN(lineRatio(tight, n, new Int32Array(0))))
})

test('purity: stars within two hops of one another stand together, or do not', () => {
  const n = 160
  const pairs = Int32Array.from(Array.from({ length: 20 }, (_, g) => [...ring(8, g * 8)]).flat())
  const tight = places(n, (i) => {
    const [x, y, z] = ball(i % 8, 8, 3)
    return [x + 100 * (Math.floor(i / 8) % 5), y + 100 * Math.floor(Math.floor(i / 8) / 5), z]
  })
  const rand = chance(7)
  const scattered = places(n, () => ball(Math.floor(rand() * 160), 160, 500))
  assert.ok(purity(tight, n, pairs) > 0.5, `${purity(tight, n, pairs)}`)
  assert.ok(purity(scattered, n, pairs) < 0.1, `${purity(scattered, n, pairs)}`)
})

test('islands apart: a shell stands beyond the linked stars, a clump does not', () => {
  const n = 130
  const pairs = ring(100)
  const shell = places(n, (i) => ball(i % (i < 100 ? 100 : 30), i < 100 ? 100 : 30, i < 100 ? 10 : 100))
  const clump = places(n, (i) => ball(i % (i < 100 ? 100 : 30), i < 100 ? 100 : 30, i < 100 ? 10 : 1))
  assert.ok(islandsApart(shell, n, pairs) > 1.2, `${islandsApart(shell, n, pairs)}`)
  assert.ok(islandsApart(clump, n, pairs) < 1.2, `${islandsApart(clump, n, pairs)}`)
})

test('a volume, not a plane: the three spreads within one to two of one another', () => {
  const lattice = (flat) =>
    places(216, (i) => {
      const a = i % 6
      const b = Math.floor(i / 6) % 6
      const c = Math.floor(i / 36)
      return [a, b, flat ? 0 : c]
    })
  const pairs = new Int32Array(0)
  assert.ok(volume(lattice(false), 216, pairs).ratio <= 2, `${volume(lattice(false), 216, pairs).ratio}`)
  assert.ok(volume(lattice(true), 216, pairs).ratio > 2, `${volume(lattice(true), 216, pairs).ratio}`)
})

test('the three graphs are the same on every run, in the shape they were given', () => {
  const a = communities()
  const b = hubs()
  const c = chains()
  assert.equal(a.n, 1240)
  assert.equal(c.n, 460)
  assert.equal(b.n, 1240)
  for (const [g, islands] of [
    [a, 40],
    [b, 40],
    [c, 60],
  ]) {
    const linked = new Uint8Array(g.n)
    for (let e = 0; e + 1 < g.pairs.length; e += 2) linked[g.pairs[e]] = linked[g.pairs[e + 1]] = 1
    assert.equal(g.n - linked.reduce((s, v) => s + v, 0), islands, `${g.pairs.length / 2} lines`)
    const seen = new Set()
    for (let e = 0; e + 1 < g.pairs.length; e += 2) {
      assert.notEqual(g.pairs[e], g.pairs[e + 1])
      const key = Math.min(g.pairs[e], g.pairs[e + 1]) * g.n + Math.max(g.pairs[e], g.pairs[e + 1])
      assert.ok(!seen.has(key), 'a line is kept once')
      seen.add(key)
    }
  }
  assert.deepEqual(communities(), a)
  assert.deepEqual(hubs(), b)
  assert.deepEqual(chains(), c)
})

// The figures at rest, pinned where a threshold was given: the line ratio
// under 0.35 on the communities, purity over a half there and over a third on
// the hubs, the islands over 1.2 times as far as the linked stars, and the
// three spreads within one to two of one another. On the hubs the line ratio
// is printed and never pinned: a line from a leaf to a hub is a radius long
// in every layout, and purity is the figure that says whether a graph of hubs
// reads as clusters.
const HELD = {
  communities: { lineRatio: 0.35, purity: 0.5 },
  hubs: { purity: 0.35 },
  chains: {},
}

test('the figures of the three graphs at rest stand at their thresholds, and two runs are alike to the bit', () => {
  for (const [name, make] of Object.entries(GRAPHS)) {
    const { n, pairs } = make()
    const layout = newLayout(n, pairs)
    while (!layout.step());
    const q = layout.positions()
    const f = figures(q, n, pairs)
    const held = HELD[name]
    if (held.lineRatio !== undefined) assert.ok(f.lineRatio < held.lineRatio, `${name}: the line ratio ${f.lineRatio}`)
    if (held.purity !== undefined) assert.ok(f.purity > held.purity, `${name}: purity ${f.purity}`)
    assert.ok(f.islandsApart > 1.2, `${name}: the islands ${f.islandsApart} times as far`)
    assert.ok(f.volume >= 1 && f.volume <= 2, `${name}: the spreads ${f.volume}`)
    const again = newLayout(n, pairs)
    while (!again.step());
    assert.deepEqual(again.positions(), q, `${name}: the same positions on two runs`)
  }
})

// The figures of the three graphs at rest, and the time to rest, are printed
// only when asked for — a slow machine must not fail a test, and a build's own
// run does not wait a minute for a figure. CAPSA_LAYOUT_TIME=1 npm test.
const timed = process.env.CAPSA_LAYOUT_TIME === '1'
test(
  'the figures of the three graphs at rest, and the time to rest, printed',
  { skip: !timed && 'set CAPSA_LAYOUT_TIME=1 to measure the layout' },
  () => {
    console.log(`node ${process.version}`)
    for (const [name, make] of Object.entries(GRAPHS)) {
      const { n, pairs } = make()
      const layout = newLayout(n, pairs)
      const from = performance.now()
      while (!layout.step());
      const ms = performance.now() - from
      const f = figures(layout.positions(), n, pairs)
      console.log(
        `${name}: ${n} stars, ${pairs.length / 2} lines, ${layout.ticks} ticks, ${(ms / 1000).toFixed(2)} s — ` +
          `line ratio ${f.lineRatio.toFixed(3)}, purity ${f.purity.toFixed(3)}, islands apart ${f.islandsApart.toFixed(2)}, volume ${f.volume.toFixed(2)}`,
      )
    }
  },
)
