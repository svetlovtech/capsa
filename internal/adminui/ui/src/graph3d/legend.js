// The legend of a galaxy, pure: the mask a set of kinds makes and how it
// joins the search's, what the list under the canvas says of it, the hubs of
// a graph and the constellations the legend lists. Nothing here draws, reads
// the address or asks anything: the page hands it what it holds — the stars
// and the constellations it found — and writes what it answers.

export const HUBS = 8 // the most linked stars the legend lists, at the most
export const CONSTELLATIONS = 10 // the constellations the legend lists, at the most

const links = (n) => (n.links_in || 0) + (n.links_out || 0)
const byPath = (a, b) => (a < b ? -1 : a > b ? 1 : 0)
const none = (kinds) => !kinds || !kinds.length

// readWord is a word of the address as a browser reads it: a plus is a space,
// a percent escape is its character, one that is malformed stands as written.
export function readWord(text) {
  try {
    return decodeURIComponent(String(text).replace(/\+/g, '%20'))
  } catch {
    return String(text)
  }
}

// readKinds is a set of kinds as the address carries it — its list as it
// stands after «kind=», encoded: the kinds between the commas, each decoded
// apart, so a comma inside a kind — written «%2C» — is no separator; each
// once, an empty one out. Its order is the address's.
export function readKinds(text) {
  const out = []
  for (const kind of String(text ?? '').split(',')) {
    const k = readWord(kind).trim()
    if (k && !out.includes(k)) out.push(k)
  }
  return out
}

// writeKinds is a set of kinds as the address writes it: the kinds between
// the commas, each encoded as a path is.
export const writeKinds = (kinds) => (kinds ?? []).map(encodeURIComponent).join(',')

// maskOf is the mask of a set of kinds: null — every star, nothing dimmed —
// with no kind pressed and with a kind the base lacks alone; a star of a
// pressed kind is true otherwise, the rest false.
export function maskOf(nodes, kinds) {
  const set = new Set(kinds ?? [])
  if (!set.size) return null
  let any = false
  const mask = nodes.map((n) => {
    const on = set.has(n.type)
    if (on) any = true
    return on
  })
  return any ? mask : null
}

// keptOf is the mask the page hands the scene and the flat Map: the search's
// and the kinds' — a star is kept that both keep, as to-day's rules combine
// them; one alone is that one; none is null.
export function keptOf(search, kinds) {
  if (!search) return kinds
  if (!kinds) return search
  return search.map((s, i) => Boolean(s && kinds[i]))
}

// matchOf is the page's own match, which it reads as an array at every star —
// the list under the canvas, the picker, a row of the finder: what keptOf
// keeps, and with no query and no kind pressed every star, as the search keeps
// them with no query. The scene and the flat Map are given keptOf's answer,
// null when nothing stands; this one is never null.
export function matchOf(query, bySearch, byKind) {
  return keptOf(String(query ?? '').trim() ? bySearch : null, byKind) ?? bySearch
}

// listed is a set of kinds as a sentence writes it: one by its name, two
// joined by «and», more by commas and «and».
export function listed(kinds) {
  if (none(kinds)) return ''
  if (kinds.length === 1) return kinds[0]
  if (kinds.length === 2) return `${kinds[0]} and ${kinds[1]}`
  return `${kinds.slice(0, -1).join(', ')} and ${kinds[kinds.length - 1]}`
}

// saidOf names a set of kinds for a canvas's accessible name: nothing with
// none pressed — the name does not say what is whole — «Kinds: Note, Decision»
// otherwise.
export const saidOf = (kinds) => (none(kinds) ? '' : `Kinds: ${(kinds ?? []).join(', ')}.`)

// sentences is a canvas's accessible name from its sentences: joined by one
// space whatever stands, a sentence that is empty dropped with its space —
// with no kind pressed the kinds' sentence leaves no gap.
export const sentences = (parts) => parts.filter(Boolean).join(' ')

// captionOf is what the list under the canvas says of itself: every star of
// the map, all kinds, with no kind pressed; the stars of the kinds pressed
// otherwise. The list is the same data as the canvas, so it says what the
// canvas keeps.
export function captionOf(kinds) {
  if (none(kinds)) return 'Every star of the map, all kinds, as the API answers it, with its counts'
  return kinds.length === 1
    ? `The stars of the kind ${kinds[0]} as the API answers them, with their counts`
    : `The stars of the kinds ${listed(kinds)} as the API answers them, with their counts`
}

// pathSaid is what the caption under the canvas says of a path between two
// stars: the hops counted when it is found; «no path within N hops» when the
// walk was ended by its bound — never «no path», and with the map cut, that
// the base holds more than it draws, for a path may run through a star left
// out. A second star the map does not draw is named: no path was walked.
export function pathSaid(found, { hops = 0, bound, truncated = false, drawn = 0, total = 0, undrawn = false } = {}) {
  if (found) return hops === 0 ? 'the same star' : `${hops} ${hops === 1 ? 'hop' : 'hops'}, within ${bound}`
  const cut = undrawn
    ? ' — the second star is not among the stars the map draws'
    : truncated
      ? ` — the map draws ${drawn} of ${total} stars, and a path may run through one left out`
      : ''
  return `No path within ${bound} hops${cut}`
}

// hubsOf is the most linked stars of a graph: eight at the most, the most
// linked first, ties in path order; a star with no line is no hub. Each
// carries its index and its count of links.
export function hubsOf(nodes) {
  const out = []
  for (let i = 0; i < nodes.length; i++) {
    const count = links(nodes[i])
    if (count > 0) out.push({ i, links: count })
  }
  out.sort((a, b) => b.links - a.links || byPath(nodes[a.i].path, nodes[b.i].path))
  return out.length > HUBS ? out.slice(0, HUBS) : out
}

// listOf is the legend's list of a base's constellations: ten at the most,
// the biggest first, a tie of size in the order given — as the legend counts
// them.
export function listOf(groups) {
  return [...(groups ?? [])].sort((a, b) => b.size - a.size).slice(0, CONSTELLATIONS)
}
