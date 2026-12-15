// The gallery's pure parts: the line of the graph reads, the worker's line of
// layouts, what a card says and the order of the cards.
import test from 'node:test'
import assert from 'node:assert/strict'
import { cardsOf, countsOf, endsOf, islandsOf, lineOf, mayAsk, newLine, newQueue, whyOf } from '../src/gallery-data.js'

const tick = () => new Promise((yes) => setImmediate(yes))

// A read the test answers by hand: every call is a gate.
function gates() {
  const calls = []
  const open = new Map()
  const read = (key) => {
    calls.push(key)
    return new Promise((yes, no) => open.set(key, { yes, no }))
  }
  return { calls, open, read }
}

test('two graph reads at a time, in the order of the cards; a third waits for a place', async () => {
  const g = gates()
  const q = newQueue({ read: g.read })
  q.ask('first', 0)
  q.ask('second', 1)
  await tick()
  assert.deepEqual(g.calls, ['first', 'second'])
  q.ask('fourth', 3)
  q.ask('third', 2)
  assert.deepEqual(q.state().going.sort(), ['first', 'second'])
  assert.deepEqual(q.state().waiting, ['third', 'fourth'], 'the line is the list’s, not the order they came into view')
  g.open.get('first').yes({ nodes: [] })
  await tick()
  await tick()
  assert.deepEqual(g.calls, ['first', 'second', 'third'], 'a place freed is taken by the first of the line')
  q.ask('first', 0)
  await tick()
  assert.deepEqual(g.calls, ['first', 'second', 'third'], 'a card read once is kept while the page stands')
  g.open.get('second').yes({ nodes: [] })
  g.open.get('third').yes({ nodes: [] })
  await tick()
  assert.deepEqual(q.state().going, ['fourth'], 'and the last of the line takes the second place')
  g.open.get('fourth').yes({ nodes: [] })
  await tick()
  assert.deepEqual(q.state(), { going: [], waiting: [] })
})

test('an answer is kept: asked again it is the same answer, and no request more', async () => {
  const g = gates()
  const q = newQueue({ read: g.read })
  const a = q.ask('a', 0)
  await tick()
  g.open.get('a').yes({ nodes: [{}] })
  assert.deepEqual(await a, { ok: true, data: { nodes: [{}] } })
  assert.equal(q.ask('a', 0), a, 'the same promise')
  assert.equal(q.ask('a', 5), a)
  await tick()
  assert.deepEqual(g.calls, ['a'])
})

test('a failure frees the place, and the card is asked again only by a retry', async () => {
  const g = gates()
  const q = newQueue({ read: g.read })
  const one = q.ask('one', 0)
  const two = q.ask('two', 1)
  q.ask('three', 2)
  await tick()
  g.open.get('one').no(new Error('capsa did not answer'))
  assert.deepEqual(await one, { ok: false, error: new Error('capsa did not answer') })
  await tick()
  await tick()
  assert.deepEqual(g.calls, ['one', 'two', 'three'], 'the failure freed its place')
  assert.equal(q.ask('one', 0), one, 'a failed card asked again is not read again')
  const again = q.retry('one')
  assert.notEqual(again, one, 'a retry is a new read')
  g.open.get('three').yes({})
  await tick()
  await tick()
  assert.deepEqual(g.calls, ['one', 'two', 'three', 'one'])
  assert.equal(q.retry('two'), two, 'a read that did not fail is not taken again')
  g.open.get('one').yes({})
  await tick()
  assert.deepEqual(await again, { ok: true, data: {} })
})

test('a card out of view is not asked for while it waits, and a read that began is kept', async () => {
  const g = gates()
  const q = newQueue({ read: g.read })
  q.ask('a', 0)
  q.ask('b', 1)
  q.ask('c', 2)
  q.ask('d', 3)
  await tick()
  q.drop('c')
  q.drop('a') // began: nothing is dropped
  q.drop('never')
  g.open.get('a').yes({})
  g.open.get('b').yes({})
  await tick()
  await tick()
  assert.deepEqual(g.calls, ['a', 'b', 'd'], 'c was taken out of the line')
  assert.deepEqual(q.state().waiting, [])
})

test('a card whose grant goes while its read waits is not read, and given again it is a new read; a read that began is kept', async () => {
  const g = gates()
  const q = newQueue({ read: g.read })
  const a = q.ask('a', 0)
  q.ask('b', 1)
  const c = q.ask('c', 2)
  assert.deepEqual(q.state(), { going: ['a', 'b'], waiting: ['c'] }, 'two reads are going: the third waits')
  await tick()
  // The session loses two bases. c waits: its observation ends and takes the
  // read out of the line. a began: nothing is dropped, and its answer comes.
  q.drop('c')
  q.drop('a')
  assert.deepEqual(q.state(), { going: ['a', 'b'], waiting: [] })
  g.open.get('a').yes({ nodes: [{}] })
  assert.deepEqual(await a, { ok: true, data: { nodes: [{}] } }, 'a read that began is kept')
  g.open.get('b').yes({})
  await tick()
  await tick()
  assert.deepEqual(g.calls, ['a', 'b'], 'a place freed is not taken by a base the session is not given')
  assert.deepEqual(q.state(), { going: [], waiting: [] })
  // Given again and in view: watched again, and asked for again — a new read,
  // not the dropped one, which never answers.
  const again = q.ask('c', 2)
  assert.notEqual(again, c)
  await tick()
  assert.deepEqual(g.calls, ['a', 'b', 'c'])
  assert.deepEqual(q.state().going, ['c'])
  g.open.get('c').yes({ nodes: [] })
  assert.deepEqual(await again, { ok: true, data: { nodes: [] } })
})

test('the gallery gone ends every observation: nothing that waits is read, and what began is answered', async () => {
  const g = gates()
  const q = newQueue({ read: g.read })
  const a = q.ask('a', 0)
  q.ask('b', 1)
  q.ask('c', 2)
  q.ask('d', 3)
  assert.deepEqual(q.state(), { going: ['a', 'b'], waiting: ['c', 'd'] })
  await tick()
  for (const key of ['a', 'b', 'c', 'd']) q.drop(key)
  assert.deepEqual(q.state(), { going: ['a', 'b'], waiting: [] })
  g.open.get('a').yes({})
  g.open.get('b').yes({})
  await tick()
  await tick()
  assert.deepEqual(g.calls, ['a', 'b'], 'the places freed take nothing of the line')
  assert.deepEqual(q.state(), { going: [], waiting: [] })
  assert.deepEqual(await a, { ok: true, data: {} })
})

// A worker made by hand: every message a gate, the posts written down.
function workers() {
  const made = []
  const make = () => {
    const w = { posts: [], terminated: 0, onmessage: null, onerror: null }
    w.postMessage = (message) => w.posts.push(message)
    w.terminate = () => w.terminated++
    made.push(w)
    return w
  }
  const answer = (w, k, positions) => w.onmessage({ data: { positions, tick: 10, ticks: 10, rest: true } })
  return { made, make, answer }
}

test('one worker serves the gallery and lays the graphs out one at a time, at rest alone', async () => {
  const w = workers()
  const line = newLine({ make: w.make })
  const order = []
  const one = line.lay(1, 3, [0, 1, 1, 2]).then((p) => (order.push(['one', p]), p))
  const two = line.lay(0, 2, [0, 1]).then((p) => (order.push(['two', p]), p))
  assert.equal(w.made.length, 1, 'one worker')
  assert.equal(w.made[0].posts.length, 1, 'and one graph at a time')
  assert.deepEqual(w.made[0].posts[0].n, 3)
  assert.equal(w.made[0].posts[0].every, 0, 'the positions at rest alone')
  assert.ok(w.made[0].posts[0].pairs instanceof Int32Array)
  assert.deepEqual([...w.made[0].posts[0].pairs], [0, 1, 1, 2], 'the first of the line by the cards’ order: one comes first')
  w.answer(w.made[0], 0, new Float32Array([1, 2, 3, 4, 5, 6, 7, 8, 9]))
  await one
  assert.equal(w.made[0].posts.length, 2, 'the second is posted after the first answered')
  w.answer(w.made[0], 1, new Float32Array([1, 2, 3, 4, 5, 6]))
  assert.deepEqual(await two, new Float32Array([1, 2, 3, 4, 5, 6]))
  assert.deepEqual(line.state(), { busy: false, waiting: 0 })
})

test('a worker that fails fails the line, and the next lay makes a worker anew; stop ends the line', async () => {
  const w = workers()
  const line = newLine({ make: w.make })
  const said = []
  const one = line.lay(0, 2, [0, 1]).catch((e) => said.push(e.message))
  const two = line.lay(1, 2, [0, 1]).catch((e) => said.push(e.message))
  w.made[0].onerror({ error: new Error('the worker failed') })
  await Promise.all([one, two])
  assert.deepEqual(said, ['the worker failed', 'the worker failed'])
  const three = line.lay(0, 2, [0, 1])
  assert.equal(w.made.length, 2, 'a worker anew')
  w.answer(w.made[1], 0, new Float32Array(6))
  await three
  const four = line.lay(0, 1, []).catch((e) => said.push(e.message))
  line.stop()
  await four
  assert.equal(said.length, 3)
  assert.ok(w.made.every((x) => x.terminated === 1), 'every worker is let go')
  const made = workers()
  made.make = () => {
    throw new Error('no worker here')
  }
  const nowhere = newLine({ make: made.make })
  await assert.rejects(nowhere.lay(0, 1, []), /no worker here/)
})

test('the caption of the counts: whole, cut, and a base with no star', () => {
  // A graph made for the test: n stars by path, and `n` lines from a star to the next one.
  const nodes = (n) => Array.from({ length: n }, (_, i) => ({ path: `notes/${i}` }))
  const lines = (count, of) => Array.from({ length: count }, (_, i) => ({ from: `notes/${i % of}`, to: `notes/${(i % of) + 1}` }))
  assert.equal(countsOf({ nodes: nodes(240), links: lines(400, 239), islands: 12, total: 1200, truncated: true }), 'the 240 most linked of 1200 stars · 400 lines · 12 islands')
  assert.equal(countsOf({ nodes: nodes(37), links: lines(51, 36), islands: 3, total: 37, truncated: false }), '37 stars · 51 lines · 3 islands')
  assert.equal(countsOf({ nodes: nodes(1), links: [], islands: 1, total: 1 }), '1 star · 0 lines · 1 island')
  // The lines are the still’s: a self-link and a link out of the map are none of them.
  const stray = [{ from: 'notes/0', to: 'notes/0' }, { from: 'notes/0', to: 'notes/1' }, { from: 'notes/1', to: 'gone' }]
  assert.equal(countsOf({ nodes: nodes(2), links: stray, islands: 1, total: 2 }), '2 stars · 1 line · 1 island')
  assert.equal(countsOf({ nodes: [{ path: 'notes/0' }], links: [{ from: 'notes/0', to: 'notes/0' }], islands: 1, total: 1 }), '1 star · 0 lines · 1 island')
  assert.equal(countsOf({ nodes: [], links: [], islands: 0, total: 0, tasks: 4 }), 'No stars yet — its 4 tasks are on the Board')
  assert.equal(countsOf({ nodes: [], links: [], islands: 0, total: 0, tasks: 1 }), 'No stars yet — its 1 task is on the Board')
  assert.equal(countsOf({ nodes: [], links: [], islands: 0, total: 0 }), 'No stars yet')
  assert.equal(lineOf(null), '')
  assert.equal(lineOf({ status: 'reading' }), 'Reading the graph…')
  assert.equal(lineOf({ status: 'layout' }), 'Laying out the stars…')
  assert.equal(lineOf({ status: 'failed' }), 'Not read')
  assert.equal(lineOf({ status: 'ready', data: { nodes: nodes(2), links: [], islands: 2 } }), '2 stars · 0 lines · 2 islands')
})

test('a card whose read failed says what capsa answered; a read that stands says nothing', () => {
  assert.equal(whyOf({ status: 'failed', error: { status: 404, detail: 'no bundle of this name' } }), 'capsa answered 404 — no bundle of this name')
  assert.equal(whyOf({ status: 'failed', error: { status: 0, detail: 'The server may be down, or the tunnel closed.' } }), 'capsa answered nothing — The server may be down, or the tunnel closed.')
  assert.equal(whyOf({ status: 'reading' }), '')
  assert.equal(whyOf({ status: 'ready', data: { nodes: [] } }), '')
  assert.equal(whyOf({ status: 'failed' }), '', 'a failure with no error names nothing')
  assert.equal(whyOf(null), '')
})

test('the cards are the list’s, each named by its title or its slug, and a base not given is not asked for', () => {
  const me = { login: 'mia', role: 'user', bases: [{ slug: 'notes', level: 'read' }] }
  const bundles = [{ slug: 'zeta', title: '' }, { slug: 'notes', title: 'The notes' }, { slug: 'alpha', title: 'A' }]
  assert.deepEqual(cardsOf(bundles, me), [
    { slug: 'zeta', title: 'zeta', given: false },
    { slug: 'notes', title: 'The notes', given: true },
    { slug: 'alpha', title: 'A', given: false },
  ])
  assert.ok(cardsOf(bundles, { login: 'ada', role: 'admin' }).every((c) => c.given))
  assert.deepEqual(cardsOf([], me), [])
  assert.deepEqual(cardsOf(null, me), [])
})

test('the grant is read before every read — a card that comes into view and a retry — and a base the session is not given is not asked for', () => {
  const me = { login: 'mia', role: 'user', bases: [{ slug: 'notes', level: 'read' }] }
  const cards = cardsOf([{ slug: 'zeta', title: '' }, { slug: 'notes', title: 'The notes' }], me)
  assert.equal(mayAsk(cards, 'notes', 1), true)
  assert.equal(mayAsk(cards, 'zeta', 0), false, 'not given')
  assert.equal(mayAsk(cards, 'notes', 0), false, 'the list moved under the index: the card there is another base')
  assert.equal(mayAsk(cards, 'notes', 2), false, 'no card at the index')
  assert.equal(mayAsk(cards, 'notes', -1), false)
  assert.equal(mayAsk([], 'notes', 0), false)
})

test('the lines of a still are those between two stars drawn, and an island is a star with none', () => {
  const nodes = [{ path: 'a' }, { path: 'b' }, { path: 'c' }]
  const links = [{ from: 'a', to: 'b' }, { from: 'b', to: 'b' }, { from: 'c', to: 'gone' }, { from: 'c', to: 'a' }]
  assert.deepEqual(endsOf(nodes, links), [[0, 1], [2, 0]])
  assert.deepEqual(endsOf(nodes, null), [])
  assert.deepEqual([...islandsOf(3, endsOf(nodes, links))], [0, 0, 0])
  assert.deepEqual([...islandsOf(3, [[0, 1]])], [0, 0, 1])
  assert.deepEqual([...islandsOf(0, [])], [])
})
