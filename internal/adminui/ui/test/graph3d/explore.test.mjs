import test from 'node:test'
import assert from 'node:assert/strict'
import { MATCHES, PATH_HOPS, alightOf, hazeOf, keptPlace, lightAt, lightOf, matchesOf, missedTo, newTrail, pathOf, placeSearch, prunedPlace, readPlace, reach, searchOf, trailBack, trailForward, trailPush } from '../../src/graph3d/explore.js'
import { chance } from './graphs.js'

const star = (path, title, links = 0, type = 'Concept') => ({ path, title, type, links_in: links, links_out: 0 })
// Twelve stars: three whose title or path holds «deploy», two of them linked alike.
const nodes = [
  star('ops/deploy', 'Deploy', 3),
  star('run/deploy-script', '', 5, 'Skill'),
  star('a/ansIBLE', 'Deploying', 5),
  star('b/rollback', 'Rollback'),
  star('c/up', 'deploy'),
  ...Array.from({ length: 7 }, (_, k) => star(`x/${k}`, `deploy ${k}`, k + 1)),
]

test('the finder lists the most linked first, ties in path order, eight at the most', () => {
  const found = matchesOf(nodes, 'deploy')
  assert.equal(found.length, MATCHES, 'eleven match: eight are listed')
  assert.deepEqual(matchesOf(nodes, 'DEPLOY'), [11, 10, 2, 1, 9, 8, 0, 7], 'the most linked first, the case no difference')
  assert.deepEqual(matchesOf(nodes, 'deploy').slice(2, 4), [2, 1], 'three linked alike: the path decides')
  assert.deepEqual(matchesOf(nodes, 'rollback'), [3], 'a title alone')
  assert.deepEqual(matchesOf(nodes, 'script'), [1], 'a path alone')
  assert.deepEqual(matchesOf(nodes, '  '), [], 'no query, no list')
  // A star the search dims by its kind is still a match: the mask is the page's, the list is the query's.
  const dim = searchOf(nodes, 'deploy').map((m, i) => m && nodes[i].type !== 'Skill')
  assert.equal(dim[1], false)
  assert.ok(matchesOf(nodes, 'deploy').includes(1))
})

test('the search lights a title or a path, and nothing is lit out of the query', () => {
  assert.deepEqual(searchOf(nodes, 'rollb'), [false, false, false, true, false, false, false, false, false, false, false, false])
  assert.deepEqual(searchOf(nodes, ''), nodes.map(() => true))
  assert.deepEqual(searchOf(nodes, 'X/1'), nodes.map((n) => n.path === 'x/1'))
})

test('the trail is walked back and forward, a branch drops what stood after it, and the same star twice is one entry', () => {
  let t = newTrail()
  assert.equal(trailBack(t), null)
  assert.equal(trailForward(t), null)
  t = trailPush(t, 'a')
  assert.deepEqual(t, { entries: ['a'], at: 0 })
  assert.equal(trailPush(t, 'a'), t, 'the same star twice in a row is one entry')
  t = trailPush(trailPush(t, 'b'), 'c')
  assert.deepEqual(t.entries, ['a', 'b', 'c'])
  const back = trailBack(t)
  assert.equal(back.star, 'b')
  assert.deepEqual(back.trail, { entries: ['a', 'b', 'c'], at: 1 })
  assert.equal(trailBack(back.trail).star, 'a')
  assert.equal(trailBack(trailBack(back.trail).trail), null, 'the first entry: nowhere to go back')
  const forth = trailForward(back.trail)
  assert.equal(forth.star, 'c')
  assert.equal(trailForward(forth.trail), null, 'the last entry: nowhere to go forward')
  // From b a new star is opened: c is dropped, and forward is nowhere.
  const branched = trailPush(back.trail, 'd')
  assert.deepEqual(branched, { entries: ['a', 'b', 'd'], at: 2 })
  assert.equal(trailForward(branched), null)
  // The value is never changed in place.
  assert.deepEqual(t.entries, ['a', 'b', 'c'])
  assert.equal(trailPush(t, ''), t, 'nothing opened changes nothing')
})

test('the address carries the star, Near and the hops — read, written and dropped', () => {
  // The kinds the legend keeps pressed are the same place's (legend.test.mjs).
  assert.deepEqual(readPlace('?star=ops%2Fdeploy&near=1&hop=1'), { star: 'ops/deploy', near: true, hop: 1, to: '', kinds: [] })
  assert.deepEqual(readPlace('?star=a%20b&hop=2'), { star: 'a b', near: false, hop: 2, to: '', kinds: [] })
  assert.deepEqual(readPlace('?hop=3'), { star: '', near: false, hop: 0, to: '', kinds: [] }, 'a hop out of its bounds is 0')
  assert.deepEqual(readPlace('?hop=0&near=0'), { star: '', near: false, hop: 0, to: '', kinds: [] })
  assert.deepEqual(readPlace(''), { star: '', near: false, hop: 0, to: '', kinds: [] })
  assert.equal(placeSearch({ star: 'ops/deploy', near: true, hop: 1 }), 'star=ops%2Fdeploy&near=1&hop=1')
  assert.equal(placeSearch({ star: 'a b', near: false, hop: 2 }), 'star=a+b&hop=2')
  assert.equal(placeSearch({ star: '', near: false, hop: 0 }), '', 'a default place writes nothing')
  assert.equal(placeSearch({ star: '', near: false, hop: 3 }), '', 'a hop out of its bounds writes nothing')
  assert.deepEqual(readPlace(placeSearch({ star: 'a/b', near: true, hop: 2 })), { star: 'a/b', near: true, hop: 2, to: '', kinds: [] }, 'what is written is read back')
  const paths = nodes.map((n) => n.path)
  assert.equal(keptPlace(readPlace('?star=ops%2Fdeploy'), paths).star, 'ops/deploy')
  assert.deepEqual(keptPlace(readPlace('?star=gone&hop=1'), paths), { star: '', near: false, hop: 1, to: '', kinds: [] }, 'a star the base lacks is dropped, the rest stands')
})

test('a star the base does not draw and a kind it lacks are dropped from the address together, in one place', () => {
  const base = [{ path: 'a', type: 'Note' }, { path: 'b', type: 'Decision' }]
  const gone = readPlace('?star=gone&kind=Task')
  assert.deepEqual(prunedPlace(gone, base), { ...gone, star: '', kinds: [] }, 'the star dropped, the kind is dropped too')
  const one = readPlace('?star=gone&kind=Note&hop=1')
  assert.deepEqual(prunedPlace(one, base), { ...one, star: '' }, 'a kind the base has stands')
  const kind = readPlace('?kind=Task,Note')
  assert.deepEqual(prunedPlace(kind, base), { ...kind, kinds: ['Note'] }, 'a kind the base lacks is dropped, a kind it has stands')
  const whole = readPlace('?star=a&kind=Note,Decision&near=1')
  assert.equal(prunedPlace(whole, base), whole, 'a place the base keeps is itself')
  assert.deepEqual(prunedPlace(readPlace('?kind=Task'), []), { ...readPlace('?kind=Task'), kinds: [] }, 'with no star drawn every kind is dropped')
})

test('the address carries the second star of a path — written beside the star opened, read, and dropped when not drawn', () => {
  assert.equal(placeSearch({ star: 'a', to: 'ops/deploy', near: false, hop: 1, kinds: [] }), 'star=a&to=ops%2Fdeploy&hop=1', 'after the star opened')
  assert.equal(readPlace('?star=a&to=b%20c').to, 'b c')
  assert.equal(readPlace('?star=a').to, '', 'no second star: none')
  assert.deepEqual(readPlace(placeSearch({ star: 'a', to: 'b/c', near: false, hop: 0, kinds: [] })), { star: 'a', to: 'b/c', near: false, hop: 0, kinds: [] }, 'what is written is read back')
  const base = [{ path: 'a', type: 'Note' }, { path: 'b', type: 'Decision' }]
  const both = readPlace('?star=a&to=b&hop=1')
  assert.equal(prunedPlace(both, base), both, 'two stars drawn: the place is itself')
  const far = readPlace('?star=a&to=gone&hop=1')
  assert.deepEqual(prunedPlace(far, base), { ...far, to: '' }, 'a second star the base does not draw is dropped, the rest stands')
  assert.deepEqual(keptPlace(far, ['a']), { ...far, to: '' }, 'and kept the same way')
  assert.equal(keptPlace(both, ['a', 'b']), both)
  const none = readPlace('?to=b&hop=1')
  assert.deepEqual(prunedPlace(none, base), { ...none, star: 'b', to: '' }, 'a path asked from no opened star opens the star chosen for it')
  const lost = readPlace('?to=gone')
  assert.deepEqual(prunedPlace(lost, base), { ...lost, star: '', to: '' }, 'a star chosen and not drawn opens nothing')
  assert.deepEqual(prunedPlace(readPlace('?star=gone&to=b'), base), { ...readPlace('?star=gone&to=b'), star: 'b', to: '' }, 'the star opened gone, the path is gone with it and its other end is opened')
})

test('a flight frames a star and its one-hop neighbours; an opened star lights its neighbourhood at one hop and at two', () => {
  const pairs = [[0, 1], [1, 2], [2, 3], [3, 4], [5, 6]]
  assert.deepEqual(reach(pairs, 1), [1, 0, 2])
  assert.deepEqual(reach(pairs, 4), [4, 3])
  assert.deepEqual(reach(pairs, 7), [7], 'a star alone')
  assert.deepEqual(reach(pairs, 0), [0, 1])
  // The lights as the page reads them: a Float32Array, read to a hundredth.
  const at = (what) => [...what].map((v) => Math.round(v * 100) / 100)
  const whole = Array(8).fill(1)
  assert.deepEqual(at(lightOf(8, pairs, {})), whole)
  assert.deepEqual(at(lightOf(8, pairs, { selected: 1, hops: 0 })), whole, 'no hop: nothing is dimmed')
  assert.deepEqual(at(lightOf(8, pairs, { selected: 1, hops: 1 })), [1, 1, 1, 0.1, 0.1, 0.1, 0.1, 0.1])
  assert.deepEqual(at(lightOf(8, pairs, { selected: 1, hops: 2 })), [1, 1, 1, 0.5, 0.1, 0.1, 0.1, 0.1])
  assert.deepEqual(at(lightOf(8, pairs, { selected: 7, hops: 1 })), [0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 1], 'a star alone lights itself')
  assert.deepEqual(at(lightOf(8, pairs, { chosen: [5, 6] })), [0.1, 0.1, 0.1, 0.1, 0.1, 1, 1, 0.1], 'a constellation chosen lights its stars')
  // The query that found a star stands after its pick: the choice's light is
  // not cut by the search, in the 3D view and on the flat Map alike.
  assert.equal(lightAt(0.1, 1, true), 1, 'a neighbour the search does not match is lit at the hops')
  assert.equal(lightAt(0.1, 0.5, true), 0.5, 'the second ring keeps its half')
  assert.equal(lightAt(0.1, 0.1, true), 0.1, 'outside the lit set the search and the choice agree')
  assert.equal(lightAt(0.1, 1, false), 0.1, 'with nothing chosen the search rules')
  assert.equal(lightAt(1, 1, false), 1)
  assert.equal(alightOf(false, 1, true), true)
  assert.equal(alightOf(true, 0.5, false), true, 'a match at a half is alight')
  assert.equal(alightOf(false, 0.5, true), true)
  assert.equal(alightOf(false, 0.1, true), false)
  assert.equal(alightOf(false, 1, false), false, 'the search dims a star it does not match when nothing is chosen')
})

test('a haze is whole, the share of its stars that match under a search, out under an opened star, and its own alone under a constellation chosen', () => {
  const stars = [0, 1, 2, 3]
  assert.equal(hazeOf(stars), 1, 'with nothing chosen a haze is whole')
  assert.equal(hazeOf(stars, { match: [true, false, false, true] }), 0.5, 'under a search the share that match')
  assert.equal(hazeOf(stars, { match: [false, false, false, false] }), 0)
  assert.equal(hazeOf(stars, { opened: true }), 0, 'an opened star leaves every haze out')
  assert.equal(hazeOf(stars, { opened: true, match: [true, true, true, true] }), 0, 'the search lights none back')
  const chosen = [1, 0, 1, 0]
  assert.equal(hazeOf([0, 2], { chosen }), 1, 'the constellation chosen keeps its own')
  assert.equal(hazeOf([1, 3], { chosen }), 0, 'the others are out')
  assert.equal(hazeOf([0, 2], { chosen, match: [false, true, false, true] }), 1, 'its own stands whatever the search')
  assert.equal(hazeOf([], { match: [] }), 0)
})

test('the shortest path is the fewest hops along the lines, each walked both ways, a tie in the order of the lines', () => {
  // 0 — 1 — 2 — 3 the long way, 0 — 4 — 3 the short one, 5 hung off 3.
  const pairs = [[0, 1], [1, 2], [2, 3], [0, 4], [4, 3], [3, 5]]
  assert.deepEqual(pathOf(pairs, 0, 3), { stars: [0, 4, 3], lines: [[0, 4], [4, 3]] }, 'the shorter of two')
  assert.deepEqual(pathOf(pairs, 3, 0), { stars: [3, 4, 0], lines: [[4, 3], [0, 4]] }, 'walked back: the lines as they are written')
  assert.deepEqual(pathOf(pairs, 5, 1), { stars: [5, 3, 2, 1], lines: [[3, 5], [2, 3], [1, 2]] }, 'a line written to the star is walked from it')
  assert.deepEqual(pathOf(pairs, 2, 2), { stars: [2], lines: [] }, 'a star to itself is a path of no line')
  // Two ways of two hops: the one whose line comes first in the order of the lines.
  const tie = [[0, 1], [0, 2], [1, 3], [2, 3]]
  assert.deepEqual(pathOf(tie, 0, 3).stars, [0, 1, 3], 'the first line wins the tie')
  assert.deepEqual(pathOf([[0, 2], [0, 1], [1, 3], [2, 3]], 0, 3).stars, [0, 2, 3], 'and the other order the other')
})

test('a star not drawn is said so, and a star not reached within the bound is said so — never «no path»', () => {
  const pairs = Array.from({ length: 9 }, (_, k) => [k, k + 1]) // a chain of ten stars
  assert.equal(PATH_HOPS, 8, 'the bound stands at eight until a measurement moves it')
  assert.deepEqual(pathOf(pairs, 0, 9, 9), { stars: [0, 1, 2, 3, 4, 5, 6, 7, 8, 9], lines: pairs }, 'a path of exactly the bound is found')
  assert.deepEqual(pathOf(pairs, 0, 9), { stars: null, lines: null, reason: 'bound' }, 'one hop more than the bound is not, by the default bound')
  assert.deepEqual(pathOf(pairs, 0, 8), { stars: [0, 1, 2, 3, 4, 5, 6, 7, 8], lines: pairs.slice(0, 8) }, 'eight hops are within eight')
  assert.deepEqual(pathOf(pairs, 0, 10), { stars: null, lines: null, reason: 'bound' }, 'a star with no line is drawn, and alone: the bound ended the walk')
  assert.deepEqual(pathOf(pairs, -1, 3), { stars: null, lines: null, reason: 'not drawn' }, 'the star opened is not drawn')
  assert.deepEqual(pathOf(pairs, 0, -1), { stars: null, lines: null, reason: 'not drawn' }, 'the second star is not drawn')
  assert.deepEqual(pathOf(pairs, 1.5, 3), { stars: null, lines: null, reason: 'not drawn' })
  assert.deepEqual(pathOf([], 0, 0), { stars: [0], lines: [] }, 'no line at all: a star to itself')
  assert.deepEqual(pathOf([], 0, 1), { stars: null, lines: null, reason: 'bound' })
})

test('a path lights its stars alone — beside the opened star\'s hops, a constellation and a search', () => {
  const pairs = [[0, 1], [1, 2], [2, 3], [0, 4], [4, 3], [3, 5]]
  const path = pathOf(pairs, 0, 3)
  const at = (what) => [...what].map((v) => Math.round(v * 100) / 100) // a Float32Array, read to a hundredth
  assert.deepEqual(at(lightOf(6, pairs, { path })), [1, 0.1, 0.1, 1, 1, 0.1], 'the stars of the path lit, the rest at a tenth')
  assert.deepEqual(at(lightOf(6, pairs, { path, selected: 0, hops: 2 })), [1, 0.1, 0.1, 1, 1, 0.1], 'not the opened star\'s neighbourhood: a path is the choice')
  assert.deepEqual(at(lightOf(6, pairs, { path, chosen: [1, 2] })), [1, 0.1, 0.1, 1, 1, 0.1], 'not a constellation\'s')
  assert.deepEqual(at(lightOf(6, pairs, { path: pathOf(pairs, 0, -1) })), [1, 1, 1, 1, 1, 1], 'no path asked of, nothing is dimmed')
})

// A thousand pairs over a graph of five thousand stars and fifteen thousand
// lines — both ends chosen by a seeded source — every answer walked back.
// The worst time is printed only when asked for: a slow machine must not fail
// a test. CAPSA_LAYOUT_TIME=1 npm test.
const timed = process.env.CAPSA_LAYOUT_TIME === '1'
test('a thousand pairs over five thousand stars are answered, the worst time printed', { skip: !timed && 'set CAPSA_LAYOUT_TIME=1 to measure' }, () => {
  const rand = chance(5000)
  const seen = new Set()
  const pairs = []
  while (pairs.length < 15000) {
    const a = Math.floor(rand() * 5000)
    const b = Math.floor(rand() * 5000)
    if (a === b) continue
    const key = a < b ? a * 5000 + b : b * 5000 + a
    if (seen.has(key)) continue
    seen.add(key)
    pairs.push([a, b])
  }
  const joined = new Set(pairs.map(([a, b]) => (a < b ? a * 5000 + b : b * 5000 + a)))
  const lengths = new Map()
  let worst = 0
  let none = 0
  for (let k = 0; k < 1000; k++) {
    const from = Math.floor(rand() * 5000)
    const to = Math.floor(rand() * 5000)
    const at = performance.now()
    const p = pathOf(pairs, from, to)
    worst = Math.max(worst, performance.now() - at)
    if (!p.stars) {
      none++
      continue
    }
    assert.equal(p.stars[0], from)
    assert.equal(p.stars[p.stars.length - 1], to)
    assert.equal(new Set(p.stars).size, p.stars.length, 'a star once in a path')
    for (let i = 1; i < p.stars.length; i++) {
      const a = p.stars[i - 1]
      const b = p.stars[i]
      assert.ok(joined.has(a < b ? a * 5000 + b : b * 5000 + a), 'every hop is a line')
    }
    lengths.set(p.stars.length - 1, (lengths.get(p.stars.length - 1) || 0) + 1)
  }
  console.log(`node ${process.version}; the worst of a thousand pairs ${worst.toFixed(2)} ms; ${none} not reached within ${PATH_HOPS}; the hops: ${[...lengths].sort((a, b) => a[0] - b[0]).map(([h, c]) => `${h}:${c}`).join(' ')}`)
})

test('the second star a pruning drops is kept for the caption, a star drawn is no miss', () => {
  const base = [{ path: 'a' }, { path: 'b' }]
  assert.equal(missedTo({ star: 'a', to: 'gone' }, base), 'gone')
  assert.equal(missedTo({ star: 'a', to: 'b' }, base), null, 'a star the map draws')
  assert.equal(missedTo({ star: 'a' }, base), null, 'no second star asked')
  assert.equal(missedTo({ star: '', to: 'gone' }, base), 'gone', 'named whatever star is opened; the caption asks one')
})
