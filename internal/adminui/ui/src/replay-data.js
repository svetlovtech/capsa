// The Replay's events, read from the admin API's rows and put in the order
// of their time. A frame of the Replay is «the memory after event k», so
// the screen needs one list: a write, a delete, a search — and the rows
// that are the list's alone (a task's, an import's). What is read is
// identifiers and counters, and — on a search alone — its query's text: for
// the card under the stage and the caption, drawn nowhere else.
import { api } from './api.js'
import { targetsOf } from './journal-data.js'
import { hueOf } from './stars.js'
import { lineOnStage } from './replay-field.js'

const PAGE = 1000
// At most twenty pages of the feed and of the query log are read; a window
// that holds more is played on its newest, and the screen says so.
const PAGES = 20
const DAY = 86400000
const WRITES = new Set(['concept.put', 'concept.edit', 'concept.deprecate'])
const DELETE = 'concept.delete'
// A search without a token is the console's own; a write without an actor
// is nobody's.
export const CONSOLE = 'the console'
export const NO_ACTOR = 'no actor'
// A concept written in the window and gone from the link graph now — deleted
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

// readJournal reads the journal of one base — the calls that read a concept, identifiers alone —
// oldest first: from the beginning while it fits in PAGES pages, else the pages that end at the
// journal's head. The cursor walks forward alone, so the pages before the window's start are
// turned and their rows left out by the window. cut says whether older rows are left out.
export async function readJournal(slug) {
  const q = `bundle=${enc(slug)}&limit=${PAGE}`
  const first = await api.get(`/api/admin/journal?since=0&${q}`)
  if (!first.has_more) return { rows: first.journal || [], cut: false }
  const head = await api.get(`/api/admin/journal?${q}`)
  const start = Math.max(0, (head.next || 0) - PAGES * PAGE)
  const rows = start > 0 ? [] : first.journal || []
  let since = start > 0 ? start : first.next
  for (let pages = 1; pages < PAGES; pages++) {
    const page = await api.get(`/api/admin/journal?since=${since}&${q}`)
    rows.push(...(page.journal || []))
    if (!page.has_more) return { rows, cut: false }
    since = page.next
  }
  return { rows, cut: true }
}

// loadReplay reads the routes and answers the model. With `searches` false — a user's session, which the query log
// refuses — no search is read and the model plays the writes alone: noSearches says so. A journal the session
// is not answered leaves no read, and noJournal says so. The token names are
// the installation's: a token the listing no longer names is drawn under
// its id. A logged search names its bundle by id, so the bundle's id is
// read from the listing of bundles.
export async function loadReplay(slug, days, { searches = true } = {}) {
  const base = `/api/admin/bundles/${enc(slug)}`
  const [graph, changes, queries, tokens, listed, journal] = await Promise.all([
    api.get(`${base}/graph`),
    readChanges(slug),
    searches ? readQueries() : { rows: [], cut: false },
    api.get('/api/admin/tokens').then(
      (t) => t.tokens || [],
      () => [],
    ),
    api
      .get('/api/admin/bundles')
      .then((l) => (Array.isArray(l) ? l.find((b) => b.slug === slug) : null), () => null),
    readJournal(slug).catch(() => ({ rows: [], cut: false, refused: true })),
  ])
  return { ...buildReplay({ slug, bundleId: listed ? listed.id || '' : '', days, graph, changes, queries, journal, tokens }), noSearches: !searches, noJournal: Boolean(journal.refused) }
}

// buildReplay is the model from what the routes answered: the field (the
// link graph's stars, and a star for each concept written in the window and
// gone from the link graph since), the actors, the events in the order of
// their time, the walks, and what was cut. days is the window's length; 0 is
// all of it.
export function buildReplay({ slug, bundleId = '', days, graph, changes, queries, journal, tokens, now = Date.now() }) {
  const reads = journal || { rows: [], cut: false }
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
  const lineIndex = linesByStar(ends, nodes.length)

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
  // The query log is the installation's. A row that names a base is that base's alone, and a row that
  // names none — a search over every base the token is granted — is an event of a base alone where one
  // of its hits is of that base: that search touched no other. A search that found nothing is an
  // event of none. results stays the row's own figure; hits, answered and unlinked are this base's.
  for (const q of queries.rows || []) {
    if (q.bundle && q.bundle !== bundleId) continue
    const t = ms(q.created_at)
    if (!(t >= from)) continue
    const prefix = `${slug}/`
    // answered is the search's row among this base's documents, in its order: a star's index, or -1 for a concept the
    // link graph does not hold — unlinked keeps the path of each, in its order. hits is the stars alone: what the field lights.
    const keys = (q.hits || []).filter((k) => k.startsWith(prefix))
    if (!q.bundle && keys.length === 0) continue
    const answered = keys.map((k) => at.get(k.slice(prefix.length)) ?? -1)
    const hits = answered.filter((i) => i >= 0)
    const unlinked = keys.filter((k, j) => answered[j] < 0).map((k) => k.slice(prefix.length))
    events.push({ t, at: q.created_at, kind: 'search', actor: actor(q.token_id ? names.get(q.token_id) || q.token_id : CONSOLE), mode: q.mode, results: q.results, hits, answered, unlinked, query: q.query || '', id: q.id })
  }
  // A read is a call that asked for one concept, or for several in one list: the journal's row keeps
  // the key of every document its read answered — `targets`, in the order answered, the first of them
  // `target`; a row of the shape before the list keeps the one key alone — and each key of this base
  // is an event of its own. A key of another base is none of the Replay's, as a call that read no
  // concept. The actor is the token's, named as a search's; the star is the concept's when the link
  // graph holds it, and -1 when it does not: born later, or gone.
  const keyPrefix = `${slug}/`
  for (const r of reads.rows || []) {
    const t = ms(r.at)
    if (!(t >= from)) continue
    for (const key of targetsOf(r)) {
      if (!key.startsWith(keyPrefix)) continue
      const path = key.slice(keyPrefix.length)
      const star = at.get(path)
      events.push({ t, at: r.at, kind: 'read', actor: actor(r.token_id ? names.get(r.token_id) || r.token_id : NO_ACTOR), star: star === undefined ? -1 : star, path, key, id: r.seq })
    }
  }
  const key = (e) => `${e.feed || e.kind}`
  events.sort((a, b) => a.t - b.t || key(a).localeCompare(key(b)) || (a.id || 0) - (b.id || 0))
  const walks = walksOf(events, ends)

  // born is the event a star is born at: -1 for one the feed has no row
  // for in the window. lastWrite is the event of its last write.
  const born = new Int32Array(nodes.length).fill(-1)
  const lastWrite = new Int32Array(nodes.length).fill(-1)
  events.forEach((e, i) => {
    if (e.kind !== 'write' && e.kind !== 'delete') return
    if (born[e.star] < 0) born[e.star] = i
    lastWrite[e.star] = i
  })
  return {
    slug,
    from,
    nodes,
    ends,
    lineIndex,
    actors,
    events,
    walks,
    born,
    lastWrite,
    cut: { changes: Boolean(changes.cut), queries: Boolean(queries.cut), journal: Boolean(reads.cut) },
    truncated: Boolean(graph.truncated),
    leftOut: graph.left_out || 0,
    tasks: graph.tasks || 0,
  }
}

// linesByStar indexes the graph's lines by the stars they touch: off is
// where the lines of each star begin in idx — a star's lines are
// idx[off[s] … off[s + 1]) —, a line named once under each of its ends. The
// frame lights a star's lines at its birth from it, never walking the graph.
export function linesByStar(ends, n) {
  const off = new Int32Array(n + 1)
  for (const [a, b] of ends) {
    off[a + 1]++
    off[b + 1]++
  }
  for (let i = 0; i < n; i++) off[i + 1] += off[i]
  const idx = new Int32Array(off[n])
  const fill = off.slice(0, n)
  ends.forEach(([a, b], j) => {
    idx[fill[a]++] = j
    idx[fill[b]++] = j
  })
  return { off, idx }
}

// A walk is a token's events with gaps under five minutes: its writes, its searches and the
// concepts it asked for. walksOf marks each event with its walk and keeps, on the events, what
// the walk makes of them — a read's hop: the concept is linked to one the same token read before
// in the same walk, and the link between them (its index in ends); a search's refined ask: the
// earlier search of the same walk and the hits the two share; and until when a read's star keeps
// its glow: the walk's next event. A walk with no ask — no search, no read — is no walk of the
// list, and its events keep none. ends is the link graph's lines, by the stars' indices.
export const WALK_GAP = 5 * 60000
export function walksOf(events, ends) {
  const linked = new Map()
  const line = new Map()
  ;(ends || []).forEach(([a, b], j) => {
    for (const [x, y] of [
      [a, b],
      [b, a],
    ]) {
      if (!linked.has(x)) linked.set(x, new Set())
      if (!linked.get(x).has(y)) {
        linked.get(x).add(y)
        line.set(`${x},${y}`, j)
      }
    }
  })
  const all = []
  const open = new Map()
  events.forEach((e, i) => {
    if (!(e.kind === 'search' || e.kind === 'read' || e.kind === 'write' || e.kind === 'delete') || !(e.actor >= 0)) return
    let w = open.get(e.actor)
    if (!w || !(e.t - w.lastT < WALK_GAP)) {
      w = { actor: e.actor, index: all.length, first: i, last: i, lastT: e.t, searches: 0, reads: 0, hops: 0, refined: 0, readStars: [], lastSearch: -1 }
      all.push(w)
    } else if (events[w.last].kind === 'read') events[w.last].glowUntil = i
    open.set(e.actor, w)
    e.walk = w.index
    w.last = i
    w.lastT = e.t
    if (e.kind === 'search') {
      w.searches++
      if (w.lastSearch >= 0) {
        const before = new Set(events[w.lastSearch].hits)
        e.refined = { of: w.lastSearch, shared: e.hits.map((s, j) => (before.has(s) ? j : -1)).filter((j) => j >= 0) }
        w.refined++
      }
      w.lastSearch = i
    } else if (e.kind === 'read') {
      w.reads++
      // The hop: the most recent of the walk's reads whose concept is linked to this one's.
      if (e.star >= 0 && linked.has(e.star)) {
        for (let r = w.readStars.length - 1; r >= 0; r--) {
          const t = w.readStars[r]
          if (linked.get(e.star).has(t)) {
            e.hop = { from: t, link: line.get(`${e.star},${t}`) }
            w.hops++
            break
          }
        }
        w.readStars.push(e.star)
      }
    }
  })
  const walks = []
  const kept = new Map()
  all.forEach((w, i) => {
    delete w.index
    if (w.searches + w.reads > 0) kept.set(i, walks.push(w) - 1)
  })
  for (const e of events) {
    if (e.walk === undefined) continue
    if (kept.has(e.walk)) e.walk = kept.get(e.walk)
    else delete e.walk
  }
  for (const e of events) if (e.kind === 'read' && e.glowUntil === undefined) e.glowUntil = events.length
  return walks
}

// ASKED bounds the ask card's list: the first ASKED of a search's hits, and
// how many more stand after them.
export const ASKED = 20

// searchOnStage is the search whose card stands under the stage while event
// k is on stage: the latest search at or before it in the event's walk — none
// (-1) for an event of no walk, one before the first search of its walk, or
// before the first event; at the end of the window, k past its last event,
// the window's last search. A search's card stays while the walk's next
// events land, until another search of the walk or an event of another walk
// comes on stage.
export function searchOnStage(model, k) {
  const { events, walks } = model
  if (!(k >= 0) || events.length === 0) return -1
  if (k >= events.length) {
    for (let i = events.length - 1; i >= 0; i--) if (events[i].kind === 'search') return i
    return -1
  }
  const walk = events[k].walk
  if (walk === undefined) return -1
  const first = walks && walks[walk] ? walks[walk].first : 0
  for (let i = k; i >= first; i--) if (events[i].kind === 'search' && events[i].walk === walk) return i
  return -1
}

// searchLanded is the search on stage for the event that landed last — the
// frame's own record of the event, never the count of the events it has
// taken: a row applied while a search's comet is in flight steps the count to
// the search, whose card waits for its landing. At the end of the window —
// ended, as the caption over the stage says it — it is the window's last
// search: the last walk's card stays beside the summary when the window ends
// with a row of another kind, which on stage has no card.
export const searchLanded = (model, landed, ended) => searchOnStage(model, ended ? model.events.length : landed)

const lastOf = (path) => String(path || '').split('/').pop() || ''
// NONE is the reads of a row the walk never read.
const NONE = []

// askOf is a search's card — what was asked and the documents the search was
// answered with, in their order: search is the event's index, query its text.
// A row is a hit: its rank; the concept's title from the link graph, or the
// last segment of its path for one without a title; its path as its id; and
// reads, the events of the walk's every read of it after the search, in their
// order (none: the walk never read it). A read finds its row by the star for
// a concept the link graph holds and by the path for one it does not — the
// row and the read are without a star both, and the same document still. A
// read of another walk, or one before the search, marks nothing. A hit whose concept
// the link graph does not hold is a row of its path alone, marked missing; a
// ghost — written in the window and gone since — is marked gone. The list is
// bounded to the first ASKED hits; more says how many stand after them.
export function askOf(model, i) {
  const e = model.events[i]
  if (!e || e.kind !== 'search') return null
  const row = e.answered || e.hits || []
  const rows = []
  let lost = 0
  row.forEach((s, j) => {
    if (s < 0) {
      const path = (e.unlinked || [])[lost++]
      if (rows.length < ASKED && path !== undefined) rows.push({ rank: j + 1, star: -1, path, title: '', missing: true, gone: false, reads: NONE })
      return
    }
    if (rows.length >= ASKED) return
    const n = model.nodes[s]
    rows.push({ rank: j + 1, star: s, path: n.path, title: n.title || lastOf(n.path), missing: false, gone: Boolean(n.ghost) || n.type === GONE, reads: NONE })
  })
  const walk = model.walks && model.walks[e.walk]
  if (walk) {
    const listed = new Set(rows.filter((hit) => !hit.missing).map((hit) => `s${hit.star}`))
    for (const hit of rows) if (hit.missing) listed.add(`p${hit.path}`)
    const every = new Map()
    for (let r = i + 1; r <= walk.last; r++) {
      const x = model.events[r]
      if (x.kind !== 'read' || x.walk !== e.walk) continue
      const key = x.star >= 0 ? `s${x.star}` : `p${x.path}`
      if (!listed.has(key)) continue
      if (every.has(key)) every.get(key).push(r)
      else every.set(key, [r])
    }
    for (const hit of rows) hit.reads = every.get(hit.missing ? `p${hit.path}` : `s${hit.star}`) || NONE
  }
  return { search: i, query: e.query || '', results: e.results, rows, more: Math.max(0, row.length - ASKED) }
}

// fetchedOf says for each of a card's rows whether a read of it has landed —
// any of the walk's reads of the document after the search: the first read's
// beam may be in flight while a later one, finding no comet free, landed at
// once, and the mark stands; while every read of the document is in flight
// it marks nothing. The frame's record of the reads that have landed, by each
// read's event.
export const fetchedOf = (ask, frame) => ask.rows.map((row) => row.reads.some((r) => frame.fetched[r] === 1))

// The filter by agent is the model's, never the scene's: «all agents» — the
// default — or one of the model's actors, a token by its name, the console's
// own searches or the writes without an actor. One agent's model is the
// window's with its events alone, in their order: its walks made among them,
// each star born and last written by its writes alone, and the ring's one
// mark. The field is the window's own — its stars and their lines stand as
// they were — so a star another agent wrote in the window is drawn from the
// first frame, as one written before it. agentChoices is the actors busiest
// first, the window's order among equals; agentModel answers the model
// itself for «all agents» and for a name the window does not carry.
export const ALL_AGENTS = 'all agents'
// NO_AGENT is the value of the choice «all agents»: empty, which no token's
// name takes — a token may be called «all agents», and it is then one actor.
export const NO_AGENT = ''
export const agentChoices = (model) => [...(model ? model.actors : [])].sort((a, b) => b.events - a.events)
export function agentModel(model, name) {
  if (!model || !name) return model
  const i = model.actors.findIndex((a) => a.name === name)
  if (i < 0) return model
  const events = []
  for (const e of model.events) {
    if (e.actor !== i) continue
    // A copy, without the marks of the window's walks: they are made again
    // below, by the agent's own order.
    const c = { ...e }
    delete c.walk
    delete c.refined
    delete c.hop
    delete c.glowUntil
    c.actor = 0
    events.push(c)
  }
  const born = new Int32Array(model.nodes.length).fill(-1)
  const lastWrite = new Int32Array(model.nodes.length).fill(-1)
  // A star the agent deletes before it writes it existed from the first frame,
  // as one written before the window — hollow from its delete on — and a later
  // write of it is no birth: only a write is, when no delete came before it.
  const deleted = new Uint8Array(model.nodes.length)
  events.forEach((e, k) => {
    if (e.kind !== 'write' && e.kind !== 'delete') return
    if (e.kind === 'delete') deleted[e.star] = 1
    else if (!deleted[e.star] && born[e.star] < 0) born[e.star] = k
    lastWrite[e.star] = k
  })
  return { ...model, actors: [model.actors[i]], events, walks: walksOf(events, model.ends), born, lastWrite, agent: model.actors[i].name }
}

// A frame is the memory after event k: which stars are drawn and which are
// hollow rings (deleted, and not written since), the version of each star
// and the event of its last write (-1: before the log), the frame's
// counts, which reads have landed — for the ask card's «fetched» marks, which
// are each read's landing and never the frame's count: a row applied while a
// read's beam is in flight steps the count past the read — and event, the
// event that landed last, for the card's search by the same rule: the count
// stands for a search whose comet is in flight, whose card waits for its
// landing. A star the feed has no row for in the window is drawn at every
// frame. k is -1 before the first event.
//
// lines, a line of the graph each, says which lines are on the stage: one
// exactly when both of the line's ends are drawn — the lines among the stars
// that stood before the window from the first frame, and a star's lines from
// the event that writes it into the frame, the frame its birth is. A line to
// a star not yet born is nothing until then, whatever stage draws it.
//
// The clock makes a frame once (newFrame) and moves it: applyEvent steps it
// forward by one event, resetFrame makes it the frame after any k again — a
// step back is a reset, since an event cannot be undone without its
// history. Both fill the arrays in place; nothing is made while the clock
// runs.
export function newFrame(model) {
  const { nodes, events } = model
  return {
    k: -1,
    visible: new Uint8Array(nodes.length),
    hollow: new Uint8Array(nodes.length),
    version: new Int32Array(nodes.length),
    written: new Int32Array(nodes.length),
    counts: { writes: 0, searches: 0, reads: 0, empty: 0 },
    // fetched, for each event, is whether it is a read that has landed;
    // landings is grown at each change of it.
    fetched: new Uint8Array((events || []).length),
    landings: 0,
    event: -1,
    lines: new Uint8Array((model.ends || []).length),
  }
}

// NO_LINES is the index of a model without lines.
const NO_LINES = { off: new Int32Array(1), idx: new Int32Array(0) }

// linesDrawn lights, in the frame's lines, every line whose both ends the
// frame draws — the whole graph walked once, as a frame is reset; a step
// lights a written star's lines alone (applyEvent).
const linesDrawn = (model, frame) => {
  const { visible, lines } = frame
  ;(model.ends || []).forEach(([a, b], j) => {
    lines[j] = lineOnStage(visible, a, b)
  })
}

export function resetFrame(model, frame, k) {
  const { nodes, events, born } = model
  const { visible, version, written, counts, fetched } = frame
  // A rewind starts with no star hollow: a delete is played again from its event.
  frame.hollow.fill(0)
  written.fill(-1)
  counts.writes = counts.searches = counts.reads = counts.empty = 0
  for (let i = 0; i < nodes.length; i++) {
    visible[i] = born[i] < 0 ? 1 : 0
    version[i] = nodes[i].version || 0
  }
  linesDrawn(model, frame)
  fetched.fill(0)
  for (let i = 0; i <= k && i < events.length; i++) if (events[i].kind === 'read') fetched[i] = 1
  frame.landings++
  frame.k = -1
  frame.event = k
  for (let i = 0; i <= k && i < events.length; i++) applyEvent(model, frame, events[i])
  return frame
}

// applyEvent steps the frame forward by one event. outrun — a later event of
// the star has landed already, as at the top speed, where an event that finds
// no comet free lands at once — counts the event and changes no star: a write
// landing after its star's delete does not make it solid, and a delete landing
// after a later write does not hollow it. The newest event a star has reached
// wins a landing.
export function applyEvent(model, frame, e, outrun = false) {
  const { counts } = frame
  frame.k++
  if (e.kind === 'write') {
    counts.writes++
    frame.visible[e.star] = 1
    // The star's lines come on the stage with it: those whose other end is drawn.
    const { off, idx } = model.lineIndex || NO_LINES
    const { ends } = model
    for (let p = off[e.star]; p < off[e.star + 1]; p++) {
      const j = idx[p]
      frame.lines[j] = lineOnStage(frame.visible, ends[j][0], ends[j][1])
    }
    if (outrun) return
    frame.version[e.star] = e.version || frame.version[e.star]
    frame.written[e.star] = frame.k
    frame.hollow[e.star] = 0
  } else if (e.kind === 'delete') {
    if (outrun) return
    frame.written[e.star] = frame.k
    frame.hollow[e.star] = 1
  } else if (e.kind === 'search') {
    counts.searches++
    if (!e.results) counts.empty++
  } else if (e.kind === 'read') counts.reads++
}

// landEvent is the frame's step by event i as its comet lands, and says
// whether the landing was out of order. landed is, for each star, the newest
// event that has landed on it (-1: none); a landing that a later event of its
// star has outrun counts and changes no star. The landing is out of order when
// the frame had stepped past its event — a later one landed first, of its star
// or of none: a feed row's, a search's — whatever the star: the event of a
// star's last write (written) is then a step of the landed events, not the
// event's own. While comets fly the frame is the landed events'; at rest it is
// built again in order (resetFrame), so the glow of a star is by its last
// write as the scrubber shows it. The event is the frame's last landed one,
// whatever the count of the events it has taken.
export function landEvent(model, frame, e, i, landed) {
  const s = e.star
  const outrun = s !== undefined && landed[s] > i
  if (s !== undefined && landed[s] < i) landed[s] = i
  applyEvent(model, frame, e, outrun)
  frame.event = i
  if (e.kind === 'read' && !frame.fetched[i]) {
    frame.fetched[i] = 1
    frame.landings++
  }
  return i < frame.k
}

// The Replay has ended — its caption is the window's summary — when the clock
// stands still after the last event, the frame has taken every event and no
// comet is in flight: a Next on the last event waits for its landing. Under
// reduced motion an event lands at once, so nothing waits.
export const endedOf = (events, playing, applied, flying) => !playing && events > 0 && applied >= events && !flying

// The end holds — the frame stays its two seconds with its glow cooling, and
// a camera that followed the action goes back to the rest view — from the
// landing of the last event, whether the clock's play reached it or a Next
// began it: a Next on the last event ends the window as a play does, and a
// camera left on its star would stay there. A scrubber's frame is the
// scrubber's and holds nothing; k is the clock's event. While the last comet
// flies the end waits — under reduced motion, where an event lands at once,
// at once.
export const holdsOf = (events, k, playing, begun, flying) => events > 0 && k + 1 >= events && (playing || begun) && !flying

// A search's light on a star its row kept: the row lights in its order, each
// this long after the one before; the first is the brightest and the longest,
// and a row lights wholly within a moment whatever its size.
export const HIT = 1400
const rank = (j, n) => j / Math.max(n - 1, 1)
export const hitStagger = (n) => Math.min(90, 600 / Math.max(n, 1))
export const hitLife = (j, n) => HIT * (1 - 0.65 * rank(j, n))
// A hit a refined ask does not share with the earlier search keeps a share
// DIM of its light: the shared ones keep theirs.
export const DIM = 0.35
export const hitAlpha = (j, n, dim = false) => (0.95 - 0.55 * rank(j, n)) * (dim ? DIM : 1)

export function frameAt(model, k) {
  return resetFrame(model, newFrame(model), k)
}

// Preserve even a single empty search in a busy column. Other columns
// show the most frequent kind. Only the index lists grow with the log.
// A column's label names the events it stands for — its place in the
// window and what they are — for a pointer resting on it: the scrubber's
// steps by name.
export function eventStrip(events) {
  const n = Math.min(events.length, 160)
  const misses = []
  const bars = []
  const labels = []
  for (let k = 0; k < n; k++) {
    let writes = 0
    let searches = 0
    let reads = 0
    let others = 0
    let empty = false
    const from = Math.floor((k * events.length) / n)
    const end = Math.floor(((k + 1) * events.length) / n)
    for (let i = from; i < end; i++) {
      const e = events[i]
      if (e.kind === 'search') {
        searches++
        if (!e.results) {
          empty = true
          misses.push(i)
        }
      } else if (e.kind === 'write' || e.kind === 'delete') writes++
      else if (e.kind === 'read') reads++
      else others++
    }
    bars.push(empty ? 'empty' : searches > writes ? 'search' : writes ? 'write' : 'other')
    labels.push(`Events ${from + 1}–${end} · ${[writes && said(writes, 'write'), searches && said(searches, 'search'), reads && said(reads, 'read'), others && said(others, 'other row')].filter(Boolean).join(', ')}`)
  }
  return { bars, misses, labels }
}

const said = (count, noun) => `${count} ${noun}${count === 1 ? '' : noun.endsWith('row') ? 's' : noun === 'search' ? 'es' : 's'}`

// nextMiss answers the first empty search after the event k, and the first of
// all once the last is passed: the shortcut visits each one and wraps.
export function nextMiss(misses, k) {
  return misses.find((i) => i > k) ?? misses[0]
}

// listedEvents are the events under the stage, oldest first — the newest count
// at most, ending at the event that landed last. Never by the frame's count:
// while comets fly, a row that lands at once steps the count while a write's
// comet is still in flight, and by the count the list would mark the write
// while the actors' ring names the row. The last row is the list's current
// one, the event the ring and the search's card stand after. Before the
// first event the list is empty.
export function listedEvents(events, landed, count) {
  if (landed < 0) return []
  return events.slice(Math.max(0, landed - count + 1), landed + 1)
}

// columnAt answers the column of the strip under a pointer at x of the
// strip's width, or -1 outside the columns: the scrubber's input covers the
// strip, so the column's name is set on the input by where the pointer rests.
export function columnAt(x, width, n) {
  if (n < 1 || width <= 0 || x < 0 || x >= width) return -1
  return Math.min(n - 1, Math.floor((x / width) * n))
}
