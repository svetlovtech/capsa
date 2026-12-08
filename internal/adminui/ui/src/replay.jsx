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
import { TAU, drawStar, fit, fitLayout, hueOf, newLayout, radiusOf, starAt, starPaint, tick } from './stars.js'
import { Failure, Figure, Loading, View, When } from './ui.jsx'
import { frameAt, loadReplay } from './replay-data.js'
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
// drawnCount is the stars a frame draws.
const drawnCount = (frame) => frame.visible.reduce((sum, v) => sum + v, 0)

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
// search travels to, and the log band with its notes — filled while one
// waits, an outline once it is consolidated. Everything is passed in; it
// asks nothing, and nothing is made while it paints.
function drawReplay(canvas, r) {
  const dpr = window.devicePixelRatio || 1
  const w = canvas.width / dpr
  const h = canvas.height / dpr
  if (w < 1 || h < 1) return
  const ctx = canvas.getContext('2d')
  const paint = starPaint(ctx)
  const fg = tokenOf(canvas, '--color-fg')
  const muted = tokenOf(canvas, '--color-muted')
  const body = tokenOf(canvas, '--font-body')
  const { nodes, ends, pos, view, frame, actors, ring, band, under, selected } = r
  const { visible, hollow } = frame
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

  // The centre, where a search arrives.
  const cx = w / 2
  const cy = (TOP + h - BAND) / 2
  ctx.globalAlpha = 0.6
  ctx.strokeStyle = muted
  ctx.beginPath()
  ctx.arc(cx, cy, 3.5, 0, TAU)
  ctx.stroke()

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
      ctx.fillText(fit(ctx, actors[j].name, slot - 8), X, Y + 17)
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
    if (frame.band.has(band[j])) {
      ctx.globalAlpha = 0.75
      ctx.fillStyle = fg
      ctx.fillRect(x - s / 2, y - s / 2, s, s)
    } else {
      ctx.globalAlpha = 0.7
      ctx.strokeStyle = muted
      ctx.strokeRect(x - s / 2 + 0.5, y - s / 2 + 0.5, s - 1, s - 1)
    }
  }

  // The stars.
  for (let i = 0; i < nodes.length; i++) {
    if (!visible[i]) continue
    const n = nodes[i]
    const r0 = radiusOf(n)
    ctx.globalAlpha = 1
    drawStar(ctx, n, sx(i), sy(i), r0, paint, Boolean(hollow[i]))
    if ((under && under.kind === 'star' && under.i === i) || i === selected) {
      ctx.lineWidth = i === selected ? 2 : 1.5
      ctx.strokeStyle = fg
      ctx.beginPath()
      ctx.arc(sx(i), sy(i), r0 + 3, 0, TAU)
      ctx.stroke()
    }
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
        ) : frame.band.has(e.note) ? (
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

// Replay is /replay/<slug>: the field, its clock and counts, the list.
function Replay({ slug }) {
  const [days, setDays] = useState(30)
  const q = useReplay(slug, days)
  const model = q.data
  const [layout, setLayout] = useState(null) // {x, y}: the stars at rest
  const [box, setBox] = useState({ w: 0, h: 0 })
  const [under, setUnder] = useState(null)
  const [selected, setSelected] = useState(null)
  const [, setStamp] = useState(0)
  const canvasRef = useRef(null)
  const progressRef = useRef(null)
  const view = useRef({ k: 1, tx: 0, ty: 0 })
  const bump = () => setStamp((n) => n + 1)

  const nodes = model ? model.nodes : []
  const ends = model ? model.ends : []
  const actors = model ? model.actors : []
  const band = model ? model.band : []
  // The frame is the memory after the last event of the window.
  const frame = useMemo(() => (model ? frameAt(model, model.events.length - 1) : null), [model])
  const ring = useMemo(() => ringOf(box.w, actors.length), [box.w, actors.length])
  const at = model && model.events.length > 0 ? model.events[model.events.length - 1].at : null
  const listed = model ? model.events.slice(Math.max(0, model.events.length - LISTED)) : []
  const selectedIndex = selected ? nodes.findIndex((n) => n.path === selected) : -1
  const star = selectedIndex >= 0 ? nodes[selectedIndex] : null

  // The size of the canvas follows its box; a change repaints.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return undefined
    const size = () => {
      const dpr = window.devicePixelRatio || 1
      canvas.width = Math.max(1, Math.round(canvas.clientWidth * dpr))
      canvas.height = Math.max(1, Math.round(canvas.clientHeight * dpr))
      setBox({ w: canvas.width / dpr, h: canvas.height / dpr })
    }
    size()
    const ro = new ResizeObserver(size)
    ro.observe(canvas)
    const dark = window.matchMedia('(prefers-color-scheme: dark)')
    const changed = () => bump()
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
      const v = fitLayout(canvasRef.current, L.x, L.y, INSET)
      if (v) view.current = v
      setLayout({ x: L.x, y: L.y })
    }
    schedule()
    return () => {
      live = false
      if (hasIdle) window.cancelIdleCallback(idle)
      else window.clearTimeout(idle)
    }
  }, [nodes, ends])

  // Paint after every render.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas || !layout || !frame || !box.w) return
    drawReplay(canvas, { nodes, ends, pos: layout, view: view.current, frame, actors, ring, band, under, selected: selectedIndex })
  })

  const pointOf = (e) => {
    const rect = e.currentTarget.getBoundingClientRect()
    return [e.clientX - rect.left, e.clientY - rect.top]
  }
  const hit = (px, py) => {
    for (let j = 0; j < actors.length; j++) {
      if (Math.hypot(ring.xy[2 * j] - px, ring.xy[2 * j + 1] - py) <= 9) return { kind: 'actor', i: j }
    }
    if (!layout) return null
    const i = starAt(nodes, layout, view.current, px, py, frame.visible)
    return i >= 0 ? { kind: 'star', i } : null
  }
  const move = (e) => {
    if (!frame) return
    const [px, py] = pointOf(e)
    setUnder(hit(px, py))
  }
  const click = (e) => {
    if (!frame) return
    const [px, py] = pointOf(e)
    const u = hit(px, py)
    // A deleted concept has nothing to read; a click on empty space closes
    // what a click opened.
    setSelected(u && u.kind === 'star' && !nodes[u.i].ghost ? nodes[u.i].path : null)
  }
  const close = () => {
    setSelected(null)
    if (canvasRef.current) canvasRef.current.focus()
  }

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
              <div className={`map-split${star ? ' has-reader' : ''}`}>
                <div className="replay-stage">
                  <canvas
                    ref={canvasRef}
                    className="replay-canvas"
                    role="img"
                    aria-label={`Replay of ${slug} at ${at ? new Date(at).toLocaleString() : 'the start'}: ${drawnCount(frame)} stars drawn, ${frame.counts.writes} writes, ${frame.counts.notes} notes, ${frame.counts.searches} searches.`}
                    onPointerMove={move}
                    onPointerLeave={() => setUnder(null)}
                    onClick={click}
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
                A mark on the ring above is an actor; the square on the band under the field is a note, filled while it waits and empty once it is consolidated.
                {model.tasks > 0 ? ` The ${model.tasks} tasks of the bundle are on the Board, and their rows are in the list alone.` : ''}
              </p>
              <div className="table-wrap">
                <table className="table">
                  <caption>The last {listed.length} events of the frame, oldest first — the whole window holds {model.events.length}</caption>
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
                      <EventRow key={model.events.length - listed.length + i} slug={slug} e={e} model={model} frame={frame} />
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
