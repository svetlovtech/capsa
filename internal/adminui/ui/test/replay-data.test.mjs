// The Replay's model from the rows the routes answer — pure functions, run
// by `npm test` (node --test, no dependency). Every row below is fictional.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { applyEvent, ASKED, askOf, buildReplay, CONSOLE, endedOf, fetchedOf, frameAt, GONE, HIT, hitAlpha, hitLife, hitStagger, holdsOf, landEvent, loadReplay, newFrame, NO_ACTOR, readJournal, resetFrame, searchLanded, searchOnStage, WALK_GAP, walksOf } from '../src/replay-data.js'

// The hours are the sixth of December; NOW is two days later.
const NOW = Date.parse('2026-12-08T12:00:00Z')
const at = (hour) => new Date(Date.UTC(2026, 11, 6, hour)).toISOString()
const star = (path, type, chunks) => ({ path, type, title: '', status: 'stable', trust_tier: '', chunks, links_in: 0, links_out: 0, version: 2, updated_at: at(1) })
const change = (kind, path, hour, actor, extra = {}) => ({ cursor: hour, at: at(hour), kind, actor, bundle: 'guide', path, version: 3, ...extra })
const search = (id, hour, extra = {}) => ({ id, created_at: at(hour), tool: 'memory_search', query: 'not kept', mode: 'fts', latency_ms: 4, results: 2, ...extra })

const graph = {
  nodes: [star('run', 'Concept', 4), star('print', 'How-to', 1), star('tasks/one', 'Task', 2)],
  links: [{ from: 'run', to: 'print' }, { from: 'print', to: 'run' }, { from: 'run', to: 'nowhere' }],
  truncated: false,
  left_out: 0,
  tasks: 1,
}
const rows = {
  slug: 'guide',
  // A logged search names its bundle by id, never by slug.
  bundleId: 'id-guide',
  days: 0,
  graph,
  changes: {
    rows: [
      change('bundle.import', '', 1, 'cli:user'),
      change('concept.put', 'run', 1, 'agent'),
      change('concept.put', 'gone-now', 2, 'agent'),
      change('concept.edit', 'print', 3, 'second'),
      change('concept.delete', 'gone-now', 4, 'agent'),
      change('task.claim', 'tasks/one', 5, 'second'),
    ],
    cut: false,
  },
  queries: {
    rows: [
      search(9, 6, { bundle: 'id-guide', token_id: 't-agent', hits: ['guide/print', 'other/x', 'guide/nowhere'], results: 3 }),
      search(8, 5, { results: 0 }),
      search(7, 4, { bundle: 'id-other', results: 5 }),
      search(6, 3, { bundle: 'id-guide', token_id: 't-second', results: 2 }),
    ],
    cut: true,
  },
  tokens: [{ id: 't-agent', name: 'agent one' }, { id: 't-second', name: 'second agent' }],
}

test('the events stand in the order of their time, a kind each', () => {
  const m = buildReplay({ ...rows, now: NOW })
  assert.deepEqual(m.events.map((e) => e.feed || e.kind), ['bundle.import', 'concept.put', 'concept.put', 'concept.edit', 'search', 'concept.delete', 'search', 'task.claim', 'search'])
  assert.deepEqual(m.cut, { changes: false, queries: true, journal: false })
  // A link to a path outside the link graph is not a line; two links between two stars are two lines.
  assert.deepEqual(m.ends, [
    [0, 1],
    [1, 0],
  ])
})

test('a star is born at its first write, and a concept gone from the link graph is a star until its delete', () => {
  const m = buildReplay({ ...rows, now: NOW })
  assert.deepEqual([...m.born], [1, 3, -1, 2])
  assert.deepEqual([...m.lastWrite], [1, 3, -1, 5])
  assert.equal(m.nodes[3].type, GONE)
  assert.equal(m.nodes[3].ghost, true)
  // A task's row is the list's alone: its concept has no birth.
  assert.equal(m.events[7].kind, 'row')
})

test('a search keeps this bundle alone, the console asks without a token, and a row of another bundle is dropped', () => {
  const m = buildReplay({ ...rows, now: NOW })
  const searches = m.events.filter((e) => e.kind === 'search')
  assert.deepEqual(
    searches.map((s) => [m.actors[s.actor].name, s.mode, s.results, s.hits]),
    [
      ['second agent', 'fts', 2, []],
      [CONSOLE, 'fts', 0, []],
      ['agent one', 'fts', 3, [1]],
    ],
  )
  // A search's event keeps its query's text — for the card under the stage and the caption alone — with its row
  // among this base's documents (a star's index, -1 for one the link graph does not hold, its path in unlinked).
  const [second, own, agent] = searches
  assert.deepEqual([second.query, own.query, agent.query], ['not kept', 'not kept', 'not kept'])
  assert.deepEqual([agent.answered, agent.unlinked], [[1, -1], ['nowhere']])
  assert.deepEqual([second.answered, second.unlinked, own.answered, own.unlinked], [[], [], [], []])
})

test('a window opens on its own day: an event before it is not played, and no star is born', () => {
  const day = buildReplay({ ...rows, days: 1, now: Date.parse('2026-12-07T00:00:00Z') })
  assert.deepEqual(
    day.events.map((e) => e.kind),
    ['row', 'write', 'write', 'write', 'search', 'delete', 'search', 'row', 'search'],
  )
  assert.deepEqual([...day.born], [1, 3, -1, 2])
  // No row falls in the window: no event, no star is born, and none is a ghost.
  const none = buildReplay({ ...rows, days: 1, now: NOW })
  assert.deepEqual(none.events, [])
  assert.deepEqual([...none.born], [-1, -1, -1])
})

test('a frame is the memory after an event: what is drawn, what is a hollow ring, what is counted', () => {
  const m = buildReplay({ ...rows, now: NOW })
  // Before the first event: the stars the feed has no row for.
  const start = frameAt(m, -1)
  assert.deepEqual([...start.visible], [0, 0, 1, 0])
  assert.deepEqual(start.counts, { writes: 0, searches: 0, reads: 0, empty: 0 })
  // After the delete (the fifth event): a hollow ring stays.
  const cut = frameAt(m, 5)
  assert.deepEqual([...cut.visible], [1, 1, 1, 1])
  assert.deepEqual([...cut.hollow], [0, 0, 0, 1])
  assert.deepEqual(cut.counts, { writes: 3, searches: 1, reads: 0, empty: 0 })
  // At the end: three searches, one of them empty; a star's version is its last write's.
  const end = frameAt(m, m.events.length - 1)
  assert.deepEqual(end.counts, { writes: 3, searches: 3, reads: 0, empty: 1 })
  assert.deepEqual([...end.version], [3, 3, 2, 3])
  assert.deepEqual([...end.written], [1, 3, -1, 5])
  // A write after a delete lights the star again.
  const again = buildReplay({
    ...rows,
    changes: { cut: false, rows: [change('concept.put', 'run', 1, 'agent'), change('concept.delete', 'run', 2, 'agent'), change('concept.put', 'run', 3, 'agent')] },
    queries: { rows: [], cut: false },
  })
  assert.deepEqual([...frameAt(again, 1).hollow], [1, 0, 0])
  assert.deepEqual([...frameAt(again, 2).hollow], [0, 0, 0])
})

test('the actors are named once, each with its events counted, and a write without an actor is nobody’s', () => {
  // The same token through two doors is one actor; a name that is no token's is kept as written.
  const m = buildReplay({
    ...rows,
    changes: { rows: [change('concept.put', 'run', 1, ''), change('concept.edit', 'guide/run', 2, 'api:agent one'), change('concept.put', 'print', 3, 'admin:agent one'), change('bundle.import', '', 4, 'cli:user')], cut: false },
    queries: { rows: [], cut: false },
  })
  assert.deepEqual(
    m.actors.map((a) => [a.name, a.events]),
    [
      [NO_ACTOR, 1],
      ['agent one', 2],
      ['cli:user', 1],
    ],
  )
  assert.notEqual(m.actors[0].hue, m.actors[1].hue)
})

test('the cuts of the two listings are said, and the link graph says what it left out', () => {
  const m = buildReplay({ ...rows, changes: { rows: [], cut: true }, graph: { ...graph, truncated: true, left_out: 40 } })
  assert.deepEqual(m.cut, { changes: true, queries: true, journal: false })
  assert.equal(m.truncated, true)
  assert.equal(m.leftOut, 40)
})

test('a frame is stepped forward one event at a time, and reset to any event, making nothing', () => {
  const m = buildReplay({ ...rows, now: NOW })
  const f = newFrame(m)
  const kept = { visible: f.visible, hollow: f.hollow, version: f.version, written: f.written, counts: f.counts }
  resetFrame(m, f, -1)
  m.events.forEach((e) => applyEvent(m, f, e))
  const end = frameAt(m, m.events.length - 1)
  assert.deepEqual([...f.visible], [...end.visible])
  assert.deepEqual([...f.hollow], [...end.hollow])
  assert.deepEqual([...f.version], [...end.version])
  assert.deepEqual([...f.written], [...end.written])
  assert.deepEqual(f.counts, end.counts)
  // The same arrays: the clock makes nothing while it steps.
  for (const [name, array] of Object.entries(kept)) assert.equal(f[name], array)
  // A step back is a reset to the frame after that event.
  resetFrame(m, f, 5)
  const cut = frameAt(m, 5)
  assert.equal(f.k, 5)
  assert.deepEqual([...f.hollow], [...cut.hollow])
  assert.deepEqual(f.counts, cut.counts)
})

test('before the logs are read the model is empty, and its frame is made without an error', () => {
  const f = frameAt({ nodes: [], events: [], born: [] }, -1)
  assert.equal(f.k, -1)
  assert.deepEqual(f.counts, { writes: 0, searches: 0, reads: 0, empty: 0 })
  assert.equal(f.visible.length, 0)
})

test('a landing a later event of its star has outrun changes no star: at the top speed a delete lands at once, the writes in flight land after it, and the star stays hollow — as in order', () => {
  const m = { nodes: [{ path: 'a', title: 'A', version: 1 }], events: [{ kind: 'write', star: 0, version: 2 }, { kind: 'write', star: 0, version: 3 }, { kind: 'delete', star: 0 }], born: Int32Array.of(0) }
  // Stepped as they land, without the rule, the last write makes the star solid.
  const plain = newFrame(m)
  for (const i of [2, 0, 1]) applyEvent(m, plain, m.events[i])
  assert.equal(plain.hollow[0], 0)
  // The rule: the delete landed first, having found no comet free.
  const f = newFrame(m)
  const landed = new Int32Array(m.nodes.length).fill(-1)
  assert.equal(landEvent(m, f, m.events[2], 2, landed), false)
  assert.equal(f.hollow[0], 1)
  assert.equal(landed[0], 2)
  // The two writes land after it: each counts, is born, and leaves the star hollow.
  assert.equal(landEvent(m, f, m.events[0], 0, landed), true)
  assert.equal(landEvent(m, f, m.events[1], 1, landed), true)
  assert.equal(landed[0], 2, 'the newest event landed stands')
  assert.equal(f.hollow[0], 1, 'hollow, as in order')
  assert.equal(f.visible[0], 1, 'born, as in order')
  assert.equal(f.k, 2, 'three events stepped: the frame is after the last')
  assert.deepEqual(f.counts, frameAt(m, 2).counts)
  // A newer landing is never outrun: the star is the later event's.
  m.events.push({ kind: 'write', star: 0, version: 4 })
  assert.equal(landEvent(m, f, m.events[3], 3, landed), false)
  assert.equal(f.hollow[0], 0)
  // At rest the frame is built again in order: the glow is by the last write then.
  resetFrame(m, f, 2)
  assert.deepEqual([...f.written], [...frameAt(m, 2).written])
})

test('a landing after a later event is out of order whatever the later event\'s star: a write outrun by a feed row has its star\'s last write at the write once the frame is built in order', () => {
  const m = { nodes: [{ path: 'a', title: 'A', version: 1 }], events: [{ kind: 'write', star: 0, version: 2 }, { kind: 'row' }], born: Int32Array.of(0) }
  const f = newFrame(m)
  const landed = new Int32Array(m.nodes.length).fill(-1)
  // The write's comet is in flight; the feed row after it finds no comet free
  // and lands at once — first, so its landing is in order.
  assert.equal(landEvent(m, f, m.events[1], 1, landed), false)
  // The write lands after the row: its star is written, at the row's step.
  assert.equal(landEvent(m, f, m.events[0], 0, landed), true)
  assert.equal(f.written[0], 1)
  // At rest the frame is built again in order: the star's last write is the write's own event.
  resetFrame(m, f, 1)
  assert.equal(f.written[0], 0)
  assert.deepEqual([...f.written], [...frameAt(m, 1).written])
})

test('a delete a later write of its star has outrun changes no star: the star stays written — as in order', () => {
  const m = { nodes: [{ path: 'a', title: 'A', version: 1 }], events: [{ kind: 'write', star: 0, version: 2 }, { kind: 'delete', star: 0 }, { kind: 'write', star: 0, version: 4 }], born: Int32Array.of(0) }
  // Stepped as they land, without the rule, the late delete hollows the star.
  const plain = newFrame(m)
  for (const i of [0, 2, 1]) applyEvent(m, plain, m.events[i])
  assert.equal(plain.hollow[0], 1)
  // The rule: the delete's comet is in flight; the write after it lands at once.
  const f = newFrame(m)
  const landed = new Int32Array(m.nodes.length).fill(-1)
  assert.equal(landEvent(m, f, m.events[0], 0, landed), false)
  assert.equal(landEvent(m, f, m.events[2], 2, landed), false)
  assert.equal(f.version[0], 4)
  // The delete lands after the write: it counts and leaves the star written.
  assert.equal(landEvent(m, f, m.events[1], 1, landed), true)
  assert.equal(f.hollow[0], 0, 'written, as in order')
  assert.equal(f.visible[0], 1)
  assert.equal(f.version[0], 4)
  assert.equal(landed[0], 2, 'the newest event landed stands')
  assert.equal(f.k, 2, 'three events stepped')
  resetFrame(m, f, 2)
  assert.deepEqual([...f.written], [...frameAt(m, 2).written])
  assert.equal(f.hollow[0], 0)
})

test('the card of a search: its rows by rank, titled from the link graph or by the last segment of the path, «fetched» by a later read of the same walk alone, a hit not in the graph, and the bound of twenty', () => {
  const at = (h) => new Date(Date.UTC(2026, 11, 6, h)).toISOString()
  const n = (path, title, extra = {}) => ({ path, type: 'Concept', title, status: 'stable', chunks: 1, version: 1, ...extra })
  const nodes = [n('run', 'Run it'), n('print', ''), n('gone/before', 'Was here'), n('ghost', 'A ghost', { type: GONE, ghost: true })]
  const hit = Array.from({ length: 24 }, (_, j) => (j === 2 ? 'guide/vanished' : `guide/${nodes[j % nodes.length].path}`))
  const when = (h, m = 0, s = 0) => new Date(Date.UTC(2026, 11, 6, h, m, s)).toISOString()
  const q = (id, extra) => ({ id, created_at: when(6), tool: 'memory_search', query: 'an invented ask', mode: 'fts', results: 40, ...extra })
  const read = (seq, path, token, at) => ({ seq, at, token_id: token, actor: 'api:x', kind: 'api', name: 'memory_get', bundle: 'guide', target: `guide/${path}`, status: '200', ms: 1 })
  const graph = { nodes, links: [], truncated: false }
  const changes = { rows: [], cut: false }
  const tokens = [{ id: 't-agent', name: 'agent one' }, { id: 't-other', name: 'other' }]
  // A read before the search, a read of another token after it, and two reads of this walk after it.
  const journal = { rows: [read(1, 'run', 't-agent', when(5)), read(2, 'run', 't-other', when(6, 0, 20)), read(3, 'run', 't-agent', when(6, 0, 40)), read(4, 'print', 't-agent', when(6, 0, 50)), read(0, 'vanished', 't-agent', when(5, 0, 10)), read(5, 'vanished', 't-agent', when(6, 0, 55))], cut: false }
  const m = buildReplay({ ...rows, graph, changes, tokens, journal, queries: { rows: [q(9, { bundle: 'id-guide', token_id: 't-agent', hits: ['other/x', ...hit] })], cut: false }, now: NOW })
  const i = m.events.findIndex((e) => e.kind === 'search')
  const card = askOf(m, i)
  assert.equal(card.query, 'an invented ask')
  assert.equal(card.results, 40)
  assert.equal(card.more, 4, 'the first twenty of twenty-four hits')
  const lastOf = (path) => path.split('/').pop()
  assert.deepEqual(
    card.rows.map((r) => [r.rank, r.title, r.path, r.missing, r.gone]),
    hit.slice(0, ASKED).map((k, j) => {
      const path = k.slice('guide/'.length)
      const n = nodes.find((x) => x.path === path)
      return [j + 1, n ? n.title || lastOf(path) : '', path, !n, Boolean(n && n.ghost)]
    }),
    'the rank among this base\u2019s hits, a title from the graph, the last segment for one without, a hit not in the graph marked',
  )
  assert.equal(card.rows.length, ASKED)
  assert.equal(card.more, hit.length - ASKED)
  // «fetched»: the walk's read after the search marks every row of that concept; the read before the search and the
  // other token's read mark nothing.
  const run = card.rows.filter((r) => r.path === 'run')
  assert.ok(run.length > 1)
  for (const r of run) assert.deepEqual(r.reads, [i + 2])
  assert.deepEqual(card.rows[1].reads, [i + 3])
  // A hit the link graph does not hold is a row without a star, and so is its read: the walk's read of it after the
  // search finds the row by its path, and a read before the search marks nothing.
  assert.deepEqual([card.rows[2].reads, card.rows[3].reads], [[i + 4], []])
  assert.equal(m.events[i + 4].star, -1, 'the read of a concept the graph does not hold has no star')
  assert.deepEqual([m.events[i + 1].path, m.events[i + 2].path, m.events[i + 3].path, m.events[i + 4].path], ['run', 'run', 'print', 'vanished'])
})

test('the search on stage is the latest search at or before the event in its walk, none for an event of no walk or before the walk\u2019s first search, and the window\u2019s last search at the end', () => {
  const m = buildReplay({ ...rows, now: NOW })
  const kinds = m.events.map((e) => e.kind)
  // The events in their order: the import's row and a write, a write, the second agent's write and its search, the
  // agent's delete, the console's search and the task's row, the agent's search.
  assert.deepEqual(kinds, ['row', 'write', 'write', 'write', 'search', 'delete', 'search', 'row', 'search'])
  const on = (k) => searchOnStage(m, k)
  assert.equal(on(-1), -1, 'before the first event')
  assert.equal(on(0), -1, 'a row of no walk')
  assert.equal(on(1), -1, 'a write of a walk before its search')
  assert.equal(on(3), -1, 'the second agent\u2019s write, before its search')
  assert.equal(on(4), 4, 'the second agent\u2019s search is its own card')
  assert.equal(on(5), -1, 'the agent\u2019s delete: a walk of no search')
  assert.equal(on(6), 6, 'the console\u2019s search takes the place: another walk')
  assert.equal(on(7), -1, 'the task\u2019s row is of no walk')
  assert.equal(on(8), 8, 'the agent\u2019s search')
  assert.equal(on(m.events.length), 8, 'at the end of the window the last search stays')
  assert.equal(searchOnStage({ events: [], walks: [] }, 0), -1)
})

test('a «fetched» mark waits for its read to land, and at the end of the window the last search\u2019s card stays beside the summary', () => {
  // The events of the case: a search, its read, and a task\u2019s row. The words are invented.
  const at = (m) => new Date(Date.UTC(2026, 11, 6, 6, m)).toISOString()
  const events = [
    { kind: 'search', actor: 0, walk: 0, mode: 'fts', results: 1, hits: [0], answered: [0], unlinked: [], query: 'an invented ask', at: at(0) },
    { kind: 'read', actor: 0, walk: 0, star: 0, path: 'notes/run', at: at(1) },
    { kind: 'row', actor: -1, path: '', at: at(2) },
  ]
  const m = { events, nodes: [{ path: 'notes/run', title: 'Run it', version: 1 }], actors: [{ name: 'alpha' }], walks: [{ first: 0, last: 2 }], born: new Int32Array([-1]), ends: [] }
  const ask = askOf(m, 0)
  assert.deepEqual(ask.rows[0].reads, [1])
  // The search lands; the read\u2019s beam is in flight; the row — of no star — lands at once.
  const f = newFrame(m)
  const landed = new Int32Array(m.nodes.length).fill(-1)
  landEvent(m, f, events[0], 0, landed)
  landEvent(m, f, events[2], 2, landed)
  assert.equal(f.k, 1, 'the frame has taken two events: its count stands for the read by number')
  assert.deepEqual(fetchedOf(ask, f), [false], 'and nothing is fetched: the read has not landed')
  // The beam lands.
  assert.equal(landEvent(m, f, events[1], 1, landed), true, 'out of order: the frame had stepped past the read')
  assert.deepEqual(fetchedOf(ask, f), [true])
  assert.equal(f.landings, 1)
  // A scrub makes the frame again: after the search alone the read has not landed; after the read it has.
  resetFrame(m, f, 0)
  assert.deepEqual(fetchedOf(ask, f), [false])
  resetFrame(m, f, 1)
  assert.deepEqual(fetchedOf(ask, f), [true])
  assert.equal(f.landings, 3)
  // The card on stage: the row has none; at the end of the window the last search\u2019s card stays beside the summary.
  assert.equal(searchOnStage(m, 2), -1)
  assert.equal(searchLanded(m, 2, false), -1)
  assert.equal(searchLanded(m, 2, true), 0)
  assert.equal(searchLanded(m, 1, true), 0)
  assert.equal(searchLanded({ events: [], walks: [] }, 0, true), -1)
})

test('a document is «fetched» when any read of it has landed: the first matching read in flight — the comet slots taken — and a later one landed', () => {
  // The events of the case: a search, two reads of its first hit by the star and two of its second by the path. The words are invented.
  const at = (m) => new Date(Date.UTC(2026, 11, 6, 6, m)).toISOString()
  const read = (m, star, path) => ({ kind: 'read', actor: 0, walk: 0, star, path, at: at(m) })
  const events = [
    { kind: 'search', actor: 0, walk: 0, mode: 'fts', results: 2, hits: [0, -1], answered: [0, -1], unlinked: ['notes/vanished'], query: 'an invented ask', at: at(0) },
    read(1, 0, 'notes/run'),
    read(2, 0, 'notes/run'),
    read(3, -1, 'notes/vanished'),
    read(4, -1, 'notes/vanished'),
  ]
  const m = { events, nodes: [{ path: 'notes/run', title: 'Run it', version: 1 }], actors: [{ name: 'alpha' }], walks: [{ first: 0, last: 4 }], born: new Int32Array([-1]), ends: [] }
  const ask = askOf(m, 0)
  assert.deepEqual(ask.rows.map((r) => r.reads), [[1, 2], [3, 4]], 'every read of the walk after the search, by the star and by the path alike')
  const f = newFrame(m)
  const landed = new Int32Array(m.nodes.length).fill(-1)
  landEvent(m, f, events[0], 0, landed)
  assert.deepEqual(fetchedOf(ask, f), [false, false], 'while every matching read is in flight nothing is fetched')
  // The first read of each took a comet; the second of each finds every slot taken and lands at once.
  landEvent(m, f, events[2], 2, landed)
  landEvent(m, f, events[4], 4, landed)
  assert.deepEqual(fetchedOf(ask, f), [true, true], 'a later read of each has landed: the marks stand')
  // The first beams land: nothing moves.
  landEvent(m, f, events[1], 1, landed)
  landEvent(m, f, events[3], 3, landed)
  assert.deepEqual(fetchedOf(ask, f), [true, true])
  // A scrub makes the frame again: after the search alone, after the star's second read, after them all.
  resetFrame(m, f, 0)
  assert.deepEqual(fetchedOf(ask, f), [false, false])
  resetFrame(m, f, 2)
  assert.deepEqual(fetchedOf(ask, f), [true, false])
  resetFrame(m, f, 4)
  assert.deepEqual(fetchedOf(ask, f), [true, true])
})

test('the card is the search of the event that landed last, never of the count: a search B in flight while a task\u2019s row lands at once — B\u2019s card waits for B\u2019s landing', () => {
  // The events of the case: two searches of a walk and a task's row. The words are invented.
  const at = (m) => new Date(Date.UTC(2026, 11, 6, 6, m)).toISOString()
  const search = (query, m) => ({ kind: 'search', actor: 0, walk: 0, mode: 'fts', results: 1, hits: [0], answered: [0], unlinked: [], query, at: at(m) })
  const events = [search('an invented ask', 0), search('a refined ask', 1), { kind: 'row', actor: -1, path: '', at: at(2) }]
  const m = { events, nodes: [{ path: 'notes/run', title: 'Run it', version: 1 }], actors: [{ name: 'alpha' }], walks: [{ first: 0, last: 2 }], born: new Int32Array([-1]), ends: [] }
  const f = newFrame(m)
  const landed = new Int32Array(m.nodes.length).fill(-1)
  assert.equal(f.event, -1, 'before the first event')
  // A lands; B's comet is in flight; the row — of no star — lands at once.
  landEvent(m, f, events[0], 0, landed)
  assert.equal(searchLanded(m, f.event, false), 0, 'A is on stage')
  assert.equal(askOf(m, searchLanded(m, f.event, false)).query, 'an invented ask')
  landEvent(m, f, events[2], 2, landed)
  assert.equal(f.k, 1, 'the frame has taken two events: its count stands for B by number')
  assert.equal(searchOnStage(m, f.k), 1)
  assert.equal(searchLanded(m, f.event, false), -1, 'and by the event that landed — the row, of no walk — there is no card: B\u2019s card waits')
  // B lands.
  landEvent(m, f, events[1], 1, landed)
  assert.equal(searchLanded(m, f.event, false), 1, 'B\u2019s card')
  assert.equal(askOf(m, searchLanded(m, f.event, false)).query, 'a refined ask')
  assert.equal(searchLanded(m, f.event, true), 1, 'at the end of the window the last search\u2019s card stays beside the summary')
  // A scrub makes the frame again: the event it stands after is the one that landed.
  resetFrame(m, f, 0)
  assert.equal(searchLanded(m, f.event, false), 0)
  resetFrame(m, f, 1)
  assert.equal(searchLanded(m, f.event, false), 1)
  resetFrame(m, f, -1)
  assert.equal(f.event, -1)
})

test('the window has ended when the clock stands still after its last event and nothing is in flight; a Next on the last event waits for its landing, and under reduced motion nothing waits', () => {
  assert.equal(endedOf(0, false, 0, false), false, 'an empty window never ends')
  assert.equal(endedOf(3, true, 3, false), false, 'still playing')
  assert.equal(endedOf(1, false, 0, true), false, 'the last event in flight after a Next')
  assert.equal(endedOf(1, false, 1, true), false, 'the frame complete, a comet still flying')
  assert.equal(endedOf(1, false, 1, false), true, 'landed')
  assert.equal(endedOf(1, false, 0, false), false, 'the last event begun and not landed')
})

test('the end holds from the landing of its last event — by a play or by a Next on it; a scrub to the last event holds nothing, and a comet in flight keeps it waiting', () => {
  assert.equal(holdsOf(1, 0, true, false, false), true, 'a play at the end, the last comet down')
  assert.equal(holdsOf(1, 0, true, false, true), false, 'a play at the end, the last comet in flight')
  assert.equal(holdsOf(1, 0, false, true, false), true, 'a Next on the only event, its comet down: the camera that followed goes home')
  assert.equal(holdsOf(1, 0, false, true, true), false, 'a Next on the only event, its comet in flight')
  assert.equal(holdsOf(1, 0, false, false, false), false, 'the scrubber at the only event: the camera stays')
  assert.equal(holdsOf(9, 8, false, true, false), true, 'a Next on the last of nine')
  assert.equal(holdsOf(9, 7, false, true, false), false, 'a Next on the eighth: no end yet')
  assert.equal(holdsOf(0, -1, false, false, false), false, 'an empty window holds nothing')
})

test('a search lights its row in order: the first is the brightest and the longest, and a row lights within a moment', () => {
  for (const n of [1, 2, 5, 8, 20, 60]) {
    assert.equal(hitLife(0, n), HIT)
    assert.equal(hitAlpha(0, n), 0.95)
    for (let j = 1; j < n; j++) {
      assert.ok(hitLife(j, n) < hitLife(j - 1, n))
      assert.ok(hitAlpha(j, n) < hitAlpha(j - 1, n))
      assert.ok(hitAlpha(j, n) > 0.3)
    }
    assert.ok((n - 1) * hitStagger(n) <= 600)
  }
  assert.equal(hitStagger(3), 90)
})

// A journal row: a call that read one concept, by its key. The rows are fictional.
const row = (seq, when, target, token = 't-agent') => ({ seq, at: when, token_id: token, actor: 'api:agent one', kind: 'api', name: 'GET /api/v1/bundles/{slug}/concepts/{path}', bundle: 'guide', target, status: '200', ms: 3 })
const T0 = Date.parse(at(3))
const when = (seconds) => new Date(T0 + seconds * 1000).toISOString()
const none = { rows: [], cut: false }

// answered stands in for the API: the pages of the journal by the cursor they are asked after.
const answered = (pages) => {
  const asked = []
  globalThis.fetch = async (url) => {
    asked.push(String(url))
    const raw = new URL(String(url), 'http://console').searchParams.get('since')
    return { ok: true, status: 200, headers: { get: () => null }, text: async () => JSON.stringify(pages(raw === null ? null : Number(raw))) }
  }
  return asked
}

test('the journal is read by its cursor, oldest first, to the head: from the beginning while it fits, else from the pages that end at the head', async (t) => {
  const saved = globalThis.fetch
  t.after(() => {
    globalThis.fetch = saved
  })
  // Five rows in two pages: the head is read once, then the second page is asked after the first's last row.
  let asked = answered((since) =>
    since === 0 ? { journal: [row(1, when(0), 'guide/run'), row(2, when(10), 'other/x'), row(3, when(20), '')], next: 3, has_more: true } : { journal: [row(4, when(30), 'guide/print'), row(5, when(40), 'guide/nowhere')], next: 5, has_more: false },
  )
  const whole = await readJournal('guide')
  assert.deepEqual(asked, ['/api/admin/journal?since=0&bundle=guide&limit=1000', '/api/admin/journal?bundle=guide&limit=1000', '/api/admin/journal?since=3&bundle=guide&limit=1000'])
  assert.equal(whole.cut, false)
  assert.equal(whole.rows.length, 5)
  // A journal past twenty pages: the head is read once, and the pages are the twenty that end at it.
  asked = answered((since) => (since === null ? { journal: [], next: 30000, has_more: false } : { journal: [row(since, when(0), 'guide/run')], next: since + 1000, has_more: true }))
  const cut = await readJournal('guide')
  assert.equal(asked[1], '/api/admin/journal?bundle=guide&limit=1000', 'the baseline: no rows, the head')
  assert.equal(asked[2], '/api/admin/journal?since=10000&bundle=guide&limit=1000')
  assert.equal(asked.length, 21, 'the first page, the head and nineteen more')
  assert.equal(cut.cut, true)
  assert.equal(cut.rows.length, 19, 'the first page, before the head’s twenty, is left out')
})

test('a read is a journal row that read a concept of this base: another base’s row and a row with no target are none; a concept not in the link graph is a star of none', () => {
  const journal = { cut: false, rows: [row(1, when(0), 'guide/run'), row(2, when(10), 'other/x'), row(3, when(20), ''), row(4, when(30), 'guide/print', 't-second'), row(5, when(40), 'guide/nowhere')] }
  const m = buildReplay({ ...rows, journal, now: NOW })
  const reads = m.events.filter((e) => e.kind === 'read')
  assert.deepEqual(
    reads.map((e) => [m.actors[e.actor].name, e.path, e.star, e.key]),
    [
      ['agent one', 'run', 0, 'guide/run'],
      ['second agent', 'print', 1, 'guide/print'],
      ['agent one', 'nowhere', -1, 'guide/nowhere'],
    ],
  )
  // The reads are events of the window beside the writes and the searches, and no ghost is made for one.
  assert.equal(m.nodes.filter((n) => n.ghost).length, 1)
  assert.equal(m.cut.journal, false)
  // The frame counts a read apart from the writes and the searches.
  const end = frameAt(m, m.events.length - 1)
  assert.equal(end.counts.reads, 3)
  assert.equal(end.counts.writes, 3)
  assert.equal(end.counts.searches, 3)
  const first = m.events.findIndex((e) => e.kind === 'read')
  assert.deepEqual(frameAt(m, first - 1).counts, { writes: 3, searches: 0, reads: 0, empty: 0 })
  assert.deepEqual(frameAt(m, first).counts, { writes: 3, searches: 0, reads: 1, empty: 0 })
  // A row before the window is no event.
  const day = buildReplay({ ...rows, journal, days: 1, now: NOW })
  assert.equal(day.events.filter((e) => e.kind === 'read').length, 0)
})

test('a walk is a token’s events with gaps under five minutes: a hop is found by a link and by the same token, and none across walks', () => {
  assert.equal(WALK_GAP, 300000)
  // The link graph: run and print are linked both ways; tasks/one stands alone.
  const journal = { cut: false, rows: [row(1, when(0), 'guide/run'), row(2, when(60), 'guide/print'), row(3, when(120), 'guide/tasks/one'), row(4, when(60), 'guide/run', 't-second'), row(5, when(421), 'guide/print')] }
  const m = buildReplay({ ...rows, changes: none, queries: none, journal, now: NOW })
  const reads = m.events.filter((e) => e.kind === 'read')
  assert.deepEqual(
    reads.map((e) => [e.path, e.walk, e.hop || null, e.glowUntil]),
    [
      ['run', 0, null, 1],
      ['print', 0, { from: 0, link: 0 }, 3],
      ['run', 1, null, 5],
      ['tasks/one', 0, null, 5],
      ['print', 2, null, 5],
    ],
  )
  assert.deepEqual(
    m.walks.map((w) => [m.actors[w.actor].name, w.first, w.last, w.reads, w.hops, w.searches, w.refined]),
    [
      ['agent one', 0, 3, 3, 1, 0, 0],
      ['second agent', 2, 2, 1, 0, 0, 0],
      ['agent one', 4, 4, 1, 0, 0, 0],
    ],
  )
})

test('a refined ask is a search by the same token after an earlier one in its walk, keeping the hits the two share', () => {
  const queries = {
    cut: false,
    rows: [
      { ...search(11, 3, { bundle: 'id-guide', token_id: 't-agent', hits: ['guide/run', 'guide/print'], results: 2 }), created_at: when(0) },
      { ...search(12, 3, { bundle: 'id-guide', token_id: 't-agent', hits: ['guide/print', 'guide/nowhere'], results: 2 }), created_at: when(30) },
      { ...search(13, 9, { bundle: 'id-guide', token_id: 't-agent', hits: ['guide/print'], results: 1 }), created_at: when(400) },
      { ...search(14, 9, { bundle: 'id-guide', token_id: 't-second', hits: ['guide/print'], results: 1 }), created_at: when(410) },
    ],
  }
  const m = buildReplay({ ...rows, changes: none, queries, now: NOW })
  const [first, again, later, other] = m.events
  assert.equal(first.refined, undefined)
  assert.deepEqual(again.refined, { of: 0, shared: [0] }, 'print is the one hit both kept')
  assert.equal(later.refined, undefined, 'a gap over five minutes is another walk')
  assert.equal(other.refined, undefined, 'another token is another walk')
  assert.deepEqual(
    m.walks.map((w) => [m.actors[w.actor].name, w.searches, w.refined]),
    [
      ['agent one', 2, 1],
      ['agent one', 1, 0],
      ['second agent', 1, 0],
    ],
  )
  // A walk of writes alone is no walk of the list.
  const writes = walksOf([{ t: 0, kind: 'write', actor: 0, star: 0 }, { t: 1, kind: 'delete', actor: 0, star: 0 }, { t: 2, kind: 'row', actor: -1 }], [])
  assert.deepEqual(writes, [])
})

test('a journal the session is not answered leaves no read, and the model says so', async (t) => {
  const saved = globalThis.fetch
  t.after(() => {
    globalThis.fetch = saved
  })
  globalThis.fetch = async (url) => {
    const u = String(url)
    if (!u.includes('/journal')) return { ok: true, status: 200, headers: { get: () => null }, text: async () => JSON.stringify(u.includes('/graph') ? { nodes: [], links: [] } : u.includes('/queries') ? { queries: [], has_more: false } : u.includes('/changes') ? { changes: [], has_more: false } : u.includes('/tokens') ? { tokens: [] } : []) }
    return { ok: false, status: 403, headers: { get: () => null }, text: async () => '{"detail":"no"}' }
  }
  const m = await loadReplay('guide', 30)
  assert.equal(m.noJournal, true)
  assert.deepEqual(m.events, [])
})
