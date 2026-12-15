// The graph's places, in three dimensions: pure — the same stars and lines
// give the same positions to the bit, on every load and in every process.
// The layout is the house's own, stepped by hand: whoever runs it owns the
// pace. Nothing is placed by chance — there is no random source here at all.
//
// A star is pushed away from every star near it, as the flat Map pushes its
// stars (stars.js' tick): the nearer, the harder, and nothing beyond the
// cutoff — at a tenth alone when the two are within two hops of each other:
// a line's ends, or two stars one star is linked to, sit together and a
// cluster reads. A line is a spring to a line's length: a short one pushes its
// ends apart, a long one draws them together, and the more its stars are
// linked the weaker it is — a hub's many lines must not crush the graph. A star with
// no line — an island — is held to the shell round the linked stars, where the
// repulsion spreads them: a thin shell, never a clump at the centre. The near
// edges are no second layout: they are lines over this one.
//
// The repulsion asks of a uniform grid, as the flat Map asks of one in two
// dimensions: a star meets the stars in the twenty-seven cells round its own,
// and no other — the pairs a cutoff keeps are the work, the rest is not.

const K = 40 // a line's length at rest
const K2 = K * K
const CUT = 2 // the cutoff of the repulsion, in lengths of a line
const CUT2 = (CUT * K) * (CUT * K)
const TEMP = 60 // a step's bound, at the start
const REST = 0.4 // and at rest
const SPRING = 6 // a spring's strength, before the share of its stars' links
const PULL = 0.02 // the pull to the centre
const SHELL = 0.6 // how firmly an island is held to the shell
const KIN = 0.1 // the share of the repulsion between two stars within two hops
const CLEARED = 12 // how far the shell stands beyond the farthest linked star
const CELLS = 40 // the grid's cells on an axis, at most
const GOLDEN = Math.PI * (3 - Math.sqrt(5))

// newLayout takes n stars and their lines — pairs is [from, to] by index, as
// stars.js' newLayout takes them — and gives a layout that is stepped by
// hand: step() runs one tick and says whether it is at rest; positions()
// writes x, y and z a star at a time into a Float32Array.
//
// The seeds are the flat layout's spiral wound on a sphere — the same golden
// angle, the height advancing evenly — so they are spread and never in a
// plane. The layout cools over a number of ticks that depends on the count
// alone, so the work is bounded and two runs are alike.
export function newLayout(n, pairs) {
  const x = new Float32Array(n)
  const y = new Float32Array(n)
  const z = new Float32Array(n)
  const R = 6 * Math.sqrt(n)
  for (let i = 0; i < n; i++) {
    const u = 1 - (2 * (i + 0.5)) / n
    const r = R * Math.sqrt(1 - u * u)
    x[i] = r * Math.cos(i * GOLDEN)
    y[i] = r * Math.sin(i * GOLDEN)
    z[i] = R * u
  }
  const islands = new Uint8Array(n).fill(1)
  const lines = []
  for (let e = 0; e + 1 < pairs.length; e += 2) {
    const a = pairs[e]
    const b = pairs[e + 1]
    if (!(a >= 0 && a < n && b >= 0 && b < n) || a === b) continue
    islands[a] = 0
    islands[b] = 0
    lines.push(a, b)
  }
  const deg = new Uint16Array(n)
  for (let e = 0; e + 1 < lines.length; e += 2) {
    deg[lines[e]]++
    deg[lines[e + 1]]++
  }
  // Two stars are kin within two hops: a line between them, or a star both
  // are linked to. The pairs are kept as a bit a pair — the star's row and
  // the other's column — and asked of the repulsion alone.
  const kin = new Uint32Array((n * n + 31) >>> 5)
  const head = new Int32Array(n).fill(-1)
  const next = new Int32Array(lines.length)
  for (let e = 0; e + 1 < lines.length; e += 2) {
    next[e] = head[lines[e]]
    head[lines[e]] = e
    next[e + 1] = head[lines[e + 1]]
    head[lines[e + 1]] = e + 1
  }
  for (let i = 0; i < n; i++) {
    const row = i * n
    for (let a = head[i]; a >= 0; a = next[a]) {
      const j = lines[a ^ 1]
      kin[(row + j) >>> 5] |= 1 << ((row + j) & 31)
      for (let b = head[j]; b >= 0; b = next[b]) {
        const k = lines[b ^ 1]
        kin[(row + k) >>> 5] |= 1 << ((row + k) & 31)
      }
    }
  }
  const linked = []
  const alone = []
  for (let i = 0; i < n; i++) (islands[i] ? alone : linked).push(i)

  const ticks = n === 0 ? 0 : n > 1200 ? 300 : 400
  const cells = CELLS * CELLS * CELLS
  return {
    n,
    pairs: Int32Array.from(lines),
    deg,
    x,
    y,
    z,
    dx: new Float32Array(n),
    dy: new Float32Array(n),
    dz: new Float32Array(n),
    islands,
    tick: 0,
    ticks,
    temp: TEMP,
    decay: (REST / TEMP) ** (1 / ticks),
    cellOf: new Int32Array(n),
    order: new Uint32Array(n),
    start: new Int32Array(cells + 1),
    fill: new Int32Array(cells),
    step() {
      if (this.tick >= ticks) return true
      const { dx, dy, dz, cellOf, order, start, fill } = this
      dx.fill(0)
      dy.fill(0)
      dz.fill(0)

      // The grid: a cell's side is the cutoff, unless that makes more cells
      // than are kept — then a cell is wider and holds more stars. The stars
      // are counted into their cells and listed by them.
      let ax = Infinity
      let bx = -Infinity
      let ay = Infinity
      let by = -Infinity
      let az = Infinity
      let bz = -Infinity
      for (let i = 0; i < n; i++) {
        if (x[i] < ax) ax = x[i]
        if (x[i] > bx) bx = x[i]
        if (y[i] < ay) ay = y[i]
        if (y[i] > by) by = y[i]
        if (z[i] < az) az = z[i]
        if (z[i] > bz) bz = z[i]
      }
      const side = Math.max(CUT * K, Math.max(bx - ax, by - ay, bz - az) / (CELLS - 1))
      const nx = Math.floor((bx - ax) / side) + 1
      const ny = Math.floor((by - ay) / side) + 1
      const nz = Math.floor((bz - az) / side) + 1
      const count = nx * ny * nz
      start.fill(0, 0, count + 1)
      for (let i = 0; i < n; i++) {
        const c = (Math.min(nx - 1, Math.floor((x[i] - ax) / side)) * ny + Math.min(ny - 1, Math.floor((y[i] - ay) / side))) * nz + Math.min(nz - 1, Math.floor((z[i] - az) / side))
        cellOf[i] = c
        start[c + 1]++
      }
      for (let c = 0; c < count; c++) start[c + 1] += start[c]
      fill.set(start.subarray(0, count))
      for (let i = 0; i < n; i++) order[fill[cellOf[i]]++] = i

      // The repulsion: every pair nearer than the cutoff, each asked once.
      for (let i = 0; i < n; i++) {
        const c = cellOf[i]
        const ck = c % nz
        const cj = ((c / nz) | 0) % ny
        const ci = (c / (ny * nz)) | 0
        const px = x[i]
        const py = y[i]
        const pz = z[i]
        const a0 = ci > 0 ? ci - 1 : 0
        const b0 = cj > 0 ? cj - 1 : 0
        const d0 = ck > 0 ? ck - 1 : 0
        const a1 = ci < nx - 1 ? ci + 1 : nx - 1
        const b1 = cj < ny - 1 ? cj + 1 : ny - 1
        const d1 = ck < nz - 1 ? ck + 1 : nz - 1
        for (let a = a0; a <= a1; a++) {
          for (let b = b0; b <= b1; b++) {
            const row = (a * ny + b) * nz
            for (let d = d0; d <= d1; d++) {
              const cell = row + d
              for (let k = start[cell]; k < start[cell + 1]; k++) {
                const j = order[k]
                if (j <= i) continue
                const ex = px - x[j]
                const ey = py - y[j]
                const ez = pz - z[j]
                let d2 = ex * ex + ey * ey + ez * ez
                if (d2 >= CUT2) continue
                if (d2 < 0.01) d2 = 0.01
                const len = Math.sqrt(d2)
                const pair = i * n + j
                const f = (K2 / len) * ((kin[pair >>> 5] >> (pair & 31)) & 1 ? KIN : 1)
                const ux = (ex / len) * f
                const uy = (ey / len) * f
                const uz = (ez / len) * f
                dx[i] += ux
                dy[i] += uy
                dz[i] += uz
                dx[j] -= ux
                dy[j] -= uy
                dz[j] -= uz
              }
            }
          }
        }
      }

      // The lines are springs, weak in proportion to the more linked of
      // their stars' many lines.
      const { pairs, deg } = this
      for (let e = 0; e + 1 < pairs.length; e += 2) {
        const a = pairs[e]
        const b = pairs[e + 1]
        const ex = x[b] - x[a]
        const ey = y[b] - y[a]
        const ez = z[b] - z[a]
        const len = Math.sqrt(ex * ex + ey * ey + ez * ez) || 0.1
        const f = ((len - K) / len) * (SPRING / Math.min(deg[a], deg[b]))
        const ux = ex * f
        const uy = ey * f
        const uz = ez * f
        dx[a] += ux
        dy[a] += uy
        dz[a] += uz
        dx[b] -= ux
        dy[b] -= uy
        dz[b] -= uz
      }

      // A mild pull keeps the graph about its centre.
      for (let i = 0; i < n; i++) {
        dx[i] -= x[i] * PULL
        dy[i] -= y[i] * PULL
        dz[i] -= z[i] * PULL
      }

      // The islands are held to the shell: clear of the farthest linked star,
      // and never inside a ball the islands fill at the seed's spacing. The
      // radius is read from the linked stars as they stand, so the shell
      // follows the graph as it assembles.
      if (alone.length) {
        let far = 0
        for (let k = 0; k < linked.length; k++) {
          const i = linked[k]
          far = Math.max(far, Math.sqrt(x[i] * x[i] + y[i] * y[i] + z[i] * z[i]))
        }
        const radius = Math.max(3.2 * Math.sqrt(alone.length), far + CLEARED)
        for (let k = 0; k < alone.length; k++) {
          const i = alone[k]
          const d = Math.sqrt(x[i] * x[i] + y[i] * y[i] + z[i] * z[i]) || 1e-6
          const g = ((radius - d) / d) * SHELL
          dx[i] += x[i] * g
          dy[i] += y[i] * g
          dz[i] += z[i] * g
        }
      }

      // Every star moves by its force's way, a step no longer than the
      // temperature, which cools.
      const temp = this.temp
      for (let i = 0; i < n; i++) {
        const m = Math.sqrt(dx[i] * dx[i] + dy[i] * dy[i] + dz[i] * dz[i]) || 1
        const step = Math.min(m, temp)
        x[i] += (dx[i] / m) * step
        y[i] += (dy[i] / m) * step
        z[i] += (dz[i] / m) * step
      }
      this.temp *= this.decay
      this.tick++
      return this.tick >= ticks
    },
    positions(out = new Float32Array(n * 3)) {
      for (let i = 0; i < n; i++) {
        out[i * 3] = x[i]
        out[i * 3 + 1] = y[i]
        out[i * 3 + 2] = z[i]
      }
      return out
    },
  }
}
