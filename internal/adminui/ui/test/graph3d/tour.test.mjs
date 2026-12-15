import test from 'node:test'
import assert from 'node:assert/strict'
import { communitiesOf } from '../../src/graph3d/communities.js'
import { MIN_CONSTELLATIONS, STOPS, STAR_STOPS, tourOf, visited } from '../../src/graph3d/tour.js'
import { GRAPHS } from './graphs.js'

const star = (path, title, links = 0) => ({ path, title, type: 'Concept', links_in: links, links_out: 0 })
const lines = (ends) => Int32Array.from(ends.flat())
const groupsOf = (n, ends) => communitiesOf(n, lines(ends)).groups
const byLinks = (nodes) => nodes.map((_, i) => i).sort((a, b) => nodes[b].links_in + nodes[b].links_out - nodes[a].links_in - nodes[a].links_out || a - b)
const names = (n) => Array.from({ length: n }, (_, k) => star(`p/${k}`, `Star ${k}`))

// Three constellations apart from one another: four, six and three stars.
const three = [
  [0, 1], [1, 2], [2, 3], [3, 0], [0, 2],
  [4, 5], [5, 6], [6, 7], [7, 8], [8, 9], [9, 4], [4, 6],
  [10, 11], [11, 12], [12, 10],
]

test('the biggest constellation is the first stop, and a stop carries the stars it frames and its caption', () => {
  const nodes = names(13)
  const tour = tourOf(nodes, three, groupsOf(13, three), byLinks(nodes))
  assert.deepEqual(tour.map((s) => s.kind), ['constellation', 'constellation', 'constellation'])
  assert.deepEqual(tour.map((s) => s.hub), [4, 0, 10], 'the six, the four and the three: the biggest first, a tie of size by the smaller first star')
  assert.deepEqual([...tour[0].stars], [4, 5, 6, 7, 8, 9], 'a stop frames every star of its constellation')
  assert.equal(tour[0].title, 'Star 4', 'a constellation is named by its hub')
  assert.equal(tour[0].line, '6 stars · 7 lines within', 'and counted: its stars and the lines among them')
  assert.equal(tour[1].line, '4 stars · 5 lines within')
  assert.equal(tour[2].title, 'Star 10')
})

test('a long title is the title alone: its counts stand apart from it, whole', () => {
  const nodes = names(13)
  nodes[4].title = 'A title that goes on and on. '.repeat(24)
  const tour = tourOf(nodes, three, groupsOf(13, three), byLinks(nodes))
  assert.equal(tour[0].title, nodes[4].title)
  assert.equal(tour[0].line, '6 stars · 7 lines within', 'the counts are not of the title: the caption cuts the one and keeps the other')
})

test('a tour is ten stops at the most', () => {
  const ends = []
  for (let t = 0; t < 13; t++) ends.push([t * 3, t * 3 + 1], [t * 3 + 1, t * 3 + 2], [t * 3 + 2, t * 3])
  const tour = tourOf(names(39), ends, groupsOf(39, ends))
  assert.equal(STOPS, 10)
  assert.equal(tour.length, STOPS, 'thirteen triangles: ten are visited')
  assert.deepEqual(tour.map((s) => s.hub), [0, 3, 6, 9, 12, 15, 18, 21, 24, 27], 'alike in size, in the order of their stars')
})

test('under three constellations of three stars the stops are the six most linked stars, six at the most', () => {
  // A triangle, a pair and a chain of three: two constellations of three stars, under three.
  const ends = [
    [0, 1], [1, 2], [2, 0],
    [6, 7],
    [8, 9], [9, 10],
  ]
  const nodes = names(11)
  // The most linked by what the base counts is an island on the canvas: its links leave the view.
  nodes[11] = star('p/11', 'Island', 9)
  const groups = groupsOf(12, ends)
  assert.equal(groups.filter((g) => g.size >= 3).length, 2)
  const tour = tourOf(nodes, ends, groups, [11, 9, 0, 1, 2, 8, 10, 6, 7])
  assert.equal(tour.length, STAR_STOPS, 'eight linked stars: six are visited')
  assert.deepEqual(tour.map((s) => s.star), [9, 0, 1, 2, 8, 10], 'the island is no stop: it has no neighbourhood on the canvas')
  assert.ok(tour.every((s) => s.kind === 'star'), 'a constellation of two stars is not a stop')
  assert.deepEqual(tour[0].stars, [9, 8, 10], 'a star is framed with its one-hop neighbours')
  assert.equal(tour[0].title, 'Star 9')
  assert.equal(tour[0].line, '2 links', 'a star is counted by its links on the canvas')
})

test('a star with one link is one link, and a galaxy of islands has no tour', () => {
  const ends = [[0, 1]]
  const nodes = names(5)
  nodes[2].links_in = 7
  const tour = tourOf(nodes, ends, groupsOf(5, ends), byLinks(nodes))
  assert.deepEqual(tour.map((s) => s.star), [0, 1], 'by the lines on the canvas when the base counts another')
  assert.equal(tour[0].line, '1 link')
  assert.deepEqual(tourOf(names(3), [], []), [], 'no line, no stop')
})

test('the stops on the three graphs, printed when asked for and never pinned', { skip: process.env.CAPSA_LAYOUT_TIME !== '1' && 'set CAPSA_LAYOUT_TIME=1 to print the stops' }, () => {
  console.log(`node ${process.version}`)
  for (const [name, make] of Object.entries(GRAPHS)) {
    const { n, pairs } = make()
    const nodes = names(n)
    const degree = new Int32Array(n)
    for (let e = 0; e + 1 < pairs.length; e += 2) {
      degree[pairs[e]]++
      degree[pairs[e + 1]]++
    }
    const ends = []
    for (let e = 0; e + 1 < pairs.length; e += 2) ends.push([pairs[e], pairs[e + 1]])
    for (let i = 0; i < n; i++) nodes[i].links_in = degree[i]
    const groups = communitiesOf(n, pairs).groups
    const tour = tourOf(nodes, ends, groups, byLinks(nodes))
    const kinds = tour.filter((s) => s.kind === 'constellation').length
    console.log(`${name}: ${n} stars, ${pairs.length / 2} lines, ${groups.length} constellations (${groups.filter((g) => g.size >= 3).length} of three stars and more): ${tour.length} stops — ${kinds} constellations, ${tour.length - kinds} stars; ${visited(n, pairs, tour).toFixed(3)} of the linked stars in a visited constellation`)
  }
})
