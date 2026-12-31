// The Replay's model from the rows the routes answer — pure functions, run
// by `npm test` (node --test, no dependency). Every row below is fictional.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { applyEvent, ASKED, askOf, buildReplay, CONSOLE, endedOf, fetchedOf, frameAt, GONE, HIT, hitAlpha, hitLife, hitStagger, holdsOf, landEvent, listedEvents, linesByStar, loadReplay, newFrame, nextMiss, NO_ACTOR, readJournal, resetFrame, searchLanded, searchOnStage, WALK_GAP, walksOf, agentChoices, agentModel, NO_AGENT } from '../src/replay-data.js'
import { lineOnStage } from '../src/replay-field.js'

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
      // The console's search names the base, as the console's do: it asks within one.
      search(8, 5, { bundle: 'id-guide', results: 0 }),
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

test('a search that named no base is an event of a base alone where one of its hits is of that base: of the bases its hits are of and of no third, with no hit of none — and a search that names a base is drawn there alone', () => {
  // The query log is the installation's. A row without a base is a search over every base the token is granted, and a
  // hit's key names its base: the slug, a slash and the path. A row that names a base is that base's alone, whatever it hit.
  const empty = { rows: [], cut: false }
  const queries = {
    cut: false,
    rows: [
      search(8, 3, { token_id: 't-zed', hits: ['guide/nowhere'], results: 1 }),
      search(9, 4, { token_id: 't-zed', hits: ['other/x', 'third/y'], results: 2 }),
      search(10, 5, { bundle: 'id-other', token_id: 't-agent', hits: ['guide/print'], results: 1 }),
      search(11, 6, { token_id: 't-agent', results: 0 }),
      search(12, 7, { token_id: 't-agent', hits: ['guide/print', 'other/x', 'third/y'], results: 3 }),
    ],
  }
  const tokens = [...rows.tokens, { id: 't-zed', name: 'zed' }]
  // The model of a base, its one star the document the rows above hit under that base.
  const base = (slug, id, path) => buildReplay({ ...rows, slug, bundleId: id, graph: { nodes: [star(path, 'Concept', 1)], links: [], truncated: false }, changes: empty, journal: empty, queries, tokens, now: NOW })
  // A search of a model: its actor, the row's own results, this base's stars it hit, its row among the base's documents and the paths the link graph does not hold.
  const searches = (m) => m.events.filter((e) => e.kind === 'search').map((e) => [m.actors[e.actor].name, e.results, e.hits, e.answered, e.unlinked])
  const guide = base('guide', 'id-guide', 'print')
  const other = base('other', 'id-other', 'x')
  const third = base('third', 'id-third', 'y')
  // A hit the link graph does not hold is of its base still; results is the row's figure, not the count of this base's hits.
  assert.deepEqual(
    searches(guide),
    [
      ['zed', 1, [], [-1], ['nowhere']],
      ['agent one', 3, [0], [0], []],
    ],
    'guide: the row that hit nowhere and the row of three bases — not the row that found nothing, nor the rows of other bases'
  )
  assert.deepEqual(
    searches(other),
    [
      ['zed', 2, [0], [0], []],
      ['agent one', 1, [], [], []],
      ['agent one', 3, [0], [0], []],
    ],
    'other: the row that names it is drawn there with this base\u2019s hits alone, none'
  )
  assert.deepEqual(
    searches(third),
    [
      ['zed', 2, [0], [0], []],
      ['agent one', 3, [0], [0], []],
    ]
  )
  // A token none of whose searches touched the base is no actor of its Replay, and the frame counts the searches drawn alone.
  assert.deepEqual([guide, other, third].map((m) => m.actors.map((a) => a.name)), [
    ['zed', 'agent one'],
    ['zed', 'agent one'],
    ['zed', 'agent one'],
  ])
  assert.deepEqual([guide, other, third].map((m) => frameAt(m, m.events.length - 1).counts.searches), [2, 3, 2])
  // A base none of the rows touched plays no search and names no actor.
  const apart = base('apart', 'id-apart', 'none')
  assert.deepEqual(searches(apart), [])
  assert.deepEqual(apart.actors, [])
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

test('the list under the stage ends at the event that landed last, never at the count: a task\u2019s row lands at once while a write\u2019s comet is in flight — the row is the current one, and by the count it would have been the write', () => {
  // The events of the case: a write, a task's row and a search. The words are invented.
  const at = (m) => new Date(Date.UTC(2026, 11, 6, 6, m)).toISOString()
  const events = [
    { kind: 'write', star: 0, path: 'notes/run', version: 2, actor: 0, at: at(0) },
    { kind: 'task.claim', actor: 1, at: at(1) },
    { kind: 'search', actor: 0, mode: 'fts', results: 1, hits: [0], at: at(2) },
  ]
  const m = { events, nodes: [{ path: 'notes/run', title: 'Run it', version: 1 }], actors: [{ name: 'alpha' }, { name: 'beta' }], born: new Int32Array([-1]), ends: [] }
  const f = newFrame(m)
  const landed = new Int32Array(m.nodes.length).fill(-1)
  assert.deepEqual(listedEvents(events, f.event, 20), [], 'before the first event')
  // The write's comet is in flight; the row — of no star — lands at once.
  assert.equal(landEvent(m, f, events[1], 1, landed), false)
  assert.equal(f.k, 0, 'the frame has taken one event: its count stands for the write by number')
  assert.equal(f.event, 1, 'and the event that landed is the row')
  assert.equal(events[f.k], events[0], 'by the count the list would have ended at the write, still in flight')
  assert.deepEqual(listedEvents(events, f.event, 20), [events[0], events[1]], 'the list ends at the row — the actor the ring names')
  // At most the newest count, oldest first.
  const many = Array.from({ length: 30 }, (_, i) => ({ kind: 'write', star: 0, at: at(i) }))
  const newest = listedEvents(many, 29, 20)
  assert.equal(newest.length, 20)
  assert.equal(newest[0], many[10])
  assert.equal(newest[19], many[29])
  assert.equal(listedEvents(many, 4, 20).length, 5, 'fewer events than the count: all of them')
  // The write lands; a scrub builds the frame again in order, and the count and the event agree.
  landEvent(m, f, events[0], 0, landed)
  resetFrame(m, f, 1)
  assert.equal(f.k, 1)
  assert.equal(f.event, 1)
  assert.deepEqual(listedEvents(events, f.event, 20), [events[0], events[1]])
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

test('a read of several documents is an event a document: every key of the row’s list, of this base alone, in the order answered', () => {
  const batch = { ...row(2, when(10), 'guide/run'), kind: 'tool', name: 'memory_get', targets: ['guide/run', 'other/x', 'guide/print'] }
  const journal = { cut: false, rows: [row(1, when(0), 'guide/run'), batch, row(3, when(20), '')] }
  const m = buildReplay({ ...rows, journal, now: NOW })
  const reads = m.events.filter((e) => e.kind === 'read')
  assert.deepEqual(
    reads.map((e) => [e.key, e.path, e.star]),
    [
      ['guide/run', 'run', 0],
      ['guide/run', 'run', 0],
      ['guide/print', 'print', 1],
    ],
    'a key of another base is none of the Replay’s, as a row that read no concept',
  )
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

test('a token called «all agents» is one actor — the choice of no agent is empty; a star the agent deletes before it writes is drawn from the first frame', () => {
  const m = buildReplay({
    ...rows,
    changes: { rows: [change('concept.put', 'run', 1, 'all agents'), change('concept.delete', 'print', 2, 'beta'), change('concept.put', 'print', 3, 'beta'), change('concept.put', 'run', 4, 'beta'), change('concept.delete', 'run', 5, 'beta')], cut: false },
    queries: { rows: [], cut: false },
    journal: { rows: [], cut: false },
    tokens: [{ id: 't-a', name: 'all agents' }, { id: 't-b', name: 'beta' }],
    now: NOW,
  })
  // The words of the default are a token’s name like any other: the actor is one, and no actor is the empty choice.
  assert.deepEqual(agentChoices(m).map((a) => a.name), ['beta', 'all agents'])
  assert.equal(agentModel(m, ''), m)
  assert.equal(agentModel(m, NO_AGENT), m)
  const named = agentModel(m, 'all agents')
  assert.notEqual(named, m)
  assert.deepEqual(named.events.map((e) => [e.kind, e.actor, e.path]), [['write', 0, 'run']])
  // print: deleted by the agent before it wrote it — it existed from the first frame, hollow from the delete on, whole after the write.
  // run: written by the agent, born at its write, hollow after its delete — the window’s rule is its own and stands.
  const beta = agentModel(m, 'beta')
  assert.deepEqual(beta.events.map((e) => e.kind), ['delete', 'write', 'write', 'delete'])
  assert.deepEqual([beta.born[0], beta.born[1]], [2, -1])
  assert.deepEqual([beta.lastWrite[0], beta.lastWrite[1]], [3, 1])
  assert.deepEqual([frameAt(beta, -1).visible[0], frameAt(beta, -1).visible[1]], [0, 1])
  assert.deepEqual([frameAt(beta, 0).hollow[1], frameAt(beta, 1).hollow[1]], [1, 0])
  assert.deepEqual([frameAt(beta, 2).visible[0], frameAt(beta, 2).hollow[0], frameAt(beta, 3).hollow[0]], [1, 0, 1])
  assert.ok(m.born[1] >= 0, 'in the window print is born at its first row, the delete')
})

test('one agent’s model is the window’s with its events alone in their order; «all agents» is the window’s model itself', () => {
  const journal = { cut: false, rows: [row(1, when(60), 'guide/run', 't-alpha'), row(2, when(150), 'guide/run', 't-beta'), row(3, when(240), 'guide/print', 't-alpha'), row(4, when(300), 'guide/print', 't-beta')] }
  const m = buildReplay({
    ...rows,
    changes: { rows: [change('concept.put', 'run', 1, 'api:alpha'), change('concept.edit', 'print', 2, 'beta'), change('concept.put', 'tasks/one', 3, ''), change('task.claim', 'tasks/one', 4, 'api:gamma'), change('bundle.import', '', 5, 'cli:user')], cut: false },
    queries: { rows: [search(9, 5, { bundle: 'id-guide', token_id: 't-alpha', hits: ['guide/run'], results: 1 }), search(8, 5, { bundle: 'id-guide', results: 0 }), search(7, 4, { bundle: 'id-guide', token_id: 't-beta', results: 0 }), search(6, 3, { bundle: 'id-guide', token_id: 't-gamma', results: 2 })], cut: false },
    tokens: [{ id: 't-alpha', name: 'alpha' }, { id: 't-beta', name: 'beta' }, { id: 't-gamma', name: 'gamma' }],
    journal,
    now: NOW,
  })
  // The choices are the actors busiest first, the window’s order among equals; the console’s searches and the writes without an actor are entries of their own.
  assert.deepEqual(
    agentChoices(m).map((a) => [a.name, a.events]),
    [
      ['alpha', 4],
      ['beta', 4],
      ['gamma', 2],
      [NO_ACTOR, 1],
      ['cli:user', 1],
      [CONSOLE, 1],
    ]
  )
  assert.equal(agentModel(m, NO_AGENT), m, '«all agents» — no agent — is the model as it stands')
  assert.equal(agentModel(m, 'nobody'), m, 'a name the window does not carry')
  const alpha = agentModel(m, 'alpha')
  assert.equal(alpha.nodes, m.nodes, 'the field is the window’s own')
  assert.equal(alpha.ends, m.ends)
  assert.deepEqual(alpha.actors.map((a) => a.name), ['alpha'])
  assert.equal(alpha.agent, 'alpha')
  // Its events alone, in their order, each the ring’s one mark.
  assert.deepEqual(
    alpha.events.map((e) => [e.kind, e.actor, e.star ?? -1]),
    [
      ['write', 0, 0],
      ['read', 0, 0],
      ['read', 0, 1],
      ['search', 0, -1],
    ]
  )
  // The walk is made among its own events: the glow of a read ends at the agent’s next event, and the hop is its own.
  assert.deepEqual(
    alpha.walks.map((w) => [w.reads, w.searches, w.hops]),
    [
      [2, 0, 1],
      [0, 1, 0],
    ]
  )
  assert.equal(alpha.events[1].glowUntil, 2, 'in the agent’s model: the next event of its walk, the other agent’s read between them left out')
  assert.equal(alpha.events[2].hop.from, 0)
  assert.equal(m.events.filter((e) => e.kind === 'read')[0].glowUntil, 6)
  // The strip counts the agent’s alone.
  assert.deepEqual(frameAt(alpha, alpha.events.length - 1).counts, { writes: 1, searches: 1, reads: 2, empty: 0 })
  const beta = agentModel(m, 'beta')
  assert.deepEqual(
    beta.events.map((e) => [e.kind, e.actor]),
    [
      ['write', 0],
      ['read', 0],
      ['read', 0],
      ['search', 0],
    ]
  )
  assert.deepEqual(frameAt(beta, beta.events.length - 1).counts, { writes: 1, searches: 1, reads: 2, empty: 1 })
  assert.deepEqual(frameAt(agentModel(m, CONSOLE), 0).counts, { writes: 0, searches: 1, reads: 0, empty: 1 })
  assert.deepEqual(frameAt(agentModel(m, NO_ACTOR), 0).counts, { writes: 1, searches: 0, reads: 0, empty: 0 })
  assert.deepEqual(agentModel(m, CONSOLE).events.map((e) => e.kind), ['search'])
  // A star another agent wrote is drawn from the first frame, as one written before the window; the agent’s own is born at its write.
  assert.ok(m.born[1] >= 0, 'in the window print is born at beta’s write')
  assert.equal(alpha.born[1], -1)
  assert.equal(alpha.lastWrite[1], -1)
  assert.equal(alpha.born[0], 0)
  assert.deepEqual(
    [frameAt(alpha, -1).visible[0], frameAt(alpha, -1).visible[1]],
    [0, 1]
  )
  assert.deepEqual(
    [frameAt(m, -1).visible[0], frameAt(m, -1).visible[1]],
    [0, 0]
  )
  // The window’s model is not written into.
  assert.equal(m.actors.length, 6)
  assert.deepEqual(
    m.events.filter((e) => e.kind === 'read').map((e) => m.actors[e.actor].name),
    ['alpha', 'beta', 'alpha', 'beta']
  )
  assert.equal(agentModel(null, 'alpha'), null)
  assert.deepEqual(agentChoices(null), [])
})

test('with one agent chosen the card follows that agent\u2019s events alone: its search is fetched by its own later read, another agent\u2019s search at the same tick is never the card of its stage, and at the end its last search stays beside the summary', () => {
  const when = (h, m = 0, s = 0) => new Date(Date.UTC(2026, 11, 6, h, m, s)).toISOString()
  const n = (path, title) => ({ path, type: 'Concept', title, status: 'stable', chunks: 1, version: 1 })
  const nodes = [n('run', 'Run it'), n('print', 'Print')]
  const read = (seq, path, token, at) => ({ seq, at, token_id: token, actor: 'api:x', kind: 'api', name: 'memory_get', bundle: 'guide', target: `guide/${path}`, status: '200', ms: 1 })
  const q = (id, token, hits) => ({ id, created_at: when(6), tool: 'memory_search', query: 'an invented ask', mode: 'fts', results: hits.length, bundle: 'id-guide', token_id: token, hits: hits.map((hit) => `guide/${hit}`) })
  const tokens = [
    { id: 't-agent', name: 'agent one' },
    { id: 't-other', name: 'other' },
  ]
  // Both agents search at the same tick, for the same two documents; agent one reads one of them a minute later, the other never does.
  const journal = { rows: [read(1, 'run', 't-agent', when(6, 1))], cut: false }
  const m = buildReplay({ ...rows, graph: { nodes, links: [], truncated: false }, changes: { rows: [], cut: false }, tokens, journal, queries: { rows: [q(9, 't-agent', ['run', 'print']), q(8, 't-other', ['print', 'run'])], cut: false }, now: NOW })
  const of = (model, name) => model.events.findIndex((e) => e.kind === 'search' && model.actors[e.actor].name === name)
  const first = of(m, 'agent one')
  const second = of(m, 'other')
  const r = m.events.findIndex((e) => e.kind === 'read')
  assert.deepEqual(m.events.map((e) => e.kind), ['search', 'search', 'read'])
  assert.notEqual(first, second)
  assert.equal(m.events[first].at, m.events[second].at, 'the two searches are at one tick')
  // With all agents each search is its own card on its tick, and agent one\u2019s search is back on stage at its read.
  assert.deepEqual([first, second, r].map((k) => searchOnStage(m, k)), [first, second, first])
  assert.deepEqual(askOf(m, second).rows.map((row) => row.path), ['print', 'run'])
  assert.deepEqual([askOf(m, second).rows[0].reads, askOf(m, second).rows[1].reads], [[], []], 'another agent\u2019s read marks nothing')
  const a = agentModel(m, 'agent one')
  // The chosen agent\u2019s timeline is its search and its read: the card is its search on both, and fetched after the read.
  assert.deepEqual(a.events.map((e) => [e.kind, e.actor]), [
    ['search', 0],
    ['read', 0],
  ])
  assert.deepEqual([searchOnStage(a, -1), searchOnStage(a, 0), searchOnStage(a, 1)], [-1, 0, 0])
  assert.equal(searchLanded(a, 1, true), 0, 'at the end of the window the agent\u2019s last search stays beside the summary')
  assert.equal(searchLanded(a, 1, false), 0)
  const ask = askOf(a, 0)
  assert.deepEqual(ask.rows.map((row) => [row.path, row.reads]), [
    ['run', [1]],
    ['print', []],
  ])
  assert.deepEqual(fetchedOf(ask, frameAt(a, 0)), [false, false], 'the read\u2019s beam is not landed on the search')
  assert.deepEqual(fetchedOf(ask, frameAt(a, 1)), [true, false])
  assert.deepEqual(frameAt(a, 1).counts, { writes: 0, searches: 1, reads: 1, empty: 0 })
  // The other agent alone: its own search, never fetched — agent one\u2019s read of the same document is another agent\u2019s.
  const b = agentModel(m, 'other')
  assert.deepEqual(b.events.map((e) => e.kind), ['search'])
  assert.deepEqual([searchOnStage(b, 0), searchLanded(b, 0, true), searchOnStage(b, -1)], [0, 0, -1])
  assert.deepEqual(askOf(b, 0).rows.map((row) => [row.path, row.reads]), [
    ['print', []],
    ['run', []],
  ])
  // A search of the console\u2019s own is a model of one event, and its card is its own.
  const mine = buildReplay({ ...rows, graph: { nodes, links: [], truncated: false }, changes: { rows: [], cut: false }, tokens, journal, queries: { rows: [q(7, undefined, ['run'])], cut: false }, now: NOW })
  const c = agentModel(mine, CONSOLE)
  assert.equal(searchLanded(c, c.events.length - 1, true), 0)
  assert.deepEqual(askOf(c, 0).rows.map((row) => row.path), ['run'])
})

test('the next empty search is the first search that found nothing after the event, and the first of all once the last is passed', () => {
  const misses = [3, 17, 40]
  assert.equal(nextMiss(misses, -1), 3)
  assert.equal(nextMiss(misses, 3), 17)
  assert.equal(nextMiss(misses, 18), 40)
  assert.equal(nextMiss(misses, 40), 3, 'after the last the shortcut wraps to the first')
})

test('a line is on the stage exactly when both its ends are: the lines among the stars that stood before the window from the first frame, a star’s lines from the event that writes it in, and a line to a star not yet born nothing until then', () => {
  const m = buildReplay({ ...rows, journal: { rows: [], cut: false }, now: NOW })
  // The fixture: run is born at event 1, print at 3; the graph's two lines run between them.
  assert.deepEqual(
    m.events.map((e, i) => [i, e.kind, e.path || '']),
    [
      [0, 'row', ''],
      [1, 'write', 'run'],
      [2, 'write', 'gone-now'],
      [3, 'write', 'print'],
      [4, 'search', ''],
      [5, 'delete', 'gone-now'],
      [6, 'search', ''],
      [7, 'row', 'tasks/one'],
      [8, 'search', ''],
    ],
  )
  assert.deepEqual([...m.born], [1, 3, -1, 2], 'tasks/one stood before the window; gone-now, a ghost, is born at its write')
  assert.deepEqual([...linesByStar(m.ends, m.nodes.length).idx], [0, 1, 0, 1], 'a line under each of its ends, in the order of the ends')
  // The rule, by the frame alone: a line is on when both ends are drawn.
  const byRule = (frame) => [...m.ends].map(([a, b]) => lineOnStage(frame.visible, a, b))
  const open = frameAt(m, -1)
  assert.deepEqual([...open.lines], [0, 0], 'at the open no line stands: neither end is drawn')
  assert.deepEqual([...frameAt(m, 1).lines], [0, 0], 'run is born and its line waits for print')
  assert.deepEqual([...frameAt(m, 2).lines], [0, 0], 'gone-now’s write lights nothing: no line reaches it')
  assert.deepEqual([...frameAt(m, 3).lines], [1, 1], 'print’s write puts both lines on the stage, the frame of its birth')
  assert.deepEqual([...frameAt(m, 8).lines], [1, 1], 'and they stay to the end of the window')
  for (let k = -1; k < m.events.length; k++) {
    const frame = frameAt(m, k)
    assert.deepEqual([...frame.lines], byRule(frame), `at step ${k}`)
    // None of a star born after k: the lines of every star not drawn are nothing.
    m.ends.forEach(([a, b], j) => {
      if (!frame.visible[a] || !frame.visible[b]) assert.equal(frame.lines[j], 0, `line ${j} at step ${k} reaches a star not yet born`)
    })
  }
  // Stepped one event at a time, as the clock plays, the frame answers the same as a reset.
  const frame = newFrame(m)
  assert.deepEqual([...frame.lines], [0, 0])
  for (let k = 0; k < m.events.length; k++) {
    applyEvent(m, frame, m.events[k])
    assert.deepEqual([...frame.lines], [...frameAt(m, k).lines], `stepped to ${k}`)
    assert.deepEqual([...frame.lines], byRule(frame), `stepped to ${k}, by the rule`)
  }
  // A model of one agent keeps the graph's lines and lights them by its own writes alone.
  const one = agentModel(m, 'agent')
  assert.equal(one.lineIndex, m.lineIndex)
  // run is the agent’s birth; print, another agent’s write, is drawn from the first frame of this model.
  assert.deepEqual([...frameAt(one, -1).lines], [0, 0], 'run is not born: its line waits')
  assert.deepEqual([...frameAt(one, 0).lines], [1, 1], 'born, it lights the line to the star that stood')
  // A landing a later event outran still draws its star, and its lines with it.
  const r = newFrame(m)
  const landed = new Int32Array(m.nodes.length).fill(-1)
  landEvent(m, r, m.events[3], 3, landed)
  landEvent(m, r, m.events[1], 1, landed)
  assert.deepEqual([...r.lines], [1, 1])
})

test('lineOnStage is the one answer both stages read: a line with an end the frame has not seen is nothing, and without a frame every line is on', () => {
  const seen = new Float32Array([1, 0, 1])
  assert.equal(lineOnStage(seen, 0, 2), 1)
  assert.equal(lineOnStage(seen, 0, 1), 0)
  assert.equal(lineOnStage(seen, 1, 2), 0)
  assert.equal(lineOnStage(null, 1, 2), 1, 'a graph at rest')
  assert.equal(lineOnStage(undefined, 1, 2), 1)
  assert.equal(lineOnStage(new Uint8Array(0), 0, 1), 0)
})
