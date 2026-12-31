import assert from 'node:assert/strict'
import { test } from 'node:test'
import { skyOf } from '../src/graph3d/sky.js'
import { galaxyPaint, starScale } from '../src/graph3d/galaxy.js'
import { columnAt, eventStrip, newFrame, resetFrame } from '../src/replay-data.js'

test('the sky uses the whole range of each 16-bit sample', () => {
  const skies = Array.from({ length: 128 }, (_, k) => skyOf('base-' + k))
  for (const n of [0, 1]) {
    for (const axis of ['x', 'y']) {
      const values = skies.map((sky) => sky.nebulae[n][axis])
      assert.ok(Math.min(...values) < 0.25)
      assert.ok(Math.max(...values) > 0.75)
    }
  }
})

test('galaxy dust is repeatable, different per base and dimmer under data', () => {
  function texture(slug, cover) {
    let pixels
    const ctx = {
      canvas: { width: 64, height: 32 },
      fillRect() {},
      createRadialGradient: () => ({ addColorStop() {} }),
      getImageData: (x, y, w, h) => ({ data: new Uint8ClampedArray(w * h * 4).fill(16) }),
      putImageData: (frame) => { pixels = frame.data },
    }
    galaxyPaint(ctx, slug, 'black', cover)
    return pixels
  }
  const a = texture('atlas', false)
  assert.deepEqual(a, texture('atlas', false))
  assert.notDeepEqual(a, texture('coast', false))
  const bright = texture('atlas', true)
  assert.ok(bright.every((v, i) => i % 4 === 3 ? v === 16 : v >= a[i]))
  assert.ok(bright.some((v, i) => v > a[i]))
})

test('star sizes adapt to density without erasing sparse maps or dense stars', () => {
  assert.equal(starScale(1, 358, 400), 1)
  assert.ok(starScale(180, 358, 400) < starScale(180, 1100, 640))
  assert.ok(starScale(5000, 320, 400) >= 0.3)
})

test('a replay strip preserves every miss even when many events share one bar', () => {
  assert.deepEqual(eventStrip([]), { bars: [], misses: [], labels: [] })
  const empty = { kind: 'search', results: 0 }
  const write = { kind: 'write' }
  const short = eventStrip([empty, write, { kind: 'row' }, { kind: 'search', results: 2 }])
  assert.deepEqual(short.bars, ['empty', 'write', 'other', 'search'])
  // Each column names its steps: the events it stands for and what they are.
  assert.deepEqual(short.labels, ['Events 1–1 · 1 search', 'Events 2–2 · 1 write', 'Events 3–3 · 1 other row', 'Events 4–4 · 1 search'])
  const mixed = eventStrip([{ kind: 'write' }, { kind: 'write' }, { kind: 'delete' }, { kind: 'read' }, { kind: 'read' }, { kind: 'read' }, { kind: 'search', results: 2 }, { kind: 'task.claim' }])
  assert.equal(mixed.bars.length, 8, 'a column an event while the log is short')
  assert.deepEqual(mixed.labels.slice(4, 8), ['Events 5–5 · 1 read', 'Events 6–6 · 1 read', 'Events 7–7 · 1 search', 'Events 8–8 · 1 other row'])
  const paired = eventStrip(Array(320).fill(write).concat([{ kind: 'read' }, { kind: 'search', results: 2 }, { kind: 'task.claim' }, { kind: 'read' }]))
  assert.deepEqual(paired.labels.slice(-2), ['Events 320–321 · 1 write, 1 read', 'Events 322–324 · 1 search, 1 read, 1 other row'])
  const events = Array(40000).fill(write)
  for (const k of [0, 7, 20000, 39999]) events[k] = empty
  const strip = eventStrip(events)
  assert.equal(strip.bars.length, 160)
  assert.equal(strip.bars.filter((b) => b === 'empty').length, 3)
  assert.deepEqual(strip.misses, [0, 7, 20000, 39999])
  assert.deepEqual(strip.labels.slice(0, 2), ['Events 1–250 · 248 writes, 2 searches', 'Events 251–500 · 250 writes'], 'the two misses of the first column in its name, the next none')
  assert.equal(strip.labels[159], 'Events 39751–40000 · 249 writes, 1 search')
})

test('the column under a pointer on the scrubber is the strip’s width cut in as many, the last closed at its right edge; outside the strip, or with no column, none', () => {
  assert.equal(columnAt(0, 600, 160), 0, 'the left edge is the first column’s')
  assert.equal(columnAt(3.7499, 600, 160), 0, 'a column of 160 on 600 is 3.75 wide')
  assert.equal(columnAt(3.75, 600, 160), 1)
  assert.equal(columnAt(599.99, 600, 160), 159, 'the last column closes at the right edge')
  assert.equal(columnAt(600, 600, 160), -1, 'the right edge itself is outside')
  assert.equal(columnAt(-0.5, 600, 160), -1, 'left of the strip')
  assert.equal(columnAt(0, 120, 5), 0)
  assert.equal(columnAt(24, 120, 5), 1)
  assert.equal(columnAt(119, 120, 5), 4)
  assert.equal(columnAt(300, 600, 1), 0, 'one column is the whole strip')
  assert.equal(columnAt(300, 600, 0), -1, 'no column')
  assert.equal(columnAt(300, 0, 5), -1, 'no width read')
})

test('seeking behind a deletion restores the pre-window star', () => {
  const model = { nodes: [{ version: 3 }], born: [-1], events: [{ kind: 'delete', star: 0 }] }
  const frame = resetFrame(model, newFrame(model), 0)
  assert.equal(frame.hollow[0], 1)
  resetFrame(model, frame, -1)
  assert.equal(frame.hollow[0], 0)
  assert.equal(frame.visible[0], 1)
})
