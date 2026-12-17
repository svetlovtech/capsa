// How a galaxy is explored, pure: which stars the finder lists, the trail of
// the stars opened in turn, and the place the address carries. Nothing here
// draws, reads the address or asks anything: the page hands it what it holds
// — the stars and the lines on the canvas — and writes what it answers. The
// set of kinds the address carries is read and written by legend.js.
import { readKinds, readWord, writeKinds } from './legend.js'

export const MATCHES = 8 // the finder's list, at the most
export const HOPS = [0, 1, 2] // how far an opened star's neighbourhood is lit

const links = (n) => (n.links_in || 0) + (n.links_out || 0)
const byPath = (a, b) => (a < b ? -1 : a > b ? 1 : 0)
const holds = (n, s) => String(n.title || '').toLowerCase().includes(s) || String(n.path || '').toLowerCase().includes(s)

// searchOf is the search's mask: a star whose title or path holds the query,
// the case no difference; with no query, every star.
export function searchOf(nodes, query) {
  const s = String(query ?? '').trim().toLowerCase()
  if (!s) return nodes.map(() => true)
  return nodes.map((n) => holds(n, s))
}

// matchesOf is the finder's list: the stars whose title or path holds the
// query, the most linked first, ties in path order, eight at the most. What
// the page dims by a star's kind is no business of the finder's: a title or a
// path that holds the query is a match.
export function matchesOf(nodes, query) {
  const s = String(query ?? '').trim().toLowerCase()
  if (!s) return []
  const out = []
  for (let i = 0; i < nodes.length; i++) if (holds(nodes[i], s)) out.push(i)
  out.sort((a, b) => links(nodes[b]) - links(nodes[a]) || byPath(nodes[a].path, nodes[b].path))
  return out.length > MATCHES ? out.slice(0, MATCHES) : out
}

// reach is a star and its one-hop neighbours over the lines on the canvas:
// what a flight frames.
export function reach(pairs, i) {
  const out = [i]
  for (const [a, b] of pairs) {
    if (a === i && !out.includes(b)) out.push(b)
    else if (b === i && !out.includes(a)) out.push(a)
  }
  return out
}

// PATH_HOPS is how far a path is looked for, in hops: a path found within it
// is named «within N hops», one not found «no path within N hops» — never
// «no path», for the base may hold more than the map draws and the bound may
// have ended the walk. Eight at first; it moves only by a measurement written
// beside it (internal/adminui/DESIGN.md, the Graph).
export const PATH_HOPS = 8

const undrawn = (i) => !Number.isInteger(i) || i < 0

// pathOf is the shortest path between two stars along the lines on the
// canvas — breadth-first, each line walked both ways, as reach walks, a tie
// in the order of the lines. It answers the stars in order and the lines
// between them; a star the page does not draw — an index below zero — is
// answered «not drawn», a star the walk does not reach in `bound` hops «no
// path within the bound». A star to itself is a path of no line.
export function pathOf(pairs, from, to, bound = PATH_HOPS) {
  if (undrawn(from) || undrawn(to)) return { stars: null, lines: null, reason: 'not drawn' }
  if (from === to) return { stars: [from], lines: [] }
  // Each star's lines as a list, in the order of the lines: a line's two
  // ends are two slots of one table.
  let n = 0
  for (let k = 0; k < pairs.length; k++) if (pairs[k][0] >= n || pairs[k][1] >= n) n = Math.max(pairs[k][0], pairs[k][1]) + 1
  if (from >= n || to >= n) return { stars: null, lines: null, reason: 'bound' } // a star with no line is drawn, and alone
  const head = new Int32Array(n).fill(-1)
  const lineOf = new Int32Array(pairs.length * 2)
  const after = new Int32Array(pairs.length * 2).fill(-1)
  for (let k = pairs.length - 1; k >= 0; k--) {
    for (let end = 1; end >= 0; end--) {
      const slot = k * 2 + end
      const v = pairs[k][end]
      after[slot] = head[v]
      head[v] = slot
      lineOf[slot] = k
    }
  }
  // The walk: a star is reached once, by the first line that comes to it in
  // the breadth's order; `by` is the slot that reached it.
  const by = new Int32Array(n).fill(-2)
  by[from] = -1
  let frontier = [from]
  for (let depth = 0; depth < bound && frontier.length; depth++) {
    const next = []
    for (const i of frontier) {
      for (let slot = head[i]; slot >= 0; slot = after[slot]) {
        const k = lineOf[slot]
        const j = pairs[k][0] === i ? pairs[k][1] : pairs[k][0]
        if (by[j] !== -2) continue
        by[j] = slot
        if (j === to) return walked(pairs, lineOf, by, to)
        next.push(j)
      }
    }
    frontier = next
  }
  return { stars: null, lines: null, reason: 'bound' }
}

// walked is the path read back from the walk: the slots that reached its
// stars, the first star first.
const walked = (pairs, lineOf, by, to) => {
  const stars = [to]
  const lines = []
  for (let j = to; by[j] >= 0; ) {
    const line = pairs[lineOf[by[j]]]
    lines.push(line)
    j = line[0] === j ? line[1] : line[0]
    stars.push(j)
  }
  return { stars: stars.reverse(), lines: lines.reverse() }
}

// lightOf is what each star is drawn at on the flat Map — the 3D view's rule
// for an opened star: at one hop the star and its neighbours lit and the rest
// at a tenth, at two the neighbours' neighbours at a half too; a constellation
// chosen lights its stars alone; a path lights its own stars alone, whatever
// else is opened or chosen. Nothing opened: whole.
export function lightOf(n, pairs, { selected = -1, hops = 0, chosen = null, path = null } = {}) {
  const light = new Float32Array(n).fill(1)
  const group = path ? path.stars : chosen || (hops > 0 && selected >= 0 ? reach(pairs, selected) : null)
  if (!group || !group.length) return light
  const lit = new Uint8Array(n)
  for (const i of group) lit[i] = 1
  for (let i = 0; i < n; i++) if (!lit[i]) light[i] = 0.1
  if (!chosen && !path && hops === 2)
    for (const j of group)
      for (const k of reach(pairs, j)) if (!lit[k]) light[k] = 0.5
  return light
}

// lightAt is what a star is drawn at in the 3D view: the search's share and
// the choice's multiplied — and, while a choice lights the canvas (the hops of
// an opened star, a constellation chosen), the choice's share alone where it
// is the more. The query that found a star stands after its pick, and the
// search dims what the choice leaves, never the choice's own.
export const lightAt = (bySearch, byChoice, kept) => Math.max(bySearch * byChoice, kept ? byChoice : 0)

// hazeOf is what a constellation's haze is drawn at in the 3D view: whole;
// under a search the share of its stars that match, as before; nothing under
// an opened star's hops — a haze is a constellation's and the lit set is a
// neighbourhood's, and from near at hand a haze at its whole light covered
// the stage; under a constellation chosen its own alone, whatever the search.
export function hazeOf(stars, { match = null, opened = false, chosen = null } = {}) {
  if (opened) return 0
  if (chosen) {
    for (let k = 0; k < stars.length; k++) if (chosen[stars[k]]) return 1
    return 0
  }
  if (!match) return 1
  let hit = 0
  for (let k = 0; k < stars.length; k++) if (match[stars[k]]) hit++
  return stars.length ? hit / stars.length : 0
}

// alightOf says whether a star is alight on the flat Map — the same rule: at
// a half or more, by the search or by the choice that lights the canvas.
export const alightOf = (matched, light, picked) => light >= 0.5 && (matched || picked)

// The trail is the stars opened in turn, as a browser keeps its history: the
// paths in their order and a cursor. It is a value — every step answers a
// new one, and a step that opens nothing answers the same.
export const newTrail = () => ({ entries: [], at: -1 })

// trailPush is the trail after a star is opened: the same star twice in a row
// is one entry, and an opening forward of the cursor drops what stood after it.
export function trailPush(trail, path) {
  if (!path || trail.entries[trail.at] === path) return trail
  const entries = [...trail.entries.slice(0, trail.at + 1), path]
  return { entries, at: entries.length - 1 }
}

const step = (trail, to) => (to < 0 || to >= trail.entries.length ? null : { trail: { entries: trail.entries, at: to }, star: trail.entries[to] })
// trailBack is the step back: the trail after it and the star it opens — null
// at the first entry, nowhere to go.
export const trailBack = (trail) => step(trail, trail.at - 1)
// trailForward is the step forward, the same.
export const trailForward = (trail) => step(trail, trail.at + 1)

// rawOf is a parameter's value as the address carries it, encoded — null
// when it is not there. The address is walked by hand for the kinds alone:
// URLSearchParams decodes a value whole, and their list is split before each
// kind is decoded.
export function rawOf(search, name) {
  for (const part of String(search ?? '').replace(/^[?#]/, '').split('&')) {
    const at = part.indexOf('=')
    if (readWord(at < 0 ? part : part.slice(0, at)) === name) return at < 0 ? '' : part.slice(at + 1)
  }
  return null
}

// readPlace is the place the address carries: the star opened, the second
// star of a path, whether Near is chosen, how many hops of its neighbourhood
// are lit and the kinds the legend keeps pressed. A hop out of 0, 1 and 2 is 0.
export function readPlace(search) {
  const p = new URLSearchParams(search ?? '')
  const hop = p.get('hop')
  return { star: p.get('star') ?? '', to: p.get('to') ?? '', near: p.get('near') === '1', hop: hop === '1' ? 1 : hop === '2' ? 2 : 0, kinds: readKinds(rawOf(search, 'kind')) }
}

// placeSearch is the address's query for a place: what is default writes nothing.
export function placeSearch(place) {
  const p = new URLSearchParams()
  if (place.star) p.set('star', place.star)
  if (place.to) p.set('to', place.to)
  if (place.near) p.set('near', '1')
  if (place.hop === 1 || place.hop === 2) p.set('hop', String(place.hop))
  // The kinds are written after the rest, between commas: the address reads
  // «?kind=Note,Decision», as a person would write it.
  const kinds = place.kinds && place.kinds.length ? `kind=${writeKinds(place.kinds)}` : ''
  return [p.toString(), kinds].filter(Boolean).join('&')
}

// keptPlace is a place whose stars the base draws: one it lacks is dropped —
// the star opened, the second star of a path.
export function keptPlace(place, paths) {
  const star = !place.star || paths.includes(place.star) ? place.star : ''
  const to = !place.to || paths.includes(place.to) ? place.to : ''
  return star === place.star && to === place.to ? place : { ...place, star, to }
}

// prunedPlace is a place as the base keeps it: a star it does not draw — the
// star opened or the second star of a path — and a kind it lacks are dropped
// from the address, all together; the place itself when it keeps them. A path
// asked from no opened star opens the star chosen for it. The page asks with
// the base's stars — on load, when the graph comes or changes, and on
// popstate, where the address is read again and the graph does not change.
// missedTo is the second star a pruning drops: the path the address named
// and the map does not draw. The address drops it, as it drops every star it
// does not draw; the page keeps it for the caption, which says that no path
// was walked. Null when the pruning dropped no second star.
export function missedTo(place, nodes) {
  return place.to && !nodes.some((n) => n.path === place.to) ? place.to : null
}

export function prunedPlace(place, nodes) {
  const drawn = (path) => nodes.some((n) => n.path === path)
  let star = place.star && !drawn(place.star) ? '' : place.star
  let to = place.to && !drawn(place.to) ? '' : place.to
  if (!star && to) {
    star = to
    to = ''
  }
  const kinds = (place.kinds ?? []).filter((k) => nodes.some((n) => n.type === k))
  return star === place.star && to === place.to && kinds.length === (place.kinds ?? []).length ? place : { ...place, star, to, kinds }
}
