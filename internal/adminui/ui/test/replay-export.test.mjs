// The Replay's export, derived — run by `npm test`. The module is pure:
// nothing is asked and nothing is imported, so the cases are read under node
// alone — the video's mime by a stub of the browser's answer, the file's
// name, the GIF's plan and the words. The library's frame is written once, to
// read the GIF's own bytes. What no test measures is named in DESIGN.md: a
// real canvas under MediaRecorder, the file a browser writes.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { GIFEncoder, applyPalette, quantize } from 'gifenc/dist/gifenc.esm.js'
import { BEFORE, CHANGED, FAILED, GIF_FRAMES, NO_VIDEO, SHOWN, extOf, fileNameOf, gifProgress, planOf, saved, sizeOf, videoOf, videoProgress } from '../src/replay-export.js'

test('the module is a leaf: nothing is imported, nothing is asked', () => {
  // The Replay's «window» is the days it plays — a word of its comments and of
  // its words; the code alone is asked.
  const src = readFileSync(fileURLToPath(new URL('../src/replay-export.js', import.meta.url)), 'utf8')
    .replace(/^\s*\/\/.*$/gm, '')
    .replace(/`(?:[^`\\]|\\.)*`|'(?:[^'\\]|\\.)*'/g, "''")
  assert.doesNotMatch(src, /^import /m)
  assert.doesNotMatch(src, /\b(document|window|fetch|localStorage|sessionStorage|MediaRecorder)\b/)
})

test('the mime is the first the browser answers, of the four in their order; where none stands, null', () => {
  const ORDER = ['video/webm;codecs=vp9', 'video/webm;codecs=vp8', 'video/webm', 'video/mp4']
  assert.equal(videoOf(() => true), ORDER[0])
  for (const [i, mime] of ORDER.entries()) {
    // The browser answers the i-th alone and all after it.
    assert.equal(videoOf((m) => ORDER.indexOf(m) >= i), mime)
    // And the i-th alone.
    assert.equal(videoOf((m) => m === mime), mime)
  }
  assert.equal(videoOf(() => false), null)
  assert.equal(videoOf(null), null)
  assert.equal(extOf('video/webm;codecs=vp9'), 'webm')
  assert.equal(extOf('video/mp4'), 'mp4')
})

test('the file’s name carries the slug, the window and the scene; a character a file’s name refuses becomes _', () => {
  assert.equal(fileNameOf('notes', 30, '3d', 'webm'), 'replay-notes-30d-3d.webm')
  assert.equal(fileNameOf('notes', 90, '2d', 'gif'), 'replay-notes-90d-2d.gif')
  assert.equal(fileNameOf('notes', 0, '3d', 'mp4'), 'replay-notes-all-3d.mp4')
  assert.equal(fileNameOf('a/b', 30, '3d', 'webm'), 'replay-a_b-30d-3d.webm')
  const refused = fileNameOf('a:*?"<>|\\', 30, '3d', 'webm')
  assert.doesNotMatch(refused, /[\\/:*?"<>|]/)
  assert.ok(refused.endsWith('-30d-3d.webm'))
})

test('the GIF’s plan: 480 wide at most, the height by the stage’s ratio, and the rate its length allows within 120 frames', () => {
  assert.deepEqual(planOf(10000, 1200, 700), { fps: 10, frames: 100, delay: 100, width: 480, height: 280, cut: false })
  assert.deepEqual(planOf(12000, 1200, 700), { fps: 10, frames: 120, delay: 100, width: 480, height: 280, cut: false })
  // Twelve seconds and one millisecond: five a second.
  assert.equal(planOf(12001, 1200, 700).fps, 5)
  assert.equal(planOf(25000, 1200, 700).fps, 2)
  assert.equal(planOf(61000, 1200, 700).fps, 1)
  assert.equal(planOf(61000, 1200, 700).frames, 61)
  // Longer than 120 seconds: cut at 120 frames, one a second.
  const cut = planOf(180000, 1200, 700)
  assert.deepEqual([cut.fps, cut.frames, cut.cut], [1, GIF_FRAMES, true])
  // A stage narrower than the bound keeps its width and is not scaled up.
  assert.deepEqual([planOf(10000, 358, 200).width, planOf(10000, 358, 200).height], [358, 200])
  // No stage measured: nothing to draw.
  assert.equal(planOf(10000, 0, 0).width, 0)
})

// One frame written by the library, its bytes read back: the graphic control
// extension's delay — two bytes, in centiseconds — and the loop's extension.
const written = (delay) => {
  const gif = GIFEncoder()
  const data = new Uint8Array(4 * 2 * 2).fill(120)
  const palette = quantize(data, 256)
  gif.writeFrame(applyPalette(data, palette), 2, 2, { palette, delay })
  gif.finish()
  const bytes = gif.bytes()
  const at = (b, i) => b.every((v, k) => bytes[i + k] === v)
  const gce = bytes.findIndex((_, i) => at([0x21, 0xf9, 0x04], i))
  const loop = bytes.findIndex((_, i) => at([0x21, 0xff, 0x0b], i))
  return { gce, loop, bytes }
}

test('the delay passed to the library is in milliseconds: the frame’s own bytes carry the centiseconds, and the loop is forever', () => {
  assert.deepEqual([0x47, 0x49, 0x46], [...written(100).bytes.slice(0, 3)], 'GIF8')
  for (const [ms, cs] of [[100, 10], [200, 20], [500, 50], [1000, 100]]) {
    const { gce, loop, bytes } = written(ms)
    assert.ok(gce > 0, 'the graphic control extension stands in the frame')
    assert.equal(bytes[gce + 4] + bytes[gce + 5] * 256, cs, `${ms} ms`)
    // The Netscape extension's sub-block: its size, its id, and the loop count — zero, forever.
    assert.ok(loop > 0, 'the loop’s extension stands')
    assert.deepEqual([bytes[loop + 14], bytes[loop + 15], bytes[loop + 16], bytes[loop + 17]], [3, 1, 0, 0])
  }
  for (const plan of [planOf(10000, 1200, 700), planOf(25000, 1200, 700), planOf(180000, 1200, 700)]) {
    assert.equal(plan.delay * plan.fps, 1000, 'a frame’s delay is the plan’s second over its rate')
  }
})

test('the words: what is in no file, the progress of a video and of a GIF, the cut, a recording that failed or lost its walk, and where no video stands', () => {
  assert.match(BEFORE, /stage alone/)
  assert.equal(videoProgress(3, 60, 1234567), `Recording the video · 3 s of 60 s · 1.2 MB`)
  assert.equal(sizeOf(340 * 1024), '340 KB')
  assert.equal(gifProgress(12, planOf(10000, 1200, 700)), 'Recording the GIF · 12 of 100 frames · 10 a second')
  assert.equal(gifProgress(12, planOf(180000, 1200, 700)), 'Recording the GIF · 12 of 120 frames · 1 a second · the window is cut at 120 s')
  assert.match(NO_VIDEO, /no video; a GIF stands/)
  assert.match(SHOWN, /hidden tab/)
  assert.equal(saved('replay-notes-30d-3d.webm'), 'Saved replay-notes-30d-3d.webm.')
  assert.match(FAILED, /nothing was saved. Try again/)
  assert.match(CHANGED, /walk changed while it recorded/)
})
