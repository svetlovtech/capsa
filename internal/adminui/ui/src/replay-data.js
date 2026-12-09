// The Replay's events, read from the admin API's rows and put in the order
// of their time. A frame of the Replay is «the memory after event k», so
// the screen needs one list: a write, a delete, a note that arrives, a note
// that is consolidated, a search — and the rows that are the list's alone
// (a task's, an import's). What is read is identifiers and counters. A
// query's text and a note's text are on their rows and are not kept here:
// the Replay never draws them.
import { api } from './api.js'
import { hueOf } from './stars.js'

export const PAGE = 1000
// At most twenty pages of the feed and of the query log are read; a window
// that holds more is played on its newest, and the screen says so.
export const PAGES = 20
// The episode log answers its newest notes, at most this many.
export const NOTES = 200
const DAY = 86400000
export const WRITES = new Set(['concept.put', 'concept.edit', 'concept.deprecate'])
export const DELETE = 'concept.delete'
// A search without a token is the console's own; a write without an actor
// is nobody's.
export const CONSOLE = 'the console'
export const NO_ACTOR = 'no actor'
// A concept written in the window and gone from the graph now — deleted
// since — is drawn as a star of this type, from its first write to its
// delete, and as a hollow ring after.
export const GONE = 'gone'

const enc = encodeURIComponent
const ms = (iso) => {
  const t = Date.parse(iso)
  return Number.isFinite(t) ? t : NaN
}

// readChanges reads the bundle's change feed, oldest first: from the
// beginning while the log fits in PAGES pages, else the pages that end at
// the log's head. cut says whether older rows are left out.
async function readChanges(slug) {
  const q = `bundle=${enc(slug)}&limit=${PAGE}`
  const first = await api.get(`/api/admin/changes?since=0&${q}`)
  if (!first.has_more) return { rows: first.changes || [], cut: false }
  const head = await api.get(`/api/admin/changes?newest&limit=1&${q}`)
  const start = Math.max(0, (head.next || 0) - PAGES * PAGE)
  const rows = start > 0 ? [] : first.changes || []
  let since = start > 0 ? start : first.next
  for (let pages = 1; pages < PAGES; pages++) {
    const page = await api.get(`/api/admin/changes?since=${since}&${q}`)
    rows.push(...(page.changes || []))
    if (!page.has_more) return { rows, cut: false }
    since = page.next
  }
  return { rows, cut: true }
}

// readQueries reads the query log, the newest page first, below the id each
// page names. cut says whether older rows are left out.
async function readQueries() {
  const rows = []
  let before = null
  for (let pages = 0; pages < PAGES; pages++) {
    const page = await api.get(`/api/admin/queries?limit=${PAGE}${before ? `&before=${before}` : ''}`)
    rows.push(...(page.queries || []))
    if (!page.has_more) return { rows, cut: false }
    before = page.next
  }
  return { rows, cut: true }
}

// loadReplay reads the routes and answers the model. The token names are
// the installation's: a token the listing no longer names is drawn under
// its id. A logged search names its bundle by id, so the bundle's id is
// read from the listing of bundles.
export async function loadReplay(slug, days) {
  const base = `/api/admin/bundles/${enc(slug)}`
  const [graph, changes, queries, episodes, tokens, listed] = await Promise.all([
    api.get(`${base}/graph`),
    readChanges(slug),
    readQueries(),
    api.get(`${base}/episodes?limit=${NOTES}`),
    api.get('/api/admin/tokens').then(
      (t) => t.tokens || [],
      () => [],
    ),
    api
      .get('/api/admin/bundles')
      .then((l) => (Array.isArray(l) ? l.find((b) => b.slug === slug) : null), () => null),
  ])
  return buildReplay({ slug, bundleId: listed ? listed.id || '' : '', days, graph, changes, queries, episodes, tokens })
}

// buildReplay is the model from what the routes answered: the field (the
// graph's stars, and a star for each concept written in the window and gone
// from the graph since), the actors, the events in the order of their time,
// and what was cut. days is the window's length; 0 is all of it.
export function buildReplay({ slug, bundleId = '', days, graph, changes, queries, episodes, tokens, now = Date.now() }) {
  const from = days ? now - days * DAY : 0
  const names = new Map((tokens || []).map((t) => [t.id, t.name]))
  const known = new Set(names.values())
  // The audit log names a token under its door: api:alpha through /api/v1,
  // admin:alpha through the admin API. The Replay shows the token under its
  // name alone, so an orb leaves the same mark whichever door it came
  // through; an actor that is no token (cli, cli:user, an agent's name) is
  // kept as written.
  const actorOf = (a) => {
    const i = a.lastIndexOf(':')
    return i > 0 && known.has(a.slice(i + 1)) ? a.slice(i + 1) : a
  }
  const at = new Map()
  const nodes = []
  const addStar = (n) => {
    at.set(n.path, nodes.length)
    nodes.push(n)
  }
  for (const n of graph.nodes || []) addStar(n)
  const feed = (changes.rows || []).filter((r) => ms(r.at) >= from)
  for (const r of feed) {
    if ((WRITES.has(r.kind) || r.kind === DELETE) && r.path && !at.has(r.path)) {
      addStar({ path: r.path, type: GONE, title: '', status: 'stable', trust_tier: '', chunks: 0, version: r.version || 0, ghost: true })
    }
  }
  const ends = []
  for (const l of graph.links || []) {
    if (at.has(l.from) && at.has(l.to) && l.from !== l.to) ends.push([at.get(l.from), at.get(l.to)])
  }

  const actors = []
  const actorAt = new Map()
  const actor = (name) => {
    if (!actorAt.has(name)) {
      actorAt.set(name, actors.length)
      actors.push({ name, hue: hueOf(name), events: 0 })
    }
    const i = actorAt.get(name)
    actors[i].events++
    return i
  }
  const events = []
  for (const r of feed) {
    const star = r.path ? at.get(r.path) : undefined
    if ((WRITES.has(r.kind) || r.kind === DELETE) && star !== undefined) {
      events.push({ t: ms(r.at), at: r.at, kind: r.kind === DELETE ? 'delete' : 'write', actor: actor(actorOf(r.actor || NO_ACTOR)), star, path: r.path, version: r.version, feed: r.kind })
    } else {
      events.push({ t: ms(r.at), at: r.at, kind: 'row', actor: r.actor ? actor(actorOf(r.actor)) : -1, path: r.path || '', feed: r.kind })
    }
  }
  // A note that arrived before the window waits from the first frame. The
  // log answers its newest first; the band keeps the oldest at its left.
  const waiting = []
  const before = []
  for (const e of episodes.episodes || []) {
    const arrived = ms(e.happened_at)
    const marked = e.consolidated_at ? ms(e.consolidated_at) : NaN
    if (arrived >= from) events.push({ t: arrived, at: e.happened_at, kind: 'note', note: e.id })
    else if (!(marked < from)) before.push({ id: e.id, t: arrived })
    if (e.consolidated_at && marked >= from) {
      // The light of a note goes to the concepts that cite it; a mark that
      // named the concepts it wrote into, and no concept cites the note,
      // sends it to those.
      const to = [...new Set([...(e.cited_by || []), ...(e.paths || [])])].map((p) => at.get(p)).filter((i) => i !== undefined)
      events.push({ t: marked, at: e.consolidated_at, kind: 'consolidate', note: e.id, to, outcome: e.outcome || '' })
    }
  }
  before.sort((a, b) => a.t - b.t)
  for (const n of before) waiting.push(n.id)
  for (const q of queries.rows || []) {
    if (q.bundle && q.bundle !== bundleId) continue
    const t = ms(q.created_at)
    if (!(t >= from)) continue
    const prefix = `${slug}/`
    const hits = (q.hits || []).filter((k) => k.startsWith(prefix)).map((k) => at.get(k.slice(prefix.length))).filter((i) => i !== undefined)
    events.push({ t, at: q.created_at, kind: 'search', actor: actor(q.token_id ? names.get(q.token_id) || q.token_id : CONSOLE), mode: q.mode, results: q.results, hits, id: q.id })
  }
  const key = (e) => `${e.feed || e.kind}`
  events.sort((a, b) => a.t - b.t || key(a).localeCompare(key(b)) || (a.id || 0) - (b.id || 0))
  // band is the notes of the log band in the order of their arrival: those
  // that waited at the window's start, then those that arrived in it.
  const band = waiting.concat(events.filter((e) => e.kind === 'note').map((e) => e.note))

  // born is the event a star is born at: -1 for one the feed has no row
  // for in the window. lastWrite is the event of its last write.
  const born = new Int32Array(nodes.length).fill(-1)
  const lastWrite = new Int32Array(nodes.length).fill(-1)
  events.forEach((e, i) => {
    if (e.kind !== 'write' && e.kind !== 'delete') return
    if (born[e.star] < 0) born[e.star] = i
    lastWrite[e.star] = i
  })
  const notes = episodes.episodes || []
  return {
    slug,
    from,
    nodes,
    ends,
    actors,
    events,
    born,
    lastWrite,
    waiting,
    band,
    cut: { changes: Boolean(changes.cut), queries: Boolean(queries.cut), notes: (episodes.total || 0) > notes.length },
    truncated: Boolean(graph.truncated),
    leftOut: graph.left_out || 0,
    tasks: graph.tasks || 0,
  }
}

// A frame is the memory after event k: which stars are drawn and which are
// hollow rings (deleted, and not written since), the version of each star
// and the event of its last write (-1: before the log), the notes on the
// log band, and the frame's counts. A star the feed has no row for in the
// window is drawn at every frame. k is -1 before the first event.
//
// The clock makes a frame once (newFrame) and moves it: applyEvent steps it
// forward by one event, resetFrame makes it the frame after any k again — a
// step back is a reset, since an event cannot be undone without its
// history. Both fill the arrays in place; nothing is made while the clock
// runs.
export function newFrame(model) {
  const { nodes, band } = model
  return {
    k: -1,
    visible: new Uint8Array(nodes.length),
    hollow: new Uint8Array(nodes.length),
    version: new Int32Array(nodes.length),
    written: new Int32Array(nodes.length),
    onBand: new Uint8Array(band.length),
    bandAt: new Map(band.map((id, j) => [id, j])),
    counts: { writes: 0, notes: 0, searches: 0, empty: 0 },
  }
}

export function resetFrame(model, frame, k) {
  const { nodes, events, born, waiting } = model
  const { visible, version, written, onBand, counts } = frame
  written.fill(-1)
  onBand.fill(0)
  counts.writes = counts.notes = counts.searches = counts.empty = 0
  for (let i = 0; i < nodes.length; i++) {
    visible[i] = born[i] < 0 ? 1 : 0
    version[i] = nodes[i].version || 0
  }
  for (const id of waiting) onBand[frame.bandAt.get(id)] = 1
  frame.k = -1
  for (let i = 0; i <= k && i < events.length; i++) applyEvent(model, frame, events[i])
  return frame
}

export function applyEvent(model, frame, e) {
  const { counts } = frame
  frame.k++
  if (e.kind === 'write') {
    counts.writes++
    frame.visible[e.star] = 1
    frame.version[e.star] = e.version || frame.version[e.star]
    frame.written[e.star] = frame.k
    frame.hollow[e.star] = 0
  } else if (e.kind === 'delete') {
    frame.written[e.star] = frame.k
    frame.hollow[e.star] = 1
  } else if (e.kind === 'note') {
    counts.notes++
    frame.onBand[frame.bandAt.get(e.note)] = 1
  } else if (e.kind === 'consolidate') frame.onBand[frame.bandAt.get(e.note)] = 0
  else if (e.kind === 'search') {
    counts.searches++
    if (!e.results) counts.empty++
  }
}

// onBand says whether a note waits on the band at this frame.
export const onBand = (frame, id) => Boolean(frame.onBand[frame.bandAt.get(id)])

// A search's light on a star its row kept: the row lights in its order, each
// this long after the one before; the first is the brightest and the longest,
// and a row lights wholly within a moment whatever its size.
export const HIT = 1400
const rank = (j, n) => j / Math.max(n - 1, 1)
export const hitStagger = (n) => Math.min(90, 600 / Math.max(n, 1))
export const hitLife = (j, n) => HIT * (1 - 0.65 * rank(j, n))
export const hitAlpha = (j, n) => 0.95 - 0.55 * rank(j, n)

export function frameAt(model, k) {
  return resetFrame(model, newFrame(model), k)
}
