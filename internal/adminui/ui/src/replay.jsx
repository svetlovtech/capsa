// The Replay: a bundle's galaxy as the still shows it — the link graph's
// stars and a ghost for each concept written in the window and gone since,
// laid out by the house's own layout in the module worker, projected at the
// rest view under the base's own sky — played over the change feed and the
// query log. Routes: /replay (the bases as a gallery) and /replay/<slug>.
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
import { isAdmin, levelOn, NO_BASE, notGiven } from './access.js'
import { StarReader } from './map.jsx'
import { browseTo } from './reader.jsx'
import { Link } from './router.jsx'
import { ACTIVITY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { TAU, clamp, fit, hueOf, starPaint } from './stars.js'
import { FLOOR, REST, frameOf, paintStill, sizesOf, stillOf } from './graph3d/still.js'
import { skyOf, skyPaint } from './graph3d/sky.js'
import { Gallery } from './gallery.jsx'
import { islandsOf, newLine } from './gallery-data.js'
import { BIRTH, DELETE, OPEN, TAIL_ALPHA, WARM, WRITE, flareOf, hitAt, pulseOf, ringOf as flareRing, tailOf, turnOf, warmthOf } from './replay-field.js'
import { HIT, applyEvent, hitAlpha, hitLife, hitStagger, loadReplay, newFrame, resetFrame } from './replay-data.js'
import { Failure, Figure, Loading, View, When } from './ui.jsx'
import './replay.css'

const enc = encodeURIComponent
const tokenOf = (canvas, name) => getComputedStyle(canvas).getPropertyValue(name).trim()
// The canvas's band, in the page's pixels: the actors' ring above the field.
const TOP = 56
// The list under the canvas holds this many events of the frame.
const LISTED = 20
// The clock's speeds, in events a second.
const SPEEDS = [2, 8, 32]
// A comet's flight, and how long a change is drawn: a birth growing, a
// write's flare, a delete's shrink.
const FLIGHT = 440
const EFFECT = 520
// What a search leaves on the centre: a count beside it, a hollow ring that
// fades when nothing was found. A star's ray from the centre when a search
// lights it.
const CENTRE = 700
const RAY = 260
// A comet: its head, and its tail in this many strokes, each fainter.
const HEAD = 3.5
const STROKES = 4
// The comets in flight at once; an event that finds none free lands at once.
const ORBS = 96
// At most thirty paints a second while something moves; nothing at rest.
const GAP = 1000 / 30
const NEVER = -1e12
// The model before the logs are read: nothing to draw, nothing to step.
const NOTHING = Object.freeze({ nodes: [], events: [], born: [] })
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

// drawEvents paints what moves over the still: the actors' ring, the centre
// a search travels to and what it leaves there, the rings a change leaves on
// a star, a search's rays and lights, the comets in flight. The stars and
// their lines are the still's own. Everything is passed in; it asks nothing,
// and nothing is made while it paints.
function drawEvents(canvas, r) {
  const dpr = window.devicePixelRatio || 1
  const w = canvas.width / dpr
  const h = canvas.height / dpr
  if (w < 1 || h < 1) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  const { screen, frame, ring, actors, under, selected, fx, flights, hitAt: hitTime, hitRank, hitOf, centre, now, lit } = r
  const { visible, hollow } = frame
  const { ink, muted, body, paint } = r.tokens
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
  if (centre.kind && centre.at > NEVER) {
    const t = now - centre.at
    if (t < 500) {
      ctx.globalAlpha = 1 - t / 500
      ctx.strokeStyle = ink
      ctx.lineWidth = 1.5
      ctx.beginPath()
      ctx.arc(cx, cy, pulseOf(t), 0, TAU)
      ctx.stroke()
    }
    const p = clamp(t / CENTRE, 0, 1)
    if (p < 1 && centre.kind !== 0) {
      ctx.globalAlpha = 1 - p
      ctx.strokeStyle = ink
      ctx.fillStyle = ink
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
    }
  }

  // The stars' changes: a ring leaves a star a comet reached, travelling out
  // as the star swells, grows or shrinks under it.
  ctx.lineWidth = 1.5
  for (let i = 0; i < visible.length; i++) {
    if (!fx.fxKind[i] || !before(i)) continue
    const p = clamp((now - fx.fxAt[i]) / EFFECT, 0, 1)
    if (p >= 1) continue
    const ringOut = flareRing(rOf(i), p)
    ctx.globalAlpha = ringOut.alpha
    ctx.strokeStyle = paint.colour(paint.light.stable, paint.chroma, hueOf(r.nodes[i].type))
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
    if (hitTime[i] > NEVER && now - hitTime[i] < HIT) {
      const size = hitOf[i]
      const t = now - hitTime[i]
      const life = hitLife(hitRank[i], size)
      if (t >= 0 && t < life) {
        const colour = paint.colour(paint.light.stable, paint.chroma, hueOf(r.nodes[i].type))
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
        ctx.globalAlpha = hitAlpha(hitRank[i], size) * (1 - q)
        ctx.strokeStyle = colour
        ctx.beginPath()
        ctx.arc(X(i), Y(i), Math.max(7, rOf(i) + 3 + 5 * q), 0, TAU)
        ctx.stroke()
      }
    }
    if (lit && lit[i]) {
      ctx.globalAlpha = 1
      ctx.strokeStyle = paint.colour(paint.light.stable, paint.chroma, hueOf(r.nodes[i].type))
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

  // The actors' ring and its marks, in the poster's ink.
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
    if (here) {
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

  // The comets in flight: an event on its way from an actor to a star, or to
  // the centre — a head in the actor's colour and a tail behind it. A comet's
  // end is its star's place read now, so a turn never misses.
  ctx.lineWidth = 1.5
  ctx.lineCap = 'round'
  for (let j = 0; j < flights.length; j++) {
    const f = flights[j]
    if (!f.live) continue
    const to = f.search ? [cx, cy] : before(f.star) ? [X(f.star), Y(f.star)] : null
    if (!to) continue
    const p = ease(clamp((now - f.start) / (f.end - f.start), 0, 1))
    const x = f.x0 + (to[0] - f.x0) * p
    const y = f.y0 + (to[1] - f.y0) * p
    const [tx, ty] = tailOf(p, f.x0, f.y0, to[0], to[1])
    ctx.strokeStyle = f.colour
    for (let s = 0; s < STROKES; s++) {
      const a = s / STROKES
      const b = (s + 1) / STROKES
      ctx.globalAlpha = TAIL_ALPHA * (1 - (s + 0.5) / STROKES)
      ctx.beginPath()
      ctx.moveTo(tx + (x - tx) * a, ty + (y - ty) * a)
      ctx.lineTo(tx + (x - tx) * b, ty + (y - ty) * b)
      ctx.stroke()
    }
    ctx.globalAlpha = 1
    ctx.fillStyle = f.colour
    ctx.beginPath()
    ctx.arc(x, y, HEAD, 0, TAU)
    ctx.fill()
  }
  ctx.globalAlpha = 1
  ctx.lineCap = 'butt'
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

// EventRow is one event of the frame as a row: a write, a delete, a
// search — and the rows that are the list's alone (a task's, an import's).
function EventRow({ slug, e, model }) {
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
  else if (e.kind === 'search') {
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
          <Gallery bundles={bundles.data} me={me} into={(slug) => `/replay/${enc(slug)}`} />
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
// arrays, the comets and the stars' changes are made once per model.
// paint(now) is called after every step, at most thirty times a second while
// something moves, and once after a render.
//
// The field turns while the page stands — one turn in four minutes about the
// rest view — until an input stills it: the pointer over the canvas, a key of
// it, a control. «Turn» starts it again. Under reduced motion nothing flies,
// nothing fades and nothing turns: an event lands at once, and the star it
// reached keeps a light until the next event.
function useClock(model, reduced, paintRef, places) {
  const [, setStamp] = useState(0)
  const ref = useRef(null)
  if (!ref.current || ref.current.model !== model) {
    ref.current = {
      model,
      frame: resetFrame(model, newFrame(model), OPEN),
      k: OPEN,
      playing: false,
      speed: SPEEDS[1],
      next: null,
      raf: 0,
      last: 0,
      flights: Array.from({ length: ORBS }, () => ({ live: false })),
      fxAt: new Float64Array(model.nodes.length).fill(NEVER),
      fxKind: new Uint8Array(model.nodes.length),
      lit: new Uint8Array(model.nodes.length),
      // A search's light on each star: when it began, its place in the row
      // and the row's size; and what the last search left on the centre.
      hitAt: new Float64Array(model.nodes.length).fill(NEVER),
      hitRank: new Uint16Array(model.nodes.length),
      hitOf: new Uint16Array(model.nodes.length),
      centre: { at: NEVER, kind: 0, count: 0 },
      // The turn: the azimuth the field stands at, when the turn began, and
      // whether it runs.
      azimuth: REST[0],
      turnAt: 0,
      turning: false,
      shown: null,
    }
  }
  const C = ref.current
  const { events } = model

  const announce = () => {
    const now = `${C.k}·${C.frame.k}·${C.playing}·${C.speed}·${C.turning}`
    if (C.shown !== now) {
      C.shown = now
      setStamp((n) => n + 1)
    }
  }
  const moving = (now) => {
    for (let i = 0; i < C.fxKind.length; i++) if (C.fxKind[i] && now - C.fxAt[i] < EFFECT) return true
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
    if (e.kind === 'search') reach(e, NEVER)
  }
  // apply steps the frame by an event that has landed.
  const apply = (e) => {
    applyEvent(model, C.frame, e)
    if (reduced) light(e)
  }
  // land ends a comet: the event steps when the comet carried it, and the
  // star it reached is lit — a birth grows, a write swells.
  const land = (f, now) => {
    f.live = false
    const e = events[f.i]
    if (f.apply) apply(e)
    if (f.search) return reach(e, now)
    if (f.star < 0 || reduced) return
    C.fxAt[f.star] = now
    C.fxKind[f.star] = e.kind === 'delete' ? DELETE : model.born[f.star] === f.i ? BIRTH : WRITE
  }
  // launch starts one comet of event i between two places. apply says the
  // event waits for this comet; a comet that reaches a star lights it; one
  // that reaches the centre carries a search. The places are read at every
  // paint, so only where it leaves is kept.
  const launch = (i, now, from, star, apply, search = false) => {
    const f = C.flights.find((o) => !o.live)
    if (!f || !from) return false
    Object.assign(f, { live: true, i, apply, star, search, start: now, end: now + FLIGHT, x0: from[0], y0: from[1], colour: from[2] })
    return true
  }
  // begin starts an event: its comet leaves, or the event lands at once —
  // under reduced motion, when no comet is free, or when it has nowhere to go.
  const begin = (i, now) => {
    const e = events[i]
    // A search's comet reaches the centre, and what it answered lights then.
    if (e.kind === 'search') {
      if (reduced) return apply(e)
      if (!launch(i, now, places.current.from(e), -1, true, true)) {
        apply(e)
        reach(e, now)
      }
      return
    }
    if (reduced || (e.kind !== 'write' && e.kind !== 'delete')) {
      apply(e)
      return
    }
    if (!places.current.star(e.star) || !launch(i, now, places.current.from(e), e.star, true)) apply(e)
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
    // The end of the events pauses, once the last comet has landed.
    if (C.playing && C.k + 1 >= events.length && !C.flights.some((f) => f.live)) C.playing = false
    announce()
  }
  const busy = (now) => C.playing || C.turning || C.flights.some((f) => f.live) || moving(now)
  const loop = (now) => {
    C.raf = 0
    step(now)
    if (now - C.last >= GAP) {
      C.last = now
      paintRef.current(now)
    }
    if (busy(now)) C.raf = requestAnimationFrame(loop)
  }
  const wake = () => {
    if (C.raf) return
    C.last = performance.now() - GAP
    C.raf = requestAnimationFrame(loop)
  }
  // angle is the camera's now: the rest view, turned by the azimuth that
  // stands.
  const angle = (now) => [C.azimuth + (C.turning ? turnOf(now - C.turnAt)[0] : 0), REST[1]]
  const turn = () => {
    if (reduced) return
    C.azimuth = angle(performance.now())[0] % TAU
    C.turnAt = performance.now()
    C.turning = true
    wake()
  }
  // still ends the turn where it stands: the first input does, and the next.
  const still = () => {
    if (!C.turning) return
    C.azimuth = angle(performance.now())[0] % TAU
    C.turning = false
    wake()
  }
  // drop puts the frame after event k: the comets in flight are forgotten.
  const drop = (k) => {
    for (const f of C.flights) f.live = false
    C.fxKind.fill(0)
    C.hitAt.fill(NEVER)
    resetFrame(model, C.frame, k)
    C.k = k
    C.centre.kind = 0
    // The frame is already after event k: under reduced motion only its
    // light is marked, and the event is not stepped a second time.
    if (reduced && k >= 0) light(events[k])
    wake()
  }
  const landAll = (now) => {
    for (const f of C.flights) if (f.live) land(f, now)
  }

  const toggle = () => {
    if (!events.length) return
    still()
    // A play at the end starts over.
    if (!C.playing && C.k + 1 >= events.length) drop(OPEN)
    C.playing = !C.playing
    if (C.playing) {
      C.next = null
      wake()
    } else announce()
  }
  const goTo = (k) => {
    still()
    C.playing = false
    drop(clamp(k, -1, events.length - 1))
    announce()
  }
  const next = () => {
    if (C.k + 1 >= events.length) return
    still()
    landAll(performance.now())
    C.playing = false
    C.k++
    begin(C.k, performance.now())
    wake()
  }
  const prev = () => goTo(C.k - 1)
  const setSpeed = (speed) => {
    still()
    C.speed = speed
    if (C.playing && C.next !== null) C.next = Math.min(C.next, performance.now() + 1000 / speed)
    announce()
  }
  // state writes what the still draws of a frame into the arrays kept with
  // its places: seen, hollow, grown and glowing by the frame, the clock and
  // the search lights.
  const state = (now, out) => {
    const { frame } = C
    warmthOf(frame, out.glow)
    for (let i = 0; i < frame.visible.length; i++) {
      out.seen[i] = frame.visible[i]
      const kind = C.fxKind[i]
      const p = kind ? clamp((now - C.fxAt[i]) / EFFECT, 0, 1) : 1
      out.hollow[i] = frame.hollow[i] && !(kind === DELETE && p < 1)
      out.grow[i] = kind && p < 1 ? flareOf(kind, p) : 1
      // A search's light: the halo glows while the star lights, the first of
      // a row the most; under reduced motion a star the event reached keeps
      // its light.
      if (C.hitAt[i] > NEVER && now - C.hitAt[i] < HIT) {
        const t = now - C.hitAt[i]
        const life = hitLife(C.hitRank[i], C.hitOf[i])
        if (t >= 0 && t < life) out.glow[i] = Math.max(out.glow[i], 1 + (WARM - 1) * hitAlpha(C.hitRank[i], C.hitOf[i]) * (1 - t / life))
      }
      if (C.lit[i]) out.glow[i] = WARM
    }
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
  // Under reduced motion the field never turns.
  useEffect(() => still(), [reduced, C])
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
    turning: C.turning,
    speed: C.speed,
    fx: { fxAt: C.fxAt, fxKind: C.fxKind },
    lit: C.lit,
    flights: C.flights,
    hitAt: C.hitAt,
    hitRank: C.hitRank,
    hitOf: C.hitOf,
    centre: C.centre,
    angle,
    state,
    toggle,
    goTo,
    next,
    prev,
    turn,
    still,
    setSpeed,
    wake,
  }
}

// Controls is the clock's: Play or Pause, the speed, the scrubber across the
// events, Previous and Next — and Turn, which starts the slow turn of the
// field at rest again.
function Controls({ slug, clock, events, at, reduced }) {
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
        {!reduced && (
          <button type="button" onClick={clock.turn} aria-pressed={clock.turning}>
            Turn
          </button>
        )}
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
function Replay({ slug, admin }) {
  const [days, setDays] = useState(30)
  const q = useReplay(slug, days, admin)
  const model = q.data
  const [layout, setLayout] = useState(null) // { positions }: the stars at rest, or { failed }
  const [layTick, setLayTick] = useState(0)
  const [box, setBox] = useState({ w: 0, h: 0 })
  const [under, setUnder] = useState(null)
  const [selected, setSelected] = useState(null)
  const canvasRef = useRef(null)
  const line = useRef(null) // the worker's line of layouts
  const field = useRef(null) // what a paint keeps between two frames
  const reduced = useReducedMotion()

  const nodes = model ? model.nodes : []
  const ends = model ? model.ends : []
  const actors = model ? model.actors : []
  const events = model ? model.events : []
  const ring = useMemo(() => ringOf(box.w, actors.length), [box.w, actors.length])
  const selectedIndex = selected ? nodes.findIndex((n) => n.path === selected) : -1
  const star = selectedIndex >= 0 ? nodes[selectedIndex] : null

  // The painter and the comets' places read the render through refs: the
  // clock's loop outlives a render, and what it reads is the latest.
  const paintRef = useRef(() => {})
  paintRef.current = (now) => {
    const canvas = canvasRef.current
    const ctx = canvas && canvas.getContext('2d')
    if (!ctx || !layout || !layout.positions || !box.w) return
    const dpr = window.devicePixelRatio || 1
    const width = canvas.width / dpr
    const height = canvas.height / dpr
    if (width < 1 || height < 1) return
    const positions = layout.positions
    // What a paint keeps: the sizes, the frame's bounds and the screen's
    // buffer — made once a size, a layout or a graph — and the state the
    // still reads, made once with them and written into.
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
        seen: new Uint8Array(nodes.length),
        hollow: new Uint8Array(nodes.length),
        grow: new Float32Array(nodes.length).fill(1),
        glow: new Float32Array(nodes.length).fill(1),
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
    clock0.state(now, F)
    paintStill(ctx, { nodes, ends, screen: F.screen, fit: F.fit, width, height, dpr, ground: F.ground, seen: F.seen, hollow: F.hollow, grow: F.grow, glow: F.glow })
    if (!paintOf.current) paintOf.current = starPaint(ctx)
    drawEvents(canvas, { screen: F.screen, frame: clock0.frame, ring, actors, under, selected: selectedIndex, fx: clock0.fx, flights: clock0.flights, hitAt: clock0.hitAt, hitRank: clock0.hitRank, hitOf: clock0.hitOf, centre: clock0.centre, now, lit: clock0.lit, nodes, tokens: { ink: tokenOf(canvas, '--poster-ink'), muted: tokenOf(canvas, '--poster-muted'), body: tokenOf(canvas, '--font-body'), paint: paintOf.current } })
  }
  const paintOf = useRef(null)
  // A comet leaves the actor's mark and reaches a star, or the centre: the
  // place of its end is read at every paint, from the places the still
  // projected.
  const places = useRef({ from: () => null, star: () => null, centre: () => null })
  places.current = {
    star: (i) => {
      const s = field.current && field.current.screen
      return s && s[i * 4 + 3] > 0 ? [s[i * 4], s[i * 4 + 1]] : null
    },
    centre: () => (box.w ? [box.w / 2, box.h / 2] : null),
    from: (e) => {
      const j = e.actor
      if (j < 0) return [box.w / 2, TOP + 12, paintOf.current?.accent]
      return [ring.xy[2 * j], ring.xy[2 * j + 1], paintOf.current.colour(paintOf.current.light.stable, paintOf.current.chroma, actors[j].hue)]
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
    const changed = () => {
      paintOf.current = null
      if (field.current) field.current.poster = null
      clock0.wake()
    }
    dark.addEventListener('change', changed)
    return () => {
      ro.disconnect()
      dark.removeEventListener('change', changed)
    }
  }, [Boolean(model)])

  // The layout: the house's own, in the module worker — the positions at
  // rest alone, posted once. Nothing is laid out in the page's thread.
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
  // The field turns from the first moment it stands at rest.
  useEffect(() => {
    if (layout && !layout.failed) clock0.turn()
  }, [layout])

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
    const F = field.current
    if (!F || !clock) return null
    const i = hitAt(F.screen, px, py, clock.frame.visible, pad)
    return i >= 0 ? { kind: 'star', i } : null
  }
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
  const close = () => {
    setSelected(null)
    if (canvasRef.current) canvasRef.current.focus()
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

  const frame = clock ? clock.frame : null
  const at = clock && clock.applied >= 0 ? events[clock.applied].at : null
  const listed = clock ? events.slice(Math.max(0, clock.applied - LISTED + 1), clock.applied + 1) : []
  const drawn = nodes.length > 0
  const laid = Boolean(layout && layout.positions && layout.positions.length === nodes.length * 3)
  return (
    <View title={`Replay · ${slug}`}>
      <p className="lede">Step through changes and search results for this bundle.</p>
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
          {model.noSearches && (
            <p className="state">
              The query log is the whole installation&apos;s, a user is not answered it: the writes alone are played here.
            </p>
          )}
          {(model.cut.changes || model.cut.queries || model.truncated) && (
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
          {drawn && layout && layout.failed && (
            <p className="state" role="status">
              The stars were not laid out.{' '}
              <button type="button" className="btn btn-quiet" onClick={() => setLayTick((t) => t + 1)}>
                Retry
              </button>
            </p>
          )}
          {drawn && !layout?.failed && (
            <>
              <div className="replay-bar">
                <Clock at={at} />
                <dl className="replay-counts">
                  <Figure term="Writes" value={frame.counts.writes} />
                  <Figure term="Searches" value={frame.counts.searches} />
                  <Figure term="Empty answers" value={frame.counts.empty} />
                </dl>
              </div>
              <Controls slug={slug} clock={clock} events={events} at={at} reduced={reduced} />
              <div className={`map-split${star ? ' has-reader' : ''}`}>
                <div className="replay-stage">
                  <canvas
                    ref={canvasRef}
                    className="replay-canvas"
                    role="img"
                    tabIndex={0}
                    aria-label={`Replay of ${slug}, after event ${clock.applied + 1} of ${events.length}${at ? `, at ${new Date(at).toLocaleString()}` : ''}: ${drawnCount(frame)} stars drawn, ${frame.counts.writes} writes, ${frame.counts.searches} searches.`}
                    onPointerMove={move}
                    onPointerLeave={() => setUnder(null)}
                    onClick={click}
                    onKeyDown={key}
                  />
                  {!laid && (
                    <p className="replay-progress" role="status">
                      Laying out <span className="num">{nodes.length}</span> stars…
                    </p>
                  )}
                </div>
                {star && <StarReader key={star.path} slug={slug} path={star.path} star={star} lines={linesOf(nodes, ends, selectedIndex)} onClose={close} onOpen={setSelected} />}
              </div>
              <Hover model={model} frame={frame} under={under} />
              <p className="help">
                Space plays and pauses when the canvas has the focus; the arrow keys step by one event. A mark on the ring above is an actor: a comet carries its event to a star, or to the centre for a search — there the concepts its row kept light up in their order, the first brightest and the longest, and a hollow ring is an empty answer. A star glows warm where the memory was written lately. The field turns slowly until the canvas is touched;{' '}
                {reduced ? 'under reduced motion it never turns' : 'Turn starts it again'}.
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
                      <EventRow key={clock.applied - listed.length + 1 + i} slug={slug} e={e} model={model} />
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
