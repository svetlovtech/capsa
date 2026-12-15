// Four figures of shape, at rest — pure functions of positions and pairs:
// test material, never imported by the page. `q` is x, y and z a star; `n`
// the stars; `pairs` is [from, to] by index.
//
// - lineRatio: the mean length of a line over the mean distance between two
//   unlinked stars — two thousand pairs drawn under a fixed seed.
// - purity: for every linked star, the share of its six nearest linked stars,
//   by the layout's distance, within two hops of it in the graph; the mean.
// - islandsApart: the islands' mean distance from the centre — the linked
//   stars' own — over the linked stars'.
// - volume: the three spreads of the linked stars, along x, y and z, and the
//   largest over the smallest: one is a cube, two a slab, more a plane.
import { chance } from './graphs.js'

const dist = (q, i, j) => Math.hypot(q[i * 3] - q[j * 3], q[i * 3 + 1] - q[j * 3 + 1], q[i * 3 + 2] - q[j * 3 + 2])

export function linkedOf(n, pairs) {
  const linked = new Uint8Array(n)
  for (let e = 0; e + 1 < pairs.length; e += 2) {
    if (pairs[e] >= 0 && pairs[e] < n) linked[pairs[e]] = 1
    if (pairs[e + 1] >= 0 && pairs[e + 1] < n) linked[pairs[e + 1]] = 1
  }
  return linked
}

export function lineRatio(q, n, pairs, draws = 2000) {
  let lines = 0
  let mean = 0
  const joined = new Set()
  for (let e = 0; e + 1 < pairs.length; e += 2) {
    const a = pairs[e]
    const b = pairs[e + 1]
    if (!(a >= 0 && a < n && b >= 0 && b < n) || a === b) continue
    mean += dist(q, a, b)
    lines++
    joined.add(a < b ? a * n + b : b * n + a)
  }
  if (!lines) return NaN
  mean /= lines
  const rand = chance(2000)
  let sum = 0
  let drawn = 0
  for (let tries = 0; drawn < draws && tries < draws * 50; tries++) {
    const a = Math.floor(rand() * n)
    const b = Math.floor(rand() * n)
    if (a === b || joined.has(a < b ? a * n + b : b * n + a)) continue
    sum += dist(q, a, b)
    drawn++
  }
  if (!drawn) return NaN
  return mean / (sum / drawn)
}

// purity: the two hops are walked over the lines alone; a tie in distance is
// broken by the index, so the six are the same on every run.
export function purity(q, n, pairs) {
  const linked = linkedOf(n, pairs)
  const near = Array.from({ length: n }, () => [])
  for (let e = 0; e + 1 < pairs.length; e += 2) {
    if (pairs[e] === pairs[e + 1]) continue
    near[pairs[e]].push(pairs[e + 1])
    near[pairs[e + 1]].push(pairs[e])
  }
  const stars = []
  for (let i = 0; i < n; i++) if (linked[i]) stars.push(i)
  if (!stars.length) return NaN
  const within = new Uint8Array(n)
  let sum = 0
  for (const i of stars) {
    within.fill(0)
    within[i] = 1
    for (const j of near[i]) {
      within[j] = 1
      for (const k of near[j]) within[k] = 1
    }
    let kept = 0 // the six nearest linked stars, the farthest of them last
    const best = []
    for (const j of stars) {
      if (j === i) continue
      const d = dist(q, i, j)
      if (kept === 6 && !(d < best[5][0])) continue
      let at = kept
      while (at > 0 && (best[at - 1][0] > d || (best[at - 1][0] === d && best[at - 1][1] > j))) at--
      if (at === 6) continue
      best.splice(at, 0, [d, j])
      if (best.length > 6) best.pop()
      else kept++
    }
    let close = 0
    for (const [, j] of best) close += within[j]
    sum += close / best.length
  }
  return sum / stars.length
}

// starsOf is the linked stars — every star when none is linked.
const starsOf = (n, linked) => {
  const stars = []
  for (let i = 0; i < n; i++) if (linked[i]) stars.push(i)
  if (stars.length) return stars
  for (let i = 0; i < n; i++) stars.push(i)
  return stars
}

// centre is the linked stars' mean place.
export function centre(q, stars) {
  let x = 0
  let y = 0
  let z = 0
  for (const i of stars) {
    x += q[i * 3]
    y += q[i * 3 + 1]
    z += q[i * 3 + 2]
  }
  return stars.length ? [x / stars.length, y / stars.length, z / stars.length] : [0, 0, 0]
}

export function islandsApart(q, n, pairs) {
  const linked = linkedOf(n, pairs)
  const [cx, cy, cz] = centre(q, starsOf(n, linked))
  let far = 0
  let alone = 0
  let near = 0
  let joined = 0
  for (let i = 0; i < n; i++) {
    const d = Math.hypot(q[i * 3] - cx, q[i * 3 + 1] - cy, q[i * 3 + 2] - cz)
    if (linked[i]) {
      near += d
      joined++
    } else {
      far += d
      alone++
    }
  }
  return alone && joined ? far / alone / (near / joined) : NaN
}

// volume: the spread of the linked stars along each axis, and the largest
// over the smallest.
export function volume(q, n, pairs) {
  const linked = linkedOf(n, pairs)
  const stars = starsOf(n, linked)
  if (!stars.length) return { x: NaN, y: NaN, z: NaN, ratio: NaN }
  const mean = centre(q, stars)
  const sum = [0, 0, 0]
  for (const i of stars) for (let a = 0; a < 3; a++) sum[a] += (q[i * 3 + a] - mean[a]) ** 2
  const [x, y, z] = sum.map((s) => Math.sqrt(s / stars.length))
  return { x, y, z, ratio: Math.max(x, y, z) / Math.min(x, y, z) }
}

export function figures(q, n, pairs) {
  return { lineRatio: lineRatio(q, n, pairs), purity: purity(q, n, pairs), islandsApart: islandsApart(q, n, pairs), volume: volume(q, n, pairs).ratio }
}
