// The Replay: a bundle's galaxy played over the change feed and the query
// log on the engine the Graph draws on — the link graph's stars and lines as
// the 3D view draws them, the bloom, the depth, the base's sky behind, the
// camera free — with a ghost for each concept written in the window and gone
// since, and the events as the engine's own: comets, flares, rings, a pulse.
// Until the engine's chunk stands and its layout is at rest, and wherever
// WebGL 2 is refused or lost, the still's field is drawn and the line says
// why — and while «Scene» is 2D, the person's choice for a machine without
// WebGL: the same still's field under the same clock, the engine's chunk
// never imported (replay-flat.js). The walk is saved as a video or a GIF by
// the export of its own (replay-export.jsx): the canvas that draws the stage
// at the clock's pace, and no word of the page. Routes: /replay (the bases as
// a gallery) and /replay/<slug>.
//
// A frame is «the memory after event k». A memory's time is bursts and quiet
// weeks, so the clock walks the events: the scrubber is their order and the
// date beside it is the event's own. What moves is an event, and nothing
// else — the layout is at rest before anything is drawn, and no model is
// called. The picture reads what the admin API answers, identifiers and
// counters; a query's text is never drawn. The list under the canvas is the
// same frame as text.
//
// The pace is cinematic: the window plays in about a minute — the events a
// second are the greater of one and the count of the events over sixty — and
// the speeds offered are its half, it and four times it. Over the stage each
// event is said in words (Caption), the end holds two seconds and says so,
// and «Follow» frames the event's star with its neighbourhood as a star
// opened is framed. The hubs' labels stand at rest and hide while the
// events play.
import { memo, useEffect, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { isAdmin, levelOn, NO_BASE, notGiven } from './access.js'
import { icon } from './icons.jsx'
import { StarReader } from './map.jsx'
import ReplayAsk from './replay-ask.jsx'
import { ReplayExport } from './replay-export.jsx'
import { ENGINE, FLAT_SCENE, SCENE_2D, SCENE_3D, SCENE_NAMES, choseScene, shownScene, stageOf } from './replay-flat.js'
import { browseTo } from './reader.jsx'
import { Link } from './router.jsx'
import { ACTIVITY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { TAU, clamp, fit, hueOf, starPaint } from './stars.js'
import { FLOOR, REST, frameOf, paintStill, sizesOf, stillOf } from './graph3d/still.js'
import { skyOf, skyPaint } from './graph3d/sky.js'
import { Gallery } from './gallery.jsx'
import { islandsOf, newLine } from './gallery-data.js'
import { BEAM_WIDTH, BIRTH, CHANGE_MS, DELETE, FLIGHT_MS, GLOW_MS, HOP_FADE, NEVER, OPEN, TAIL_ALPHA, THREADS, WARM, WRITE, beamStar, captionOf, coreOf, endOf, flareOf, followOf, haloAlpha, hitAt, lengthOf, lightsHeld, nameOf, newEvents, pulseInk, pulseOf, ringOf as flareRing, saidOf, speedsOf, tailOf, threadAlpha, turnOf, warmthOf } from './replay-field.js'
import { ASKED, HIT, askOf, columnAt, endedOf, fetchedOf, hitAlpha, hitLife, hitStagger, holdsOf, landEvent, listedEvents, loadReplay, newFrame, eventStrip, nextMiss, readJournal, resetFrame, searchLanded, walksOf, agentChoices, agentModel, ALL_AGENTS, NO_AGENT } from './replay-data.js'
import { Failure, Figure, Loading, View, When } from './ui.jsx'
import { flushSync } from 'react-dom'
import './replay.css'

const enc = encodeURIComponent
const tokenOf = (canvas, name) => getComputedStyle(canvas).getPropertyValue(name).trim()
// The canvas's band, in the page's pixels: the actors' ring above the field.
const TOP = 56
// The list under the canvas holds this many events of the frame.
const LISTED = 20
// The end holds: the last frame stays this long, its glow cooling, before
// the clock is at rest — and a pause this long returns the camera to the
// rest view when it follows the action.
const HOLD_MS = 2000
// What a search leaves on the centre: a count beside it, a hollow ring that
// fades when nothing was found. A star's ray from the centre when a search
// lights it.
const CENTRE = 700
const RAY = 260
// A comet on the still: its head, and its tail in this many strokes, each
// fainter. A beam — a read's — is thinner, with a smaller head.
const HEAD = 3.5
const BEAM_HEAD = HEAD * 0.6
const STROKES = 4
// At most thirty paints a second while something moves; nothing at rest.
const GAP = 1000 / 30
// The model before the logs are read: nothing to draw, nothing to step.
const NOTHING = Object.freeze({ nodes: [], events: [], born: [], actors: [] })
// A search's light on the centre: its count, or a hollow ring for an empty
// answer.
const COUNT = 1
const EMPTY = 2
const ease = (p) => 1 - (1 - p) ** 3
// drawnCount is the stars a frame draws.
const drawnCount = (frame) => frame.visible.reduce((sum, v) => sum + v, 0)

// figuresOf is the frame's counts as the strip over the stage and the
// canvas's name draw them: one reading of one frame, in one render with the
// scrubber — a figure is what the frame drawn beside it says, and a step of
// the clock moves them together. A delete is in no figure: it is a write
// undone, and the hollow stands for it.
const ZERO = { writes: 0, searches: 0, reads: 0, empty: 0 }
const figuresOf = (frame) => (frame ? frame.counts : ZERO)
export { figuresOf }

// useReducedMotion is the browser's setting: nothing flies when it is on.
function useReducedMotion() {
  const [on, setOn] = useState(() => window.matchMedia('(prefers-reduced-motion: reduce)').matches)
  useEffect(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    const changed = () => setOn(mq.matches)
    mq.addEventListener('change', changed)
    return () => mq.removeEventListener('change', changed)
  }, [])
  return on
}

// useBundles is the entry's bundles, and their retry.
function useBundles() {
  const [st, setSt] = useState({ data: null, error: null, tick: 0 })
  useEffect(() => {
    let live = true
    setSt((s) => ({ ...s, data: null, error: null }))
    api.get('/api/admin/bundles').then(
      (d) => live && setSt((s) => ({ ...s, data: d })),
      (e) => live && setSt((s) => ({ ...s, error: e })),
    )
    return () => {
      live = false
    }
  }, [st.tick])
  return { data: st.data, error: st.error, reload: () => setSt((s) => ({ ...s, tick: s.tick + 1 })) }
}

// useReplay is the screen's one read of the model, and its retry.
function useReplay(slug, days, admin) {
  const [st, setSt] = useState({ data: null, error: null, tick: 0 })
  useEffect(() => {
    let live = true
    setSt((s) => ({ ...s, data: null, error: null }))
    loadReplay(slug, days, { searches: admin }).then(
      (d) => live && setSt((s) => ({ ...s, data: d })),
      (e) => live && setSt((s) => ({ ...s, error: e })),
    )
    return () => {
      live = false
    }
  }, [slug, days, admin, st.tick])
  return { data: st.data, error: st.error, reload: () => setSt((s) => ({ ...s, tick: s.tick + 1 })) }
}

// ringOf places the actors on an arc near the canvas's top: the middle one
// at the arc's lowest point, the others rising to its left and right. The
// positions are made once per width and filled in place.
function ringOf(w, n) {
  const R = Math.max(6 * w, 600)
  const cy = TOP - 24 - R
  const span = Math.asin(Math.min(0.99, (w / 2 - 14) / R))
  const xy = new Float32Array(Math.max(n, 1) * 2)
  for (let j = 0; j < n; j++) {
    const a = (n > 1 ? j / (n - 1) - 0.5 : 0) * 2 * span
    xy[2 * j] = w / 2 + R * Math.sin(a)
    xy[2 * j + 1] = cy + R * Math.cos(a)
  }
  return { R, cy, span, xy }
}

// makeGround paints the stage once for a size and a scheme into a canvas of
// its own: the poster, then the base's two nebulae. A frame draws it as it
// is — no gradient is made in a frame's path.
function makeGround(w, h, slug, poster, light) {
  const ground = document.createElement('canvas')
  ground.width = Math.max(1, Math.round(w))
  ground.height = Math.max(1, Math.round(h))
  const ctx = ground.getContext('2d')
  if (ctx) skyPaint(ctx, w, h, skyOf(slug), poster, light)
  return ground
}

// ReplayFallback is the line under the controls while the engine is not on
// the stage: the Graph's own words for it, with the Replay's noun — what is
// drawn instead is the still's field, not the flat Map.
export function ReplayFallback({ reason }) {
  if (!reason) return null
  return (
    <p className="state" role="status">
      {reason === 'lost'
        ? 'The graphics context was lost; the still’s field is drawn instead.'
        : reason === 'chunk'
          ? 'The engine could not be loaded; the still’s field is drawn instead.'
          : 'The engine needs WebGL 2, which this browser does not give; the still’s field is drawn instead.'}
    </p>
  )
}

// drawRing paints the actors' ring and its marks, in the poster's ink, into
// the canvas that stands over the stage — over the still's field and the
// engine's alike. It is painted on a change alone, never in a frame's path,
// and catches no pointer: the page finds an actor under it by the same
// places.
function drawRing(canvas, r) {
  const dpr = window.devicePixelRatio || 1
  const w = canvas.width / dpr
  const h = canvas.height / dpr
  if (w < 1 || h < 1) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  const { ring, actors, under, ink, muted, body, paint, current } = r
  const cx = w / 2
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.clearRect(0, 0, w, h)
  ctx.globalAlpha = 0.3
  ctx.strokeStyle = ink
  ctx.lineWidth = 1
  ctx.beginPath()
  ctx.arc(cx, ring.cy, ring.R, Math.PI / 2 - ring.span, Math.PI / 2 + ring.span)
  ctx.stroke()
  ctx.textAlign = 'center'
  ctx.textBaseline = 'alphabetic'
  ctx.font = `11px ${body}`
  const slot = (w - 28) / Math.max(actors.length, 1)
  for (let j = 0; j < actors.length; j++) {
    const Xj = ring.xy[2 * j]
    const Yj = ring.xy[2 * j + 1]
    const here = under && under.kind === 'actor' && under.i === j
    ctx.globalAlpha = 1
    ctx.fillStyle = paint.colour(paint.light.stable, paint.chroma, actors[j].hue)
    ctx.beginPath()
    ctx.arc(Xj, Yj, 4.5, 0, TAU)
    ctx.fill()
    // The actor of the event the frame stands after keeps a ring until the
    // next event lands: the ring says whose step is on the stage.
    if (here || j === current) {
      ctx.strokeStyle = ink
      ctx.lineWidth = 1.5
      ctx.beginPath()
      ctx.arc(Xj, Yj, 8, 0, TAU)
      ctx.stroke()
    }
    if (slot >= 44) {
      ctx.fillStyle = muted
      const name = fit(ctx, actors[j].name, slot - 8)
      const half = ctx.measureText(name).width / 2
      // The ends of the ring are near the canvas's edges: their names turn inward.
      ctx.textAlign = Xj - half < 8 ? 'left' : Xj + half > w - 8 ? 'right' : 'center'
      ctx.fillText(name, Xj, Yj + 17)
      ctx.textAlign = 'center'
    }
  }
  ctx.globalAlpha = 1
}

// drawEvents paints what moves over the still: the centre a search travels
// to and what it leaves there, the rings a change leaves on a star, a
// search's rays and lights, the comets in flight. The stars and their lines
// are the still's own and the actors' ring is its canvas's. ev is the clock's
// record (replay-field.js' newEvents), read by the engine's step alike.
// Everything is passed in; it asks nothing, and nothing is made while it
// paints.
function drawEvents(canvas, r) {
  const dpr = window.devicePixelRatio || 1
  const w = canvas.width / dpr
  const h = canvas.height / dpr
  if (w < 1 || h < 1) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  const { screen, frame, under, selected, ev, centreKind, centreCount, nodes, actors, now, lit, reduced, k } = r
  const { visible } = frame
  const { ink, muted, body, paint, accent } = r.tokens
  const X = (i) => screen[i * 4]
  const Y = (i) => screen[i * 4 + 1]
  const rOf = (i) => Math.max(FLOOR, screen[i * 4 + 2])
  const before = (i) => screen[i * 4 + 3] > 0
  const cx = w / 2
  const cy = h / 2
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)

  // The centre, where a search arrives, and what the last one left there:
  // its pulse as it lands, its count when no star of its row is in the
  // frame, a hollow ring that fades when nothing was found. The next event
  // clears it.
  ctx.globalAlpha = 0.6
  ctx.strokeStyle = muted
  ctx.lineWidth = 1
  ctx.beginPath()
  ctx.arc(cx, cy, 3.5, 0, TAU)
  ctx.stroke()
  if (centreKind && ev.centre > NEVER) {
    const t = now - ev.centre
    if (t < 500) {
      ctx.globalAlpha = pulseInk(t, Boolean(ev.refined))
      ctx.strokeStyle = ink
      ctx.lineWidth = 1.5
      ctx.beginPath()
      ctx.arc(cx, cy, pulseOf(t, Boolean(ev.refined)), 0, TAU)
      ctx.stroke()
    }
    const p = clamp(t / CENTRE, 0, 1)
    if (p < 1 && centreKind !== 0) {
      ctx.globalAlpha = 1 - p
      ctx.strokeStyle = ink
      ctx.fillStyle = ink
      ctx.lineWidth = 1.5
      if (centreKind === EMPTY) {
        ctx.beginPath()
        ctx.arc(cx, cy, 6 + 14 * p, 0, TAU)
        ctx.stroke()
      } else {
        ctx.beginPath()
        ctx.arc(cx, cy, 4 + 3 * p, 0, TAU)
        ctx.fill()
        ctx.textAlign = 'left'
        ctx.font = `11px ${body}`
        ctx.fillText(`${centreCount} answered`, cx + 14, cy + 4)
      }
    }
  }

  // The stars' changes: a ring leaves a star a comet reached, travelling out
  // as the star swells, grows or shrinks under it.
  ctx.lineWidth = 1.5
  for (let i = 0; i < visible.length; i++) {
    if (!ev.flare.kind[i] || !before(i)) continue
    const p = clamp((now - ev.flare.at[i]) / CHANGE_MS, 0, 1)
    if (p >= 1) continue
    const ringOut = flareRing(rOf(i), p)
    ctx.globalAlpha = ringOut.alpha
    ctx.strokeStyle = paint.colour(paint.light.stable, paint.chroma, hueOf(nodes[i].type))
    ctx.beginPath()
    ctx.arc(X(i), Y(i), ringOut.r, 0, TAU)
    ctx.stroke()
  }

  // A search's light on a star its row kept: a ray from the centre as it
  // lights, then a ring that fades — the first of a row the brightest and
  // the longest. Under reduced motion a star the event reached keeps a light.
  ctx.lineWidth = 2
  for (let i = 0; i < visible.length; i++) {
    if (!before(i) || !visible[i]) continue
    if (ev.hit.at[i] > NEVER && now - ev.hit.at[i] < HIT) {
      const size = ev.hit.of[i]
      const t = now - ev.hit.at[i]
      const life = hitLife(ev.hit.rank[i], size)
      if (t >= 0 && t < life) {
        const colour = paint.colour(paint.light.stable, paint.chroma, hueOf(nodes[i].type))
        const q = t / life
        if (t < RAY) {
          ctx.globalAlpha = 0.5 * (1 - t / RAY)
          ctx.strokeStyle = colour
          ctx.lineWidth = 1
          ctx.beginPath()
          ctx.moveTo(cx, cy)
          ctx.lineTo(X(i), Y(i))
          ctx.stroke()
          ctx.lineWidth = 2
        }
        ctx.globalAlpha = hitAlpha(ev.hit.rank[i], size, Boolean(ev.hit.dim[i])) * (1 - q)
        ctx.strokeStyle = colour
        ctx.beginPath()
        ctx.arc(X(i), Y(i), Math.max(7, rOf(i) + 3 + 5 * q), 0, TAU)
        ctx.stroke()
      }
    }
    if (lit && lit[i]) {
      ctx.globalAlpha = 1
      ctx.strokeStyle = paint.colour(paint.light.stable, paint.chroma, hueOf(nodes[i].type))
      ctx.beginPath()
      ctx.arc(X(i), Y(i), Math.max(7, rOf(i) + 3), 0, TAU)
      ctx.stroke()
    }
    if ((under && under.kind === 'star' && under.i === i) || i === selected) {
      ctx.globalAlpha = 1
      ctx.lineWidth = i === selected ? 2 : 1.5
      ctx.strokeStyle = ink
      ctx.beginPath()
      ctx.arc(X(i), Y(i), rOf(i) + 3, 0, TAU)
      ctx.stroke()
      ctx.lineWidth = 2
    }
  }

  // The glow of a star a read asked for, in the actor's colour — until the
  // walk's next event or five seconds, whichever comes first —, and the
  // threads along the links hops took, fading over the four events after.
  ctx.lineWidth = 1.5
  const halo = ev.halo.at
  for (let i = 0; i < visible.length; i++) {
    if (!(halo[i] > NEVER) || !before(i) || !visible[i]) continue
    const a = haloAlpha(now - halo[i], k >= ev.halo.until[i], reduced)
    if (!(a > 0)) continue
    const colour = paint.colour(paint.light.stable, paint.chroma, actors[ev.halo.actor[i]].hue)
    ctx.fillStyle = colour
    ctx.strokeStyle = colour
    ctx.globalAlpha = a * 0.3
    ctx.beginPath()
    ctx.arc(X(i), Y(i), rOf(i) * 3, 0, TAU)
    ctx.fill()
    ctx.globalAlpha = a
    ctx.beginPath()
    ctx.arc(X(i), Y(i), rOf(i) * 2, 0, TAU)
    ctx.stroke()
  }
  ctx.lineWidth = 2
  const th = ev.thread
  for (let j = 0; j < THREADS; j++) {
    if (!th.live[j]) continue
    const a = threadAlpha(k - th.event[j])
    if (!(a > 0) || !before(th.a[j]) || !before(th.b[j])) continue
    ctx.globalAlpha = a
    ctx.strokeStyle = paint.colour(paint.light.stable, paint.chroma, actors[th.actor[j]].hue)
    ctx.beginPath()
    ctx.moveTo(X(th.a[j]), Y(th.a[j]))
    ctx.lineTo(X(th.b[j]), Y(th.b[j]))
    ctx.stroke()
  }

  // The comets in flight: an event on its way from an actor's mark to a
  // star, or to the centre — a head in the actor's colour and a tail behind
  // it. A comet's end is its star's place read now, so a turn never misses. A
  // beam — a read's — is straight to the star asked for, thinner and with a
  // smaller head, and to the centre for a concept the frame does not draw.
  ctx.lineCap = 'round'
  const c = ev.comets
  for (let j = 0; j < c.live.length; j++) {
    if (!c.live[j]) continue
    const beam = Boolean(c.beam[j])
    const to = c.search[j] || (beam && c.star[j] < 0) ? [cx, cy] : before(c.star[j]) ? [X(c.star[j]), Y(c.star[j])] : null
    if (!to) continue
    const p = ease(clamp((now - c.start[j]) / (c.end[j] - c.start[j]), 0, 1))
    const x = c.mark[2 * j] + (to[0] - c.mark[2 * j]) * p
    const y = c.mark[2 * j + 1] + (to[1] - c.mark[2 * j + 1]) * p
    const [tx, ty] = tailOf(p, c.mark[2 * j], c.mark[2 * j + 1], to[0], to[1])
    const colour = c.actor[j] >= 0 ? paint.colour(paint.light.stable, paint.chroma, actors[c.actor[j]].hue) : accent
    ctx.strokeStyle = colour
    ctx.lineWidth = beam ? BEAM_WIDTH : 1.5
    for (let s = 0; s < STROKES; s++) {
      const a = s / STROKES
      const b = (s + 1) / STROKES
      ctx.globalAlpha = (beam ? 1 : TAIL_ALPHA) * (1 - (s + 0.5) / STROKES)
      ctx.beginPath()
      ctx.moveTo(tx + (x - tx) * a, ty + (y - ty) * a)
      ctx.lineTo(tx + (x - tx) * b, ty + (y - ty) * b)
      ctx.stroke()
    }
    ctx.globalAlpha = 1
    ctx.fillStyle = colour
    ctx.beginPath()
    ctx.arc(x, y, beam ? BEAM_HEAD : HEAD, 0, TAU)
    ctx.fill()
  }
  ctx.lineWidth = 1.5
  ctx.globalAlpha = 1
  ctx.lineCap = 'butt'
}

// Hover says what is under the pointer, as text under the canvas.
const HOVER_HINT = 'Hover a star for its path and its last write, an actor for its name; click a star to read the concept here.'
export function Hover({ model, frame, under }) {
  if (!under) return <p className="replay-hover">{HOVER_HINT}</p>
  if (under.kind === 'actor') {
    const a = model.actors[under.i]
    // An actor the pointer rested on may be gone with the model — one agent
    // chosen, the window changed: the hint stands in its place.
    if (!a) return <p className="replay-hover">{HOVER_HINT}</p>
    return (
      <p className="replay-hover">
        <strong className="mono">{a.name}</strong> — <span className="num">{a.events}</span> events
      </p>
    )
  }
  const n = model.nodes[under.i]
  const e = model.events[frame.written[under.i]]
  return (
    <p className="replay-hover">
      <strong className="mono">{n.path}</strong> — {n.type} · version <span className="num">{frame.version[under.i]}</span> ·{' '}
      {e ? (
        <>
          {frame.hollow[under.i] ? 'deleted' : 'written'} <When at={e.at} />
        </>
      ) : (
        'last written before the log'
      )}
    </p>
  )
}

// linesOf is a star's lines as the reader shows them: the paths at the far
// end of each, by the index of the star.
function linesOf(nodes, ends, index) {
  const to = new Set()
  const from = new Set()
  for (const [a, b] of ends) {
    if (a === index) to.add(nodes[b].path)
    if (b === index) from.add(nodes[a].path)
  }
  return { to: [...to].sort(), from: [...from].sort() }
}

// Clock is the frame's date and time in the browser's zone, with When's word
// beside it.
function Clock({ at }) {
  if (!at) return <p className="replay-clock">No event in the window</p>
  const d = new Date(at)
  return (
    <p className="replay-clock">
      <time dateTime={d.toISOString()}>{d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short'})}</time>{' '}
      <When at={at} />
    </p>
  )
}

// EventRow is one event of the frame as a row: a write, a delete, a
// search — and the rows that are the list's alone (a task's, an import's).
// A row is its event's: the list moves by an event at a step and a row that
// stays is not rendered again — its event, its base and its model are the
// same objects.
const EventRow = memo(function EventRow({ slug, e, model, current }) {
  const who = e.actor >= 0 ? model.actors[e.actor].name : null
  let what
  if (e.kind === 'write') {
    what = (
      <>
        <Link className="mono" to={browseTo(slug, e.path)}>
          {e.path}
        </Link>{' '}
        to version <span className="num">{e.version}</span>
      </>
    )
  } else if (e.kind === 'delete') what = <span className="mono">{e.path}</span>
  else if (e.kind === 'read') {
    const earlier = e.hop ? model.nodes[e.hop.from] : null
    what = (
      <>
        <Link className="mono" to={browseTo(slug, e.path)}>
          {e.path}
        </Link>
        {e.hop ? ` — linked to ${earlier && (earlier.title || earlier.path)}` : ''}
      </>
    )
  } else if (e.kind === 'search') {
    what = (
      <>
        <span className="mono">{e.mode}</span> · <span className="num">{e.results}</span> answered{e.refined ? ' · refined' : ''} · <Link to="/logs">Activity</Link>
      </>
    )
  } else what = e.path ? <span className="mono">{e.path}</span> : '—'
  // The current row — the event the frame stands after, the last of the frame — is marked.
  return (
    <tr className={current ? 'is-current' : undefined} aria-current={current ? 'step' : undefined}>
      <td className="nowrap">
        <When at={e.at} />
      </td>
      <td className="mono">{e.feed || e.kind}</td>
      <td>{who || '—'}</td>
      <td>{what}</td>
    </tr>
  )
})

// WalksTable is the walks of the window: made for the model alone. A step
// of the clock changes nothing in it, so it is not rendered again at an
// event while the window plays.
const WalksTable = memo(function WalksTable({ walks, events, model }) {
  return (
    <div className="table-wrap">
      <table className="table replay-walks">
        <caption>
          The walks of the window, oldest first — an agent, its span, its searches, the documents it asked for, its hops along the links and its refined asks
          {model.walks.length > walks.length ? `; the newest ${walks.length} of ${model.walks.length}` : ''}
        </caption>
        <thead>
          <tr>
            <th scope="col">Agent</th>
            <th scope="col">From</th>
            <th scope="col">To</th>
            <th scope="col" className="num">
              Searches
            </th>
            <th scope="col" className="num">
              Documents
            </th>
            <th scope="col" className="num">
              Hops
            </th>
            <th scope="col" className="num">
              Refined asks
            </th>
          </tr>
        </thead>
        <tbody>
          {walks.map((w) => (
            <tr key={w.first}>
              <td className="mono">{model.actors[w.actor].name}</td>
              <td className="nowrap">
                <When at={events[w.first].at} />
              </td>
              <td className="nowrap">
                <When at={events[w.last].at} />
              </td>
              <td className="num">{w.searches}</td>
              <td className="num">{w.reads}</td>
              <td className="num">{w.hops}</td>
              <td className="num">{w.refined}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
})

// ReplayHelp is the paragraph under the stage. It speaks of the setting,
// the engine and the bundle's tasks — none of which an event changes — and,
// where the flat scene stands by choice, of it: what it is and what the 3D
// scene adds.
const ReplayHelp = memo(function ReplayHelp({ reduced, engineOn, flat, tasks }) {
  return (
    <p className="help">
      Space plays and pauses when the canvas has the focus; the arrow keys step by one event. A mark on the ring above is an actor: a comet carries its event to a star, or to the centre for a search — there the concepts its row kept light up in their order, the first brightest and the longest, and a hollow ring is an empty answer. A straight thin stroke is an agent asking for a document: the star asked for glows in the agent’s colour until its next move, and when it reads on along a link, the link lights for a few events; a smaller, brighter pulse is a search the same agent refined. A star glows warm where the memory was written lately. The field turns slowly until it is touched;{' '}
      {reduced ? 'under reduced motion it never turns' : 'Turn starts it again'}
      {engineOn ? '. Drag orbits the galaxy, Shift-drag or the right button pans it, the wheel zooms, and Fit shows the whole of it again; Follow frames the star of each event with its neighbourhood while the window plays, and goes back to the whole when the play ends or a pause lasts' : ''}
      {flat ? ` ${FLAT_SCENE}` : ''}.
      {tasks > 0 ? ` The ${tasks} tasks of the bundle are on the Board, and their rows are in the list alone.` : ''}
    </p>
  )
})

// Caption is the event in words over the stage: the event the clock is at —
// what happened, to what, by whom and when — one line, replaced at each
// event. At the end of the window it says the end: how many events were
// played and what the frame counts. A search says what was asked: the first
// words of its query, a text node — the card under the stage carries the whole.
// Before the first event the caption says so — «nothing replayed yet», the
// memory as the window opens — and a window with no event says that alone:
// the stage is never without a word of where the playhead stands.
export function Caption({ model, k, ended, counts }) {
  if (ended) return <p className="replay-caption is-end">{endOf(model.events.length, counts)}</p>
  const e = k >= 0 ? model.events[k] : null
  if (!e) return <p className="replay-caption is-start">{model.events.length ? 'Nothing replayed yet — the memory as the window opens. Play, or step to the first event.' : 'Nothing to replay in this window.'}</p>
  const { verb, what, who, ask } = captionOf(model, e, k)
  return (
    <p className="replay-caption">
      <strong>{verb}</strong>
      {ask && <span className="replay-ask-said">«{ask}»</span>}
      {what && <span className="mono">{what}</span>}
      {who ? ` · ${who}` : ''} · <When at={e.at} /> · {k + 1} / {model.events.length}
    </p>
  )
}

// ReplayHead is /replay: the gallery — every base a card with a still of its
// own galaxy, the whole card the way into its replay — and, under it, the
// list of the bases as text.
function ReplayHead({ me }) {
  const bundles = useBundles()
  const admin = isAdmin(me)
  return (
    <View title="Replay">
      <p className="lede">Choose a base to replay its edits and searches in order.</p>
      <ScreenSwitch screens={ACTIVITY_SCREENS} />
      <p className="help">Nothing is asked of a model here: the picture is drawn from what the log already holds.</p>
      {bundles.error && <Failure error={bundles.error} onRetry={bundles.reload} />}
      {Array.isArray(bundles.data) && bundles.data.length === 0 && (
        <p className="state">
          {admin ? (
            <>
              No bundle yet. <Link to="/tokens">New bundle</Link> makes the first. Its first concept is its first star.
            </>
          ) : (
            NO_BASE
          )}
        </p>
      )}
      {Array.isArray(bundles.data) && bundles.data.length > 0 && (
        <>
          <Gallery bundles={bundles.data} me={me} into={(slug) => `/replay/${enc(slug)}`} cover />
          <h2 className="gallery-list-title">The bases as a list</h2>
          <ul className="replay-bundles">
            {bundles.data.map((b) => (
              <li key={b.slug}>
                <Link to={`/replay/${enc(b.slug)}`} className="mono">
                  {b.slug}
                </Link>
                <span>
                  {b.title || '—'} · {b.concepts} concepts
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      {!bundles.data && !bundles.error && <Loading what="the bundles" />}
    </View>
  )
}

// useClock is the Replay's clock. A frame is the memory after an event; the
// clock moves it one event at a time while it plays, and again to any event
// when the scrubber or the buttons ask. An event starts when its comet leaves
// and lands when the comet arrives: the frame is stepped at the landing, so a
// star is born when the light reaches it. The screen opens on the frame
// before the first event. Nothing is made while the clock runs: the frame's
// arrays and the record of what stands — the comets, the stars' changes, the
// search lights (replay-field.js' newEvents) — are made once per model and
// written into; the still's paint and the engine's step read the same record.
// paint(now) is called after every step, at most thirty times a second while
// something moves, and once after a render.
//
// The field turns while the page stands — one turn in four minutes about the
// rest view — until an input stills it: a key of it, a control. «Turn»
// starts it again. On the engine the turn is the engine's own: the clock
// hands «Turn» and the inputs to it, and the pointer over the canvas holds
// the galaxy still by itself. A frame at rest — a pause, a scrub, the end —
// holds the lights of the event it stands after until a play begins. Under
// reduced motion nothing flies, nothing fades and nothing turns: an event
// lands at once, and the star it reached keeps a light through a play until
// the next event.
function useClock(model, reduced, paintRef, places) {
  const [, setStamp] = useState(0)
  const ref = useRef(null)
  if (!ref.current || ref.current.model !== model) {
    const ev = newEvents(model.nodes.length)
    // The actors' hues, made once for the model: the engine makes their
    // colours once for the record.
    ev.actors = { hue: model.actors.map((a) => a.hue) }
    ref.current = {
      model,
      frame: resetFrame(model, newFrame(model), OPEN),
      ev,
      k: OPEN,
      playing: false,
      // The pace is the window's own: its count of events over sixty.
      speed: speedsOf(model.events.length)[1],
      // Whether the camera follows the action («Follow»), when it last went
      // back to the rest view on a pause, and when the end began to hold.
      // lastBegun: the last event was begun by a Next — the end holds from its
      // landing, as it does when a play reached it; a scrub holds nothing.
      follow: false,
      restTimer: 0,
      holdAt: 0,
      lastBegun: false,
      // Whether a landing was out of order — a later event, whatever its
      // star, landed before it: at rest, when the last comet lands, the frame
      // is built again in order.
      disordered: false,
      // Whether the frame held its event's lights at the last settle, and of
      // which event: a change of either marks the lights again.
      held: null,
      litK: -1,
      next: null,
      raf: 0,
      last: 0,
      // A render stood in the loop's own pass: it paints with the step.
      inside: false,
      again: false,
      // What the last search left on the centre: a count, or a hollow ring.
      centreKind: 0,
      centreCount: 0,
      // The still's turn: the azimuth the field stands at, when the turn
      // began, and whether it runs.
      azimuth: REST[0],
      turnAt: 0,
      turning: false,
      shown: null,
    }
  }
  const C = ref.current
  const E = C.ev
  // The clock's play stands in its record too: the engine reads it there — it
  // makes its effects' programs in a frame at rest alone (graph3d/engine.js:
  // warmDue) — and reads it again in the frame it draws, so a play begun after
  // that frame was asked for is seen.
  const play = (on) => {
    C.playing = on
    E.playing = on ? 1 : 0
  }
  // Under reduced motion a read's glow keeps until the walk's next event, and never fades by the clock.
  E.calm = reduced ? 1 : 0
  const { events, ends } = model

  // The figures, the scrubber and the canvas's name are the frame's, and they
  // stand in the page where the step stands: the render announce asks for is
  // flushed at once. Asked for at the default lane, a render is React's to
  // defer, and a busy thread — a slow renderer, a large galaxy — holds it
  // back frame after frame: the stage, painted by the clock, ran ahead of the
  // figures beside it.
  const announce = () => {
    const now = `${C.k}·${C.frame.k}·${C.playing}·${C.speed}·${C.turning}·${C.follow}`
    if (C.shown === now) return
    C.shown = now
    flushSync(() => setStamp((n) => n + 1))
  }
  const moving = (now) => {
    const kind = E.flare.kind
    for (let i = 0; i < kind.length; i++) if (kind[i] && now - E.flare.at[i] < CHANGE_MS) return true
    if (C.centreKind && E.centre > NEVER && now - E.centre < CENTRE) return true
    // A light not yet begun is in the future; one begun lives under HIT.
    const since = now - HIT
    const at = E.hit.at
    for (let i = 0; i < at.length; i++) if (at[i] > since) return true
    // A read's glow, while the walk's next event has not begun and its time is not out.
    const glow = E.halo.at
    for (let i = 0; i < glow.length; i++) if (glow[i] > NEVER && C.k < E.halo.until[i] && now - glow[i] < GLOW_MS) return true
    return false
  }
  // reach lights what a search answered: its stars that are in the frame,
  // in their order — the first the brightest and the longest. A row with no
  // star there, or an empty answer, lights the centre alone. at is NEVER
  // when the light is still.
  const reach = (e, at) => {
    const n = e.hits.length
    const stagger = hitStagger(n)
    // A refined ask: the hits it shares with the earlier search keep their
    // light, the rest dim — and a still light keeps the shared alone.
    const shared = e.refined ? e.refined.shared : null
    let seen = 0
    for (let j = 0; j < n; j++) {
      const i = e.hits[j]
      if (!C.frame.visible[i]) continue
      const keep = !shared || shared.includes(j)
      if (at === NEVER) {
        if (keep) E.lit[i] = 1
      } else {
        E.hit.at[i] = at + seen * stagger
        E.hit.rank[i] = j
        E.hit.of[i] = n
        E.hit.dim[i] = keep ? 0 : 1
      }
      seen++
    }
    E.centre = at
    E.refined = shared ? 1 : 0
    C.centreKind = !e.results ? EMPTY : seen ? 0 : COUNT
    C.centreCount = e.results
  }
  // light marks the stars an event reached, as a frame at rest holds them
  // until the next event.
  const light = (e) => {
    E.lit.fill(0)
    if (e.star >= 0) E.lit[e.star] = 1
    if (e.kind === 'search') reach(e, NEVER)
  }
  // settle holds, on a frame that holds its lights, those of the event the
  // frame stands after — the newest landed — and darkens all on a frame that
  // does not. It is read where the clock stands or moves: at every step, and
  // at a pause, a scrub and a hidden tab, where no step may follow.
  const settle = () => {
    const hold = lightsHeld(C.playing, reduced)
    if (hold === C.held && C.litK === C.frame.k) return
    C.held = hold
    C.litK = C.frame.k
    E.lit.fill(0)
    if (hold && C.frame.k >= 0) light(events[C.frame.k])
  }
  // asked is a read landed: the star it asked for keeps a glow in the
  // actor's colour until the walk's next event, and a hop lights the link
  // between the two stars — a thread, fading over the four events after. The
  // clock may have moved past the read while its beam flew, so both count
  // from the later of the read and its landing. A thread whose fade is over
  // gives its slot; none, the first does. A star the frame does not draw —
  // born later in the window — glows nothing, and a hop lights its link only
  // when the link is on the stage (the frame's lines).
  const asked = (e, who, now, i) => {
    const at = Math.max(i, C.k)
    if (e.star >= 0 && C.frame.visible[e.star]) {
      E.halo.at[e.star] = now
      E.halo.actor[e.star] = who
      E.halo.until[e.star] = Math.max(e.glowUntil ?? events.length, at + 1)
    }
    if (e.hop === undefined || !C.frame.lines[e.hop.link]) return
    const t = E.thread
    let j = 0
    while (j < THREADS && t.live[j] && C.k - t.event[j] < HOP_FADE) j++
    if (j >= THREADS) j = 0
    const [a, b] = ends[e.hop.link]
    t.live[j] = 1
    t.event[j] = at
    t.a[j] = a
    t.b[j] = b
    t.actor[j] = e.actor
  }
  // apply lands an event at once — under reduced motion, or when no comet
  // is free: the frame steps, and the star it reached is the newest landed.
  // It is the newest event begun, so its landing is never out of order.
  const apply = (i, e) => {
    landEvent(model, C.frame, e, i, E.landed)
    if (reduced) light(e)
  }
  // land ends a comet: the event steps when the comet carried it, and the
  // star it reached flares — a birth grows, a write swells. A landing out of
  // order — a later event landed first, of its star or of none — changes no
  // star when a later event of the star has outrun it; its comet and its flare
  // are kept, and the frame is set in order when the flights are over.
  const land = (j, now) => {
    const c = E.comets
    c.live[j] = 0
    const i = c.event[j]
    const e = events[i]
    if (landEvent(model, C.frame, e, i, E.landed)) C.disordered = true
    if (c.search[j]) return reach(e, now)
    if (c.beam[j]) return asked(e, c.actor[j], now, c.event[j])
    if (c.star[j] < 0 || reduced) return
    E.flare.at[c.star[j]] = now
    E.flare.kind[c.star[j]] = e.kind === 'delete' ? DELETE : model.born[c.star[j]] === i ? BIRTH : WRITE
  }
  // launch starts one comet of event i between two places: the actor's mark
  // — x, y in the canvas's pixels, and the actor (-1: nobody's) — and its
  // star, or the centre for a search. The end is read at every paint, so
  // only where it leaves is kept. A free slot is taken; none, and the event
  // lands at once.
  const launch = (i, now, from, star, search = false, beam = false) => {
    const c = E.comets
    const j = c.live.indexOf(0)
    if (j < 0 || !from) return false
    c.live[j] = 1
    c.event[j] = i
    c.star[j] = star
    c.search[j] = search ? 1 : 0
    c.beam[j] = beam ? 1 : 0
    c.mark[2 * j] = from[0]
    c.mark[2 * j + 1] = from[1]
    c.actor[j] = from[3]
    c.start[j] = now
    c.end[j] = now + FLIGHT_MS
    return true
  }
  // followTo frames an event's star with its neighbourhood, as a star opened
  // is framed and without the reader; a search frames the centre — the
  // linked stars' ball, which the rest view frames. What is framed is
  // followOf's, pure: an event with no star of its own frames nothing. The
  // engine's alone: on the still's field nothing follows, and nothing follows
  // under reduced motion, where «Follow» is not.
  const followTo = (e) => {
    const engine = places.current.engine
    if (!engine || !C.follow || !e || reduced) return
    const frame = followOf(e, places.current.ends, places.current.core, places.current.star)
    if (frame) engine.frame(frame)
  }
  // back returns the camera to the rest view: the whole galaxy again, eased
  // as the engine's glide — a straight fit where no star is linked.
  const back = () => {
    clearTimeout(C.restTimer)
    C.restTimer = 0
    const engine = places.current.engine
    if (!engine) return
    if (places.current.core.length) engine.frame(places.current.core)
    else engine.fit()
  }
  // restLater returns the camera to the rest view after a pause of HOLD_MS,
  // while the action is followed. unhold forgets the end's hold and a pause
  // that waits: a play, a step or a scrub does.
  const restLater = () => {
    clearTimeout(C.restTimer)
    C.restTimer = 0
    if (C.follow && places.current.engine) C.restTimer = setTimeout(back, HOLD_MS)
  }
  const unhold = () => {
    clearTimeout(C.restTimer)
    C.restTimer = 0
    C.holdAt = 0
    C.lastBegun = false
  }
  // begin starts an event: its comet leaves, or the event lands at once —
  // under reduced motion, when no comet is free, or when it has nowhere to go.
  const begin = (i, now) => {
    const e = events[i]
    // The record's count is the newest event begun: a glow's end and a thread's fade count from it.
    E.k = i
    followTo(e)
    // A search's comet reaches the centre, and what it answered lights then.
    if (e.kind === 'search') {
      if (reduced) return apply(i, e)
      if (!launch(i, now, places.current.from(e), -1, true)) {
        apply(i, e)
        reach(e, now)
      }
      return
    }
    // A read is a beam: straight to the star asked for — or to the centre
    // when the frame does not draw it —, and the star glows when it lands.
    if (e.kind === 'read') {
      if (reduced || !launch(i, now, places.current.from(e), beamStar(e.star, Boolean(places.current.star(e.star))), false, true)) {
        apply(i, e)
        asked(e, e.actor, now, i)
      }
      return
    }
    if (reduced || (e.kind !== 'write' && e.kind !== 'delete')) {
      apply(i, e)
      return
    }
    if (!places.current.star(e.star) || !launch(i, now, places.current.from(e), e.star)) apply(i, e)
  }
  // reorder builds the frame again in order after the last event begun, as
  // the scrubber builds it — one pass, at rest only: the clock stands still
  // and the flights are over. The glow of a star is by its last write, and the
  // event of that write is its own, wherever the comets landed among the
  // others.
  const reorder = () => {
    C.disordered = false
    resetFrame(model, C.frame, C.k)
  }
  const step = (now) => {
    if (C.playing && C.next === null) C.next = now
    if (C.playing) {
      while (C.next <= now && C.k + 1 < events.length) {
        C.k++
        begin(C.k, now)
        C.next += 1000 / C.speed
      }
    }
    const live = E.comets.live
    for (let j = 0; j < live.length; j++) if (live[j] && now >= E.comets.end[j]) land(j, now)
    // The end of the events pauses, once the last comet has landed, and the
    // frame holds its two seconds with its glow cooling — reached by a play
    // or by a Next on the last event, never by a scrub.
    if (holdsOf(events.length, C.k, C.playing, C.lastBegun, live.indexOf(1) >= 0)) {
      play(false)
      C.lastBegun = false
      C.holdAt = now
    }
    // At rest — a pause, the end — the frame is the in-order one: it is built
    // again when the last comet lands.
    if (C.disordered && !C.playing && live.indexOf(1) < 0) reorder()
    // The end has held: the clock is at rest, and a camera that followed the
    // action is back at the rest view.
    if (C.holdAt && now - C.holdAt >= HOLD_MS) {
      C.holdAt = 0
      if (C.follow) back()
    }
    settle()
    announce()
  }
  const busy = (now) => C.playing || C.turning || E.comets.live.indexOf(1) >= 0 || (C.holdAt > 0 && now - C.holdAt < HOLD_MS) || moving(now)
  const loop = (now) => {
    C.raf = 0
    C.inside = true
    try {
      step(now)
      // A render that stood in this pass — the announce is flushed where it
      // is asked — paints with it, whatever the gap.
      if (C.again || now - C.last >= GAP) {
        C.again = false
        C.last = now
        paintRef.current(now)
      }
    } finally {
      C.inside = false
    }
    if (busy(now)) C.raf = requestAnimationFrame(loop)
  }
  const wake = () => {
    // Inside the loop a render's wake is the loop's own: it paints after the
    // step, and no second loop begins beside the first.
    if (C.inside) {
      C.again = true
      return
    }
    if (C.raf) return
    C.last = performance.now() - GAP
    C.raf = requestAnimationFrame(loop)
  }
  // angle is the still's camera now: the rest view, turned by the azimuth
  // that stands.
  const angle = (now) => [C.azimuth + (C.turning ? turnOf(now - C.turnAt)[0] : 0), REST[1]]
  // turn starts the turn again: the engine's where it stands on the stage,
  // else the still's. still ends it where it stands: a key or a control does.
  const turn = () => {
    if (reduced) return
    if (places.current.engine) return places.current.engine.turn()
    C.azimuth = angle(performance.now())[0] % TAU
    C.turnAt = performance.now()
    C.turning = true
    wake()
  }
  const still = () => {
    if (places.current.engine) return places.current.engine.input?.()
    if (!C.turning) return
    C.azimuth = angle(performance.now())[0] % TAU
    C.turning = false
    wake()
  }
  // drop puts the frame after event k: the comets in flight are forgotten.
  const drop = (k) => {
    unhold()
    E.comets.live.fill(0)
    E.flare.kind.fill(0)
    E.hit.at.fill(NEVER)
    E.centre = NEVER
    E.refined = 0
    E.halo.at.fill(NEVER)
    E.halo.until.fill(-1)
    E.thread.live.fill(0)
    E.k = k
    E.landed.fill(-1)
    C.disordered = false
    resetFrame(model, C.frame, k)
    C.k = k
    C.centreKind = 0
    // The frame is already after event k: its lights are held, and the event
    // is not stepped a second time. Under reduced motion a read's glow is set
    // as its landing sets it.
    settle()
    if (reduced && k >= 0 && events[k].kind === 'read') asked(events[k], events[k].actor, performance.now(), k)
    // A frame the scrubber or a button went to is followed as an event is;
    // the frame before the first event takes a following camera home.
    if (k >= 0) followTo(events[k])
    else if (C.follow) back()
    wake()
  }
  const landAll = (now) => {
    const live = E.comets.live
    for (let j = 0; j < live.length; j++) if (live[j]) land(j, now)
    // The flights over: the frame is set in order before the next event
    // begins.
    if (C.disordered) reorder()
  }

  const toggle = () => {
    if (!events.length) return
    still()
    // A play at the end starts over.
    if (!C.playing && C.k + 1 >= events.length) drop(OPEN)
    play(!C.playing)
    settle()
    if (C.playing) {
      unhold()
      C.next = null
      wake()
    } else {
      // A pause that lasts returns a following camera to the rest view.
      restLater()
      announce()
    }
  }
  const goTo = (k) => {
    still()
    play(false)
    drop(clamp(k, -1, events.length - 1))
    announce()
  }
  const next = () => {
    if (C.k + 1 >= events.length) return
    still()
    landAll(performance.now())
    unhold()
    play(false)
    C.k++
    // The last event, begun here: the end holds once its comet is down.
    C.lastBegun = C.k + 1 >= events.length
    begin(C.k, performance.now())
    wake()
  }
  const prev = () => goTo(C.k - 1)
  // follow is «Follow»: pressed, the camera frames the star of the event the
  // frame stands after and of every event to come; pressed again, it goes
  // back to the rest view at once.
  const follow = () => {
    C.follow = !C.follow
    if (C.follow) followTo(events[C.k])
    else back()
    announce()
  }
  const setSpeed = (speed) => {
    still()
    C.speed = speed
    if (C.playing && C.next !== null) C.next = Math.min(C.next, performance.now() + 1000 / speed)
    announce()
  }
  // state writes what the frame says of its stars into the arrays the stage
  // reads: seen, hollow, grown and glowing by the frame, warm by the clock —
  // a star a comet reached turns to a white-warm and returns over the
  // change's time — and the search lights.
  const state = (now, out) => {
    const { frame } = C
    warmthOf(frame, out.glow)
    for (let i = 0; i < frame.visible.length; i++) {
      out.seen[i] = frame.visible[i]
      const kind = E.flare.kind[i]
      const p = kind ? clamp((now - E.flare.at[i]) / CHANGE_MS, 0, 1) : 1
      out.hollow[i] = frame.hollow[i] && !(kind === DELETE && p < 1)
      out.grow[i] = kind && p < 1 ? flareOf(kind, p) : 1
      out.warm[i] = kind && p < 1 ? 1 - p : 0
      // A search's light: the halo glows while the star lights, the first of
      // a row the most; a star the event reached keeps its light under
      // reduced motion and on a frame at rest.
      if (E.hit.at[i] > NEVER && now - E.hit.at[i] < HIT) {
        const t = now - E.hit.at[i]
        const life = hitLife(E.hit.rank[i], E.hit.of[i])
        if (t >= 0 && t < life) out.glow[i] = Math.max(out.glow[i], 1 + (WARM - 1) * hitAlpha(E.hit.rank[i], E.hit.of[i]) * (1 - t / life))
      }
      if (E.lit[i]) {
        out.glow[i] = WARM
        out.warm[i] = 1
      }
    }
  }

  // A hidden tab stops the clock: nothing advances while nobody sees it.
  useEffect(() => {
    const hidden = () => {
      if (document.hidden) {
        play(false)
        settle()
        announce()
      }
    }
    document.addEventListener('visibilitychange', hidden)
    return () => {
      document.removeEventListener('visibilitychange', hidden)
    }
  }, [C])
  // Under reduced motion the field never turns, and nothing follows: «Follow»
  // goes off with the change — the camera is back at the rest view at once
  // and the return of a pause is forgotten.
  useEffect(() => {
    still()
    if (reduced && C.follow) {
      C.follow = false
      back()
      announce()
    }
  }, [reduced, C])
  // A clock that goes takes its pause's return with it: left, the timer would
  // read the next engine and frame it, the next clock following nothing.
  useEffect(() => () => {
    if (C.raf) cancelAnimationFrame(C.raf)
    C.raf = 0
    clearTimeout(C.restTimer)
    C.restTimer = 0
  }, [C])

  return {
    C,
    E,
    frame: C.frame,
    k: C.k,
    applied: C.frame.k,
    playing: C.playing,
    turning: C.turning,
    speed: C.speed,
    centreKind: () => C.centreKind,
    centreCount: () => C.centreCount,
    lit: E.lit,
    angle,
    state,
    toggle,
    goTo,
    next,
    prev,
    turn,
    still,
    setSpeed,
    follow,
    followOn: C.follow,
    ended: endedOf(events.length, C.playing, C.frame.k + 1, E.comets.live.indexOf(1) >= 0),
    wake,
  }
}

// ReplayLegend names the marks a person tells apart on the stage — a link, a
// search's hit, a document asked for, a read on along a link — each with its
// swatch, and says when a line comes on the stage: from the step that draws
// both its ends, never before. The swatches are the CSS's: no inline style.
// A hit's is a ring in the foreground's ink — on the stage the ring is the
// document's own colour, which the text says — never the search's blue.
export function ReplayLegend() {
  return (
    <ul className="replay-legend" aria-label="What the stage draws">
      <li>
        <i className="is-link" aria-hidden="true" />
        A link between two documents — on the stage from the step that draws both of its ends
      </li>
      <li>
        <i className="is-hit" aria-hidden="true" />
        A search’s hit — ringed in its document’s colour
      </li>
      <li>
        <i className="is-read" aria-hidden="true" />
        A document an agent asked for, in the agent’s colour
      </li>
      <li>
        <i className="is-hop" aria-hidden="true" />A read on along a link
      </li>
    </ul>
  )
}

// Controls is the clock's: Play or Pause, the speed — half the pace, the
// pace and four times it, each named by its events a second, and under them
// the window's length at the speed chosen —, the scrubber across the events,
// Previous and Next; Turn, which starts the slow turn of the field at rest
// again; Fit, on the engine, the whole galaxy again as the rest view frames
// it; and Follow, beside Turn on the engine and never under reduced motion,
// which frames the action while the window plays. pressed and can are how
// the engine's «Turn» stands.
export function Controls({ slug, clock, events, at, reduced, engine, pressed, can, fit, player }) {
  const n = events.length
  const speeds = speedsOf(n)
  // The strip under the scrubber is by event: a column a share of the log,
  // green for the writes, blue for the searches, orange where a search found
  // nothing — the misses «Next empty search» visits in turn — and a pointer
  // resting on a column reads its steps: which events, and what they are.
  const strip = useMemo(() => eventStrip(events), [events])
  // The column's name is the input's title: the input covers the strip —
  // both stand in the one grid area, and the input is the taller —, so a
  // title on the bars was never under the pointer. It is set by where the
  // pointer rests on the input, read against the strip's own box, and
  // cleared when the pointer leaves; the input's click and drag are its own.
  const stripBox = useRef(null)
  const overColumn = (e) => {
    const box = stripBox.current ? stripBox.current.getBoundingClientRect() : null
    const j = box ? columnAt(e.clientX - box.left, box.width, strip.bars.length) : -1
    e.currentTarget.title = j < 0 ? '' : strip.labels[j]
  }
  const leaveColumn = (e) => {
    e.currentTarget.title = ''
  }
  // Full screen is the player's: the element `player` names holds the stage,
  // the reader of a star and these controls, so none of them is left outside
  // the browser's top layer. The button stands where the browser has the
  // Fullscreen API; a second press leaves full screen.
  const [expanded, setExpanded] = useState(false)
  useEffect(() => {
    if (!player) return undefined
    const change = () => setExpanded(document.fullscreenElement === player.current)
    document.addEventListener('fullscreenchange', change)
    return () => document.removeEventListener('fullscreenchange', change)
  }, [player])
  const expand = () => {
    if (expanded) document.exitFullscreen().catch(() => {})
    else player.current.requestFullscreen().catch(() => {})
  }
  return (
    <div className="replay-controls">
      <div className="replay-buttons">
        <button type="button" onClick={clock.toggle}>
          {clock.playing ? 'Pause' : 'Play'}
        </button>
        <button type="button" onClick={clock.prev} disabled={clock.k < 0}>
          Previous
        </button>
        <button type="button" onClick={clock.next} disabled={clock.k + 1 >= n}>
          Next
        </button>
        {strip.misses.length > 0 && (
          <button type="button" className="replay-miss" onClick={() => clock.goTo(nextMiss(strip.misses, clock.k))}>
            Next empty search
          </button>
        )}
        {engine && (
          <button type="button" onClick={fit}>
            Fit
          </button>
        )}
        {engine && !reduced && (
          <button type="button" onClick={clock.follow} aria-pressed={clock.followOn}>
            Follow
          </button>
        )}
        {!reduced && (
          <button type="button" onClick={clock.turn} aria-pressed={engine ? pressed : clock.turning} disabled={engine && !can}>
            Turn
          </button>
        )}
      </div>
      <fieldset className="replay-speed">
        <legend>Speed</legend>
        {speeds.map((s) => (
          <label key={s}>
            <input type="radio" name={`replay-speed-${slug}`} value={s} checked={clock.speed === s} onChange={() => clock.setSpeed(s)} /> {nameOf(s)}
          </label>
        ))}
        <p className="replay-length">The window plays in {saidOf(lengthOf(n, clock.speed))}</p>
      </fieldset>
      <label className="replay-scrub">
        <span>Event</span>
        {strip.bars.length > 0 && (
          <span className="replay-strip" aria-hidden="true" ref={stripBox}>
            {strip.bars.map((kind, i) => (
              <i key={i} className={kind} data-ahead={(i + 0.5) * n > (clock.k + 1) * strip.bars.length} />
            ))}
          </span>
        )}
        <input type="range" min={-1} max={Math.max(n - 1, 0)} step={1} value={Math.min(clock.k, Math.max(n - 1, 0))} aria-valuetext={at ? new Date(at).toLocaleString() : 'the start'} onChange={(e) => clock.goTo(Number(e.target.value))} onPointerMove={overColumn} onPointerLeave={leaveColumn} />
      </label>
      {player && document.fullscreenEnabled && (
        <button type="button" className="replay-expand" onClick={expand} aria-label={expanded ? 'Exit full screen' : 'Full screen'} title={expanded ? 'Exit full screen' : 'Full screen'}>
          {icon(expanded ? 'shrink' : 'expand')}
        </button>
      )}
    </div>
  )
}

// AgentSelect is the filter by agent, beside the Window select: «all agents»
// — the default — or one of the model's actors, the busiest first: a token by
// its name, the console's own searches, the writes without an actor. The
// choice is the page's memory — no storage, no address — and the model of it
// is the Replay's alone: the reads are the window's, whatever is chosen.
export const AgentSelect = memo(function AgentSelect({ choices, value, onChange }) {
  return (
    <label className="replay-window replay-agent">
      Agent{' '}
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value={NO_AGENT}>{ALL_AGENTS}</option>
        {choices.map((a) => (
          <option key={a.name} value={a.name}>
            {a.name}
          </option>
        ))}
      </select>
    </label>
  )
})

// SceneSelect is the choice of the stage, after the Agent select: «3D», the
// engine — the default — or «2D», the still's field with the same events, for
// a machine without WebGL. The choice is the page's memory, as the Window's
// and the Agent's are; it shows the scene that stands, so «2D» while the
// engine's answer forces the still's field, whatever was chosen.
export const SceneSelect = memo(function SceneSelect({ value, onChange }) {
  return (
    <label className="replay-window replay-scene">
      Scene{' '}
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value={SCENE_3D}>{SCENE_NAMES[SCENE_3D]}</option>
        <option value={SCENE_2D}>{SCENE_NAMES[SCENE_2D]}</option>
      </select>
    </label>
  )
})

// Replay is /replay/<slug>: the stage — the engine's once its layout is at
// rest, the still's field until then, wherever WebGL 2 is refused or lost,
// and while 2D is chosen —, its clock and controls, the list.
function Replay({ slug, admin }) {
  const [days, setDays] = useState(30)
  // The agent chosen is the page's memory, as the Window is; a window that
  // does not carry it shows «all agents».
  const [agent, setAgent] = useState(NO_AGENT)
  const q = useReplay(slug, days, admin)
  // The filter is the model's, made for the choice alone: the window's model
  // with one actor's events alone, in their order — and with «all agents» that
  // model itself. The clock is made for the model it is given, so the choice
  // begins the window again; the field, its layout and the engine stand.
  const model = useMemo(() => agentModel(q.data, agent), [q.data, agent])
  // The choices are the window's actors, made for its model alone — a stable
  // prop for the control while the clock renders at an event.
  const choices = useMemo(() => agentChoices(q.data), [q.data])
  const choice = choices.some((a) => a.name === agent) ? agent : NO_AGENT
  // The scene chosen is the page's memory too: 3D, the engine — the default —
  // or 2D, the still's field for a machine without WebGL. The stage that
  // stands is derived from it and the engine's answer below, by replay-flat.js.
  const [scene, setScene] = useState(SCENE_3D)
  // A choice at the select forgets the engine's answer: «3D» asks the engine
  // again — a second refusal is told by its line again — and «2D» stands the
  // still's field, where no line stands.
  const chooseScene = (value) => {
    const next = choseScene(value)
    setScene(next.scene)
    setFallback(next.fallback)
  }
  const [layout, setLayout] = useState(null) // { positions }: the still's stars at rest, or { failed }
  const [layTick, setLayTick] = useState(0)
  const [box, setBox] = useState({ w: 0, h: 0 })
  const [under, setUnder] = useState(null)
  // A choice made by the keyboard leaves the pointer where it rested — over
  // an actor of the window: it is let go in the same render as the model of
  // one actor comes, whose actors are fewer.
  const chooseAgent = (name) => {
    setUnder(null)
    setAgent(name)
  }
  const [selected, setSelected] = useState(null)
  const canvasRef = useRef(null) // the still's canvas
  const stageRef = useRef(null) // the engine's canvas, over the still's
  const ringRef = useRef(null) // the actors' ring, a canvas over the stage
  const player = useRef(null) // what full screen shows: the stage, the reader of a star and the controls
  const layer = useRef(null) // the engine's written layer
  const engineRef = useRef(null) // the engine, once its chunk stands
  const progressRef = useRef(null)
  const ringPaint = useRef(null) // the actors' colours, read once for the ring's canvas
  const line = useRef(null) // the worker's line of layouts
  const field = useRef(null) // what a paint keeps between two frames
  const hovered = useRef(-1) // the star the engine finds under the pointer
  const onActor = useRef(false) // the pointer is on an actor's mark
  const [fallback, setFallback] = useState(null) // 'webgl', 'lost' or 'chunk': the still's field stands, and the line says why
  const [loading, setLoading] = useState(false)
  const [phase, setPhase] = useState(null) // the engine's layout: 'running', 'rest' or 'failed'
  const [turn, setTurn] = useState({ pressed: false, can: false })
  const [schemeTick, setSchemeTick] = useState(0) // the scheme changed: the ring is painted again
  const reduced = useReducedMotion()

  const nodes = model ? model.nodes : []
  const ends = model ? model.ends : []
  const actors = model ? model.actors : []
  const events = model ? model.events : []
  const ring = useMemo(() => ringOf(box.w, actors.length), [box.w, actors.length])
  const selectedIndex = selected ? nodes.findIndex((n) => n.path === selected) : -1
  const star = selectedIndex >= 0 ? nodes[selectedIndex] : null
  const drawn = nodes.length > 0
  const laid = Boolean(layout && layout.positions && layout.positions.length === nodes.length * 3)
  // The route opens on the engine unless the person chose 2D or the engine
  // sent the page back to the still. The engine stands on the stage once its
  // layout is at rest, and leaves it for a lost context or a 2D chosen: the
  // still's field is drawn then. In 2D the engine's effect returns before its
  // import: no chunk, no renderer, no context.
  const three = drawn && stageOf(scene, fallback) === ENGINE
  const engineOn = Boolean(engineRef.current && phase === 'rest' && !fallback)
  // The flat scene stands by the person's choice — the Help says it; by the
  // engine's answer, the line under the controls does.
  const flat = scene === SCENE_2D
  const engineNow = useRef(false)
  engineNow.current = engineOn

  // The painter and the comets' places read the render through refs: the
  // clock's loop outlives a render, and what it reads is the latest.
  const paintRef = useRef(() => {})
  paintRef.current = (now) => {
    const S = clock0.E.stars
    clock0.state(now, S)
    // The engine's stage: the frame's state and the clock's record are handed
    // to it between two frames, and a frame is asked for there.
    if (engineNow.current && engineRef.current) {
      engineRef.current.state(S)
      engineRef.current.replay(clock0.E)
      return
    }
    const canvas = canvasRef.current
    const ctx = canvas && canvas.getContext('2d')
    if (!ctx || !layout || !layout.positions || !box.w) return
    const dpr = window.devicePixelRatio || 1
    const width = canvas.width / dpr
    const height = canvas.height / dpr
    if (width < 1 || height < 1) return
    const positions = layout.positions
    // What a paint keeps: the sizes, the frame's bounds and the screen's
    // buffer — made once a size, a layout or a graph.
    if (!field.current || field.current.width !== width || field.current.height !== height || field.current.positions !== positions || field.current.ends !== ends) {
      const islands = islandsOf(nodes.length, ends)
      field.current = {
        width,
        height,
        positions,
        ends,
        islands,
        radii: sizesOf(nodes, positions, islands, width, height),
        fit: frameOf(positions, islands, width, height).fit,
        screen: new Float32Array(nodes.length * 4),
        ground: null,
        poster: null,
      }
    }
    const F = field.current
    // The ground — the poster and the two nebulae — is made once for a size
    // and a scheme: the poster's colour names the scheme, and the canvas's
    // tokens are read again when the scheme changes.
    const poster = tokenOf(canvas, '--poster')
    if (F.poster !== poster) {
      F.poster = poster
      F.ground = makeGround(width, height, slug, poster, parseFloat(tokenOf(canvas, '--sky-light-l')) || 0)
    }
    stillOf(positions, F.islands, F.radii, width, height, clock0.angle(now), F.screen)
    paintStill(ctx, { nodes, ends, screen: F.screen, fit: F.fit, width, height, dpr, ground: F.ground, seen: S.seen, lines: clock0.frame.lines, hollow: S.hollow, grow: S.grow, glow: S.glow })
    if (!paintOf.current) paintOf.current = starPaint(ctx)
    drawEvents(canvas, {
      screen: F.screen,
      frame: clock0.frame,
      under,
      selected: selectedIndex,
      ev: clock0.E,
      centreKind: clock0.C.centreKind,
      centreCount: clock0.C.centreCount,
      nodes,
      actors,
      now,
      lit: clock0.E.lit,
      reduced,
      k: clock0.k,
      tokens: { ink: tokenOf(canvas, '--poster-ink'), muted: tokenOf(canvas, '--poster-muted'), body: tokenOf(canvas, '--font-body'), paint: paintOf.current, accent: paintOf.current.accent },
    })
  }
  const paintOf = useRef(null)
  // A comet leaves the actor's mark and reaches a star, or the centre: on the
  // still the place of its end is read at every paint, from the places the
  // still projected; on the engine every star of the graph is a place.
  const places = useRef({ from: () => null, star: () => null, engine: null, ends: [], core: [] })
  // The linked stars: what a camera following the action frames for a search.
  const core = useMemo(() => coreOf(ends, nodes.length), [ends, nodes.length])
  places.current = {
    engine: engineNow.current ? engineRef.current : null,
    ends,
    core,
    star: (i) => {
      if (engineNow.current) return i >= 0 && i < nodes.length
      const s = field.current && field.current.screen
      return s && s[i * 4 + 3] > 0 ? [s[i * 4], s[i * 4 + 1]] : null
    },
    from: (e) => {
      const j = e.actor
      if (j < 0) return [box.w / 2, TOP + 12, 0, -1]
      return [ring.xy[2 * j], ring.xy[2 * j + 1], 0, j]
    },
  }
  // The clock is made for the model alone; while the model is not there it
  // is made for an empty one, and draws nothing.
  const clock0 = useClock(model || NOTHING, reduced, paintRef, places)
  const clock = model ? clock0 : null

  // The size of the canvas follows its box; a change repaints. The dark
  // scheme repaints too, under a ground made again.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return undefined
    const size = () => {
      const dpr = window.devicePixelRatio || 1
      canvas.width = Math.max(1, Math.round(canvas.clientWidth * dpr))
      canvas.height = Math.max(1, Math.round(canvas.clientHeight * dpr))
      setBox({ w: canvas.width / dpr, h: canvas.height / dpr })
      clock0.wake()
    }
    size()
    const ro = new ResizeObserver(size)
    ro.observe(canvas)
    const dark = window.matchMedia('(prefers-color-scheme: dark)')
    // The ring's colours are the scheme's: it is painted again when it changes.
    const changed = () => {
      paintOf.current = null
      ringPaint.current = null
      if (field.current) field.current.poster = null
      setSchemeTick((t) => t + 1)
      clock0.wake()
    }
    dark.addEventListener('change', changed)
    return () => {
      ro.disconnect()
      dark.removeEventListener('change', changed)
    }
  }, [Boolean(model)])

  // The actors' ring is painted on a change alone, into the canvas over the
  // stage: when its box, its actors, the mark under the pointer or the scheme
  // changes — a render the clock flushes at an event changes none of them, and
  // asked for none. Its colours are read from the canvas at the paint, after
  // the page's own paint of the scheme.
  useEffect(() => {
    const canvas = ringRef.current
    if (!canvas || !box.w || !model) return
    const dpr = window.devicePixelRatio || 1
    const w = Math.max(1, Math.round(box.w * dpr))
    const h = Math.max(1, Math.round(box.h * dpr))
    if (canvas.width !== w) canvas.width = w
    if (canvas.height !== h) canvas.height = h
    if (!ringPaint.current) ringPaint.current = starPaint(canvas.getContext('2d'))
    drawRing(canvas, { ring, actors, under, current: clock0.frame.event >= 0 && model.events[clock0.frame.event] ? model.events[clock0.frame.event].actor : -1, ink: tokenOf(canvas, '--poster-ink'), muted: tokenOf(canvas, '--poster-muted'), body: tokenOf(canvas, '--font-body'), paint: ringPaint.current })
  }, [ring, actors, under, box, model, schemeTick, clock0.frame.event])

  // The still's layout: the house's own, in the module worker — the
  // positions at rest alone, posted once. Nothing is laid out in the page's
  // thread.
  useEffect(() => {
    if (!line.current) line.current = newLine({ make: () => new Worker(new URL('./graph3d/layout-worker.js', import.meta.url), { type: 'module' }) })
    return () => line.current?.stop()
  }, [])
  useEffect(() => {
    setLayout(null)
    setSelected(null)
    if (nodes.length === 0) return undefined
    const pairs = new Int32Array(ends.length * 2)
    ends.forEach(([a, b], i) => {
      pairs[i * 2] = a
      pairs[i * 2 + 1] = b
    })
    let live = true
    line.current.lay(0, nodes.length, pairs).then(
      (positions) => live && setLayout({ positions }),
      () => live && setLayout({ failed: true }),
    )
    return () => {
      live = false
    }
  }, [nodes, ends, layTick])
  // The still's field turns from the first moment it stands at rest; the
  // engine's turns of itself when it is at rest. Its canvas waits over the
  // still's, kept out of sight by its class — never hidden by attribute: a
  // canvas without a box is out of view to the engine, and no frame of its
  // layout would ever be taken, so it would never come to rest.
  useEffect(() => {
    if (layout && !layout.failed) clock0.turn()
  }, [layout])

  // The engine: its chunk is loaded the first time the model is drawn, the
  // scene is made on the canvas over the still's, and the graph — the ghosts
  // are nodes already — is handed to it: it lays it out in its own worker
  // and tells the page when it is at rest. A hover is quiet here — no card,
  // nothing dimmed: the page has its own line under the stage — and a star
  // not yet born is under no pointer. A click opens the reader.
  useEffect(() => {
    if (!three || !stageRef.current || !layer.current) return undefined
    let live = true
    let engine = null
    setLoading(true)
    setPhase(null)
    import('./graph3d/engine.js').then(
      ({ createGraph }) => {
        if (!live) return
        setLoading(false)
        const preference = window.matchMedia('(prefers-reduced-motion: reduce)')
        const syncMotion = () => engine.motion(!preference.matches)
        engine = createGraph(stageRef.current, layer.current, {
          quiet: true,
          onHover: (i) => {
            hovered.current = i
            if (!onActor.current) setUnder(i >= 0 ? { kind: 'star', i } : null)
          },
          onOpen: (i) => {
            if (!onActor.current) setSelected(i >= 0 && nodes[i] && !nodes[i].ghost ? nodes[i].path : null)
          },
          onPhase: (at) => {
            setPhase(at)
            // The engine's stage takes the turn from the still's, and the frame is handed to it at once.
            if (at === 'rest') {
              clock0.C.turning = false
              clock0.wake()
            }
          },
          progress: (f) => {
            if (progressRef.current) progressRef.current.textContent = `${Math.min(99, Math.round(100 * f))} %`
          },
          onFallback: setFallback,
          onTurn: (pressed, can) => setTurn((t) => (t.pressed === pressed && t.can === can ? t : { pressed, can })),
          facts: (i) => `${nodes[i].type} · version ${clock0.frame.version[i]}`,
        })
        engineRef.current = engine
        engine.nodes(nodes, ends, slug)
        syncMotion()
        preference.addEventListener('change', syncMotion)
        engine.untie = () => preference.removeEventListener('change', syncMotion)
      },
      () => live && setFallback('chunk'),
    )
    return () => {
      live = false
      engine?.untie?.()
      engine?.dispose()
      engineRef.current = null
      clock0.C.follow = false // the camera that followed was the engine's
      // A pause's return would read the engine that comes next: forgotten.
      clearTimeout(clock0.C.restTimer)
      clock0.C.restTimer = 0
      setLoading(false)
      setPhase(null)
      setTurn({ pressed: false, can: false })
    }
  }, [three, nodes, ends])
  // The star opened: its accent ring and its lines, as the Graph's. Asked on
  // a change alone: a render while the clock runs is no change of it.
  useEffect(() => {
    engineRef.current?.select(selectedIndex)
  }, [selectedIndex, engineOn])

  // Paint after every render.
  useEffect(() => clock0.wake())

  const pointOf = (e) => {
    const rect = e.currentTarget.getBoundingClientRect()
    return [e.clientX - rect.left, e.clientY - rect.top]
  }
  const actorAt = (px, py, pad = 0) => {
    for (let j = 0; j < actors.length; j++) {
      if (Math.hypot(ring.xy[2 * j] - px, ring.xy[2 * j + 1] - py) <= 9 + pad) return j
    }
    return -1
  }
  // A click is given one pixel more than the hover: its coordinates are whole
  // pixels and the pointer's are not, so it is asked up to one pixel from where
  // the pointer hovered.
  const hit = (px, py, pad = 0) => {
    const j = actorAt(px, py, pad)
    if (j >= 0) return { kind: 'actor', i: j }
    const F = field.current
    if (!F || !clock) return null
    const i = hitAt(F.screen, px, py, clock.frame.visible, pad)
    return i >= 0 ? { kind: 'star', i } : null
  }
  // The still's canvas: the pointer names a star, and stills the field.
  const move = (e) => {
    if (!clock) return
    clock.still()
    const [px, py] = pointOf(e)
    setUnder(hit(px, py))
  }
  const click = (e) => {
    if (!clock) return
    clock.still()
    const [px, py] = pointOf(e)
    const u = hit(px, py, 1)
    // A deleted concept has nothing to read; a click on empty space closes
    // what a click opened.
    setSelected(u && u.kind === 'star' && !nodes[u.i].ghost ? nodes[u.i].path : null)
  }
  // The engine's canvas: the pointer does not turn the galaxy — the engine
  // holds it while the pointer is over the canvas — and an actor's mark is
  // found under it by the ring's places; a star's hover is the engine's own.
  const overStage = (e) => {
    const [px, py] = pointOf(e)
    const j = actorAt(px, py)
    onActor.current = j >= 0
    setUnder(j >= 0 ? { kind: 'actor', i: j } : hovered.current >= 0 ? { kind: 'star', i: hovered.current } : null)
  }
  const leaveStage = () => {
    onActor.current = false
    hovered.current = -1
    setUnder(null)
  }
  const close = () => {
    setSelected(null)
    const canvas = engineNow.current ? stageRef.current : canvasRef.current
    if (canvas) canvas.focus()
  }
  const key = (e) => {
    if (!clock) return
    if (e.key === ' ' || e.key === 'Spacebar') {
      e.preventDefault()
      clock.toggle()
    } else if (e.key === 'ArrowLeft') {
      e.preventDefault()
      clock.prev()
    } else if (e.key === 'ArrowRight') {
      e.preventDefault()
      clock.next()
    } else clock.still()
  }
  const fit = () => engineRef.current?.fit()

  // The event the frame stands after is the one that landed last — the
  // frame's own record, never its count (replay-data.js: listedEvents): while
  // comets fly, a row that lands at once steps the count past a write still in
  // flight, and by the count the time, the canvas's name and the list would
  // name the write while the actors' ring names the row. The list ends at
  // that event and its last row is the current one.
  const frame = clock ? clock.frame : null
  const landed = frame ? frame.event : -1
  const at = landed >= 0 ? events[landed].at : null
  const listed = listedEvents(events, landed, LISTED)
  const figures = figuresOf(frame)
  const label = `Replay of ${slug}, after event ${landed + 1} of ${events.length}${at ? `, at ${new Date(at).toLocaleString()}` : ''}: ${frame ? drawnCount(frame) : 0} stars drawn, ${figures.writes} writes, ${figures.reads} requests, ${figures.searches} searches.`
  // The walks of the window, oldest first: the newest LISTED at most — the
  // same array for the same model, so the table under the stage is held.
  const walks = useMemo(() => (model ? (model.walks || []).slice(-LISTED) : []), [model])
  // The opened star's lines are its own: made again for the star alone, not
  // at an event — the reader is not rendered again while the window plays.
  const lines = useMemo(() => (star ? linesOf(nodes, ends, selectedIndex) : null), [star, nodes, ends, selectedIndex])
  // The search on stage is the latest search at or before the event that
  // landed last, in its walk; at the end of the window it is the window's
  // last search. It is the frame's own record of the event, never its count,
  // which a row applied while a search's comet is in flight steps to the
  // search, whose card waits for its landing. The card's «fetched» marks are
  // the reads that have landed — by the same rule. The card's props change
  // when the search changes and when a read lands, so under a search the
  // card renders at its events alone, never per frame.
  const ended = Boolean(clock && clock.ended)
  const landings = frame ? frame.landings : -1
  const search = useMemo(() => (model ? searchLanded(model, landed, ended) : -1), [model, landed, ended])
  const ask = useMemo(() => (search >= 0 && model ? askOf(model, search) : null), [model, search])
  // The same array stands while no mark moved: the rows are a memo component.
  const lastFetched = useRef(null)
  const fetched = useMemo(() => {
    const next = ask && frame ? fetchedOf(ask, frame) : null
    const last = lastFetched.current
    if (next && last && next.length === last.length && next.every((on, j) => on === last[j])) return last
    lastFetched.current = next
    return next
  }, [ask, frame, landings])
  const preparing = three && (loading || phase === 'running' || phase === 'failed')
  return (
    <View title={`Replay · ${slug}`}>
      <p className="lede">Step through changes and search results for this bundle.</p>
      <ScreenSwitch screens={ACTIVITY_SCREENS} />
      {q.error && <Failure error={q.error} onRetry={q.reload} />}
      {!model && !q.error && <Loading what="the logs of the bundle" />}
      {model && (
        <>
          <div className="state-actions replay-filters">
            <label className="replay-window">
              Window{' '}
              <select
                value={days}
                onChange={(e) => {
                  setSelected(null)
                  setDays(Number(e.target.value))
                }}
              >
                <option value={30}>30 days</option>
                <option value={90}>90 days</option>
                <option value={0}>all</option>
              </select>
            </label>
            <AgentSelect choices={choices} value={choice} onChange={chooseAgent} />
            <SceneSelect value={shownScene(scene, fallback)} onChange={chooseScene} />
            <ReplayExport slug={slug} days={days} clock={clock} stage={engineOn ? stageOf(scene, fallback) : null} still={canvasRef} engine={stageRef} box={box} events={events.length} />
          </div>
          {model.noSearches && (
            <p className="state">
              The query log is the whole installation&apos;s, a user is not answered it: the writes alone are played here.
            </p>
          )}
          {model.noJournal && (
            <p className="state">
              The journal is not answered to this session: the documents asked for are not played here.
            </p>
          )}
          {((model.cut && (model.cut.changes || model.cut.queries || model.cut.journal)) || model.truncated) && (
            <p className="state">
              Played on the newest the logs answer at once
              {model.truncated ? ` — and the ${nodes.length} most linked of ${nodes.length + model.leftOut} stars; ${model.leftOut} are left out` : ''}.
            </p>
          )}
          {!drawn && (
            <p className="state">
              Nothing to draw: this bundle has no current or deprecated concept
              {model.tasks > 0 ? ` — its ${model.tasks} tasks are on the Board` : ''}.
            </p>
          )}
          {drawn && layout && layout.failed && !three && (
            <p className="state" role="status">
              The stars were not laid out.{' '}
              <button type="button" className="btn btn-quiet" onClick={() => setLayTick((t) => t + 1)}>
                Retry
              </button>
            </p>
          )}
          {drawn && !(layout && layout.failed && !three) && (
            <>
              <div className="replay-player" ref={player}>
                <div className="replay-bar">
                  <Clock at={at} />
                  <dl className="replay-counts">
                    <Figure term="Writes" value={figures.writes} />
                    <Figure term="Requests" value={figures.reads} />
                    <Figure term="Searches" value={figures.searches} />
                    <Figure term="Empty answers" value={figures.empty} />
                  </dl>
                </div>
                <Controls slug={slug} clock={clock} events={events} at={at} reduced={reduced} engine={engineOn} pressed={turn.pressed} can={turn.can} fit={fit} player={player} />
                {fallback && <ReplayFallback reason={fallback} />}
                <div className={`map-split${star ? ' has-reader' : ''}`}>
                  <div className="replay-stage">
                    <canvas ref={canvasRef} className="replay-canvas" role="img" tabIndex={engineOn ? -1 : 0} aria-label={label} onPointerMove={move} onPointerLeave={() => setUnder(null)} onClick={click} onKeyDown={key} />
                    {three && (
                      <canvas
                        ref={stageRef}
                        className={`replay-canvas graph-canvas replay-engine${engineOn ? ' is-on' : ''}`}
                        role="img"
                        tabIndex={engineOn ? 0 : -1}
                        aria-label={label}
                        onPointerMove={overStage}
                        onPointerLeave={leaveStage}
                        onKeyDown={key}
                      />
                    )}
                    {three && <div ref={layer} className={clock.playing ? 'graph-labels is-playing' : 'graph-labels'} aria-hidden="true" />}
                    {/* What a search left at the centre on the engine: its count when no star of its row is in the frame, a hollow ring when nothing was found. The still draws both into its canvas. */}
                    {engineOn && clock.E.centre > NEVER && clock.C.centreKind === COUNT && (
                      <span key={`count-${clock.applied}`} className="replay-centre is-count">
                        <span className="num">{clock.C.centreCount}</span> answered
                      </span>
                    )}
                    {engineOn && clock.E.centre > NEVER && clock.C.centreKind === EMPTY && <span key={`empty-${clock.applied}`} className="replay-centre is-empty" aria-hidden="true" />}
                    <canvas ref={ringRef} className="replay-canvas replay-ring" aria-hidden="true" />
                    <Caption model={model} k={clock.k} ended={clock.ended} counts={figures} />
                    {(preparing || !laid) && (
                      <p className="replay-progress" role="status">
                        {preparing ? (
                          loading ? (
                            'Preparing the engine…'
                          ) : phase === 'failed' ? (
                            'The layout did not run on the engine; the still’s field is drawn.'
                          ) : (
                            <>
                              Laying out <span className="num">{nodes.length}</span> stars on the engine… <span ref={progressRef}>0 %</span>
                            </>
                          )
                        ) : (
                          <>
                            Laying out <span className="num">{nodes.length}</span> stars…
                          </>
                        )}
                      </p>
                    )}
                  </div>
                  {star && <StarReader key={star.path} slug={slug} path={star.path} star={star} lines={lines} onClose={close} onOpen={setSelected} />}
                </div>
                <ReplayLegend />
              </div>
              <Hover model={model} frame={frame} under={under} />
              {ask && <ReplayAsk key={ask.search} slug={slug} model={model} ask={ask} fetched={fetched} />}
              <ReplayHelp reduced={reduced} engineOn={engineOn} flat={flat} tasks={model.tasks} />
              <div className="table-wrap">
                <table className="table replay-events">
                  <caption>The last {listed.length} events of the frame, oldest first — the whole window holds {events.length}</caption>
                  <thead>
                    <tr>
                      <th scope="col">When</th>
                      <th scope="col">Event</th>
                      <th scope="col">Actor</th>
                      <th scope="col">What</th>
                    </tr>
                  </thead>
                  <tbody>
                    {listed.map((e, i) => (
                      <EventRow key={landed - listed.length + 1 + i} slug={slug} e={e} model={model} current={i === listed.length - 1} />
                    ))}
                  </tbody>
                </table>
              </div>
              {walks.length > 0 && model.cut && <WalksTable walks={walks} events={events} model={model} />}
            </>
          )}
        </>
      )}
    </View>
  )
}

// ReplayScreen is the section's screen: /replay (the bases) or /replay/<slug>.
export default function ReplayScreen({ route, me }) {
  const part = route.split('/')[2]
  let slug = ''
  try {
    slug = part ? decodeURIComponent(part) : ''
  } catch {
    slug = ''
  }
  const admin = isAdmin(me)
  // A base the session is not given is never asked: the line says so, with
  // the way back (docs/roles.md).
  if (slug && levelOn(me, slug) === null)
    return (
      <View title={`Replay · ${slug}`}>
        <ScreenSwitch screens={ACTIVITY_SCREENS} />
        <p className="state" role="status">
          {notGiven(slug)} <Link to="/replay">Every base</Link>.
        </p>
      </View>
    )
  return slug ? <Replay key={slug} slug={slug} admin={admin} /> : <ReplayHead me={me} />
}
