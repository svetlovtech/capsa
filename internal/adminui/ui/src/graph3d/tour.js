// The tour of a galaxy, pure: the stops of «Show me around», in their order,
// each with the stars it frames and the two parts of its caption. The tour
// visits the constellations of three stars and more — the biggest first, ten
// at the most; a galaxy with fewer than three of them is shown by the
// neighbourhoods of its six most linked stars instead. Nothing here draws,
// reads the address or asks anything: the page hands it what it holds — the
// stars, the lines on the canvas, the constellations and the stars by their
// links — and writes what it answers.

import { reach } from './explore.js'

export const STOPS = 10 // a tour's stops, at the most
export const STAR_STOPS = 6 // the neighbourhoods a tour visits when the galaxy has too few constellations
export const MIN_CONSTELLATIONS = 3 // under this many constellations of three stars, the tour visits stars
const CONSTELLATION = 3 // a community under three stars draws no haze and is no stop

const count = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`
const titleOf = (nodes, i) => nodes[i].title || nodes[i].path || ''

// linesWithin is how many of the lines on the canvas join two stars of a set.
const linesWithin = (pairs, stars, n) => {
  const inSet = new Uint8Array(n)
  for (const i of stars) inSet[i] = 1
  let within = 0
  for (const [a, b] of pairs) if (inSet[a] && inSet[b]) within++
  return within
}

// tourOf answers the stops in their order. A constellation's stop frames its
// stars and is captioned by its hub's title and a line of its counts — the
// stars and the lines among them; a star's frames the star and its one-hop
// neighbours and is captioned by its title and its links on the canvas. A
// star with no line on the canvas has no neighbourhood and is no stop, and a
// star is visited once. hubs is the stars by their links, the most linked
// first; without it the lines on the canvas say.
export function tourOf(nodes, pairs, groups, hubs = null) {
  const big = (groups || []).filter((g) => g.size >= CONSTELLATION).slice(0, STOPS)
  if (big.length >= MIN_CONSTELLATIONS) {
    return big.map((g) => ({
      kind: 'constellation',
      stars: [...g.stars],
      hub: g.hub,
      title: titleOf(nodes, g.hub),
      line: `${count(g.size, 'star')} · ${count(linesWithin(pairs, g.stars, nodes.length), 'line')} within`,
    }))
  }
  const degree = new Int32Array(nodes.length)
  for (const [a, b] of pairs) {
    if (a === b) continue
    degree[a]++
    degree[b]++
  }
  const order = hubs || nodes.map((_, i) => i).sort((a, b) => degree[b] - degree[a] || a - b)
  const out = []
  for (const i of order) {
    if (out.length >= STAR_STOPS) break
    if (!degree[i]) continue
    out.push({ kind: 'star', stars: reach(pairs, i), star: i, title: titleOf(nodes, i), line: count(degree[i], 'link') })
  }
  return out
}

// visited is the share of the linked stars that stand in a constellation the
// tour visits — the figure a tour is read by on a made graph.
export function visited(n, pairs, stops) {
  const linked = new Uint8Array(n)
  const seen = new Uint8Array(n)
  for (let e = 0; e + 1 < pairs.length; e += 2) {
    linked[pairs[e]] = 1
    linked[pairs[e + 1]] = 1
  }
  let stars = 0
  let held = 0
  for (const s of stops) {
    if (s.kind !== 'constellation') continue
    for (const i of s.stars) seen[i] = 1
  }
  for (let i = 0; i < n; i++) {
    if (!linked[i]) continue
    stars++
    if (seen[i]) held++
  }
  return stars ? held / stars : 0
}
