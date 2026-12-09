// The Replay: a bundle's concepts as the Map draws them, played over the
// change feed, the episode log and the query log. Routes: /replay (the
// bundles) and /replay/<slug>.
//
// A frame is «the memory after event k». A memory's time is bursts and quiet
// weeks, so the clock walks the events: the scrubber is their order and the
// date beside it is the event's own. What moves is an event, and nothing
// else — the layout is at rest before anything is drawn, and no model is
// called. The picture reads what the admin API answers, identifiers and
// counters; a query's text is never drawn. The list under the canvas is the
// same frame as text.
import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { StarReader } from './map.jsx'
import { browseTo } from './reader.jsx'
import { Link } from './router.jsx'
import { ACTIVITY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { TAU, clamp, drawStar, fit, fitLayout, hueOf, newLayout, radiusOf, starAt, starPaint, tick } from './stars.js'
import { Failure, Figure, Loading, View, When } from './ui.jsx'
import { HIT, applyEvent, hitAlpha, hitLife, hitStagger, loadReplay, newFrame, onBand, resetFrame } from './replay-data.js'
import './replay.css'

const enc = encodeURIComponent
const tokenOf = (canvas, name) => getComputedStyle(canvas).getPropertyValue(name).trim()
// The canvas's bands, in the page's pixels: the actors' ring above the
// field, the log band under it.
const TOP = 56
const BAND = 34
const INSET = { top: TOP, bottom: BAND }
// The list under the canvas holds this many events of the frame.
const LISTED = 20
// The clock's speeds, in events a second.
const SPEEDS = [2, 8, 32]
// An orb's flight, and how long a change is drawn: a birth growing, a
// write's light, a delete's fade, a note's square arriving on the band.
const FLIGHT = 440
const EFFECT = 520
// What a search leaves on the centre: a count beside it, a hollow ring that
// fades when nothing was found. A star's ray from the centre when a search
// lights it.
const CENTRE = 700
const RAY = 260
// The orbs in flight at once; an event that finds none free lands at once.
const ORBS = 96
const NEVER = -1e12
// The model before the logs are read: nothing to draw, nothing to step.
const NOTHING = Object.freeze({ nodes: [], events: [], band: [], born: [], waiting: [] })
// A star's change after an event lands: its birth, a write, a delete.
const BIRTH = 1
const WRITE = 2
const DELETE = 3
// A consolidation's light on a star the note was written into.
const LIGHT = 4
// A search's light on the centre: its count, or a hollow ring for an empty
// answer.
const COUNT = 1
const EMPTY = 2
const ease = (p) => 1 - (1 - p) ** 3
// drawnCount is the stars a frame draws.
const drawnCount = (frame) => frame.visible.reduce((sum, v) => sum + v, 0)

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
function useReplay(slug, days) {
  const [st, setSt] = useState({ data: null, error: null, tick: 0 })
  useEffect(() => {
    let live = true
    setSt((s) => ({ ...s, data: null, error: null }))
    loadReplay(slug, days).then(
      (d) => live && setSt((s) => ({ ...s, data: d })),
      (e) => live && setSt((s) => ({ ...s, error: e })),
    )
    return () => {
      live = false
    }
  }, [slug, days, st.tick])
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

// bandOf is a note's square on the log band: its centre and its side, by its
// place among the band's notes — the oldest at the left. A band that holds
// many packs them; the square is never larger than the slot.
function bandOf(w, h, n, j) {
  const slot = Math.min(16, (w - 24) / Math.max(n, 1))
  return { x: (w - slot * n) / 2 + slot * (j + 0.5), y: h - BAND / 2, s: Math.max(2, Math.min(7, slot - 4)) }
}

// drawReplay paints a frame: the actors' ring, the lines between the stars
// that are drawn, the stars (a deleted one a hollow ring), the centre a
// search travels to and what it leaves there, the log band with its notes —
// filled while one waits, an outline once it is consolidated. Everything is
// passed in; it asks nothing, and nothing is made while it paints.
function drawReplay(canvas, r) {
  const dpr = window.devicePixelRatio || 1
  const w = canvas.width / dpr
  const h = canvas.height / dpr
  if (w < 1 || h < 1) return
  const ctx = canvas.getContext('2d')
  const paint = r.paint || starPaint(ctx)
  const fg = tokenOf(canvas, '--color-fg')
  const muted = tokenOf(canvas, '--color-muted')
  const body = tokenOf(canvas, '--font-body')
  const { nodes, ends, pos, view, frame, actors, ring, band, bandFxAt, lit, under, selected, fx, flights, hitAt, hitRank, hitOf, centre, now } = r
  const { visible, hollow } = frame
  const halo = (X, Y, r, p, hue) => {
    ctx.globalAlpha = 0.7 * (1 - p)
    ctx.strokeStyle = paint.colour(paint.light.stable, paint.chroma, hue)
    ctx.lineWidth = 1.5
    ctx.beginPath()
    ctx.arc(X, Y, r + 2 + 6 * p, 0, TAU)
    ctx.stroke()
  }
  const sx = (i) => pos.x[i] * view.k + view.tx
  const sy = (i) => pos.y[i] * view.k + view.ty
  ctx.clearRect(0, 0, w, h)

  // The lines: between two stars of the frame.
  ctx.lineWidth = 1
  ctx.strokeStyle = fg
  ctx.globalAlpha = 0.1
  ctx.beginPath()
  for (const [a, b] of ends) {
    if (!visible[a] || !visible[b]) continue
    ctx.moveTo(sx(a), sy(a))
    ctx.lineTo(sx(b), sy(b))
  }
  ctx.stroke()

  // The centre, where a search arrives, and what the last one left there:
  // its count when no star of its row is in the frame, a hollow ring that
  // fades when nothing was found. Still, it is the next event that clears it.
  const cx = w / 2
  const cy = (TOP + h - BAND) / 2
  ctx.globalAlpha = 0.6
  ctx.strokeStyle = muted
  ctx.beginPath()
  ctx.arc(cx, cy, 3.5, 0, TAU)
  ctx.stroke()
  if (centre.kind) {
    const p = centre.at > NEVER ? clamp((now - centre.at) / CENTRE, 0, 1) : 0
    if (p < 1) {
      ctx.globalAlpha = 1 - p
      ctx.strokeStyle = fg
      ctx.fillStyle = fg
      ctx.lineWidth = 1.5
      if (centre.kind === EMPTY) {
        ctx.beginPath()
        ctx.arc(cx, cy, 6 + 14 * p, 0, TAU)
        ctx.stroke()
      } else {
        ctx.beginPath()
        ctx.arc(cx, cy, 4 + 3 * p, 0, TAU)
        ctx.fill()
        ctx.textAlign = 'left'
        ctx.font = `11px ${body}`
        ctx.fillText(`${centre.count} answered`, cx + 14, cy + 4)
      }
      ctx.globalAlpha = 1
    }
  }

  // The actors' ring and its marks.
  ctx.globalAlpha = 0.3
  ctx.beginPath()
  ctx.arc(cx, ring.cy, ring.R, Math.PI / 2 - ring.span, Math.PI / 2 + ring.span)
  ctx.stroke()
  ctx.textAlign = 'center'
  ctx.textBaseline = 'alphabetic'
  ctx.font = `11px ${body}`
  const slot = (w - 28) / Math.max(actors.length, 1)
  for (let j = 0; j < actors.length; j++) {
    const X = ring.xy[2 * j]
    const Y = ring.xy[2 * j + 1]
    const here = under && under.kind === 'actor' && under.i === j
    ctx.globalAlpha = 1
    ctx.fillStyle = paint.colour(paint.light.stable, paint.chroma, actors[j].hue)
    ctx.beginPath()
    ctx.arc(X, Y, 4.5, 0, TAU)
    ctx.fill()
    if (here) {
      ctx.strokeStyle = fg
      ctx.lineWidth = 1.5
      ctx.beginPath()
      ctx.arc(X, Y, 8, 0, TAU)
      ctx.stroke()
    }
    if (slot >= 44) {
      ctx.fillStyle = muted
      const name = fit(ctx, actors[j].name, slot - 8)
      const half = ctx.measureText(name).width / 2
      // The ends of the ring are near the canvas's edges: their names turn inward.
      ctx.textAlign = X - half < 8 ? 'left' : X + half > w - 8 ? 'right' : 'center'
      ctx.fillText(name, X, Y + 17)
      ctx.textAlign = 'center'
    }
  }

  // The log band.
  ctx.globalAlpha = 0.5
  ctx.strokeStyle = muted
  ctx.lineWidth = 1
  ctx.beginPath()
  ctx.moveTo(12, h - BAND + 0.5)
  ctx.lineTo(w - 12, h - BAND + 0.5)
  ctx.stroke()
  for (let j = 0; j < band.length; j++) {
    const { x, y, s } = bandOf(w, h, band.length, j)
    // A note's square grows into its place when the note arrives.
    const grew = bandFxAt[j] > NEVER ? ease(clamp((now - bandFxAt[j]) / EFFECT, 0, 1)) : 1
    const side = s * grew
    if (frame.onBand[j]) {
      ctx.globalAlpha = 0.75
      ctx.fillStyle = fg
      ctx.fillRect(x - side / 2, y - side / 2, side, side)
    } else {
      ctx.globalAlpha = 0.7
      ctx.strokeStyle = muted
      ctx.strokeRect(x - s / 2 + 0.5, y - s / 2 + 0.5, s - 1, s - 1)
    }
  }

  // The stars, each as its last change left it: a birth grows from nothing,
  // a write swells and keeps a light, a delete fades into the hollow ring.
  ctx.globalAlpha = 1
  for (let i = 0; i < nodes.length; i++) {
    if (!visible[i]) continue
    const n = nodes[i]
    const r0 = radiusOf(n)
    const X = sx(i)
    const Y = sy(i)
    const kind = fx.fxKind[i]
    const p = kind ? clamp((now - fx.fxAt[i]) / EFFECT, 0, 1) : 1
    if (kind === BIRTH) {
      drawStar(ctx, n, X, Y, r0 * ease(p), paint)
      halo(X, Y, r0, p, hueOf(n.type))
    } else if (kind === WRITE && p < 1) {
      drawStar(ctx, n, X, Y, r0 * (1 + 0.3 * (1 - p)), paint)
      halo(X, Y, r0, p, hueOf(n.type))
    } else if (kind === LIGHT && p < 1) {
      drawStar(ctx, n, X, Y, r0, paint, Boolean(hollow[i]))
      halo(X, Y, r0, p, hueOf(n.type))
    } else if (kind === DELETE && p < 1) {
      ctx.globalAlpha = 1 - p
      drawStar(ctx, n, X, Y, r0, paint)
      ctx.globalAlpha = p
      drawStar(ctx, n, X, Y, r0, paint, true)
      ctx.globalAlpha = 1
    } else drawStar(ctx, n, X, Y, r0, paint, Boolean(hollow[i]))
    // A search's light on a star its row kept: a ray from the centre as it
    // lights, then a glow that fades — the first of a row the brightest and
    // the longest.
    if (hitAt[i] > NEVER && now - hitAt[i] < HIT) {
      const size = hitOf[i]
      const t = now - hitAt[i]
      const life = hitLife(hitRank[i], size)
      if (t >= 0 && t < life) {
        const colour = paint.colour(paint.light.stable, paint.chroma, hueOf(nodes[i].type))
        const q = t / life
        if (t < RAY) {
          ctx.globalAlpha = 0.5 * (1 - t / RAY)
          ctx.strokeStyle = colour
          ctx.lineWidth = 1
          ctx.beginPath()
          ctx.moveTo(cx, cy)
          ctx.lineTo(X, Y)
          ctx.stroke()
        }
        ctx.globalAlpha = hitAlpha(hitRank[i], size) * (1 - q)
        ctx.strokeStyle = colour
        ctx.lineWidth = 2
        ctx.beginPath()
        ctx.arc(X, Y, r0 + 3 + 5 * q, 0, TAU)
        ctx.stroke()
        ctx.globalAlpha = 1
      }
    }
    // Under reduced motion a star the event reached keeps a light.
    if (lit && lit[i]) {
      ctx.strokeStyle = paint.colour(paint.light.stable, paint.chroma, hueOf(n.type))
      ctx.lineWidth = 2
      ctx.beginPath()
      ctx.arc(X, Y, r0 + 3, 0, TAU)
      ctx.stroke()
    }
    if ((under && under.kind === 'star' && under.i === i) || i === selected) {
      ctx.lineWidth = i === selected ? 2 : 1.5
      ctx.strokeStyle = fg
      ctx.beginPath()
      ctx.arc(X, Y, r0 + 3, 0, TAU)
      ctx.stroke()
    }
  }

  // The orbs in flight: an event on its way from an actor to a star.
  for (let j = 0; j < flights.length; j++) {
    const f = flights[j]
    if (!f.live) continue
    const p = ease(clamp((now - f.start) / (f.end - f.start), 0, 1))
    const x = f.x0 + (f.x1 - f.x0) * p
    const y = f.y0 + (f.y1 - f.y0) * p
    ctx.globalAlpha = 0.35
    ctx.strokeStyle = f.colour
    ctx.lineWidth = 1.5
    ctx.beginPath()
    ctx.moveTo(f.x0 + (f.x1 - f.x0) * Math.max(0, p - 0.18), f.y0 + (f.y1 - f.y0) * Math.max(0, p - 0.18))
    ctx.lineTo(x, y)
    ctx.stroke()
    ctx.globalAlpha = 1
    ctx.fillStyle = f.colour
    ctx.beginPath()
    ctx.arc(x, y, 3.2, 0, TAU)
    ctx.fill()
  }
  ctx.globalAlpha = 1
}

// Hover says what is under the pointer, as text under the canvas.
function Hover({ model, frame, under }) {
  if (!under) return <p className="replay-hover">Hover a star for its path and its last write, an actor for its name; click a star to read the concept here.</p>
  if (under.kind === 'actor') {
    const a = model.actors[under.i]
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

// EventRow is one event of the frame as a row: a write, a delete, a note, a
// search — and the rows that are the list's alone (a task's, an import's).
function EventRow({ slug, e, model, frame }) {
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
  else if (e.kind === 'note' || e.kind === 'consolidate') {
    what = (
      <>
        note <span className="num">{e.note}</span> ·{' '}
        {e.kind === 'consolidate' ? (
          <>
            consolidated into <span className="num">{e.to.length}</span> {e.to.length === 1 ? 'concept' : 'concepts'}
          </>
        ) : onBand(frame, e.note) ? (
          'waiting'
        ) : (
          'consolidated'
        )}
      </>
    )
  } else if (e.kind === 'search') {
    what = (
      <>
        <span className="mono">{e.mode}</span> · <span className="num">{e.results}</span> answered · <Link to="/logs">Activity</Link>
      </>
    )
  } else what = e.path ? <span className="mono">{e.path}</span> : '—'
  return (
    <tr>
      <td className="nowrap">
        <When at={e.at} />
      </td>
      <td className="mono">{e.feed || e.kind}</td>
      <td>{who || '—'}</td>
      <td>{what}</td>
    </tr>
  )
}

// ReplayHead is /replay: the bundles, a replay each.
function ReplayHead() {
  const bundles = useBundles()
  return (
    <View title="Replay">
      <p className="lede">How the memory works, played back: a bundle&apos;s concepts as stars, and over them its writes, its notes and its searches, one event at a time.</p>
      <ScreenSwitch screens={ACTIVITY_SCREENS} />
      <p className="help">Nothing is asked of a model here: the picture is drawn from what the log already holds.</p>
      {bundles.error && <Failure error={bundles.error} onRetry={bundles.reload} />}
      {Array.isArray(bundles.data) && bundles.data.length === 0 && (
        <p className="state">No bundle yet. One is made behind a token that may — through memory_put, or the admin API&apos;s POST /bundles; its first concept is its first star.</p>
      )}
      {Array.isArray(bundles.data) && bundles.data.length > 0 && (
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
      )}
      {!bundles.data && !bundles.error && <Loading what="the bundles" />}
    </View>
  )
}

// useClock is the Replay's clock. A frame is the memory after an event; the
// clock moves it one event at a time while it plays, and again to any event
// when the scrubber or the buttons ask. An event starts when its orb leaves
// and lands when the orb arrives: the frame is stepped at the landing, so a
// star is born when the light reaches it. Nothing is made while the clock
// runs: the frame's arrays, the orbs and the stars' changes are made once
// per model. paint(now) is called after every step.
//
// Under reduced motion nothing flies and nothing fades: an event lands at
// once, and the star it reached keeps a light until the next event.
function useClock(model, reduced, paintRef, places) {
  const [, setStamp] = useState(0)
  const ref = useRef(null)
  if (!ref.current || ref.current.model !== model) {
    ref.current = {
      model,
      frame: resetFrame(model, newFrame(model), model.events.length - 1),
      k: model.events.length - 1,
      playing: false,
      speed: SPEEDS[1],
      next: null,
      raf: 0,
      flights: Array.from({ length: ORBS }, () => ({ live: false })),
      fxAt: new Float64Array(model.nodes.length).fill(NEVER),
      fxKind: new Uint8Array(model.nodes.length),
      bandFxAt: new Float64Array(model.band.length).fill(NEVER),
      lit: new Uint8Array(model.nodes.length),
      // A search's light on each star: when it began, its place in the row
      // and the row's size; and what the last search left on the centre.
      hitAt: new Float64Array(model.nodes.length).fill(NEVER),
      hitRank: new Uint16Array(model.nodes.length),
      hitOf: new Uint16Array(model.nodes.length),
      centre: { at: NEVER, kind: 0, count: 0 },
      shown: null,
    }
  }
  const C = ref.current
  const { events } = model

  const announce = () => {
    const now = `${C.k}·${C.frame.k}·${C.playing}·${C.speed}`
    if (C.shown !== now) {
      C.shown = now
      setStamp((n) => n + 1)
    }
  }
  const moving = (now) => {
    for (let i = 0; i < C.fxKind.length; i++) if (C.fxKind[i] && now - C.fxAt[i] < EFFECT) return true
    for (let j = 0; j < C.bandFxAt.length; j++) if (C.bandFxAt[j] > NEVER && now - C.bandFxAt[j] < EFFECT) return true
    if (C.centre.kind && C.centre.at > NEVER && now - C.centre.at < CENTRE) return true
    // A light not yet begun is in the future; one begun lives under HIT.
    const since = now - HIT
    for (let i = 0; i < C.hitAt.length; i++) if (C.hitAt[i] > since) return true
    return false
  }
  // reach lights what a search answered: its stars that are in the frame,
  // in their order — the first the brightest and the longest. A row with no
  // star there, or an empty answer, lights the centre alone. at is NEVER
  // when the light is still.
  const reach = (e, at) => {
    const n = e.hits.length
    const stagger = hitStagger(n)
    let seen = 0
    for (let j = 0; j < n; j++) {
      const i = e.hits[j]
      if (!C.frame.visible[i]) continue
      if (reduced) C.lit[i] = 1
      else {
        C.hitAt[i] = at + seen * stagger
        C.hitRank[i] = j
        C.hitOf[i] = n
      }
      seen++
    }
    C.centre.at = at
    C.centre.kind = !e.results ? EMPTY : seen ? 0 : COUNT
    C.centre.count = e.results
  }
  // light marks the stars an event reached: under reduced motion they keep
  // a light until the next event.
  const light = (e) => {
    C.lit.fill(0)
    if (e.star !== undefined) C.lit[e.star] = 1
    for (const i of e.to || []) C.lit[i] = 1
    if (e.kind === 'search') reach(e, NEVER)
  }
  // apply steps the frame by an event that has landed.
  const apply = (e) => {
    applyEvent(model, C.frame, e)
    if (reduced) light(e)
  }
  // land ends an orb: the event steps when the orb carried it, and the star
  // it reached is lit — a birth grows, a write swells, a consolidation glows.
  const land = (f, now) => {
    f.live = false
    const e = events[f.i]
    if (f.apply) apply(e)
    if (f.search) return reach(e, now)
    if (f.star < 0 || reduced) return
    C.fxAt[f.star] = now
    C.fxKind[f.star] = f.consolidates ? LIGHT : e.kind === 'delete' ? DELETE : model.born[f.star] === f.i ? BIRTH : WRITE
  }
  // launch starts one orb of event i between two places. apply says the
  // event waits for this orb; an orb that reaches a star lights it; an orb
  // that reaches the centre carries a search.
  const launch = (i, now, from, to, apply, star, consolidates = false, search = false) => {
    const f = C.flights.find((o) => !o.live)
    if (!f || !from || !to) return false
    Object.assign(f, { live: true, i, apply, star, consolidates, search, start: now, end: now + FLIGHT, x0: from[0], y0: from[1], x1: to[0], y1: to[1], colour: from[2] })
    return true
  }
  // begin starts an event: its orb leaves, or the event lands at once —
  // under reduced motion, when no orb is free, or when it has nowhere to go.
  const begin = (i, now) => {
    const e = events[i]
    // A search's orb reaches the centre, and what it answered lights then.
    if (e.kind === 'search') {
      if (reduced) return apply(e)
      if (!launch(i, now, places.current.from(e), places.current.centre(e), true, -1, false, true)) {
        apply(e)
        reach(e, now)
      }
      return
    }
    if (reduced || (e.kind !== 'write' && e.kind !== 'delete' && e.kind !== 'consolidate')) {
      apply(e)
      // A note's square grows into its place on the band.
      if (e.kind === 'note' && !reduced) C.bandFxAt[C.frame.bandAt.get(e.note)] = now
      return
    }
    if (e.kind === 'consolidate') {
      // One orb a concept that cites the note; the first carries the event,
      // so the square empties when the orbs reach the stars.
      const from = places.current.square(e)
      let sent = 0
      for (const s of e.to) if (launch(i, now, from, places.current.star(s), sent === 0, s, true)) sent++
      if (!sent) apply(e)
      return
    }
    if (!launch(i, now, places.current.from(e), places.current.star(e.star), true, false)) apply(e)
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
    for (const f of C.flights) if (f.live && now >= f.end) land(f, now)
    // The end of the events pauses, once the last orb has landed.
    if (C.playing && C.k + 1 >= events.length && !C.flights.some((f) => f.live)) C.playing = false
    announce()
  }
  const loop = (now) => {
    C.raf = 0
    step(now)
    paintRef.current(now)
    if (C.playing || C.flights.some((f) => f.live) || moving(now)) C.raf = requestAnimationFrame(loop)
  }
  const wake = () => {
    if (!C.raf) C.raf = requestAnimationFrame(loop)
  }
  // drop puts the frame after event k: the orbs in flight are forgotten.
  const drop = (k) => {
    for (const f of C.flights) f.live = false
    C.fxKind.fill(0)
    C.bandFxAt.fill(NEVER)
    C.hitAt.fill(NEVER)
    C.centre.kind = 0
    resetFrame(model, C.frame, k)
    C.k = k
    // The frame is already after event k: under reduced motion only its
    // light is marked, and the event is not stepped a second time.
    C.centre.kind = 0
    if (reduced && k >= 0) light(events[k])
    wake()
  }
  const landAll = (now) => {
    for (const f of C.flights) if (f.live) land(f, now)
  }

  const toggle = () => {
    // A play at the end starts over.
    if (!C.playing && C.k + 1 >= events.length) drop(-1)
    C.playing = !C.playing
    if (C.playing) {
      C.next = null
      wake()
    } else announce()
  }
  const goTo = (k) => {
    C.playing = false
    drop(clamp(k, -1, events.length - 1))
    announce()
  }
  const next = () => {
    if (C.k + 1 >= events.length) return
    landAll(performance.now())
    C.playing = false
    C.k++
    begin(C.k, performance.now())
    wake()
  }
  const prev = () => goTo(C.k - 1)
  const setSpeed = (speed) => {
    C.speed = speed
    if (C.playing && C.next !== null) C.next = Math.min(C.next, performance.now() + 1000 / speed)
    announce()
  }

  // A hidden tab stops the clock: nothing advances while nobody sees it.
  useEffect(() => {
    const hidden = () => {
      if (document.hidden) {
        C.playing = false
        announce()
      }
    }
    document.addEventListener('visibilitychange', hidden)
    return () => {
      document.removeEventListener('visibilitychange', hidden)
    }
  }, [C])
  useEffect(() => () => {
    if (C.raf) cancelAnimationFrame(C.raf)
    C.raf = 0
  }, [C])

  return {
    C,
    frame: C.frame,
    k: C.k,
    applied: C.frame.k,
    playing: C.playing,
    speed: C.speed,
    fx: { fxAt: C.fxAt, fxKind: C.fxKind },
    bandFxAt: C.bandFxAt,
    lit: C.lit,
    flights: C.flights,
    hitAt: C.hitAt,
    hitRank: C.hitRank,
    hitOf: C.hitOf,
    centre: C.centre,
    toggle,
    goTo,
    next,
    prev,
    setSpeed,
    wake,
  }
}

// Controls is the clock's: Play or Pause, the speed, the scrubber across the
// events, Previous and Next.
function Controls({ slug, clock, events, at }) {
  const n = events.length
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
      </div>
      <fieldset className="replay-speed">
        <legend>Speed</legend>
        {SPEEDS.map((s) => (
          <label key={s}>
            <input type="radio" name={`replay-speed-${slug}`} value={s} checked={clock.speed === s} onChange={() => clock.setSpeed(s)} /> {s} a second
          </label>
        ))}
      </fieldset>
      <label className="replay-scrub">
        <span>Event</span>
        <input type="range" min={-1} max={Math.max(n - 1, 0)} step={1} value={Math.min(clock.k, Math.max(n - 1, 0))} aria-valuetext={at ? new Date(at).toLocaleString() : 'the start'} onChange={(e) => clock.goTo(Number(e.target.value))} />
      </label>
    </div>
  )
}

// Replay is /replay/<slug>: the field, its clock and controls, the list.
function Replay({ slug }) {
  const [days, setDays] = useState(30)
  const q = useReplay(slug, days)
  const model = q.data
  const [layout, setLayout] = useState(null) // {x, y}: the stars at rest
  const field = useRef(null) // the same arrays, for a canvas that changes its width
  const [box, setBox] = useState({ w: 0, h: 0 })
  const [under, setUnder] = useState(null)
  const [selected, setSelected] = useState(null)
  const canvasRef = useRef(null)
  const progressRef = useRef(null)
  const view = useRef({ k: 1, tx: 0, ty: 0 })
  const reduced = useReducedMotion()

  const nodes = model ? model.nodes : []
  const ends = model ? model.ends : []
  const actors = model ? model.actors : []
  const band = model ? model.band : []
  const events = model ? model.events : []
  const ring = useMemo(() => ringOf(box.w, actors.length), [box.w, actors.length])
  const selectedIndex = selected ? nodes.findIndex((n) => n.path === selected) : -1
  const star = selectedIndex >= 0 ? nodes[selectedIndex] : null

  // The painter and the orbs' places read the render through refs: the
  // clock's loop outlives a render, and what it reads is the latest.
  const paintRef = useRef(() => {})
  paintRef.current = (now) => {
    const canvas = canvasRef.current
    if (!canvas || !layout || !box.w) return
    if (!paintOf.current) paintOf.current = starPaint(canvas.getContext('2d'))
    drawReplay(canvas, { nodes, ends, pos: layout, view: view.current, frame: clock0.frame, actors, ring, band, bandFxAt: clock0.bandFxAt, lit: clock0.lit, under, selected: selectedIndex, fx: clock0.fx, flights: clock0.flights, hitAt: clock0.hitAt, hitRank: clock0.hitRank, hitOf: clock0.hitOf, centre: clock0.centre, now, paint: paintOf.current })
  }
  const paintOf = useRef(null)
  // An orb leaves the actor's mark or a note's square and reaches a star, or
  // the centre.
  const placeOf = (i) => (layout ? [layout.x[i] * view.current.k + view.current.tx, layout.y[i] * view.current.k + view.current.ty] : null)
  const places = useRef({ from: () => null, star: () => null, square: () => null, centre: () => null })
  places.current = {
    star: placeOf,
    // The centre of the field, where a search's orb arrives.
    centre: () => (box.w ? [box.w / 2, (TOP + box.h - BAND) / 2] : null),
    // A note's square on the band, in the band's ink.
    square: (e) => {
      const j = clock0.frame.bandAt.get(e.note)
      if (j === undefined) return null
      const { x, y } = bandOf(box.w, box.h, band.length, j)
      return [x, y, tokenOf(canvasRef.current, '--color-fg')]
    },
    from: (e) => {
      const j = e.actor
      if (j < 0 || !paintOf.current) return [box.w / 2, TOP + 12, paintOf.current.accent]
      return [ring.xy[2 * j], ring.xy[2 * j + 1], paintOf.current.colour(paintOf.current.light.stable, paintOf.current.chroma, actors[j].hue)]
    },
  }
  // The clock is made for the model alone; while the model is not there it
  // is made for an empty one, and draws nothing.
  const clock0 = useClock(model || NOTHING, reduced, paintRef, places)
  const clock = model ? clock0 : null

  // The size of the canvas follows its box; a change repaints.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return undefined
    const size = () => {
      const dpr = window.devicePixelRatio || 1
      canvas.width = Math.max(1, Math.round(canvas.clientWidth * dpr))
      canvas.height = Math.max(1, Math.round(canvas.clientHeight * dpr))
      setBox({ w: canvas.width / dpr, h: canvas.height / dpr })
      // A reader opened beside the field narrows the canvas: the field is fitted again.
      if (field.current) {
        const v = fitLayout(canvas, field.current.x, field.current.y, INSET)
        if (v) view.current = v
      }
    }
    size()
    const ro = new ResizeObserver(size)
    ro.observe(canvas)
    const dark = window.matchMedia('(prefers-color-scheme: dark)')
    const changed = () => {
      paintOf.current = null
      clock0.wake()
    }
    dark.addEventListener('change', changed)
    return () => {
      ro.disconnect()
      dark.removeEventListener('change', changed)
    }
  }, [Boolean(model)])

  // The layout: computed once, in idle slices, as the Map's.
  useEffect(() => {
    setLayout(null)
    setSelected(null)
    if (nodes.length === 0) return undefined
    const pairs = new Int32Array(ends.length * 2)
    ends.forEach(([a, b], i) => {
      pairs[i * 2] = a
      pairs[i * 2 + 1] = b
    })
    const L = newLayout(nodes.length, pairs)
    let live = true
    let idle = 0
    const hasIdle = 'requestIdleCallback' in window
    const schedule = () => {
      idle = hasIdle ? window.requestIdleCallback(run, { timeout: 400 }) : window.setTimeout(run, 16)
    }
    const run = () => {
      if (!live) return
      const until = performance.now() + 9
      let rest = false
      while (!rest && performance.now() < until) rest = tick(L)
      if (progressRef.current) progressRef.current.textContent = `${Math.min(99, Math.round((100 * L.tick) / L.ticks))} %`
      if (!rest) {
        schedule()
        return
      }
      field.current = { x: L.x, y: L.y }
      const v = fitLayout(canvasRef.current, L.x, L.y, INSET)
      if (v) view.current = v
      setLayout(field.current)
    }
    schedule()
    return () => {
      live = false
      if (hasIdle) window.cancelIdleCallback(idle)
      else window.clearTimeout(idle)
    }
  }, [nodes, ends])

  // Paint after every render.
  useEffect(() => clock0.wake())

  const pointOf = (e) => {
    const rect = e.currentTarget.getBoundingClientRect()
    return [e.clientX - rect.left, e.clientY - rect.top]
  }
  // A click is given one pixel more than the hover: its coordinates are whole
  // pixels and the pointer's are not, so it is asked up to one pixel from where
  // the pointer hovered.
  const hit = (px, py, pad = 0) => {
    for (let j = 0; j < actors.length; j++) {
      if (Math.hypot(ring.xy[2 * j] - px, ring.xy[2 * j + 1] - py) <= 9 + pad) return { kind: 'actor', i: j }
    }
    if (!layout) return null
    const i = starAt(nodes, layout, view.current, px, py, clock.frame.visible, pad)
    return i >= 0 ? { kind: 'star', i } : null
  }
  const move = (e) => {
    if (!clock) return
    const [px, py] = pointOf(e)
    setUnder(hit(px, py))
  }
  const click = (e) => {
    if (!clock) return
    const [px, py] = pointOf(e)
    const u = hit(px, py, 1)
    // A deleted concept has nothing to read; a click on empty space closes
    // what a click opened.
    setSelected(u && u.kind === 'star' && !nodes[u.i].ghost ? nodes[u.i].path : null)
  }
  const close = () => {
    setSelected(null)
    if (canvasRef.current) canvasRef.current.focus()
  }
  const key = (e) => {
    if (e.key === ' ' || e.key === 'Spacebar') {
      e.preventDefault()
      clock.toggle()
    } else if (e.key === 'ArrowLeft') {
      e.preventDefault()
      clock.prev()
    } else if (e.key === 'ArrowRight') {
      e.preventDefault()
      clock.next()
    }
  }

  const frame = clock ? clock.frame : null
  const at = clock && clock.applied >= 0 ? events[clock.applied].at : null
  const listed = clock ? events.slice(Math.max(0, clock.applied - LISTED + 1), clock.applied + 1) : []
  const drawn = nodes.length > 0
  return (
    <View title={`Replay · ${slug}`}>
      <p className="lede">How this bundle&apos;s memory works: who wrote what, which notes came in and what became of them, what was asked and what answered — one event at a time.</p>
      <ScreenSwitch screens={ACTIVITY_SCREENS} />
      {q.error && <Failure error={q.error} onRetry={q.reload} />}
      {!model && !q.error && <Loading what="the logs of the bundle" />}
      {model && (
        <>
          <div className="state-actions">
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
          </div>
          {(model.cut.changes || model.cut.queries || model.cut.notes || model.truncated) && (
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
          {drawn && (
            <>
              <div className="replay-bar">
                <Clock at={at} />
                <dl className="replay-counts">
                  <Figure term="Writes" value={frame.counts.writes} />
                  <Figure term="Notes" value={frame.counts.notes} />
                  <Figure term="Searches" value={frame.counts.searches} />
                  <Figure term="Empty answers" value={frame.counts.empty} />
                </dl>
              </div>
              <Controls slug={slug} clock={clock} events={events} at={at} />
              <div className={`map-split${star ? ' has-reader' : ''}`}>
                <div className="replay-stage">
                  <canvas
                    ref={canvasRef}
                    className="replay-canvas"
                    role="img"
                    tabIndex={0}
                    aria-label={`Replay of ${slug}, after event ${clock.applied + 1} of ${events.length}${at ? `, at ${new Date(at).toLocaleString()}` : ''}: ${drawnCount(frame)} stars drawn, ${frame.counts.writes} writes, ${frame.counts.notes} notes, ${frame.counts.searches} searches.`}
                    onPointerMove={move}
                    onPointerLeave={() => setUnder(null)}
                    onClick={click}
                    onKeyDown={key}
                  />
                  {!layout && (
                    <p className="replay-progress" role="status">
                      Laying out <span className="num">{nodes.length}</span> stars… <span ref={progressRef}>0 %</span>
                    </p>
                  )}
                </div>
                {star && <StarReader key={star.path} slug={slug} path={star.path} star={star} lines={linesOf(nodes, ends, selectedIndex)} onClose={close} onOpen={setSelected} />}
              </div>
              <Hover model={model} frame={frame} under={under} />
              <p className="help">
                Space plays and pauses when the canvas has the focus; the arrow keys step by one event. A mark on the ring above is an actor; a square on the band under the field is a note, filled while it waits and empty once its light has reached the concepts that cite it. A search is an orb to the centre: the stars its row kept light up in their order, the first brightest and the longest; a hollow ring at the centre is an empty answer.
                {model.tasks > 0 ? ` The ${model.tasks} tasks of the bundle are on the Board, and their rows are in the list alone.` : ''}
              </p>
              <div className="table-wrap">
                <table className="table">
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
                      <EventRow key={clock.applied - listed.length + 1 + i} slug={slug} e={e} model={model} frame={frame} />
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
        </>
      )}
    </View>
  )
}

// ReplayScreen is the section's screen: /replay (the bundles) or /replay/<slug>.
export default function ReplayScreen({ route }) {
  const part = route.split('/')[2]
  let slug = ''
  try {
    slug = part ? decodeURIComponent(part) : ''
  } catch {
    slug = ''
  }
  return slug ? <Replay key={slug} slug={slug} /> : <ReplayHead />
}
