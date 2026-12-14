import test from 'node:test'
import assert from 'node:assert/strict'
import { COMMUNITY_ROUNDS, communitiesOf, purity } from '../../src/graph3d/communities.js'
import { chance, chains, communities, GRAPHS, hubs } from './graphs.js'

// lines makes the flat array the layout takes: the two ends of a line in turn.
const lines = (pairs) => Int32Array.from(pairs.flat())

test('two triangles joined by one line give two communities, a star and its leaves one, an island none', () => {
  const two = communitiesOf(6, lines([[0, 1], [1, 2], [2, 0], [3, 4], [4, 5], [5, 3], [2, 3]]))
  assert.equal(two.groups.length, 2)
  assert.deepEqual([two.groups[0].stars, two.groups[1].stars].map((s) => [...s].sort((a, b) => a - b)), [[0, 1, 2], [3, 4, 5]])
  assert.equal(new Set(two.of).size, 2, 'every star is in a community')
  assert.ok(two.groups.every((g) => g.size === 3))
  // A star with four leaves is one constellation, and the star is its hub.
  const star = communitiesOf(5, lines([[0, 1], [0, 2], [0, 3], [0, 4]]))
  assert.equal(star.groups.length, 1)
  assert.equal(star.groups[0].hub, 0)
  assert.deepEqual([...star.of], [0, 0, 0, 0, 0])
  // A star with no line is in no community, and counts in no group.
  const alone = communitiesOf(7, lines([[0, 1], [1, 2], [2, 0], [3, 4], [4, 5], [5, 3], [2, 3]]))
  assert.deepEqual([...alone.of], [0, 0, 0, 1, 1, 1, -1])
  assert.equal(alone.groups.reduce((s, g) => s + g.size, 0), 6)
  assert.ok(communitiesOf(3, new Int32Array(0)).groups.length === 0, 'no line, no constellation')
  assert.deepEqual([...communitiesOf(3, new Int32Array(0)).of], [-1, -1, -1])
  // A link to itself is no line.
  assert.equal(communitiesOf(2, lines([[0, 0]])).groups.length, 0)
})

test('the biggest community is named first, ties by the smaller first index, and the hub is the most linked star', () => {
  // Two triangles and a square: the square first. Two stars tie at two lines
  // each in the square, the smaller index is the hub.
  const g = communitiesOf(7, lines([[0, 1], [1, 2], [2, 0], [3, 4], [4, 5], [5, 6], [6, 3], [2, 4]]))
  assert.equal(g.groups.length, 2)
  assert.equal(g.groups[0].size, 4)
  assert.deepEqual([...g.groups[0].stars], [3, 4, 5, 6])
  assert.ok([3, 4, 5, 6].includes(g.groups[0].hub))
  assert.deepEqual([...g.groups[1].stars], [0, 1, 2])
  // The square's most linked star is 4: it has the line to the triangle.
  assert.equal(g.groups[0].hub, 4)
  assert.equal(g.groups[0].id, 0)
  assert.equal(g.groups[1].id, 1)
  assert.equal(g.of[4], 0)
  assert.equal(g.of[1], 1)
  // Two triangles of a size: the one with the smaller first index stands first.
  const tie = communitiesOf(6, lines([[3, 4], [4, 5], [5, 3], [0, 1], [1, 2], [2, 0]]))
  assert.deepEqual(tie.groups.map((c) => [...c.stars]), [[0, 1, 2], [3, 4, 5]])
})

test('two runs are alike to the bit, and the rounds and the levels are the same', () => {
  for (const make of Object.values(GRAPHS)) {
    const { n, pairs } = make()
    const a = communitiesOf(n, pairs)
    const b = communitiesOf(n, pairs)
    assert.deepEqual(a, b)
    assert.deepEqual([...a.of], [...b.of])
    assert.ok(a.rounds >= 1 && a.rounds <= COMMUNITY_ROUNDS * a.levels)
    assert.ok(a.levels >= 1)
    assert.equal(a.capped, false)
  }
})

// The figures of the contract on the three graphs, pinned at their thresholds:
// on the communities purity 0.9 or more and twenty to twenty-eight communities
// of twenty stars and more; on the chains purity 0.95 or more and one
// community to a chain. On the hubs the count and the largest one's share are printed and
// never pinned — their truth is read by eye.
const HELD = { communities: { purity: 0.9 }, chains: { purity: 0.95 } }

test('the figures on the three graphs stand at their thresholds', () => {
  const made = communities()
  const c = communitiesOf(made.n, made.pairs)
  assert.ok(purity(made.n, made.pairs, c.of) >= HELD.communities.purity, `the communities: purity ${purity(made.n, made.pairs, c.of)}`)
  const twenty = c.groups.filter((g) => g.size >= 20).length
  assert.ok(twenty >= 20 && twenty <= 28, `the communities: ${twenty} of twenty stars and more`)
  assert.ok(c.groups.every((g) => !g.stars.some((i) => i >= 1200)), 'an island is in no constellation')
  const walked = chains()
  const w = communitiesOf(walked.n, walked.pairs)
  assert.ok(purity(walked.n, walked.pairs, w.of) >= HELD.chains.purity, `the chains: purity ${purity(walked.n, walked.pairs, w.of)}`)
  assert.equal(w.groups.length, 20, 'one community to a chain')
  for (const g of w.groups) assert.ok(new Set(g.stars.map((i) => Math.floor(i / 20))).size === 1, `a community holds one chain: ${[...g.stars]}`)
  assert.ok(w.groups.every((g) => g.size === 20))
  const by = hubs()
  const h = communitiesOf(by.n, by.pairs)
  const linked = by.n - [...h.of].filter((v) => v < 0).length
  console.log(`hubs: ${h.groups.length} communities, the largest ${h.groups[0].size} stars, ${(h.groups[0].size / linked).toFixed(3)} of the ${linked} linked; purity ${purity(by.n, by.pairs, h.of).toFixed(3)}`)
})

// The times of the three graphs and of a graph of 5,000 stars and 15,000
// lines — both ends of a line chosen by a seeded source — printed only when
// asked for: a slow machine must not fail a test. CAPSA_LAYOUT_TIME=1 npm test.
const timed = process.env.CAPSA_LAYOUT_TIME === '1'
test(
  'the time of the three graphs and of five thousand stars, printed',
  { skip: !timed && 'set CAPSA_LAYOUT_TIME=1 to measure' },
  () => {
    const rand = chance(5000)
    const seen = new Set()
    const pairs = []
    while (pairs.length < 30000) {
      const a = Math.floor(rand() * 5000)
      const b = Math.floor(rand() * 5000)
      if (a === b) continue
      const key = a < b ? a * 5000 + b : b * 5000 + a
      if (seen.has(key)) continue
      seen.add(key)
      pairs.push(a, b)
    }
    console.log(`node ${process.version}`)
    for (const [name, make] of [...Object.entries(GRAPHS), ['big', () => ({ n: 5000, pairs: Int32Array.from(pairs) })]]) {
      const { n, pairs: p } = make()
      const from = performance.now()
      const c = communitiesOf(n, p)
      const ms = performance.now() - from
      const linked = n - [...c.of].filter((v) => v < 0).length
      const twenty = c.groups.filter((g) => g.size >= 20).length
      console.log(
        `${name}: ${n} stars, ${p.length / 2} lines, ${c.groups.length} communities (${twenty} of twenty and more), the largest ${c.groups[0]?.size} (${((c.groups[0]?.size || 0) / linked).toFixed(3)} of ${linked} linked), ` +
          `purity ${purity(n, p, c.of).toFixed(3)}, ${c.rounds} rounds over ${c.levels} levels${c.capped ? ', at the bound' : ''}, ${(ms / 1000).toFixed(3)} s`,
      )
    }
  },
)
