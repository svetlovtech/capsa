// The Replay's model from the rows the routes answer — pure functions, run
// by `npm test` (node --test, no dependency). Every row below is fictional.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { CONSOLE, GONE, HIT, NO_ACTOR, applyEvent, buildReplay, endedOf, frameAt, hitAlpha, hitLife, hitStagger, holdsOf, landEvent, newFrame, resetFrame } from '../src/replay-data.js'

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
  assert.deepEqual(m.cut, { changes: false, queries: true })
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
  assert.equal(JSON.stringify(m).includes('not kept'), false)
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
  assert.deepEqual(start.counts, { writes: 0, searches: 0, empty: 0 })
  // After the delete (the fifth event): a hollow ring stays.
  const cut = frameAt(m, 5)
  assert.deepEqual([...cut.visible], [1, 1, 1, 1])
  assert.deepEqual([...cut.hollow], [0, 0, 0, 1])
  assert.deepEqual(cut.counts, { writes: 3, searches: 1, empty: 0 })
  // At the end: three searches, one of them empty; a star's version is its last write's.
  const end = frameAt(m, m.events.length - 1)
  assert.deepEqual(end.counts, { writes: 3, searches: 3, empty: 1 })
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
  assert.deepEqual(m.cut, { changes: true, queries: true })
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
  assert.deepEqual(f.counts, { writes: 0, searches: 0, empty: 0 })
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
