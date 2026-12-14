// The graph's places, in three dimensions: pure — the same stars and lines
// give the same positions to the bit, on every load and in every process.
// The layout is d3-force-3d's, stepped by hand: whoever runs it owns the
// pace, and the simulation's own timer is never started. Its random source
// is a seeded one, and no star asks it: the seeds and the velocities are
// set, so nothing is placed by chance.
//
// A star with a line is drawn to its neighbours and away from every star. A
// star with none — an island — is drawn to the shell round the linked stars,
// where the repulsion spreads them: a thin shell, never a clump at the
// centre. The near edges are no second layout: they are lines over this one.
import { forceLink, forceManyBody, forceSimulation, forceX, forceY, forceZ } from 'd3-force-3d'

const GOLDEN = Math.PI * (3 - Math.sqrt(5))
// The strengths and the distances, in one place: the layout is tuned here.
const REPULSION = -40
const PULL = 0.04
const SHELL = 0.4
const CLEARED = 12 // how far the shell stands beyond the linked stars

// seeded is the package's own way, written here so the seed is seen: a
// linear congruential generator.
function seeded(seed) {
  let s = seed >>> 0
  return () => ((s = (Math.imul(s, 1664525) + 1013904223) >>> 0) / 4294967296)
}

const length = (p) => Math.sqrt(p.x * p.x + p.y * p.y + p.z * p.z)

// shell is the islands' force, of d3's own protocol. Each is drawn to the
// sphere round the linked stars: their mean distance from the centre, two
// spreads beyond, and never inside a sphere the islands fill at the seed's
// spacing. The radius is read from the linked stars as they stand, so the
// shell follows the graph while it assembles.
function shell(nodes, linked, islands) {
  let radius = 0
  const force = (alpha) => {
    let mean = 0
    for (let k = 0; k < linked.length; k++) mean += length(nodes[linked[k]])
    mean /= linked.length || 1
    let spread = 0
    for (let k = 0; k < linked.length; k++) spread += (length(nodes[linked[k]]) - mean) ** 2
    radius = Math.max(3.2 * Math.sqrt(islands.length), mean + 2 * Math.sqrt(spread / (linked.length || 1)) + CLEARED)
    for (let k = 0; k < islands.length; k++) {
      const node = nodes[islands[k]]
      const d = length(node) || 1e-6
      const f = ((d - radius) / d) * alpha * SHELL
      node.vx -= node.x * f
      node.vy -= node.y * f
      node.vz -= node.z * f
    }
  }
  return force
}

// newLayout takes n stars and their lines — pairs is [from, to] by index, as
// stars.js' newLayout takes them — and gives a layout that is stepped by
// hand: step() runs one tick and says whether it is at rest; positions()
// writes x, y and z a star at a time into a Float32Array.
//
// The seeds are the flat layout's spiral wound on a sphere — the same golden
// angle, the height advancing evenly — so they are spread and never in a
// plane: a flat start would stay flat, since nothing here is random. The
// layout cools over a number of ticks that depends on the count alone; a
// large graph is cooled faster, so the work is bounded.
export function newLayout(n, pairs) {
  const nodes = new Array(n)
  const R = 6 * Math.sqrt(n)
  for (let i = 0; i < n; i++) {
    const z = 1 - (2 * (i + 0.5)) / n
    const r = R * Math.sqrt(1 - z * z)
    nodes[i] = { x: r * Math.cos(i * GOLDEN), y: r * Math.sin(i * GOLDEN), z: R * z, vx: 0, vy: 0, vz: 0, island: true }
  }
  const links = []
  for (let e = 0; e + 1 < pairs.length; e += 2) {
    const a = pairs[e]
    const b = pairs[e + 1]
    if (!(a >= 0 && a < n && b >= 0 && b < n) || a === b) continue
    nodes[a].island = false
    nodes[b].island = false
    links.push({ source: a, target: b })
  }
  const linked = []
  const islands = []
  for (let i = 0; i < n; i++) (nodes[i].island ? islands : linked).push(i)

  const ticks = n === 0 ? 0 : n > 2500 ? 200 : n > 1200 ? 350 : 600
  const simulation = forceSimulation(nodes, 3)
    .stop()
    .randomSource(seeded(0x2f6e2b1))
    .alphaDecay(1 - Math.pow(0.001, 1 / ticks))
    .force('link', forceLink(links))
    .force('charge', forceManyBody().strength(REPULSION))
    .force('x', forceX(0).strength(PULL))
    .force('y', forceY(0).strength(PULL))
    .force('z', forceZ(0).strength(PULL))
  if (islands.length) simulation.force('shell', shell(nodes, linked, islands))

  return {
    n,
    tick: 0,
    ticks,
    islands: new Uint8Array(n).map((_, i) => (nodes[i].island ? 1 : 0)),
    step() {
      if (this.tick >= ticks) return true
      simulation.tick()
      this.tick++
      return this.tick >= ticks
    },
    positions(out = new Float32Array(n * 3)) {
      for (let i = 0; i < n; i++) {
        const p = nodes[i]
        out[i * 3] = p.x
        out[i * 3 + 1] = p.y
        out[i * 3 + 2] = p.z
      }
      return out
    },
  }
}
