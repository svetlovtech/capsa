// ReplayExport: the Replay's walk saved as a file — a video by the browser's
// own recorder where it stands, a GIF by gifenc at the few frames the window's
// length allows (the plan and the words are replay-export.js's). The source is
// the canvas that draws the stage — the engine's on its stage, the still's on
// its own — and nothing else: on the engine's stage the ring, the hubs' labels,
// the centre's marks and the Caption stand in the DOM over it and enter no file;
// on the still's the count it draws is the still's own — a figure and one fixed
// word. The status says what is in no file before the first frame. The frames
// are taken while the clock
// plays in its own loop, as the person sees them: the export steps nothing and
// paints nothing, and reads the source in a requestAnimationFrame callback of
// its own — registered after the engine's loop, so after its draw of a frame.
// The video is the stream of the canvas (captureStream at thirty), its chunks
// asked each second; the GIF draws each sample scaled into a Canvas 2D of the
// export's own and reads it back, a palette a frame, on the main thread. The
// recording ends when the clock's end stands and the end's hold is over;
// «Cancel» pauses the clock, saves nothing and revokes the URL. The file is
// saved by an anchor the export makes and clicks once — a download is no
// fetch — and the URL is revoked after. Nothing leaves the browser but the
// file the person saves; nothing is kept: no storage, no address. What no test
// measures is named in DESIGN.md: a real canvas under MediaRecorder, the file
// a browser writes, the encoding's time against the clock's. The library is
// imported by its ESM file: under node its name alone resolves to its CommonJS
// build, whose named exports a module cannot take.
import { useRef, useState } from 'react'
import { GIFEncoder, applyPalette, quantize } from 'gifenc/dist/gifenc.esm.js'
import { ENGINE } from './replay-flat.js'
import { FLIGHT_MS, lengthOf, OPEN } from './replay-field.js'
import { BEFORE, CHANGED, FAILED, HOLD_MS, NO_VIDEO, SHOWN, extOf, fileNameOf, gifProgress, planOf, saved, videoOf, videoProgress } from './replay-export.js'
import './replay-export.css'

// The page's recorder, where a browser has one — the browser's answer to
// isTypeSupported — and null under node and in a browser that has none.
const recorderOf = () => {
  const recorder = globalThis.MediaRecorder
  return recorder && typeof recorder.isTypeSupported === 'function' ? (mime) => Boolean(recorder.isTypeSupported(mime)) : null
}

// How long a saved file's URL stands after the anchor is clicked: the download
// has begun by then, and the URL is revoked.
const URL_MS = 10000

// sample draws the source scaled into the export's canvas and writes the frame
// to the GIF: a palette of at most 256 colours by quantize, the indices by
// applyPalette, the delay of the plan in milliseconds.
const sample = (r, source) => {
  const { width, height, delay } = r.plan
  r.ctx.drawImage(source, 0, 0, width, height)
  const { data } = r.ctx.getImageData(0, 0, width, height)
  const palette = quantize(data, 256, { format: 'rgb565' })
  const index = applyPalette(data, palette, 'rgb565')
  r.gif.writeFrame(index, width, height, { palette, delay })
}

export function ReplayExport({ slug, days, clock, stage, still, engine, box, events, video }) {
  // The mime is asked of the browser once, at the mount — never at a render;
  // a test hands it over (null: one button).
  const [mime] = useState(() => (video === undefined ? videoOf(recorderOf()) : video))
  // The status: null at rest; a line while one records (on) and after a save.
  const [status, setStatus] = useState(null)
  // The recording's handles — the loop, the recorder, the stream, the encoder
  // and the URL — live outside a render: a cancel reaches them whatever
  // rendered last.
  const live = useRef(null)
  // The clock's return is a new object each render; the loop reads the latest.
  const clockRef = useRef(clock)
  clockRef.current = clock
  // The stage handed over follows the render: a recording begun before the engine
  // is on samples the still, and a video ends when the engine takes the stage.
  const stageRef = useRef(stage)
  stageRef.current = stage

  const ready = events > 0 && box.w > 0 && box.h > 0
  const seconds = lengthOf(events, clock.speed)

  const save = (blob, name) => {
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.click()
    live.current.url = url
    setStatus({ line: `${saved(name)} ${SHOWN}`, on: false })
    setTimeout(() => URL.revokeObjectURL(url), URL_MS) // the download has begun
  }

  const finish = () => {
    const r = live.current
    if (!r || r.done) return
    r.done = true
    if (r.kind === 'video') {
      r.recorder.stop() // onstop makes one Blob of the chunks and saves it
      return
    }
    r.gif.finish()
    save(new Blob([r.gif.bytes()], { type: 'image/gif' }), r.name)
    live.current = null
  }

  // stop ends a recording without a file — the loop, the clock, the recorder,
  // the stream and the URL — and a line stays where one is given.
  const stop = (line) => {
    const r = live.current
    if (!r) return
    cancelAnimationFrame(r.raf)
    if (r.state.playing) r.clock.toggle()
    if (r.recorder) {
      r.recorder.onstop = null
      if (r.recorder.state !== 'inactive') r.recorder.stop()
    }
    if (r.stream) r.stream.getTracks().forEach((track) => track.stop())
    if (r.url) URL.revokeObjectURL(r.url)
    live.current = null
    setStatus(line ? { line, on: false } : null)
  }

  const cancel = () => stop(null)

  const start = (kind) => {
    const source = stage === ENGINE ? engine.current : still.current
    if (!source || !ready || live.current) return
    const scene = stage === ENGINE ? '3d' : '2d'
    const r = { kind, name: fileNameOf(slug, days, scene, kind === 'video' ? extOf(mime) : 'gif'), done: false, failed: false, frames: 0, seconds: 0, endedAt: 0, url: '' }
    // The recorder, the stream and the encoder are taken before anything is
    // held or played: one that cannot start leaves the buttons as they were,
    // and a line says so.
    try {
      if (kind === 'video') {
        r.stream = source.captureStream(30)
        r.recorder = new MediaRecorder(r.stream, { mimeType: mime })
        r.chunks = []
        r.recorder.ondataavailable = (e) => {
          if (live.current !== r || !e.data.size) return
          r.chunks.push(e.data)
          setStatus({ line: `${videoProgress(++r.seconds, seconds, r.chunks.reduce((n, b) => n + b.size, 0))} ${SHOWN}`, on: true })
        }
        // A recorder that fails answers an error and then a stop: the chunks
        // it gathered are saved by no one.
        r.recorder.onerror = () => {
          r.failed = true
        }
        r.recorder.onstop = () => {
          r.stream.getTracks().forEach((track) => track.stop())
          if (live.current !== r) return
          if (r.failed) {
            live.current = null
            setStatus({ line: FAILED, on: false })
            return
          }
          save(new Blob(r.chunks, { type: mime }), r.name)
          live.current = null
        }
        r.recorder.start(1000)
      } else {
        // The whole playback: the window's length, the last event's landing
        // and the end's hold.
        r.plan = planOf(seconds * 1000 + FLIGHT_MS + HOLD_MS, box.w, box.h)
        r.canvas = document.createElement('canvas')
        r.canvas.width = r.plan.width
        r.canvas.height = r.plan.height
        r.ctx = r.canvas.getContext('2d')
        if (!r.ctx) throw new Error('the export has no 2D context')
        r.gif = GIFEncoder()
      }
    } catch {
      if (r.stream) r.stream.getTracks().forEach((track) => track.stop())
      setStatus({ line: FAILED, on: false })
      return
    }
    live.current = r
    // The recording plays the clock it started with: a clock replaced by
    // another model's (a new state) is not the one it plays, and ends it.
    r.clock = clockRef.current
    r.state = r.clock.C
    r.speed = r.state.speed
    setStatus({ line: `${BEFORE} ${SHOWN}`, on: true })
    // The window from its start, played by the clock in its own loop.
    r.clock.goTo(OPEN)
    r.clock.toggle()
    const tick = (now) => {
      if (live.current !== r) return
      if (!r.started) {
        r.started = true
        r.next = now // the first sample at the first frame
      }
      const c = clockRef.current
      if (c.C !== r.state || c.C.speed !== r.speed) {
        stop(CHANGED) // another walk, or another pace, stands where this one recorded
        return
      }
      // The canvas that paints now: the GIF samples it; a video's stream is bound
      // to one canvas, so a stage changed under it ends it.
      const painting = stageRef.current === ENGINE ? engine.current : still.current
      if (r.kind === 'video' && painting !== source) {
        stop(CHANGED)
        return
      }
      if (c.ended && !r.endedAt) r.endedAt = now
      if (r.plan) {
        if (now - r.next > 2 * r.plan.delay) r.next = now // a hidden tab pauses the clock: the paused frame is not sampled in a burst
        while (now >= r.next && r.frames < r.plan.frames) {
          sample(r, painting || source)
          r.frames++
          r.next += r.plan.delay
          setStatus({ line: `${gifProgress(r.frames, r.plan)} ${SHOWN}`, on: true })
        }
      }
      const held = r.endedAt > 0 && now - r.endedAt >= HOLD_MS
      // The frame budget ends a GIF where the plan says the window is cut;
      // elsewhere the walk's end does, the last frame holding what it showed.
      const cut = r.plan && r.plan.cut && r.frames >= r.plan.frames
      if (held || cut) {
        if (cut && !held && c.C.playing) c.toggle() // the cut: the clock rests where the file ends
        finish()
        return
      }
      r.raf = requestAnimationFrame(tick)
    }
    r.raf = requestAnimationFrame(tick)
  }

  const busy = Boolean(status && status.on)
  return (
    <>
      <div className="replay-export" role="group" aria-label="Export">
        {busy ? (
          <button type="button" onClick={cancel}>Cancel</button>
        ) : (
          <>
            {mime && (
              <button type="button" onClick={() => start('video')} disabled={!ready}>Save a video</button>
            )}
            <button type="button" onClick={() => start('gif')} disabled={!ready}>Save a GIF</button>
          </>
        )}
      </div>
      {status ? (
        <p className="state replay-export-status" role="status">{status.line}</p>
      ) : (
        !mime && <p className="state replay-export-note">{NO_VIDEO}</p>
      )}
    </>
  )
}
