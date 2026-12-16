// The Replay's field, pure: the glow of a star by its frame, the frame the
// screen opens on, the turn's angle, a comet's tail, the pulse at the centre
// and the hit test on the places the still projected. Run by `npm test`.
import test from 'node:test'
import assert from 'node:assert/strict'
import { BIRTH, CHANGE_MS, COOL, COMETS, DELETE, FLARE, FLIGHT_MS, GLOW_HOLD, GLOW_MS, HALO_ALPHA, HOP_FADE, NEVER, OPEN, PULSE_FROM, PULSE_TO, REFINED, REFINED_INK, RING_ALPHA, TAIL, THREAD_ALPHA, THREADS, TURN_MS, WARM, WRITE, beamOf, beamStar, captionOf, flareOf, glowOf, haloAlpha, hitAt, newEvents, pulseInk, pulseOf, ringOf, tailOf, threadAlpha, turnOf, warmthOf } from '../src/replay-field.js'
import { VIEW_ELEVATION } from '../src/graph3d/view.js'
import { REST } from '../src/graph3d/still.js'
import { applyEvent, newFrame, resetFrame } from '../src/replay-data.js'

const near = (a, b, what = '') => assert.ok(Math.abs(a - b) <= 1e-9 * Math.max(1, Math.abs(a), Math.abs(b)), `${what}${a} is not ${b}`)

// A bundle of four stars: two written in the window, one deleted after its
// write, one the log has no row for; a search among the writes.
const star = (path) => ({ path, type: 'Note', title: '', status: 'stable', chunks: 1, version: 1 })
function model() {
  const nodes = [star('a'), star('b'), star('c'), star('d')]
  const events = [
    { kind: 'write', star: 0, version: 2 },
    { kind: 'write', star: 1, version: 2 },
    { kind: 'write', star: 2, version: 3 },
    { kind: 'delete', star: 2 },
    { kind: 'row', path: '', feed: 'bundle.import' },
    { kind: 'search', results: 3, hits: [0, 3] },
    { kind: 'write', star: 1, version: 3 },
    { kind: 'row', path: '', feed: 'task.claim' },
    { kind: 'row', path: '', feed: 'task.renew' },
  ]
  return { nodes, events, born: new Int32Array([0, 1, 2, -1]) }
}
const frameAfter = (m, k) => resetFrame(m, newFrame(m), k)

test('the glow of a star is its frame\'s: none before its first write, three at its last write, cooling by eighths over the eight events after, one beyond', () => {
  assert.equal(glowOf(-1, 0), 1)
  assert.equal(glowOf(-1, 50), 1)
  assert.equal(glowOf(3, 3), WARM, 'at its last write')
  for (let since = 0; since <= COOL; since++) near(glowOf(10, 10 + since), WARM - (WARM - 1) * (since / COOL), `after ${since} events: `)
  near(glowOf(10, 10 + 1), 2.75, 'an eighth of the way cool after one event')
  assert.equal(glowOf(10, 10 + COOL + 1), 1)
  assert.equal(glowOf(10, 10 + 500), 1)
  // Over a bundle: the stars glow as the frame says, whatever way the clock came there.
  const m = model()
  const out = new Float32Array(4)
  const at = (k) => [...warmthOf(frameAfter(m, k), out)]
  assert.deepEqual(at(OPEN), [1, 1, 1, 1], 'nothing written yet')
  assert.deepEqual(at(0), [WARM, 1, 1, 1], 'a written; b, c not yet born; d before the log')
  assert.deepEqual(at(1), [WARM - 0.25, WARM, 1, 1])
  assert.deepEqual(at(3), [WARM - 0.75, WARM - 0.5, 1, 1], 'c is deleted: its hollow ring does not glow')
  assert.deepEqual(at(6), [WARM - 1.5, WARM, 1, 1], 'b written again: warm again')
  assert.deepEqual(at(7), [WARM - 1.75, WARM - 0.25, 1, 1], 'seven events after the first write, one after the second')
  assert.deepEqual(at(8), [WARM - 2, WARM - 0.5, 1, 1], 'eight events after: cool')
  assert.deepEqual(at(OPEN), [1, 1, 1, 1], 'a step back is the frame\'s')
  assert.equal(out.length, 4, 'written into the array it is given')
})

test('the screen opens on the frame before the first event: its counters at zero and the stars the log has no row for', () => {
  const m = model()
  const frame = frameAfter(m, OPEN)
  assert.equal(OPEN, -1)
  assert.deepEqual(frame.counts, { writes: 0, searches: 0, reads: 0, empty: 0 })
  assert.equal(frame.k, -1, 'no event is stepped')
  assert.deepEqual([...frame.visible], [0, 0, 0, 1])
  // And play from there steps the first event.
  applyEvent(m, frame, m.events[0])
  assert.equal(frame.counts.writes, 1)
  assert.equal(frame.visible[0], 1)
})

test('the field turns once in four minutes, about the rest view, and the function is pure', () => {
  assert.equal(TURN_MS, 240000)
  assert.deepEqual(turnOf(0), REST)
  assert.deepEqual(turnOf(TURN_MS), REST, 'a whole turn is the rest view')
  assert.deepEqual(turnOf(-5), REST, 'and so is a time before the turn began')
  const quarter = turnOf(TURN_MS / 4)
  near(quarter[0], Math.PI / 2)
  near(quarter[1], VIEW_ELEVATION)
  const half = turnOf(TURN_MS / 2)
  near(half[0], Math.PI, 1e-9)
  assert.deepEqual(turnOf(TURN_MS / 4), quarter, 'asked again, the same angle')
  assert.notEqual(turnOf(TURN_MS / 4), quarter, 'and a new array each time')
})

test('a comet\'s tail begins a quarter of the way behind its head, and at the start while the head has not gone that far', () => {
  assert.equal(TAIL, 0.25)
  assert.deepEqual(tailOf(1, 0, 0, 10, 20), [7.5, 15])
  assert.deepEqual(tailOf(0.5, 0, 0, 10, 20), [2.5, 5])
  assert.deepEqual(tailOf(0.1, 0, 0, 10, 20), [0, 0])
  assert.deepEqual(tailOf(0, 4, 6, 10, 20), [4, 6])
  assert.deepEqual(tailOf(2, 0, 0, 10, 20), [7.5, 15], 'past the end is the end')
})

test('a star swells and returns over a write, grows from nothing at a birth and shrinks to nothing at a delete; its ring travels out and fades', () => {
  assert.equal(FLARE, 0.4)
  assert.equal(flareOf(WRITE, 0), 1)
  near(flareOf(WRITE, 0.5), 1.4, 'a write swells to 1.4 radii')
  assert.equal(flareOf(WRITE, 1), 1)
  assert.equal(flareOf(BIRTH, 0), 0)
  assert.equal(flareOf(BIRTH, 1), 1)
  assert.ok(flareOf(BIRTH, 0.5) > 0.5, 'a birth grows the sooner for it')
  assert.equal(flareOf(DELETE, 0), 1)
  assert.equal(flareOf(DELETE, 1), 0)
  assert.equal(flareOf(0, 0.3), 1, 'no change is no multiplier')
  assert.equal(RING_ALPHA, 0.8)
  assert.deepEqual(ringOf(3, 0), { r: 3, alpha: RING_ALPHA })
  near(ringOf(3, 1).r, 3 + 5 * 3 + 10, 'to five radii and ten pixels beyond')
  assert.equal(ringOf(3, 1).alpha, 0)
  near(ringOf(12, 0.5).r, 12 + (5 * 12 + 10) / 2)
})

test('the pulse at the centre reaches from four pixels to twenty-four in 500 ms', () => {
  assert.equal(PULSE_FROM, 4)
  assert.equal(PULSE_TO, 24)
  assert.equal(pulseOf(0), 4)
  assert.equal(pulseOf(250), 14)
  assert.equal(pulseOf(500), 24)
  assert.equal(pulseOf(900), 24, 'and stays at its reach')
})

test('the star under a point is the nearest within its radius and the pad; a star not drawn, or behind the camera, is not found', () => {
  // x, y, the radius and the distance from the camera, a star.
  const screen = new Float32Array([10, 10, 2, 50, 20, 20, 5, 50, 100, 100, 3, 50, 140, 140, 8, -1, 180, 180, 3, 50])
  const seen = new Uint8Array([1, 1, 1, 1, 0])
  assert.equal(hitAt(screen, 11, 11, seen), 0)
  assert.equal(hitAt(screen, 23, 23, seen), 1)
  assert.equal(hitAt(screen, 15, 15, seen), 0, 'two as near: the lower index')
  assert.equal(hitAt(screen, 18, 18, seen), 1, 'the nearer of two, one alone within reach')
  assert.equal(hitAt(screen, 101, 101, seen), 2)
  assert.equal(hitAt(screen, 50, 50, seen), -1, 'empty space')
  assert.equal(hitAt(screen, 141, 141, seen), -1, 'behind the camera is nowhere')
  assert.equal(hitAt(screen, 181, 181, seen), -1, 'not seen is not under the pointer')
  assert.equal(hitAt(screen, 28, 28, seen), -1, 'outside the radius, the floor and the pad')
  assert.equal(hitAt(screen, 26, 26, seen), -1, 'a hair outside the reach')
  assert.equal(hitAt(screen, 26, 26, seen, 1), 1, 'one pixel more, as a click is given')
  assert.equal(hitAt(screen, 181, 181, null), 4, 'with nothing unseen every star is asked')
})

test('the pace is one for the still and the engine, and the clock keeps its events in arrays made once, in the shape the engine reads', () => {
  assert.equal(FLIGHT_MS, 440)
  assert.equal(CHANGE_MS, 520)
  assert.equal(COMETS, 96)
  const e = newEvents(4)
  assert.equal(e.comets.live.length, COMETS)
  assert.equal(e.comets.mark.length, COMETS * 2)
  assert.ok(e.flare.at.every((v) => v === NEVER) && e.hit.at.every((v) => v === NEVER) && e.centre === NEVER, 'nothing was ever at')
  assert.deepEqual(Object.keys(e.stars), ['seen', 'hollow', 'grow', 'glow', 'warm'], 'what a frame says of each star, as the still draws it')
  // A comet's slot is written in place: the clock makes nothing while it runs.
  const c = e.comets
  const before = [c.live, c.mark, c.start]
  c.live[7] = 1
  c.star[7] = 2
  c.mark[14] = 40
  c.mark[15] = 28
  c.actor[7] = 1
  c.start[7] = 900
  c.end[7] = 900 + FLIGHT_MS
  assert.deepEqual([c.live, c.mark, c.start], before)
})

test('a beam is straight from the mark to the star, its stroke a quarter of the way behind its head; a star the frame does not draw sends it to the centre', () => {
  const out = new Float32Array(4)
  assert.equal(beamOf(0, 2, 3, 12, 8, out), out, 'written into the array it is given')
  assert.deepEqual([...out], [2, 3, 2, 3], 'at its mark, with no stroke behind it')
  beamOf(1, 2, 3, 12, 8, out)
  assert.deepEqual([...out], [12, 8, 9.5, 6.75], 'on its star, the stroke a quarter of the way back')
  beamOf(0.5, 2, 3, 12, 8, out)
  assert.deepEqual([...out], [7, 5.5, 4.5, 4.25])
  // Every point is on the one line: the head's way and the stroke's are the same slope.
  near((out[1] - out[3]) / (out[0] - out[2]), 0.5)
  near((out[3] - 3) / (out[2] - 2), 0.5)
  beamOf(1, 2, 3, 0, 0, out)
  assert.deepEqual([...out.slice(0, 2)], [0, 0], 'to the centre when the centre is where it goes')
  // Where it goes is the star's when the frame draws the star, and the centre's (-1) when it does not, or when the link graph does not hold the concept.
  assert.equal(beamStar(3, true), 3)
  assert.equal(beamStar(3, false), -1)
  assert.equal(beamStar(-1, true), -1)
})

test('the glow of a read’s star holds four seconds, fades over the last one and is gone by five — and at once when the walk’s next event begins, whatever the clock', () => {
  assert.equal(GLOW_MS, 5000)
  assert.equal(GLOW_HOLD, 4000)
  assert.equal(haloAlpha(-1), 0)
  assert.equal(haloAlpha(0), HALO_ALPHA)
  assert.equal(haloAlpha(GLOW_HOLD), HALO_ALPHA)
  near(haloAlpha(GLOW_HOLD + 500), HALO_ALPHA / 2)
  assert.equal(haloAlpha(GLOW_MS), 0)
  assert.equal(haloAlpha(60000), 0)
  assert.equal(haloAlpha(100, true), 0)
  assert.equal(haloAlpha(GLOW_HOLD + 250, true), 0)
})

test('a thread along a link is brightest at its hop and fades to nothing over the four events after', () => {
  assert.equal(HOP_FADE, 4)
  assert.equal(threadAlpha(0), THREAD_ALPHA)
  assert.equal(threadAlpha(1), THREAD_ALPHA * 0.75)
  assert.equal(threadAlpha(2), THREAD_ALPHA * 0.5)
  assert.equal(threadAlpha(3), THREAD_ALPHA * 0.25)
  assert.equal(threadAlpha(4), 0)
  assert.equal(threadAlpha(-1), 0)
  // The record keeps a thread a slot, made once and never again.
  const ev = newEvents(3, 4)
  assert.equal(ev.thread.live.length, THREADS)
  assert.equal(ev.comets.beam.length, 4)
  assert.equal(ev.k, OPEN)
  assert.equal(ev.halo.at.length, 3)
  assert.equal(ev.refined, 0)
})

test('a refined ask’s pulse at the centre is the smaller and the brighter', () => {
  assert.equal(pulseOf(250, true), pulseOf(250) * REFINED)
  assert.equal(pulseInk(0), 1)
  assert.equal(pulseInk(0, true), 1, 'past nothing')
  near(pulseInk(250, true), pulseInk(250) * REFINED_INK)
  assert.equal(pulseInk(600, true), 0)
})

test('an event in words: a document asked for, a read along a link, a search again refined — identifiers alone, and a query’s text on none', () => {
  const model = { nodes: [{ path: 'run', title: 'Run it' }, { path: 'print', title: '' }, { path: 'gone/before' }], actors: [{ name: 'agent one' }], born: new Int32Array([0, 1, -1]) }
  assert.deepEqual(captionOf(model, { kind: 'read', actor: 0, star: 0, path: 'run' }, 3), { verb: 'Asked for', what: 'Run it', who: 'agent one' })
  assert.deepEqual(captionOf(model, { kind: 'read', actor: 0, star: 1, path: 'print', hop: { from: 0 } }, 4), { verb: 'Read', what: 'print — linked to Run it', who: 'agent one' })
  assert.deepEqual(captionOf(model, { kind: 'search', actor: 0, mode: 'hybrid', results: 2, refined: { of: 2, shared: [0] }, query: 'not kept' }, 5), { verb: 'Searched again, refined', what: 'hybrid · 2 answered', who: 'agent one' })
  // A concept the link graph does not hold is asked for by its path.
  assert.deepEqual(captionOf(model, { kind: 'read', actor: 0, star: -1, path: 'gone/before' }, 6), { verb: 'Asked for', what: 'gone/before', who: 'agent one' })
  // The writes and a plain search, as before.
  assert.deepEqual(captionOf(model, { kind: 'write', actor: 0, star: 0, path: 'run' }, 0), { verb: 'Born', what: 'Run it', who: 'agent one' })
  assert.deepEqual(captionOf(model, { kind: 'search', actor: 0, mode: 'fts', results: 0 }, 1), { verb: 'No answer', what: 'fts · 0 answered', who: 'agent one' })
  assert.equal(JSON.stringify([captionOf(model, { kind: 'search', actor: 0, mode: 'fts', results: 1, query: 'never drawn' }, 1)]).includes('never drawn'), false)
})
