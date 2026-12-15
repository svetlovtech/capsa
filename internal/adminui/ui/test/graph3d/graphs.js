// Three synthetic graphs of a fixed seed — test material for the layout's
// figures of shape (measures.js); never imported by the page. The same graph
// on every run and on every machine: the only chance here is a seeded
// xorshift32 over whole numbers, nothing of the clock or of Math.random.

// chance is a seeded source: a number from 0 to 1, the same series for a seed.
export function chance(seed) {
  return () => {
    seed = (seed ^ (seed << 13)) | 0
    seed = (seed ^ (seed >>> 17)) | 0
    seed = (seed ^ (seed << 5)) | 0
    return (seed >>> 0) / 4294967296
  }
}

// book keeps the lines unique: a line is kept once, a star never to itself.
function book(n) {
  const seen = new Set()
  const pairs = []
  return {
    pairs,
    add(a, b) {
      if (a === b) return false
      const key = a < b ? a * n + b : b * n + a
      if (seen.has(key)) return false
      seen.add(key)
      pairs.push(a, b)
      return true
    },
  }
}

// (A) Communities: 1,200 stars in 24 communities of 50 — three to six lines
// inside its community for every star, and for one star in fifteen one line to
// another community — beside 40 islands.
export function communities() {
  const n = 1240
  const rand = chance(20261214)
  const b = book(n)
  for (let i = 0; i < 1200; i++) {
    const own = Math.floor(i / 50)
    const lines = 3 + Math.floor(rand() * 4)
    for (let k = 0; k < lines; k++) b.add(i, own * 50 + Math.floor(rand() * 50))
    if (i % 15 === 0) {
      const other = (own + 1 + Math.floor(rand() * 23)) % 24
      b.add(i, other * 50 + Math.floor(rand() * 50))
    }
  }
  return { n, pairs: Int32Array.from(b.pairs) }
}

// (B) Hubs: 1,200 stars by preferential attachment — a new star takes one to
// four lines to earlier ones, an already linked star chosen the more often the
// more it is linked — beside 40 islands. The shape of a bundle with hubs.
export function hubs() {
  const n = 1240
  const rand = chance(1224)
  const b = book(n)
  const chosen = [] // an entry for every end of every line made
  for (let v = 1; v < 1200; v++) {
    const want = 1 + Math.floor(rand() * 4)
    let made = 0
    for (let tries = 0; made < want && tries < 12; tries++) {
      const u = chosen.length ? chosen[Math.floor(rand() * chosen.length)] : 0
      if (!b.add(v, u)) continue
      made++
      chosen.push(v, u)
    }
  }
  return { n, pairs: Int32Array.from(b.pairs) }
}

// (C) Chains: 400 stars in twenty chains of twenty, each linked to the next,
// beside 60 islands.
export function chains() {
  const n = 460
  const pairs = []
  for (let c = 0; c < 20; c++) for (let k = 0; k < 19; k++) pairs.push(c * 20 + k, c * 20 + k + 1)
  return { n, pairs: Int32Array.from(pairs) }
}

// (D) A stand: 228 stars — 220 in ten communities of twenty-two, two lines or
// more inside its community for every star, two of each community joined to
// the next — beside eight islands; 453 lines. The size of a base a stand
// shows; it measures how many constellations are named at rest.
export function stand() {
  const n = 228
  const rand = chance(1228)
  const b = book(n)
  for (let i = 8; i < n; i++) for (let k = 0; k < 2; k++) b.add(i, 8 + Math.floor((i - 8) / 22) * 22 + Math.floor(rand() * 22))
  while (b.pairs.length < 2 * 433) {
    const own = Math.floor(rand() * 10)
    b.add(8 + own * 22 + Math.floor(rand() * 22), 8 + own * 22 + Math.floor(rand() * 22))
  }
  for (let own = 0; own < 10; own++)
    for (const off of [0, 11]) b.add(8 + own * 22 + off, 8 + ((own + 1) % 10) * 22 + Math.floor(rand() * 22))
  return { n, pairs: Int32Array.from(b.pairs) }
}

export const GRAPHS = { communities, hubs, chains }
