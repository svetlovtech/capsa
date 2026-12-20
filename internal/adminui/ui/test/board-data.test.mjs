import assert from 'node:assert/strict'
import test from 'node:test'
import { actionsOf, arrowOf, cutMiddle, dropAction, figuresOf, holderOnce, inRail, initialOf, keyOf, leaseWords, merge, neighbourOf, placeOf, reads, requestOf, shownLane, span, stamp } from '../src/board-data.js'

// A bundle's answer as the API gives it: a card in every lane and in every state of a lease.
const card = (path, extra = {}) => ({ path, title: path.toUpperCase(), status: 'open', rank: 1, lane: 'ready', ...extra })
const board = {
  total: 7,
  next: 'tasks/a',
  lanes: [
    { lane: 'ready', count: 2, cards: [card('tasks/a'), card('tasks/b')], more: false },
    { lane: 'waiting', count: 1, cards: [card('tasks/w', { lane: 'waiting', ready: false })], more: false },
    { lane: 'in_progress', count: 1, cards: [card('tasks/h', { status: 'in_progress', lane: 'in_progress', health: 'live' })], more: false },
    { lane: 'attention', count: 2, cards: [card('tasks/f', { status: 'failed', lane: 'attention', reason: 'failed' }), card('tasks/z', { status: 'in_progress', lane: 'attention', reason: 'lease_ran_out', health: 'ran_out' })], more: false },
    { lane: 'closed', count: 1, cards: [card('tasks/d', { status: 'done', lane: 'closed', closed_at: '2026-12-09T10:00:00Z' })], more: false, closed: { done: 1, cancelled: 0, today: 1 } },
  ],
}

test('one Board of every bundle: the counts are summed, a card carries its bundle and Next is marked per bundle', () => {
  const other = { ...board, next: 'tasks/a', lanes: board.lanes.map((l) => ({ ...l, count: l.count + 1, more: l.lane === 'ready' })) }
  const one = merge([{ slug: 'guide', board }, { slug: 'paper', board: other }])
  const lane = (name) => one.lanes.find((l) => l.lane === name)
  assert.equal(one.total, 14)
  assert.equal(lane('ready').count, 5)
  assert.equal(lane('ready').more, true)
  assert.equal(lane('closed').closed.done, 2)
  assert.equal(lane('closed').closed.today, 2)
  assert.equal(lane('ready').cards.length, 4)
  assert.equal(lane('ready').cards.filter((c) => c.next).length, 2)
  assert.deepEqual(lane('ready').cards.map((c) => c.bundle), ['guide', 'guide', 'paper', 'paper'])
})

test('a card is found by its bundle and its path, wherever it stands', () => {
  const one = merge([{ slug: 'guide', board }])
  const at = placeOf(one, keyOf({ bundle: 'guide', path: 'tasks/z' }))
  assert.equal(at.lane.lane, 'attention')
  assert.equal(at.place, 1)
  assert.equal(at.card.reason, 'lease_ran_out')
  assert.equal(placeOf(one, keyOf({ bundle: 'other', path: 'tasks/z' })), null)
})

test('the head counts by lane: in progress, ready, need a look and closed today', () => {
  assert.deepEqual(figuresOf(board), [
    { lane: 'in_progress', count: 1 },
    { lane: 'ready', count: 2 },
    { lane: 'attention', count: 2 },
    { lane: 'closed', count: 1 },
  ])
  assert.deepEqual(figuresOf(null).map((f) => f.count), [0, 0, 0, 0])
})

test('the narrow screen shows the lane chosen, or the first column with a card', () => {
  assert.equal(shownLane(board, 'closed'), 'closed')
  assert.equal(shownLane(board, 'waiting'), 'ready')
  assert.equal(shownLane({ lanes: [] }, null), 'ready')
})

test('a lease in the words a person reads it, by the health the server names', () => {
  const now = Date.parse('2026-12-09T12:00:00Z')
  const lease = { holder: 'mapper', session: 'abcdef123456', claimed_at: '2026-12-09T11:48:00Z', expires_at: '2026-12-09T12:23:00Z' }
  assert.deepEqual(leaseWords({ lease, health: 'live' }, now).times.map((t) => t.text), ['held 12 min', '23 min left'])
  const running = leaseWords({ lease, health: 'running_out' }, now).times[1]
  assert.equal(running.text, '23 min left, running out')
  assert.equal(running.tone, 'warning')
  const announced = leaseWords({ lease: { ...lease, warned: true }, health: 'live' }, now).times[1]
  assert.equal(announced.text, '23 min left, running out — announced')
  assert.equal(announced.tone, 'warning')
  const ran = leaseWords({ lease: { ...lease, expires_at: '2026-12-09T11:56:00Z' }, health: 'ran_out' }, now).times[1]
  assert.equal(ran.text, 'lease ran out 4 min ago')
  assert.equal(ran.tone, 'danger')
  assert.equal(ran.stamp, 'ran out 11:56:00 UTC')
  assert.equal(leaseWords({ lease, health: '' }, Date.parse('2026-12-09T13:00:00Z')).health, 'ran_out')
  assert.equal(leaseWords({ path: 'tasks/a' }, now), null)
  assert.equal(span(20000), '20 s')
  assert.equal(span(2 * 86400000), '2 d')
  assert.equal(stamp('2026-12-01T10:00:00Z', now), '2026-12-01 10:00:00 UTC')
})

test('the menu names what the state of the card allows', () => {
  assert.deepEqual(actionsOf(card('tasks/a')), ['claim', 'edit', 'cancel'])
  assert.deepEqual(actionsOf(card('tasks/w', { lane: 'waiting' })), ['edit', 'cancel'])
  assert.deepEqual(actionsOf(card('tasks/h', { status: 'in_progress' })), ['complete', 'fail', 'release', 'handoff', 'cancel', 'edit'])
  assert.deepEqual(actionsOf(card('tasks/z', { status: 'in_progress', health: 'ran_out' })), ['claim', 'cancel'])
  assert.deepEqual(actionsOf(card('tasks/f', { status: 'failed' })), ['reopen'])
  assert.deepEqual(actionsOf(card('tasks/d', { status: 'cancelled' })), ['reopen'])
})

test('each action sends the transition an agent would make', () => {
  const c = card('tasks/h', { status: 'in_progress' })
  assert.deepEqual(requestOf('complete', c), ['move', { path: 'tasks/h', to: 'done' }])
  assert.deepEqual(requestOf('fail', c, 'the model refused'), ['move', { path: 'tasks/h', to: 'failed', reason: 'the model refused' }])
  assert.deepEqual(requestOf('handoff', c, 'where I stopped'), ['release', { path: 'tasks/h', handoff: 'where I stopped' }])
  assert.deepEqual(requestOf('claim', card('tasks/z', { status: 'in_progress', health: 'ran_out' })), ['claim', { path: 'tasks/z' }])
})

test('a drop and an arrow go only where a transition exists', () => {
  const ready = card('tasks/a')
  const held = card('tasks/h', { status: 'in_progress', lane: 'in_progress' })
  assert.equal(dropAction(ready, 'in_progress'), 'claim')
  assert.equal(dropAction(ready, 'attention'), null)
  assert.equal(dropAction(ready, 'waiting'), null)
  assert.equal(dropAction(held, 'ready'), 'release')
  assert.equal(dropAction(held, 'attention'), 'fail')
  assert.equal(dropAction(held, 'closed'), 'complete')
  assert.equal(dropAction(card('tasks/f', { status: 'failed', lane: 'attention' }), 'closed'), null)
  assert.equal(arrowOf(ready, 'ArrowRight'), 'claim')
  assert.equal(arrowOf(ready, 'ArrowLeft'), null)
  assert.equal(arrowOf(held, 'ArrowRight'), 'complete')
  assert.equal(arrowOf(held, 'ArrowLeft'), 'release')
  assert.equal(arrowOf(card('tasks/z', { status: 'in_progress', lane: 'attention', health: 'ran_out' }), 'ArrowRight'), 'claim')
  assert.equal(arrowOf(card('tasks/d', { status: 'done', lane: 'closed' }), 'ArrowLeft'), 'reopen')
  assert.equal(arrowOf(card('tasks/w', { lane: 'waiting' }), 'ArrowRight'), null)
})

test('the path is cut in the middle, the roundel takes the first letter, the rail keeps its span', () => {
  assert.equal(cutMiddle('tasks/a.md'), 'tasks/a.md')
  assert.equal(cutMiddle('tasks/a-very-long-name-of-a-task.md', 20), 'tasks/a-ver…-task.md')
  assert.equal(initialOf('admin:user:owner'), 'O')
  assert.equal(initialOf(undefined), '?')
  const now = Date.parse('2026-12-09T12:00:00Z')
  assert.equal(inRail({ closed_at: '2026-12-09T10:00:00Z' }, 'today', now), true)
  assert.equal(inRail({ closed_at: '2026-12-01T10:00:00Z' }, 'today', now), false)
  assert.equal(inRail({ closed_at: '2026-12-01T10:00:00Z' }, 'week', now), false)
  assert.equal(inRail({ closed_at: '2026-12-05T10:00:00Z' }, 'week', now), true)
  assert.equal(inRail({ closed_at: '2020-01-01T10:00:00Z' }, 'all', now), true)
})

test('a reorder names a neighbour of the card’s own bundle: a card of another bundle stands for no place', () => {
  const a = (path, rank) => card(path, { bundle: 'guide', rank })
  const b = (path, rank) => card(path, { bundle: 'paper', rank })
  const lane = { lane: 'ready', cards: [a('tasks/a1', 1), a('tasks/a2', 2), b('tasks/b1', 1), b('tasks/b2', 3)] }
  const of = (place, way) => neighbourOf(lane, place, lane.cards[place], way)
  // up: the card above, when it is of the same bundle.
  assert.equal(of(1, 'up'), lane.cards[0])
  assert.equal(of(3, 'up'), lane.cards[2])
  assert.equal(of(0, 'up'), undefined)
  assert.equal(of(2, 'up'), undefined)
  // down: before the one after the next of its bundle; the end of its bundle's cards.
  assert.equal(of(0, 'down'), null)
  assert.equal(of(2, 'down'), null)
  assert.equal(of(1, 'down'), undefined)
  assert.equal(of(3, 'down'), undefined)
  // home: before the first of its bundle.
  assert.equal(of(1, 'home'), lane.cards[0])
  assert.equal(of(3, 'home'), lane.cards[2])
  assert.equal(of(0, 'home'), undefined)
  assert.equal(of(2, 'home'), undefined)
  // end: past the last of its bundle, when one is after it.
  assert.equal(of(0, 'end'), null)
  assert.equal(of(2, 'end'), null)
  assert.equal(of(1, 'end'), undefined)
  assert.equal(of(3, 'end'), undefined)
})

test('a refusal names its holder once: nothing after a word that already names them', () => {
  assert.equal(holderOnce('tasks/a.md is held by another token (packer).', 'packer'), '')
  assert.equal(holderOnce('capsa: the version is not the one expected', 'packer'), 'packer')
  assert.equal(holderOnce('capsa: the version is not the one expected', undefined), '')
})

// A read that ends late: its promise is held until the test lets it.
const held = () => {
  let end
  const promise = new Promise((resolve) => {
    end = resolve
  })
  return { promise, end: (value) => end(value) }
}

test('a read that ends after a newer one of its bundle shows nothing and is answered by it', async () => {
  const start = reads()
  const poll = held()
  const reread = held()
  const older = start('guide', poll.promise)
  const newer = start('guide', reread.promise)
  reread.end('after the write')
  poll.end('before the write')
  assert.deepEqual(await newer, { value: 'after the write', error: null, shown: true })
  assert.deepEqual(await older, { value: 'after the write', error: null, shown: false })
})

test('each bundle is ordered by itself, and a failed read is an answer that is shown', async () => {
  const start = reads()
  const slow = held()
  const guide = start('guide', slow.promise)
  const paper = await start('paper', Promise.resolve('the paper board'))
  assert.deepEqual(paper, { value: 'the paper board', error: null, shown: true })
  slow.end('the guide board')
  assert.deepEqual(await guide, { value: 'the guide board', error: null, shown: true })
  const failed = await start('paper', Promise.reject(new Error('down')))
  assert.equal(failed.error.message, 'down')
  assert.deepEqual([failed.value, failed.shown], [null, true])
})
