// The constellations of a graph, pure: the communities of its lines, found
// by modularity — the first phase of Louvain. Every linked star begins in a
// community of its own; then, each in turn in the order of its index, a star
// leaves its community and takes that of a neighbour when the move raises the
// modularity, and a tie stays; the rounds end when one moves nothing. The
// phase is run over the graph of the communities it found — a community a
// star, the lines between them summed — as Louvain runs it, until a level
// moves nothing: over the stars alone a chain stands in pairs, each star held
// to its partner by a gain no single move beats. The gains are whole numbers
// — a line weighs one, and the gain of joining a community is its weight to
// the star less the community's weight times the star's, over the graph's —
// so nothing is compared through a float, and the answer is the same to the
// bit on every machine. An island, a star with no line, is in no community.
// Nothing here draws, asks or makes a random number: the layout does not
// enter, only the lines on the canvas.

export const COMMUNITY_ROUNDS = 50 // the bound of the rounds at a level: reached, the answer says so
export const COMMUNITY_LEVELS = 8 // the bound of the levels

// level is the first phase over a weighted graph of k stars: edges are a flat
// array of ends and weights in turn (a, b, w), a line inside a community a
// line from a star to itself, counted twice in its weight. It answers the
// community of every star, the rounds and whether the bound was reached.
function level(k, edges) {
  const twice = edges.reduce((s, v, at) => (at % 3 === 2 ? s + 2 * v : s), 0) // two of the graph's weight
  const weight = new Int32Array(k) // a star's weight: its lines, a line to itself twice
  const count = new Int32Array(k)
  for (let e = 0; e + 2 < edges.length; e += 3) {
    const a = edges[e]
    const b = edges[e + 1]
    weight[a] += edges[e + 2]
    weight[b] += edges[e + 2]
    count[a]++
    if (b !== a) count[b]++
  }
  const start = new Int32Array(k + 1)
  for (let i = 0; i < k; i++) start[i + 1] = start[i] + count[i]
  const adj = new Int32Array(start[k])
  const line = new Int32Array(start[k])
  const at = start.slice(0, k)
  for (let e = 0; e + 2 < edges.length; e += 3) {
    const a = edges[e]
    const b = edges[e + 1]
    adj[at[a]] = b
    line[at[a]++] = edges[e + 2]
    if (b !== a) {
      adj[at[b]] = a
      line[at[b]++] = edges[e + 2]
    }
  }
  // A community is born as its first star's index and keeps that id.
  const of = new Int32Array(k)
  const total = weight.slice() // the weight that leaves a community
  for (let i = 0; i < k; i++) of[i] = i
  const to = new Int32Array(k) // a star's weight to each community it touches
  const touched = [] // those communities, once each
  let rounds = 0
  let settled = false
  while (rounds < COMMUNITY_ROUNDS && !settled) {
    rounds++
    let moved = 0
    for (let i = 0; i < k; i++) {
      const d = weight[i]
      if (!d) continue
      const own = of[i]
      total[own] -= d
      touched.length = 0
      for (let c = start[i]; c < start[i + 1]; c++) {
        const j = adj[c]
        if (j === i) continue
        const community = of[j]
        if (!to[community]) touched.push(community)
        to[community] += line[c]
      }
      // The star's own community is the first candidate, as it stands without
      // the star: another takes its place only by a strictly greater gain,
      // and of two that tie the one with the smaller id.
      let best = own
      let gain = twice * to[own] - total[own] * d
      let other = false
      for (const community of touched) {
        if (community === own) continue
        const g = twice * to[community] - total[community] * d
        if (g > gain || (other && g === gain && community < best)) {
          best = community
          gain = g
          other = true
        }
      }
      if (best !== own) moved++
      of[i] = best
      total[best] += d
      for (const community of touched) to[community] = 0
    }
    settled = moved === 0
  }
  return { of, rounds, capped: !settled }
}

// communitiesOf takes the stars' count and the lines — a flat array, the two
// ends of a line in turn, as the layout takes them — and answers the community
// of every star (of[i], −1 for an island) and the communities as groups, the
// biggest first, ties by the smaller first index: their stars in the order of
// their index, their hub — the most linked of them, ties by the smaller
// index — and their size. rounds is how many rounds ran over the levels,
// levels how many ran, and capped says that the bound of the rounds was
// reached at a level before one moved nothing.
export function communitiesOf(n, pairs) {
  const deg = new Int32Array(n)
  let lines = 0
  for (let e = 0; e + 1 < pairs.length; e += 2) {
    if (pairs[e] === pairs[e + 1]) continue // a link to itself is no line here
    deg[pairs[e]]++
    deg[pairs[e + 1]]++
    lines++
  }
  let edges = new Int32Array(lines * 3)
  for (let e = 0, w = 0; e + 1 < pairs.length; e += 2) {
    if (pairs[e] === pairs[e + 1]) continue
    edges[w++] = pairs[e]
    edges[w++] = pairs[e + 1]
    edges[w++] = 1
  }
  const of = new Int32Array(n)
  for (let i = 0; i < n; i++) of[i] = i
  let k = n // the stars of the level: a community of the last one
  let at = null // a community's id at a level, as the star it is at the next
  let rounds = 0
  let levels = 0
  let capped = false
  while (levels < COMMUNITY_LEVELS) {
    levels++
    const r = level(k, edges)
    rounds += r.rounds
    if (at) for (let i = 0; i < n; i++) of[i] = r.of[at.get(of[i])]
    else of.set(r.of)
    // A level at its bound is the last: what it found stands, and the answer
    // says so. A level whose first round moved nothing merged nothing.
    if (r.capped) {
      capped = true
      break
    }
    if (r.rounds === 1) break
    // The graph of the communities: a community a star, numbered by its id,
    // a line between two of them the sum of the lines of their stars.
    const ids = [...new Set(r.of)].sort((a, b) => a - b)
    at = new Map(ids.map((id, j) => [id, j]))
    const sum = new Map()
    for (let e = 0; e + 2 < edges.length; e += 3) {
      const a = at.get(r.of[edges[e]])
      const b = at.get(r.of[edges[e + 1]])
      const key = a < b ? a * k + b : b * k + a
      sum.set(key, (sum.get(key) || 0) + edges[e + 2])
    }
    const next = new Int32Array(sum.size * 3)
    let w = 0
    for (const [key, x] of sum) {
      next[w++] = Math.floor(key / k)
      next[w++] = key % k
      next[w++] = x
    }
    edges = next
    k = ids.length
  }
  // The communities as groups, in the order they are named in: the stars of
  // each in the order of their index, and the hub among them.
  const members = new Map()
  for (let i = 0; i < n; i++) {
    if (!deg[i]) continue
    if (!members.has(of[i])) members.set(of[i], [])
    members.get(of[i]).push(i)
  }
  const groups = [...members.values()]
    .map((stars) => {
      let hub = stars[0]
      for (const i of stars) if (deg[i] > deg[hub]) hub = i
      return { stars: Int32Array.from(stars), hub, size: stars.length }
    })
    .sort((a, b) => b.size - a.size || a.stars[0] - b.stars[0])
  const answer = new Int32Array(n).fill(-1)
  groups.forEach((g, id) => {
    g.id = id
    for (const i of g.stars) answer[i] = id
  })
  return { of: answer, groups, rounds, levels, capped }
}

// purity is the share of the linked stars whose community holds the majority
// of the stars linked to them — the figure a planted graph is read by.
export function purity(n, pairs, of) {
  const inside = new Int32Array(n)
  const all = new Int32Array(n)
  for (let e = 0; e + 1 < pairs.length; e += 2) {
    const a = pairs[e]
    const b = pairs[e + 1]
    all[a]++
    all[b]++
    if (of[a] === of[b]) inside[a]++, inside[b]++
  }
  let linked = 0
  let held = 0
  for (let i = 0; i < n; i++) {
    if (!all[i]) continue
    linked++
    if (2 * inside[i] > all[i]) held++
  }
  return linked ? held / linked : 1
}
