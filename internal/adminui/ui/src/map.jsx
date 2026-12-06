// The map: a bundle's concepts as stars and its links as lines — what is in
// the bundle, how it is connected and where the islands are, at a glance,
// before any search. Routes: /map (the bundles) and /map/<slug>.
//
// One read of the admin API (GET …/graph) brings identifiers and counters —
// never a text. The layout is computed once: a force layout by hand
// (repulsion, the links' springs, a mild pull to the centre), in idle slices,
// and nothing is drawn before it is at rest — nothing moves after it, under
// reduced motion as without it. A hover reads what the page already holds:
// no request. Every mark reads as text: the list under the canvas is the
// same data. Every string of the API is a text node.
import { useContext, useEffect, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { Link, NavContext } from './router.jsx'
import { Frontmatter, Reader, browseTo, splitFile, statusWord } from './reader.jsx'
import { Failure, Loading, View } from './ui.jsx'
import './map.css'

const enc = encodeURIComponent
const apiBase = (slug) => `/api/admin/bundles/${enc(slug)}`
const apiConcept = (slug, path) => `${apiBase(slug)}/concepts/${String(path).split('/').map(enc).join('/')}`
const TAU = Math.PI * 2
const GOLDEN = Math.PI * (3 - Math.sqrt(5))
// A ring marks these trust tiers (the grammar: human-reviewed and verified).
const RING = new Set(['human-reviewed', 'verified'])
const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v))
// fit is a text with an ellipsis when it is wider than the box it is drawn in.
const fit = (ctx, text, max) => {
  if (ctx.measureText(text).width <= max) return text
  let end = text.length
  while (end > 1 && ctx.measureText(`${text.slice(0, end)}…`).width > max) end -= 1
  return `${text.slice(0, end)}…`
}
// hueOf is a type's place around the wheel: its name, hashed — the same on
// every load, and a type keeps its hue wherever it is drawn.
const hueOf = (type) => {
  let h = 0
  for (const ch of String(type || '')) h = (h * 31 + ch.codePointAt(0)) % 360
  return h
}
// A star's size is the square root of its chunks, clamped.
const radiusOf = (star) => clamp(3 + 1.6 * Math.sqrt(star.chunks || 0), 3, 12)
// field reads a view's field under both key shapes the API answers with.
const field = (obj, go, json) => (obj && typeof obj[go] !== 'undefined' ? obj[go] : obj ? obj[json] : undefined)

// newLayout seeds n stars on a phyllotaxis spiral — evenly spread, and the
// same on every load: no randomness. pairs is [from, to] by index, a pair a
// line. The layout cools from one step to the next and is at rest when a
// step is too small to see; a large bundle is cooled faster, so the work is
// bounded.
export function newLayout(n, pairs) {
  const x = new Float32Array(n)
  const y = new Float32Array(n)
  for (let i = 0; i < n; i++) {
    const r = 12 * Math.sqrt(i + 0.5)
    x[i] = r * Math.cos(i * GOLDEN)
    y[i] = r * Math.sin(i * GOLDEN)
  }
  const decay = n > 2500 ? 0.9 : n > 1200 ? 0.94 : 0.96
  return { n, pairs, x, y, dx: new Float32Array(n), dy: new Float32Array(n), k: 40, temp: 60, tick: 0, ticks: Math.ceil(Math.log(0.4 / 60) / Math.log(decay)), decay }
}

// tick runs one round of the layout in place and says whether it is at
// rest: every pair of stars near each other repels (the ideal distance k),
// a line is a spring, and a mild pull keeps the map about its centre.
export function tick(L) {
  const { n, pairs, x, y, dx, dy, k } = L
  dx.fill(0)
  dy.fill(0)
  const cut = k * k * 25
  for (let i = 0; i < n; i++) {
    for (let j = i + 1; j < n; j++) {
      const ex = x[i] - x[j]
      const ey = y[i] - y[j]
      let d2 = ex * ex + ey * ey
      if (d2 > cut) continue
      if (d2 < 0.01) d2 = 0.01
      const d = Math.sqrt(d2)
      const f = (k * k) / d
      dx[i] += (ex / d) * f
      dy[i] += (ey / d) * f
      dx[j] -= (ex / d) * f
      dy[j] -= (ey / d) * f
    }
  }
  for (let e = 0; e < pairs.length; e += 2) {
    const a = pairs[e]
    const b = pairs[e + 1]
    const ex = x[b] - x[a]
    const ey = y[b] - y[a]
    const d = Math.sqrt(ex * ex + ey * ey) || 0.1
    const f = (d * d) / k
    dx[a] += (ex / d) * f
    dy[a] += (ey / d) * f
    dx[b] -= (ex / d) * f
    dy[b] -= (ey / d) * f
  }
  for (let i = 0; i < n; i++) {
    dx[i] -= x[i] * 0.02
    dy[i] -= y[i] * 0.02
  }
  for (let i = 0; i < n; i++) {
    const m = Math.sqrt(dx[i] * dx[i] + dy[i] * dy[i]) || 1
    const step = Math.min(m, L.temp)
    x[i] += (dx[i] / m) * step
    y[i] += (dy[i] / m) * step
  }
  L.temp *= L.decay
  L.tick++
  return L.temp < 0.4
}

// starAt is the star under a point of the canvas, by the page's own
// arithmetic; -1 for empty space. A dimmed star (a search that does not
// match it) is not under the pointer.
function starAt(nodes, pos, view, px, py, match) {
  let best = -1
  let bestD = Infinity
  for (let i = 0; i < nodes.length; i++) {
    if (match && !match[i]) continue
    const dx = pos.x[i] * view.k + view.tx - px
    const dy = pos.y[i] * view.k + view.ty - py
    const d = Math.hypot(dx, dy)
    if (d <= Math.max(radiusOf(nodes[i]), 6) + 2 && d < bestD) {
      best = i
      bestD = d
    }
  }
  return best
}

// drawMap paints the map: the lines, the stubs that leave the view, the
// stars with their halos and rings, and — under the pointer — a star's
// title and path. Everything is passed in; it asks nothing. The stars'
// lightness and chroma are the canvas's tokens, so the dark mode is drawn,
// not inverted.
function drawMap(canvas, m) {
  const dpr = window.devicePixelRatio || 1
  const w = canvas.width / dpr
  const h = canvas.height / dpr
  if (w < 1 || h < 1) return
  const ctx = canvas.getContext('2d')
  const css = getComputedStyle(canvas)
  const token = (name) => css.getPropertyValue(name).trim()
  const fg = token('--color-fg')
  const muted = token('--color-muted')
  const accent = token('--color-accent')
  const surface = token('--color-raised')
  const border = token('--color-border-strong')
  const chroma = parseFloat(token('--star-chroma')) || 0.11
  const light = { stable: parseFloat(token('--star-stable-l')) || 0.6, draft: parseFloat(token('--star-draft-l')) || 0.8, gone: parseFloat(token('--star-gone-l')) || 0.66 }
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  // An engine that does not know oklch keeps the colour it had: hsl then.
  ctx.fillStyle = '#000000'
  ctx.fillStyle = `oklch(${light.stable} ${chroma} 140)`
  const okl = ctx.fillStyle !== '#000000'
  const colour = (l, c, hue) => (okl ? `oklch(${l} ${c} ${hue})` : `hsl(${hue} 72% ${Math.round(l * 100)}%)`)
  const { nodes, ends, pos, view, match, hovered, selected } = m
  const sx = (i) => pos.x[i] * view.k + view.tx
  const sy = (i) => pos.y[i] * view.k + view.ty
  ctx.clearRect(0, 0, w, h)

  // The lines: dimmed ones first, then those between two lit stars.
  ctx.lineWidth = 1
  ctx.strokeStyle = fg
  for (const lit of [false, true]) {
    ctx.globalAlpha = lit ? 0.42 : 0.05
    ctx.beginPath()
    for (const [a, b] of ends) {
      if (Boolean(match[a] && match[b]) !== lit) continue
      ctx.moveTo(sx(a), sy(a))
      ctx.lineTo(sx(b), sy(b))
    }
    ctx.stroke()
  }
  // A link out of the view ends in a faint stub, away from the centre.
  ctx.globalAlpha = 0.4
  ctx.strokeStyle = muted
  ctx.setLineDash([3, 3])
  ctx.beginPath()
  for (let i = 0; i < nodes.length; i++) {
    if (!nodes[i].stubs || !match[i]) continue
    const len = Math.hypot(pos.x[i], pos.y[i]) || 1
    const ux = pos.x[i] / len
    const uy = pos.y[i] / len
    const r = radiusOf(nodes[i])
    ctx.moveTo(sx(i) + ux * (r + 3), sy(i) + uy * (r + 3))
    ctx.lineTo(sx(i) + ux * (r + 16), sy(i) + uy * (r + 16))
  }
  ctx.stroke()
  ctx.setLineDash([])

  for (let i = 0; i < nodes.length; i++) {
    const n = nodes[i]
    const r = radiusOf(n)
    const X = sx(i)
    const Y = sy(i)
    ctx.globalAlpha = match[i] ? 1 : 0.12
    const hue = hueOf(n.type)
    if (n.status === 'deprecated') {
      // An outline only: the map's ground shows through it.
      ctx.lineWidth = 1.25
      ctx.strokeStyle = colour(light.gone, chroma, hue)
      ctx.fillStyle = surface
      ctx.beginPath()
      ctx.arc(X, Y, r - 0.6, 0, TAU)
      ctx.fill()
      ctx.stroke()
    } else {
      ctx.fillStyle = colour(n.status === 'draft' ? light.draft : light.stable, chroma, hue)
      ctx.beginPath()
      ctx.arc(X, Y, r, 0, TAU)
      ctx.fill()
    }
    if (n.waiting_episodes > 0) {
      // A halo of small dots: the episodes waiting for the concept.
      ctx.fillStyle = muted
      const dots = Math.min(n.waiting_episodes, 6)
      for (let d = 0; d < dots; d++) {
        const a = (d / dots) * TAU - Math.PI / 2
        ctx.beginPath()
        ctx.arc(X + Math.cos(a) * (r + 5), Y + Math.sin(a) * (r + 5), 1.3, 0, TAU)
        ctx.fill()
      }
    }
    if (RING.has(n.trust_tier)) {
      ctx.lineWidth = 1.25
      ctx.strokeStyle = accent
      ctx.beginPath()
      ctx.arc(X, Y, r + 2.5, 0, TAU)
      ctx.stroke()
    }
    if (i === hovered || i === selected) {
      ctx.lineWidth = i === selected ? 2 : 1.5
      ctx.strokeStyle = fg
      ctx.beginPath()
      ctx.arc(X, Y, r + (RING.has(n.trust_tier) ? 4.5 : 2.5), 0, TAU)
      ctx.stroke()
    }
  }

  if (hovered >= 0) {
    const n = nodes[hovered]
    const title = n.title || n.path
    const facts = `${statusWord(n.status, n.type)} · ${n.type} · ${n.chunks} chunks · ${n.degree} links`
    const body = token('--font-body')
    const mono = token('--font-mono')
    // The box is as wide as its longest line and no wider than the canvas, and
    // it stays inside it: a long title is cut with an ellipsis, never by the edge.
    const room = w - 36
    ctx.font = `600 13px ${body}`
    const head = fit(ctx, title, room)
    ctx.font = `12px ${mono}`
    const where = fit(ctx, n.path, room)
    const wherePx = ctx.measureText(where).width // in the face that draws it
    ctx.font = `600 13px ${body}`
    const bw = Math.ceil(Math.max(wherePx, ctx.measureText(head).width, 200)) + 20
    const bh = 58
    let bx = sx(hovered) + radiusOf(n) + 12
    const by = clamp(sy(hovered) - bh / 2, 8, h - bh - 8)
    if (bx + bw > w - 8) bx = sx(hovered) - radiusOf(n) - 12 - bw
    bx = clamp(bx, 8, w - bw - 8)
    ctx.globalAlpha = 1
    ctx.fillStyle = surface
    ctx.strokeStyle = border
    ctx.lineWidth = 1
    ctx.fillRect(bx, by, bw, bh)
    ctx.strokeRect(bx + 0.5, by + 0.5, bw - 1, bh - 1)
    ctx.fillStyle = fg
    ctx.fillText(head, bx + 10, by + 20)
    ctx.fillStyle = muted
    ctx.font = `12px ${mono}`
    ctx.fillText(where, bx + 10, by + 37)
    ctx.font = `12px ${body}`
    ctx.fillText(fit(ctx, facts, bw - 20), bx + 10, by + 50)
  }
}

// useGraph is the screen's one read of the map, and its retry.
function useGraph(slug) {
  const [st, setSt] = useState({ data: null, error: null, tick: 0 })
  useEffect(() => {
    let live = true
    setSt((s) => ({ ...s, data: null, error: null }))
    api.get(`${apiBase(slug)}/graph`).then(
      (d) => live && setSt((s) => ({ ...s, data: d })),
      (e) => live && setSt((s) => ({ ...s, error: e })),
    )
    return () => {
      live = false
    }
  }, [slug, st.tick])
  return { data: st.data, error: st.error, reload: () => setSt((s) => ({ ...s, tick: s.tick + 1 })) }
}

// useBundles is the switcher's bundles, and their retry.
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

// Switcher chooses the bundle among the installation's — the map's route
// follows. A bundle the list does not name is still drawn: it is the route's.
function Switcher({ slug, bundles, error }) {
  const navigate = useContext(NavContext)
  if (error || !Array.isArray(bundles)) return null
  if (!bundles.some((b) => b.slug === slug)) bundles = [...bundles, { slug, title: '' }]
  return (
    <p className="map-switch">
      <label htmlFor="map-bundle">Bundle</label>
      <select
        id="map-bundle"
        value={slug}
        onChange={(e) => navigate(`/map/${enc(e.target.value)}`)}
      >
        {bundles.map((b) => (
          <option key={b.slug} value={b.slug}>
            {b.slug}
          </option>
        ))}
      </select>
    </p>
  )
}

// Ends is a star's lines read as text: the path at the far end of each, a
// button that opens that star — the canvas is not the only way to the links.
function Ends({ paths, onOpen }) {
  return (
    <ul className="map-ends">
      {paths.map((p) => (
        <li key={p}>
          <button type="button" className="btn btn-quiet mono" onClick={() => onOpen(p)}>
            {p}
          </button>
        </li>
      ))}
    </ul>
  )
}

// StarReader is the concept a click opened, in the reader the content
// browser uses: one read of the concept, the star's own facts beside it and
// its lines as text. The whole of it — the chunks, the versions, the editor
// — is Browse's.
function StarReader({ slug, path, star, lines, onClose, onOpen }) {
  const [st, setSt] = useState({ data: null, error: null, tick: 0 })
  const heading = useRef(null)
  useEffect(() => {
    let live = true
    setSt((s) => ({ ...s, data: null, error: null }))
    api.get(apiConcept(slug, path)).then(
      (d) => live && setSt((s) => ({ ...s, data: d })),
      (e) => live && setSt((s) => ({ ...s, error: e })),
    )
    return () => {
      live = false
    }
  }, [slug, path, st.tick])
  useEffect(() => {
    if (heading.current) heading.current.focus()
  }, [])
  const content = field(st.data, 'Content', 'content')
  const file = splitFile(typeof content === 'string' ? content : '')
  // The time is the star's: the concept's view carries a version and no
  // updated_at. The version is the fetched file's — a writer may have saved a
  // newer one between the map's read and this one.
  const when = star.updated_at
  const version = field(st.data, 'Version', 'version')
  const newer = typeof version === 'number' && version !== star.version
  return (
    <aside className="map-reader" aria-labelledby="map-reader-title">
      <div className="map-reader-head">
        <h2 id="map-reader-title" tabIndex={-1} ref={heading}>
          {star.title || star.path}
        </h2>
        <button type="button" className="btn btn-quiet" onClick={onClose}>
          Close
        </button>
      </div>
      <p className="mono map-reader-path">{star.path}</p>
      <dl className="map-facts">
        <dt>Type</dt>
        <dd>{star.type}</dd>
        <dt>Status</dt>
        <dd>{statusWord(star.status, star.type)}</dd>
        <dt>Trust tier</dt>
        <dd>{star.trust_tier || 'unverified'}</dd>
        <dt>Chunks</dt>
        <dd>{star.chunks}</dd>
        <dt>Links</dt>
        <dd>
          {star.links_in} in · {star.links_out} out
          {star.stubs > 0 ? ` · ${star.stubs} out of the view` : ''}
        </dd>
        {lines.to.length > 0 && (
          <>
            <dt>Links to</dt>
            <dd>
              <Ends paths={lines.to} onOpen={onOpen} />
            </dd>
          </>
        )}
        {lines.from.length > 0 && (
          <>
            <dt>Linked from</dt>
            <dd>
              <Ends paths={lines.from} onOpen={onOpen} />
            </dd>
          </>
        )}
        <dt>Version</dt>
        <dd>{version === undefined ? star.version : version}</dd>
        <dt>Updated</dt>
        <dd>{when ? withMillis(when) : '—'}</dd>
      </dl>
      {newer && (
        <p className="help">
          The file is version <span className="num">{version}</span>; the map read version <span className="num">{star.version}</span>, and the
          facts beside it are that one&apos;s.
        </p>
      )}
      {st.error && <Failure error={st.error} onRetry={() => setSt((s) => ({ ...s, tick: s.tick + 1 }))} />}
      {!st.data && !st.error && <Loading what="the concept" />}
      {st.data && (
        <>
          <Frontmatter raw={file.frontmatter} />
          <Reader body={file.body} slug={slug} path={path} />
        </>
      )}
      <p>
        <Link to={browseTo(slug, path)} className="btn btn-quiet">
          Open in Browse
        </Link>
      </p>
    </aside>
  )
}

// withMillis is an instant as the API gives it, cut to the second.
function withMillis(when) {
  const d = new Date(when)
  return Number.isNaN(d.getTime()) ? when : d.toISOString().slice(0, 19).replace('T', ' ')
}

// MapHead is /map: the bundles, a map each.
function MapHead() {
  const bundles = useBundles()
  return (
    <View title="Map">
      <p className="lede">A bundle as a sky: its concepts as stars, its links as lines — what is in it, how it is connected, and where the islands are, before any search.</p>
      <p className="help">A star&apos;s size is its chunks, its hue its type, its lightness its status. The same data is a list under every canvas.</p>
      {bundles.error && <Failure error={bundles.error} onRetry={bundles.reload} />}
      {Array.isArray(bundles.data) && bundles.data.length === 0 && (
        <p className="state">
          No bundle yet. One is made behind a token that may — through memory_put, or the admin API&apos;s POST /bundles; its first concept is its
          first star.
        </p>
      )}
      {Array.isArray(bundles.data) && bundles.data.length > 0 && (
        <ul className="map-bundles">
          {bundles.data.map((b) => (
            <li key={b.slug}>
              <Link to={`/map/${enc(b.slug)}`} className="mono">
                {b.slug}
              </Link>
              <span>{b.title || '—'} · {b.concepts} concepts</span>
            </li>
          ))}
        </ul>
      )}
      {!bundles.data && !bundles.error && <Loading what="the bundles" />}
    </View>
  )
}

// StarMap is /map/<slug>: the canvas, its bar (the question is the view's
// lede), the legend, and the list.
function StarMap({ slug }) {
  const q = useGraph(slug)
  const bundles = useBundles()
  const g = q.data
  const nodes = g && Array.isArray(g.nodes) ? g.nodes : []
  const links = g && Array.isArray(g.links) ? g.links : []
  const [query, setQuery] = useState('')
  const [layout, setLayout] = useState(null) // {x, y}: the stars at rest
  const [hovered, setHovered] = useState(-1)
  const [selected, setSelected] = useState(null)
  const [, setStamp] = useState(0)
  const canvasRef = useRef(null)
  const progressRef = useRef(null)
  const view = useRef({ k: 1, tx: 0, ty: 0 })
  const drag = useRef(null)
  const bump = () => setStamp((n) => n + 1)

  // The line's ends, by index.
  const ends = useMemo(() => {
    const at = new Map(nodes.map((n, i) => [n.path, i]))
    const out = []
    for (const l of links) {
      const a = at.get(l.from)
      const b = at.get(l.to)
      if (a !== undefined && b !== undefined && a !== b) out.push([a, b])
    }
    return out
  }, [nodes, links])
  // A star's lines as text, for its reader: where they go and where they come
  // from — the self-link, which the canvas does not draw, is in neither; a
  // path is named once, whatever kinds of line reach it.
  const lines = useMemo(() => {
    const to = new Set()
    const from = new Set()
    for (const l of links) {
      if (l.to === l.from) continue
      if (l.from === selected) to.add(l.to)
      if (l.to === selected) from.add(l.from)
    }
    return { to: [...to].sort(), from: [...from].sort() }
  }, [links, selected])
  const match = useMemo(() => {
    const s = query.trim().toLowerCase()
    return nodes.map((n) => !s || String(n.title || '').toLowerCase().includes(s) || String(n.path || '').toLowerCase().includes(s))
  }, [nodes, query])
  const types = useMemo(() => {
    const seen = new Map()
    for (const n of nodes) seen.set(n.type, (seen.get(n.type) || 0) + 1)
    return [...seen.entries()].sort((a, b) => b[1] - a[1] || String(a[0]).localeCompare(String(b[0])))
  }, [nodes])

  const drawn = nodes.length > 0
  // The size of the canvas follows its box; a change repaints, the centre of
  // the map kept where it was. The canvas mounts with the data.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return undefined
    const size = () => {
      const dpr = window.devicePixelRatio || 1
      const before = canvas.width / dpr
      const above = canvas.height / dpr
      canvas.width = Math.max(1, Math.round(canvas.clientWidth * dpr))
      canvas.height = Math.max(1, Math.round(canvas.clientHeight * dpr))
      view.current.tx += (canvas.width / dpr - before) / 2
      view.current.ty += (canvas.height / dpr - above) / 2
      bump()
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
  }, [drawn])

  // The layout: computed once, in idle slices; drawn when it is at rest.
  useEffect(() => {
    setLayout(null)
    setHovered(-1)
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
      fit(L.x, L.y)
      setLayout({ x: L.x, y: L.y })
    }
    // fit centres the map in its box.
    const fit = (x, y) => {
      const canvas = canvasRef.current
      if (!canvas) return
      const dpr = window.devicePixelRatio || 1
      const w = canvas.width / dpr
      const h = canvas.height / dpr
      let x0 = Infinity
      let y0 = Infinity
      let x1 = -Infinity
      let y1 = -Infinity
      for (let i = 0; i < x.length; i++) {
        x0 = Math.min(x0, x[i])
        y0 = Math.min(y0, y[i])
        x1 = Math.max(x1, x[i])
        y1 = Math.max(y1, y[i])
      }
      const k = Math.min(1.6, (0.9 * Math.min(w / Math.max(x1 - x0, 1), h / Math.max(y1 - y0, 1))))
      view.current = { k, tx: w / 2 - ((x0 + x1) / 2) * k, ty: h / 2 - ((y0 + y1) / 2) * k }
    }
    schedule()
    return () => {
      live = false
      if (hasIdle) window.cancelIdleCallback(idle)
      else window.clearTimeout(idle)
    }
  }, [nodes, ends])

  // Paint after every render: the view, the hover and the search each
  // change what the canvas shows.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas || !layout) return
    // (selectedIndex is read after it is set: the effect runs after the render)
    drawMap(canvas, { nodes, ends, pos: layout, view: view.current, match, hovered, selected: selectedIndex })
  })

  // The wheel zooms about the pointer; a passive listener cannot keep the
  // page from scrolling, so this one is the canvas's own.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return undefined
    const zoom = (e) => {
      e.preventDefault()
      const rect = canvas.getBoundingClientRect()
      const v = view.current
      const k = clamp(v.k * Math.exp(-e.deltaY * 0.0015), 0.1, 8)
      v.tx = e.clientX - rect.left - ((e.clientX - rect.left - v.tx) * k) / v.k
      v.ty = e.clientY - rect.top - ((e.clientY - rect.top - v.ty) * k) / v.k
      v.k = k
      bump()
    }
    canvas.addEventListener('wheel', zoom, { passive: false })
    return () => canvas.removeEventListener('wheel', zoom)
  }, [drawn])

  const zoomBy = (f) => {
    const canvas = canvasRef.current
    const v = view.current
    const k = clamp(v.k * f, 0.1, 8)
    const px = canvas.clientWidth / 2
    const py = canvas.clientHeight / 2
    v.tx = px - ((px - v.tx) * k) / v.k
    v.ty = py - ((py - v.ty) * k) / v.k
    v.k = k
    bump()
  }
  const pointOf = (e) => {
    const rect = e.currentTarget.getBoundingClientRect()
    return [e.clientX - rect.left, e.clientY - rect.top]
  }
  // A drag belongs to the pointer that started it: a second touch, pressed
  // over a star and released, neither ends the first one's drag nor selects —
  // every handler but the first's own leaves the record alone.
  const down = (e) => {
    if (e.button !== 0) return
    if (drag.current) return
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = { id: e.pointerId, x: e.clientX, y: e.clientY, tx: view.current.tx, ty: view.current.ty, moved: false }
  }
  const move = (e) => {
    const d = drag.current
    if (d && d.id !== e.pointerId) return
    if (!d) {
      if (layout) {
        const [px, py] = pointOf(e)
        const i = starAt(nodes, layout, view.current, px, py, match)
        if (i !== hovered) setHovered(i)
      }
      return
    }
    const dx = e.clientX - d.x
    const dy = e.clientY - d.y
    if (Math.hypot(dx, dy) > 3) d.moved = true
    if (d.moved) {
      view.current.tx = d.tx + dx
      view.current.ty = d.ty + dy
      bump()
    }
  }
  const up = (e) => {
    const d = drag.current
    if (!d || d.id !== e.pointerId) return
    drag.current = null
    if (d.moved || !layout) return
    const [px, py] = pointOf(e)
    const i = starAt(nodes, layout, view.current, px, py, match)
    // A click on empty space closes what a click opened.
    if (i < 0) setSelected(null)
    else {
      setHovered(i)
      setSelected(nodes[i].path)
    }
  }
  // A pointer the browser cancels — or takes the capture from — ends its
  // drag and selects nothing; a record left behind would refuse the next press.
  const drop = (e) => {
    if (drag.current && drag.current.id === e.pointerId) drag.current = null
  }
  const leave = () => {
    if (!drag.current) setHovered(-1)
  }
  const key = (e) => {
    const v = view.current
    const step = 48
    if (e.key === 'ArrowLeft') v.tx += step
    else if (e.key === 'ArrowRight') v.tx -= step
    else if (e.key === 'ArrowUp') v.ty += step
    else if (e.key === 'ArrowDown') v.ty -= step
    else if (e.key === '+' || e.key === '=') zoomBy(1.25)
    else if (e.key === '-') zoomBy(0.8)
    else return
    e.preventDefault()
    bump()
  }
  const close = () => {
    setSelected(null)
    if (canvasRef.current) canvasRef.current.focus()
  }

  const shown = nodes.filter((_, i) => match[i])
  const selectedIndex = selected ? nodes.findIndex((n) => n.path === selected) : -1
  const star = selectedIndex >= 0 ? nodes[selectedIndex] : null
  const under = hovered >= 0 ? nodes[hovered] : null
  return (
    <View title={`Map · ${slug}`}>
      <p className="lede">What is in this bundle, how is it connected, and where are the islands — at a glance, before any search.</p>
      {!bundles.error && <Switcher slug={slug} bundles={bundles.data} />}
      {q.error && <Failure error={q.error} onRetry={q.reload} />}
      {g && nodes.length === 0 && (
        <p className="state">
          Nothing to draw: this bundle has no current or deprecated concept
          {g.tasks > 0 ? ` — its ${g.tasks} tasks are on the Board` : ''}. A concept written through memory_put or the admin API is a star.
        </p>
      )}
      {nodes.length > 0 && (
        <>
          <div className="map-bar">
            <p className="map-search">
              <label htmlFor="map-query">Find</label>
              <input id="map-query" type="search" value={query} placeholder="A title or a path" onChange={(e) => setQuery(e.target.value)} />
            </p>
            <div className="map-zoom" role="group" aria-label="Zoom and move the map">
              <button type="button" className="btn btn-quiet" onClick={() => zoomBy(1.25)} aria-label="Zoom in">
                +
              </button>
              <button type="button" className="btn btn-quiet" onClick={() => zoomBy(0.8)} aria-label="Zoom out">
                −
              </button>
            </div>
          </div>
          <ul className="map-legend" aria-label="Legend">
            <li>
              <span className="map-key" aria-hidden="true" /> stable
            </li>
            <li>
              <span className="map-key map-key-draft" aria-hidden="true" /> draft
            </li>
            <li>
              <span className="map-key map-key-deprecated" aria-hidden="true" /> deprecated
            </li>
            <li>
              <span className="map-key map-key-ring" aria-hidden="true" /> human-reviewed or verified
            </li>
            <li>
              <span className="map-key map-key-halo" aria-hidden="true" /> episodes waiting
            </li>
            <li>
              <span className="map-key map-key-stub" aria-hidden="true" /> a link out of the view
            </li>
            {types.map(([type, count]) => (
              <li key={type}>
                <span className="map-key map-key-type" style={{ '--star-hue': hueOf(type) }} aria-hidden="true" /> {type}
                {' · '}
                <span className="num">{count}</span>
              </li>
            ))}
          </ul>
          <p className="help">
            <span className="num">{nodes.length}</span> stars · <span className="num">{ends.length}</span> lines · <span className="num">{g.islands}</span> islands
            {g.tasks > 0 ? ` · ${g.tasks} tasks are on the Board, not here` : ''}
            {g.truncated ? ` · the ${nodes.length} most linked of ${g.total}: ${g.left_out} are left out, and a link to one ends in a stub` : ''}
          </p>
          <div className={`map-split${star ? ' has-reader' : ''}`}>
            <div className="map-stage">
              <canvas
                ref={canvasRef}
                className="map-canvas"
                tabIndex={0}
                aria-label={`Map of ${slug}: ${nodes.length} concepts as stars and ${ends.length} links as lines. The arrows move it, plus and minus zoom it; the list under it carries the same data.`}
                onPointerDown={down}
                onPointerMove={move}
                onPointerUp={up}
                onPointerCancel={drop}
                onLostPointerCapture={drop}
                onPointerLeave={leave}
                onKeyDown={key}
              />
              {!layout && (
                <p className="map-progress" role="status">
                  Laying out <span className="num">{nodes.length}</span> stars… <span ref={progressRef}>0 %</span>
                </p>
              )}
            </div>
            {star && (
              <StarReader key={star.path} slug={slug} path={star.path} star={star} lines={lines} onClose={close} onOpen={setSelected} />
            )}
          </div>
          <p className="map-hover">{under ? `${under.title || under.path} — ${under.path}` : 'Hover a star for its title and path; click it to read the concept here, click empty space to close it. The wheel zooms, a drag moves the map.'}</p>
          <details className="map-list">
            <summary>
              Read it as a list — <span className="num">{shown.length}</span> of <span className="num">{nodes.length}</span> stars
            </summary>
            <div className="map-list-wrap">
              <table>
                <caption>Every star of the map as the API answers it, with its counts</caption>
                <thead>
                  <tr>
                    <th scope="col">Path</th>
                    <th scope="col">Title</th>
                    <th scope="col">Type</th>
                    <th scope="col">Status</th>
                    <th scope="col">Trust tier</th>
                    <th scope="col" className="num">Chunks</th>
                    <th scope="col" className="num">In</th>
                    <th scope="col" className="num">Out</th>
                    <th scope="col" className="num">Waiting</th>
                    <th scope="col" className="num">Out of view</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((n) => (
                    <tr key={n.path}>
                      <td>
                        <button type="button" className="map-open mono" onClick={() => setSelected(n.path)}>
                          {n.path}
                        </button>
                      </td>
                      <td>{n.title || '—'}</td>
                      <td>{n.type}</td>
                      <td>{statusWord(n.status, n.type)}</td>
                      <td>{n.trust_tier || 'unverified'}</td>
                      <td className="num">{n.chunks}</td>
                      <td className="num">{n.links_in}</td>
                      <td className="num">{n.links_out}</td>
                      <td className="num">{n.waiting_episodes}</td>
                      <td className="num">{n.stubs}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </details>
        </>
      )}
    </View>
  )
}

// MapScreen is the section's screen: /map (the bundles) or /map/<slug>. It is
// not named `Map`: a top-level function is its module's own name, and every
// `new Map(…)` of this file would then build the screen instead of the
// collection — the map crashed on its first render until it took this name.
export default function MapScreen({ route }) {
  const part = route.split('/')[2]
  // A slug that does not decode — /map/%ZZ — is no bundle: the list is
  // shown, and a throw in a render takes the console down with it.
  let slug = ''
  try {
    slug = part ? decodeURIComponent(part) : ''
  } catch {
    slug = ''
  }
  return slug ? <StarMap key={slug} slug={slug} /> : <MapHead />
}
