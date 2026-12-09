// The walk through the list a concept was opened from — pure functions, run
// by `npm test` (node --test, no dependency). Every concept below is fictional.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { arrive, current, drawn, leave, opened, place, returning, searchOrder, step, subscribe, takeFocus } from '../src/walker.js'

// reset is a new page: nothing is kept.
function reset() {
  opened({ kind: 'none', slug: '' })
  arrive({ bundle: 'guide', path: 'reset' })
}

const rows = ['b', 'a', 'c'].map((path) => ({ bundle: 'guide', path }))
const of = (path) => ({ bundle: 'guide', path })

test('a concept opened from a list stands in it, with its two ways', () => {
  reset()
  drawn({ kind: 'catalogue', slug: 'guide', items: rows })
  opened({ kind: 'catalogue', slug: 'guide', back: null })
  assert.deepEqual(arrive(of('a')), { kind: 'catalogue', index: 1, count: 3, previous: rows[0], next: rows[2] })
  assert.equal(place(of('a')).index, 1)
})

test('a concept opened another way has no list', () => {
  reset()
  drawn({ kind: 'catalogue', slug: 'guide', items: rows })
  assert.equal(arrive(of('a')), null)
  assert.equal(place(of('a')), null)
  assert.equal(leave(), null)
})

test('a move is a step through the list, and the focus follows the button pressed', () => {
  reset()
  drawn({ kind: 'catalogue', slug: 'guide', items: rows })
  opened({ kind: 'catalogue', slug: 'guide', back: null })
  arrive(of('a'))
  const next = step(1)
  assert.deepEqual(next, rows[2])
  assert.deepEqual(arrive(next), { kind: 'catalogue', index: 2, count: 3, previous: rows[1], next: null })
  assert.equal(takeFocus(), 'next')
  assert.equal(takeFocus(), null)
  assert.equal(step(1), null, 'the end of the list')
  assert.deepEqual(step(-1), rows[1])
  arrive(rows[1])
  assert.equal(takeFocus(), 'previous')
})

test('the order a list draws again is followed; a concept left out has no line until it is back', (t) => {
  reset()
  drawn({ kind: 'catalogue', slug: 'guide', items: rows })
  opened({ kind: 'catalogue', slug: 'guide', back: null })
  arrive(of('a'))
  const seen = []
  const stop = subscribe(() => seen.push(current()))
  t.after(stop)
  drawn({ kind: 'catalogue', slug: 'guide', items: [rows[2], rows[1], rows[0]] })
  assert.deepEqual(seen.length, 1, 'the list of the open concept tells the change')
  assert.equal(place(of('a')).index, 1)
  drawn({ kind: 'catalogue', slug: 'guide', items: [rows[0], rows[2]] })
  assert.equal(place(of('a')), null, 'left out by a filter')
  assert.equal(step(1), null)
  drawn({ kind: 'catalogue', slug: 'guide', items: [rows[0], rows[1], rows[2]] })
  assert.equal(place(of('a')).index, 1)
  drawn({ kind: 'search', slug: '', items: [rows[0]] })
  assert.equal(seen.length, 3, 'another list draws and nothing moves')
})

test('the Search keeps a concept once, in the rank order of its legs', () => {
  reset()
  const hit = (path, ord) => ({ bundle: 'guide', path, ord })
  const answers = {
    vector: { status: 'done', result: { hits: [hit('a', 0), hit('b', 0), hit('a', 1)] } },
    word: { status: 'done', result: { hits: [hit('b', 0), hit('c', 0)] } },
  }
  assert.deepEqual(searchOrder(answers, ['vector', 'word']), [of('a'), of('b'), of('c')])
  assert.deepEqual(searchOrder(answers, ['word', 'vector']), [of('b'), of('c'), of('a')])
  assert.deepEqual(searchOrder({}, ['word']), [])
})

test('Escape returns to the list: its screen, or its row on this one', () => {
  reset()
  drawn({ kind: 'search', slug: '', items: rows })
  opened({ kind: 'search', slug: '', back: '/search' })
  arrive(of('a'))
  assert.deepEqual(leave(), { route: '/search' })
  assert.equal(returning('/search'), true)
  assert.equal(returning('/search'), false, 'once')
  drawn({ kind: 'catalogue', slug: 'guide', items: rows })
  opened({ kind: 'catalogue', slug: 'guide', back: null })
  arrive(of('b'))
  assert.deepEqual(leave(), { row: true })
})

test('a list of another bundle is not the list', () => {
  reset()
  drawn({ kind: 'map', slug: 'paper', items: rows })
  opened({ kind: 'map', slug: 'guide', back: '/map/guide' })
  assert.equal(arrive(of('a')), null)
})

test('Back to a concept of the list keeps the list; a concept reached another way leaves it', async () => {
  // The module listens for the browser's steps once, at its load: a second copy is loaded with a window of its own.
  let back = null
  globalThis.window = { addEventListener: (type, fn) => void (back = fn) }
  const w = await import('../src/walker.js?steps')
  delete globalThis.window
  w.drawn({ kind: 'catalogue', slug: 'guide', items: rows })
  w.opened({ kind: 'catalogue', slug: 'guide', back: null })
  w.arrive(of('a'))
  assert.equal(w.place(of('a')).index, 1)
  assert.equal(w.arrive(of('outside')), null, 'a link of a body')
  assert.equal(w.returning('/search'), false)
  back()
  assert.equal(w.arrive(of('a')).index, 1, 'Back to the concept of the list')
  assert.equal(w.returning('/search'), true, 'the step is the way back to a screen')
  back()
  assert.equal(w.arrive(of('outside')), null, 'Back to a concept of no list')
})
