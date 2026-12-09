// The Replay's model from the rows the routes answer — pure functions, run
// by `npm test` (node --test, no dependency). Every row below is fictional.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { CONSOLE, GONE, HIT, NO_ACTOR, applyEvent, buildReplay, frameAt, hitAlpha, hitLife, hitStagger, newFrame, onBand, resetFrame } from '../src/replay-data.js'

// The notes a frame has on its band, oldest first.
const bandOf = (m, f) => m.band.filter((id) => onBand(f, id))

// The hours are the sixth of December; NOW is two days later.
const NOW = Date.parse('2026-12-08T12:00:00Z')
const at = (hour) => new Date(Date.UTC(2026, 11, 6, hour)).toISOString()
const star = (path, type, chunks) => ({ path, type, title: '', status: 'stable', trust_tier: '', chunks, links_in: 0, links_out: 0, version: 2, updated_at: at(1) })
const change = (kind, path, hour, actor, extra = {}) => ({ cursor: hour, at: at(hour), kind, actor, bundle: 'guide', path, version: 3, ...extra })
const search = (id, hour, extra = {}) => ({ id, created_at: at(hour), tool: 'memory_search', query: 'not kept', mode: 'fts', latency_ms: 4, results: 2, ...extra })
const note = (id, arrived, consolidated, cited_by = []) => ({ id, content: 'not kept', actor: 'agent', happened_at: arrived, ...(consolidated ? { consolidated_at: consolidated, outcome: 'applied' } : {}), cited_by })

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
  // Note 33 arrived the evening before and is marked on the fourth hour.
  episodes: { total: 3, episodes: [note(31, at(2), at(5), ['run']), note(32, at(3)), note(33, '2026-12-05T23:00:00Z', at(4), ['print'])] },
  tokens: [{ id: 't-agent', name: 'agent one' }, { id: 't-second', name: 'second agent' }],
}

test('the events stand in the order of their time, a kind each', () => {
  const m = buildReplay({ ...rows, now: NOW })
  assert.deepEqual(
    m.events.map((e) => e.feed || e.kind),
    ['note', 'bundle.import', 'concept.put', 'concept.put', 'note', 'concept.edit', 'note', 'search', 'concept.delete', 'consolidate', 'consolidate', 'search', 'task.claim', 'search'],
  )
  assert.deepEqual(m.cut, { changes: false, queries: true, notes: false })
  // A link to a path outside the graph is not a line; two links between two stars are two lines.
  assert.deepEqual(m.ends, [
    [0, 1],
    [1, 0],
  ])
})

test('a star is born at its first write, and a concept gone from the graph is a star until its delete', () => {
  const m = buildReplay({ ...rows, now: NOW })
  assert.deepEqual([...m.born], [2, 5, -1, 3])
  assert.deepEqual([...m.lastWrite], [2, 5, -1, 8])
  assert.equal(m.nodes[3].type, GONE)
  assert.equal(m.nodes[3].ghost, true)
  // A task's row is the list's alone: its concept has no birth.
  assert.equal(m.events[12].kind, 'row')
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
  assert.equal(JSON.stringify(m).includes('not kept'), false)
})

test('a window opens on its own day: a note that arrived before it waits from the first frame', () => {
  const day = buildReplay({ ...rows, days: 1, now: Date.parse('2026-12-07T00:00:00Z') })
  assert.deepEqual(day.waiting, [33])
  assert.deepEqual(
    day.events.map((e) => e.kind),
    ['row', 'write', 'write', 'note', 'write', 'note', 'search', 'delete', 'consolidate', 'consolidate', 'search', 'row', 'search'],
  )
  assert.deepEqual([...day.born], [1, 4, -1, 2])
  assert.deepEqual(day.events[8].to, [1])
  const none = buildReplay({ ...rows, days: 1, now: NOW })
  assert.deepEqual(none.events, [])
  // Note 32 arrived before the window and is not marked: it waits from the first frame.
  assert.deepEqual(none.waiting, [32])
  // No write falls in the window: no star is born, and none is a ghost.
  assert.deepEqual([...none.born], [-1, -1, -1])
  // Two that waited stand the oldest first, though the log answers its newest first.
  const two = buildReplay({ ...rows, days: 1, now: NOW, episodes: { total: 2, episodes: [note(35, '2026-12-07T10:00:00Z'), note(34, '2026-12-07T02:00:00Z')] } })
  assert.deepEqual(two.waiting, [34, 35])
  assert.deepEqual(two.band, [34, 35])
  assert.deepEqual(bandOf(two, frameAt(two, -1)), [34, 35])
})

test('a frame is the memory after an event: what is drawn, what is a hollow ring, what the band holds', () => {
  const m = buildReplay({ ...rows, now: NOW })
  assert.deepEqual(m.band, [33, 31, 32])
  // Before the first event: the stars the feed has no row for, and no note.
  const start = frameAt(m, -1)
  assert.deepEqual([...start.visible], [0, 0, 1, 0])
  assert.deepEqual(bandOf(m, start), [])
  // The first event is a note's arrival: it is on the band from then.
  assert.deepEqual(bandOf(m, frameAt(m, 0)), [33])
  assert.deepEqual(start.counts, { writes: 0, notes: 0, searches: 0, empty: 0 })
  // After the delete (the ninth event): a hollow ring stays, and no note is consolidated yet.
  const cut = frameAt(m, 8)
  assert.deepEqual([...cut.visible], [1, 1, 1, 1])
  assert.deepEqual([...cut.hollow], [0, 0, 0, 1])
  assert.deepEqual(bandOf(m, cut), [33, 31, 32])
  assert.deepEqual(cut.counts, { writes: 3, notes: 3, searches: 1, empty: 0 })
  // At the end: two notes are consolidated and one waits; a star's version is its last write's.
  const end = frameAt(m, m.events.length - 1)
  assert.deepEqual(bandOf(m, end), [32])
  assert.deepEqual(end.counts, { writes: 3, notes: 3, searches: 3, empty: 1 })
  assert.deepEqual([...end.version], [3, 3, 2, 3])
  assert.deepEqual([...end.written], [2, 5, -1, 8])
  // A write after a delete lights the star again.
  const again = buildReplay({
    ...rows,
    changes: { cut: false, rows: [change('concept.put', 'run', 1, 'agent'), change('concept.delete', 'run', 2, 'agent'), change('concept.put', 'run', 3, 'agent')] },
    queries: { rows: [], cut: false },
    episodes: { episodes: [], total: 0 },
  })
  assert.deepEqual([...frameAt(again, 1).hollow], [1, 0, 0])
  assert.deepEqual([...frameAt(again, 2).hollow], [0, 0, 0])
})

test('a consolidation reaches the concepts that cite the note, or those its mark names when none does', () => {
  const episodes = { total: 2, episodes: [{ ...note(41, at(2), at(5)), paths: ['run', 'print', 'nowhere'] }, note(42, at(3), at(6), ['print'])] }
  const m = buildReplay({ ...rows, episodes, now: NOW })
  assert.deepEqual(
    m.events.filter((e) => e.kind === 'consolidate').map((e) => e.to.map((i) => m.nodes[i].path)),
    [['run', 'print'], ['print']],
  )
})

test('the actors are named once, each with its events counted, and a write without an actor is nobody’s', () => {
  // The same token through two doors is one actor; a name that is no token's is kept as written.
  const m = buildReplay({
    ...rows,
    changes: { rows: [change('concept.put', 'run', 1, ''), change('concept.edit', 'guide/run', 2, 'api:agent one'), change('concept.put', 'print', 3, 'admin:agent one'), change('bundle.import', '', 4, 'cli:user')], cut: false },
    queries: { rows: [], cut: false },
    episodes: { episodes: [], total: 0 },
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

test('the cuts of the three listings are said, and the graph says what it left out', () => {
  const m = buildReplay({ ...rows, changes: { rows: [], cut: true }, episodes: { episodes: [], total: 1 }, graph: { ...graph, truncated: true, left_out: 40 } })
  assert.deepEqual(m.cut, { changes: true, queries: true, notes: true })
  assert.equal(m.truncated, true)
  assert.equal(m.leftOut, 40)
})

test('a frame is stepped forward one event at a time, and reset to any event, making nothing', () => {
  const m = buildReplay({ ...rows, now: NOW })
  const f = newFrame(m)
  const kept = { visible: f.visible, hollow: f.hollow, version: f.version, written: f.written, onBand: f.onBand, counts: f.counts }
  resetFrame(m, f, -1)
  m.events.forEach((e) => applyEvent(m, f, e))
  const end = frameAt(m, m.events.length - 1)
  assert.deepEqual([...f.visible], [...end.visible])
  assert.deepEqual([...f.hollow], [...end.hollow])
  assert.deepEqual([...f.version], [...end.version])
  assert.deepEqual([...f.written], [...end.written])
  assert.deepEqual(bandOf(m, f), bandOf(m, end))
  assert.deepEqual(f.counts, end.counts)
  // The same arrays: the clock makes nothing while it steps.
  for (const [name, array] of Object.entries(kept)) assert.equal(f[name === 'counts' ? 'counts' : name], array)
  // A step back is a reset to the frame after that event.
  resetFrame(m, f, 8)
  const cut = frameAt(m, 8)
  assert.equal(f.k, 8)
  assert.deepEqual([...f.hollow], [...cut.hollow])
  assert.deepEqual(f.counts, cut.counts)
  assert.equal(onBand(f, 33), true)
})

test('before the logs are read the model is empty, and its frame is made without an error', () => {
  const f = frameAt({ nodes: [], events: [], band: [], born: [], waiting: [] }, -1)
  assert.equal(f.k, -1)
  assert.deepEqual(f.counts, { writes: 0, notes: 0, searches: 0, empty: 0 })
  assert.equal(f.visible.length, 0)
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
