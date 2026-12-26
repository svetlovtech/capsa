// The map: a bundle's concepts as stars and its links as lines — what is in
// the bundle, how it is connected and where the islands are, at a glance,
// before any search. Routes: /map (the bundles) and /map/<slug>.
//
// One read of the admin API (GET …/graph) brings identifiers and counters —
// never a text. The route opens in 3D: the graph is laid out in a worker and
// drawn on the GPU, by a chunk loaded the first time the view mounts. The flat
// map is the second view — cheap and printable; its layout settles once in
// idle slices — and the one the page falls back to without WebGL 2. Under
// reduced motion nothing assembles itself and nothing pulses.
// A control chooses what joins the stars: the
// links, or the near edges — the same route asked with near=1, read when Near
// is chosen the first time and kept while the page stands. One kind of line is
// on the canvas at a time. A hover reads what the page already holds:
// no request. Every mark reads as text: the list under the canvas is the
// same data, and a star's reader names its nearest with their scores. Every
// string of the API is a text node.
import { Fragment, useContext, useEffect, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { isAdmin, levelOn, NO_BASE, notGiven } from './access.js'
import { Link, NavContext } from './router.jsx'
import { Frontmatter, Reader, browseTo, splitFile, statusWord } from './reader.jsx'
import { Gallery } from './gallery.jsx'
import { Failure, Loading, View, When } from './ui.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { RING, TAU, clamp, drawStar, fit, fitLayout, hueOf, nearEnds, nearKept, nearScore, nearSaid, nearestOf, newLayout, radiusOf, starAt, starPaint, tick } from './stars.js'
import { moveOf } from './graph3d/view.js'
import { HOPS, PATH_HOPS, alightOf, lightOf, matchesOf, missedTo, newTrail, pathOf, placeSearch, prunedPlace, reach, readPlace, searchOf, trailBack, trailForward, trailPush } from './graph3d/explore.js'
import { skyOf, skyPaint } from './graph3d/sky.js'
import { communitiesOf } from './graph3d/communities.js'
import { captionOf, hubsOf, listOf, maskOf, matchOf, pathSaid, saidOf, sentences } from './graph3d/legend.js' // the kinds the legend keeps pressed, the hubs and the constellations it lists
import { tourOf } from './graph3d/tour.js'
import * as walker from './walker.js'
import './map.css'

const enc = encodeURIComponent
const apiBase = (slug) => `/api/admin/bundles/${enc(slug)}`
const apiConcept = (slug, path) => `${apiBase(slug)}/concepts/${String(path).split('/').map(enc).join('/')}`
const tokenOf = (canvas, name) => getComputedStyle(canvas).getPropertyValue(name).trim()
// field reads a view's field under both key shapes the API answers with.
const field = (obj, go, json) => (obj && typeof obj[go] !== 'undefined' ? obj[go] : obj ? obj[json] : undefined)
// A hop of a path's caption shows a star's title, or its path when it has
// none — drawn as its segments, each a box that cannot break inside
// (`.map-path-seg`): the break stands after a slash alone, whatever rule the
// browser has for a hyphen inside a segment.
const hopClass = (star) => `map-path-hop${star.title ? '' : ' is-path'}`
const pathSegments = (p) =>
  String(p || '')
    .split('/')
    .map((seg, i) => (
      <Fragment key={i}>
        {i > 0 && '/'}
        <span className="map-path-seg">{seg}</span>
      </Fragment>
    ))
const hopSaid = (star) => star.title || pathSegments(star.path)

// drawMap paints the flat map: the lines, the stubs that leave the view, the
// stars with their rings, and — under the pointer — a star's
// title and path. Everything is passed in; it asks nothing. The stars'
// lightness and chroma are the canvas's tokens, so the dark mode is drawn,
// not inverted. One kind of line is drawn: the links, or — near — the near
// edges, in the muted ink, thinner than a link, and none leaves the canvas.
// The base's sky is painted first at every paint, over no ground of its own:
// the page's surface shows through it, so the flat Map stays light or dark
// with the theme and prints as it did. A nebula is drawn at the page's own
// lightness, read from the canvas's token with the stars': on a light page a
// faint tint just off the page's colour, on a dark page as the 3D stage's. The
// mask is the search's and the kinds the legend keeps pressed, as the page
// hands the 3D view: a star it leaves is faint, and a line to it is fainter.
// The paint asks whether the canvas's
// context stands before anything is touched: a canvas gives one kind of
// context, and the one the 3D view drew on gives no other — the flat Map is
// painted on a canvas of its own. What each star is drawn at is the page's
// (light: the hops of an opened star, a constellation chosen), as the 3D view
// lights them; its view does not move.
export function drawMap(canvas, m) {
  const dpr = window.devicePixelRatio || 1
  const w = canvas.width / dpr
  const h = canvas.height / dpr
  if (w < 1 || h < 1) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  const paint = starPaint(ctx)
  const fg = tokenOf(canvas, '--color-fg')
  const muted = tokenOf(canvas, '--color-muted')
  const border = tokenOf(canvas, '--color-border-strong')
  const { surface, accent } = paint
  const { nodes, ends, nearLines, pos, view, match, light, picked, hovered, selected, near, sky, path, to } = m
  // A star is alight when the search lights it at a half or more — or, while
  // a choice lights the canvas (the hops of an opened star, a constellation
  // chosen), whenever the choice does: the search dims what the choice
  // leaves, never the choice's own, as the 3D view lights them.
  const at = (i) => (light ? light[i] : 1)
  const alight = (i) => alightOf(Boolean(match[i]), at(i), picked)
  const sx = (i) => pos.x[i] * view.k + view.tx
  const sy = (i) => pos.y[i] * view.k + view.ty
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
  ctx.clearRect(0, 0, w, h)
  if (sky) skyPaint(ctx, w, h, sky, 'transparent', parseFloat(tokenOf(canvas, '--sky-light-l')) || 0)

  // The lines: dimmed ones first, then those between two lit stars.
  const pairs = near ? nearLines : ends
  ctx.lineWidth = near ? 0.75 : 1
  ctx.strokeStyle = near ? muted : fg
  for (const lit of [false, true]) {
    ctx.globalAlpha = near ? (lit ? 0.6 : 0.06) : lit ? 0.42 : 0.05
    ctx.beginPath()
    for (const [a, b] of pairs) {
      if ((alight(a) && alight(b)) !== lit) continue
      ctx.moveTo(sx(a), sy(a))
      ctx.lineTo(sx(b), sy(b))
    }
    ctx.stroke()
  }
  // The path between two stars: its lines in the accent, over the rest, and
  // its second end ringed as the opened star is.
  if (path && path.lines) {
    ctx.globalAlpha = 1
    ctx.lineWidth = 2
    ctx.strokeStyle = accent
    ctx.beginPath()
    for (const [a, b] of path.lines) {
      ctx.moveTo(sx(a), sy(a))
      ctx.lineTo(sx(b), sy(b))
    }
    ctx.stroke()
  }
  // A link out of the view ends in a faint stub, away from the centre.
  if (!near) {
    ctx.globalAlpha = 0.4
    ctx.strokeStyle = muted
    ctx.setLineDash([3, 3])
    ctx.beginPath()
    for (let i = 0; i < nodes.length; i++) {
      if (!nodes[i].stubs || !alight(i)) continue
      const len = Math.hypot(pos.x[i], pos.y[i]) || 1
      const ux = pos.x[i] / len
      const uy = pos.y[i] / len
      const r = radiusOf(nodes[i])
      ctx.moveTo(sx(i) + ux * (r + 3), sy(i) + uy * (r + 3))
      ctx.lineTo(sx(i) + ux * (r + 16), sy(i) + uy * (r + 16))
    }
    ctx.stroke()
    ctx.setLineDash([])
  }

  for (let i = 0; i < nodes.length; i++) {
    const n = nodes[i]
    const r = radiusOf(n)
    const X = sx(i)
    const Y = sy(i)
    ctx.globalAlpha = match[i] || alight(i) ? at(i) : 0.12
    drawStar(ctx, n, X, Y, r, paint)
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
    // The second end of a path is ringed in the accent, as the opened star is
    // in the ink.
    if (path && i === to && i !== selected && i !== hovered) {
      ctx.lineWidth = 2
      ctx.strokeStyle = accent
      ctx.beginPath()
      ctx.arc(X, Y, r + (RING.has(n.trust_tier) ? 4.5 : 2.5), 0, TAU)
      ctx.stroke()
    }
  }

  if (hovered >= 0) {
    const n = nodes[hovered]
    const title = n.title || n.path
    const facts = `${statusWord(n.status, n.type)} · ${n.type} · ${n.chunks} chunks · ${n.degree} links`
    const body = tokenOf(canvas, '--font-body')
    const mono = tokenOf(canvas, '--font-mono')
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

// Ends is a star's lines read as text: the path at the far end of each, with
// its score where the line is a near edge, a button that opens that star —
// the canvas is not the only way to the lines.
function Ends({ items, onOpen }) {
  return (
    <ul className="map-ends">
      {items.map((it) => (
        <li key={it.path}>
          <button type="button" className="btn btn-quiet mono" onClick={() => onOpen(it.path)}>
            {it.path}
            {it.score !== undefined && (
              <>
                {' · '}
                <span className="num">{nearScore(it.score)}</span>
              </>
            )}
          </button>
        </li>
      ))}
    </ul>
  )
}

// StarReader is the concept a click opened, in the reader the content
// browser uses: one read of the concept, the star's own facts beside it and
// its lines as text — under Near, its three nearest with their scores, each a
// way to that star. The whole of it — the chunks, the versions, the editor
// — is Browse's. The Replay opens the same reader beside its field.
export function StarReader({ slug, path, star, lines, nearest = null, onClose, onOpen, onBrowse }) {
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
  // The source is the view's: a Document's hash and reader as the server parsed them, absent for any
  // other concept.
  const source = field(st.data, 'Source', 'source')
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
              <Ends items={lines.to.map((p) => ({ path: p }))} onOpen={onOpen} />
            </dd>
          </>
        )}
        {lines.from.length > 0 && (
          <>
            <dt>Linked from</dt>
            <dd>
              <Ends items={lines.from.map((p) => ({ path: p }))} onOpen={onOpen} />
            </dd>
          </>
        )}
        {nearest && (
          <>
            <dt>Nearest by meaning</dt>
            <dd>{nearest.length > 0 ? <Ends items={nearest} onOpen={onOpen} /> : 'No near edge yet — the pass makes them after the vectors.'}</dd>
          </>
        )}
        <dt>Version</dt>
        <dd>{version === undefined ? star.version : version}</dd>
        <dt>Updated</dt>
        <dd>
          <When at={when} />
        </dd>
      </dl>
      {nearest && (
        <p className="help">
          A near edge goes from this concept to one of its three nearest by the vectors of their chunks; the figure is the cosine between them, 1 the
          nearest.
        </p>
      )}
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
          <Reader body={file.body} source={source} slug={slug} path={path} />
        </>
      )}
      <p onClick={onBrowse}>
        <Link to={browseTo(slug, path)} className="btn btn-quiet">
          Open in Browse
        </Link>
      </p>
    </aside>
  )
}

// MapHead is /map: the gallery — every base a card with a still of its own
// galaxy — and, under it, the list of the bases as text.
function MapHead({ me }) {
  const bundles = useBundles()
  const admin = isAdmin(me)
  return (
    <View title="Knowledge graph">
      <p className="lede">Each base is a galaxy of its own: its concepts as stars and its links as lines, as the Graph opens them. Choose a card to go into one, or take the list under the gallery.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="help">A star&apos;s size is its chunks, its hue its type, its lightness its status. The same data is a list under every canvas.</p>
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
          <Gallery bundles={bundles.data} me={me} />
          <h2 className="gallery-list-title">The bases as a list</h2>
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
        </>
      )}
      {!bundles.data && !bundles.error && <Loading what="the bundles" />}
    </View>
  )
}

// StarMap is /map/<slug>: the canvas — the graph in 3D or the flat map — its
// bar (the question is the view's lede), the legend, and the list.
// The line that says why the flat Map stands in for the 3D view.
export function FallbackLine({ reason }) {
  if (!reason) return null
  return (
    <p className="state" role="status">
      {reason === 'lost'
        ? 'The graphics context was lost; the flat map is drawn instead.'
        : reason === 'chunk'
          ? 'The graph could not be loaded; the flat map is drawn instead.'
          : 'The graph needs WebGL 2, which this browser does not give; the flat map is drawn instead.'}
    </p>
  )
}

function StarMap({ slug }) {
  const q = useGraph(slug)
  const bundles = useBundles()
  const g = q.data
  const nodes = g && Array.isArray(g.nodes) ? g.nodes : []
  const links = g && Array.isArray(g.links) ? g.links : []
  const [query, setQuery] = useState('')
  // The place is in the address — the star opened, Near, the hops and the
  // kinds the legend keeps pressed — read on load and on popstate, written in
  // place at every change, as the Board's
  // table writes its queries: no history row.
  const [place, setPlace] = useState(() => readPlace(window.location.search))
  // The finder's list and its choice, the trail of the stars opened in turn
  // and the constellation the legend chose.
  const [listing, setListing] = useState(false)
  const [choice, setChoice] = useState(0)
  // The «Path to» finder: the second star of a path, its list and its choice.
  const [toQuery, setToQuery] = useState('')
  const [toListing, setToListing] = useState(false)
  const [toChoice, setToChoice] = useState(0)
  const toRef = useRef(null)
  const [trail, setTrail] = useState(newTrail)
  const [constellation, setConstellation] = useState(null)
  // The turn and the tour: how «Turn» stands — pressed, and pressable, which
  // it is where the page lets the galaxy turn and under a tour —, the stop
  // the tour names — a caption over the canvas — and whether motion is
  // reduced, under which neither button is shown.
  const [turn, setTurn] = useState({ pressed: false, can: false })
  const [stop, setStop] = useState(null)
  const touring = useRef(false)
  const [calm, setCalm] = useState(() => Boolean(window.matchMedia('(prefers-reduced-motion: reduce)').matches))
  // The route opens in 3D; the flat Map is the second view. A browser that
  // gives no WebGL 2, or loses it, is sent back to it, and the line says why.
  const [space, setSpace] = useState(true)
  const [fallback, setFallback] = useState(null)
  const [loading, setLoading] = useState(false)
  const [phase, setPhase] = useState(null)
  const scene = useRef(null)
  const layer = useRef(null)
  const latest = useRef(null)
  const container = useRef(null)
  const [canExpand, setCanExpand] = useState(false)
  const [expanded, setExpanded] = useState(false)
  const [layout, setLayout] = useState(null) // {x, y}: the stars at rest
  const [hovered, setHovered] = useState(-1)
  const selected = place.star || null
  const hops = place.hop
  const kinds = place.kinds ?? [] // the kinds the legend keeps pressed: none is every star
  const [, setStamp] = useState(0)
  // What joins the stars: the links until a choice says the near edges. One
  // kind of line is on the canvas at a time.
  // The kind of line stands in the address: near=1 chooses Near.
  const kind = place.near ? 'near' : 'links'
  // The near edges, once read: kept for the link graph they belong to, so a
  // link graph read again reads them again — and for no other reason.
  const [held, setHeld] = useState(null)
  const canvasRef = useRef(null)
  const progressRef = useRef(null)
  const view = useRef({ k: 1, tx: 0, ty: 0 })
  const selectedIndex = selected ? nodes.findIndex((n) => n.path === selected) : -1
  const toIndex = place.to ? nodes.findIndex((n) => n.path === place.to) : -1
  const drag = useRef(null)
  const pendingClick = useRef(null)
  const bump = () => setStamp((n) => n + 1)
  const placeRef = useRef(place)
  // pruned is a place as the base keeps it once its graph is there — a star
  // it does not draw and a kind it lacks are dropped, the two together; a
  // ref, for the popstate reader, which must ask of the graph as it stands.
  const pruned = useRef((place) => place)
  pruned.current = (place) => (g ? prunedPlace(place, nodes) : place)
  // missed is the second star of a path the address named and the map does not
  // draw: the address drops it, as it drops every star it does not draw, and
  // the caption says so — no path was walked — until the path is asked again
  // or cleared.
  const [missed, setMissed] = useState(null)
  const trailRef = useRef(trail)
  const constellationRef = useRef(constellation)
  const queryRef = useRef(query)
  const findRef = useRef(null)
  const flight = useRef(null) // a star to fly to when the graph comes to rest
  const pathFlight = useRef(null) // a path's stars to frame when the graph comes to rest
  const phaseAt = useRef(null)
  const focused = useRef(undefined) // the constellation the scene lights
  constellationRef.current = constellation
  queryRef.current = query
  // writePlace is the place after a change: the address in place, then the page.
  const writePlace = (patch) => {
    const next = { ...placeRef.current, ...patch }
    const search = placeSearch(next)
    window.history.replaceState(null, '', `${window.location.pathname}${search ? `?${search}` : ''}${window.location.hash}`)
    placeRef.current = next
    setPlace(next)
  }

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
  // The near edges on the canvas: those of the answer that join two stars
  // drawn. They are the lines while Near is chosen and the answer is in;
  // until it is — or after a read that failed — the links stay on the canvas,
  // and Links stays one choice away.
  const near = held && held.for === g ? held : null
  const nearLines = useMemo(() => nearEnds(near && near.status === 'ready' ? near.edges : null, nodes), [near, nodes])
  const showNear = kind === 'near' && Boolean(near) && near.status === 'ready'
  // A star's list under Near: its three nearest, the nearest first.
  const nearest = useMemo(() => (showNear ? nearestOf(near.edges, selected) : null), [showNear, near, selected])
  // The base's sky: from its name alone, the same on every load.
  const sky = useMemo(() => skyOf(slug), [slug])
  // The constellations: the communities of the lines on the canvas — the
  // links, or the near edges — found from the lines alone, never from the
  // layout, so choosing Near finds them again and lays nothing out. The scene
  // draws and names them from its rest; the legend reads them here. A
  // constellation is named by its hub's title.
  const onCanvas = showNear ? nearLines : ends
  const constellations = useMemo(() => {
    const flat = new Int32Array(onCanvas.length * 2)
    onCanvas.forEach(([a, b], i) => flat.set([a, b], i * 2))
    return communitiesOf(nodes.length, flat).groups
  }, [nodes.length, onCanvas])
  const constellationNames = useMemo(() => Object.fromEntries(constellations.map((g) => [g.id, nodes[g.hub]?.title || nodes[g.hub]?.path || ''])), [constellations, nodes])
  // The stars by their links, the most linked first, and the tour: the stops
  // «Show me around» visits, from what the page holds.
  const hubs = useMemo(
    () => nodes.map((_, i) => i).sort((a, b) => nodes[b].links_in + nodes[b].links_out - nodes[a].links_in - nodes[a].links_out || a - b),
    [nodes],
  )
  const tour = useMemo(() => tourOf(nodes, onCanvas, constellations, hubs), [nodes, onCanvas, constellations, hubs])
  // The legend's two lists, each a way into the galaxy: the constellations —
  // ten at the most, the biggest first — and the most linked stars. Both are
  // read from what the page holds: no request.
  const named = useMemo(() => listOf(constellations), [constellations])
  const linked = useMemo(() => hubsOf(nodes), [nodes])
  // A clause of the counts, in the body's ink: what is not made yet, how many
  // stars wait. It stands above the canvas, where it is seen at the first
  // fold — the canvas's foot is under it on a screen a thousand high.
  const said = showNear ? nearSaid(nearLines.length, near.pending) : ''
  // The near edges are read when Near is chosen the first time, or asked for
  // again after a read that failed: never otherwise, and nothing is polled.
  const readNear = () => {
    if (!g) return
    setHeld({ for: g, status: 'loading' })
    api.get(`${apiBase(slug)}/graph?near=1`).then(
      (d) => setHeld({ for: g, status: 'ready', edges: nearKept(Array.isArray(d && d.near) ? d.near : [], g.nodes), pending: Number(d && d.near_pending) || 0 }),
      (error) => setHeld({ for: g, status: 'failed', error }),
    )
  }
  const choose = (to) => {
    scene.current?.input?.() // a control ends the turn and the tour
    writePlace({ near: to === 'near' })
    if (to === 'near' && !near) readNear()
  }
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
  // The search is a mask and the kinds pressed are another: the page hands
  // the scene and the flat Map what both keep — a star of a kind let go is
  // dimmed as a star the search leaves, in both views, and the lines among
  // the stars kept stay as they were. With no query and no kind pressed
  // there is no mask: the galaxy turns. The page's own match is an array at
  // every star all the same — the list, the picker and the finder read it so —
  // and keeps every star then.
  const bySearch = useMemo(() => searchOf(nodes, query), [nodes, query])
  const byKind = useMemo(() => maskOf(nodes, kinds), [nodes, kinds])
  const match = useMemo(() => matchOf(query, bySearch, byKind), [bySearch, query, byKind])
  // The finder's list — the most linked of the matches first — and what each
  // star is drawn at on the flat Map.
  const matches = useMemo(() => matchesOf(nodes, query), [nodes, query])
  // The «Path to» list is the finder's, over the stars drawn.
  const toMatches = useMemo(() => matchesOf(nodes, toQuery), [nodes, toQuery])
  // The path between the star opened and the second star: the shortest along
  // the links, from what the page holds — no request. Near edges are not
  // links: under Near no path is walked, and the control says so.
  const asked = selectedIndex >= 0 && toIndex >= 0 && !showNear
  const path = useMemo(() => (asked ? pathOf(ends, selectedIndex, toIndex) : null), [asked, ends, selectedIndex, toIndex])
  const lit = path && path.stars ? path : null // a path not found dims nothing
  const light = useMemo(
    () => lightOf(nodes.length, onCanvas, { selected: selectedIndex, hops, chosen: constellation ? [...constellation.stars] : null, path: lit }),
    [nodes.length, onCanvas, selectedIndex, hops, constellation, lit],
  )
  const listed = listing && query.trim() !== ''
  const types = useMemo(() => {
    const seen = new Map()
    for (const n of nodes) seen.set(n.type, (seen.get(n.type) || 0) + 1)
    return [...seen.entries()].sort((a, b) => b[1] - a[1] || String(a[0]).localeCompare(String(b[0])))
  }, [nodes])

  // The route opens in 3D unless the scene sent the page back to the flat Map.
  const three = space && !fallback
  // What the page holds of the graph, the lines, the search and the
  // selection: the scene is asked through it when its chunk has arrived. The
  // finder hands every star for no query; the scene is given no search then —
  // an all-true mask would read as one and keep the galaxy from turning.
  latest.current = { nodes, ends, lines: onCanvas, near: showNear, match: query.trim() || byKind ? match : null, selected: selectedIndex, names: constellationNames, constellations, hops, constellation, path: lit, calm }
  // flyTo frames a star and its one-hop neighbours over the lines on the
  // canvas — the 3D view's alone: the flat Map does not move. A graph still
  // assembling takes the flight at its rest.
  const flyTo = (path) => {
    if (!path || !three) return
    if (!scene.current?.frame || phaseAt.current !== 'rest') {
      flight.current = path
      return
    }
    const i = latest.current.nodes.findIndex((n) => n.path === path)
    if (i >= 0) scene.current.frame(reach(latest.current.lines, i))
  }
  const drawn = nodes.length > 0
  useEffect(() => {
    const syncSize = () => setExpanded(Boolean(document.fullscreenElement) && document.fullscreenElement === container.current)
    setCanExpand(!!document.fullscreenEnabled)
    syncSize()
    document.addEventListener('fullscreenchange', syncSize)
    return () => document.removeEventListener('fullscreenchange', syncSize)
  }, [])
  // Under reduced motion the galaxy neither turns nor is toured.
  useEffect(() => {
    const preference = window.matchMedia('(prefers-reduced-motion: reduce)')
    const sync = () => setCalm(preference.matches)
    preference.addEventListener('change', sync)
    return () => preference.removeEventListener('change', sync)
  }, [])

  // The 3D view: its chunk is loaded the first time it mounts, the scene is
  // made on the canvas, and the graph is handed to it — again whenever the
  // bundle is read again, which lays it out again. What the page holds of
  // the lines, the search and the selection is applied as it changes.
  useEffect(() => {
    if (!three || !drawn || !canvasRef.current || !layer.current) return undefined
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
        engine = createGraph(canvasRef.current, layer.current, {
          onHover: setHovered,
          // A click on a star opens the reader, and the camera does not move.
          onOpen: (i) => openStar(i < 0 ? null : (nodes[i]?.path ?? null), false),
          onPhase: (at) => {
            setPhase(at)
            phaseAt.current = at
            // A star read from the address is flown to when the graph comes to rest.
            if (at === 'rest' && flight.current) {
              const path = flight.current
              flight.current = null
              flyTo(path)
            }
            // A path read from the address frames its stars then, the same way.
            if (at === 'rest' && pathFlight.current) {
              scene.current?.frame?.(pathFlight.current)
              pathFlight.current = null
            }
          },
          progress: (f) => {
            if (progressRef.current) progressRef.current.textContent = `${Math.min(99, Math.round(100 * f))} %`
          },
          onFallback: setFallback,
          onTurn: (pressed, can) => setTurn((t) => (t.pressed === pressed && t.can === can ? t : { pressed, can })),
          // The tour's stop is its caption; null is the tour ended.
          onTour: (at) => {
            touring.current = Boolean(at)
            setStop(at)
          },
          facts: (i) => {
            const n = nodes[i]
            return `${statusWord(n.status, n.type)} · ${n.type} · ${n.chunks} chunks · ${n.degree} links`
          },
        })
        scene.current = engine
        const now = latest.current
        engine.nodes(now.nodes, now.ends, slug)
        engine.lines(now.lines, now.near)
        engine.constellations?.(now.names, now.constellations)
        engine.match(now.match)
        engine.select(now.selected)
        engine.hops(now.hops)
        // A star the address names on load is flown to when the graph comes to
        // rest: the flight is kept for it, as for a star opened while it assembles.
        if (placeRef.current.star) flyTo(placeRef.current.star)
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
      scene.current = null
      touring.current = false
      setStop(null)
      setTurn({ pressed: false, can: false })
      focused.current = undefined
      flight.current = null
      pathFlight.current = null
      phaseAt.current = null
    }
  }, [drawn, three, nodes, ends])
  useEffect(() => {
    const now = latest.current
    if (!scene.current) return
    scene.current.lines(now.lines, now.near)
    scene.current.constellations?.(now.names, now.constellations)
    scene.current.match(now.match)
    scene.current.select(now.selected)
    scene.current.hops?.(now.hops)
    const key = now.path || now.constellation
    if (key !== focused.current) {
      // A constellation chosen lights its stars; its flight is the legend's own.
      // A path lights its stars the same way and frames them, flying unless
      // motion is reduced.
      focused.current = key
      scene.current.focus?.(now.path ? now.path.stars : now.constellation ? [...now.constellation.stars] : null)
      if (now.path && !now.calm) {
        // A graph still assembling takes the flight at its rest.
        if (phaseAt.current === 'rest') scene.current?.frame?.(now.path.stars)
        else pathFlight.current = now.path.stars
      } else {
        // A path cleared — or left for a constellation — while the graph
        // assembles takes no flight when the graph comes to rest.
        pathFlight.current = null
      }
    }
  })
  // An input anywhere on the stage — a pointer down or a key on a control
  // beside the canvas — lands the galaxy while it arrives: the stars at their
  // places at once. The canvas's own inputs are the engine's, and the turn
  // and a tour are not this listener's to end.
  useEffect(() => {
    const stage = container.current
    if (!three || !stage) return undefined
    const land = () => scene.current?.land?.()
    stage.addEventListener('pointerdown', land, true)
    stage.addEventListener('keydown', land, true)
    return () => {
      stage.removeEventListener('pointerdown', land, true)
      stage.removeEventListener('keydown', land, true)
    }
  }, [drawn, three])
  // The address is read again on popstate, and the star it names is flown to.
  // The graph does not change there, so a star the base does not draw and a
  // kind it lacks are dropped as the address is read.
  useEffect(() => {
    const onPop = () => {
      const before = placeRef.current.star
      const read = readPlace(window.location.search)
      const next = pruned.current(read)
      setMissed(next === read ? null : missedTo(read, nodes))
      if (next === read) {
        placeRef.current = next
        setPlace(next)
      } else writePlace(next)
      if (next.star && next.star !== before) flyTo(next.star)
    }
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [drawn, three])
  // The address may choose Near before any click did: its edges are read then,
  // once — as the button reads them.
  useEffect(() => {
    if (kind === 'near' && g && !near) readNear()
  }, [kind, g, near])
  // A star the base no longer draws, and a kind it lacks, are dropped from
  // the address when the graph comes or changes — the two together, in one
  // write: dropping one alone would leave the other until the graph changed.
  useEffect(() => {
    if (!g) return
    const here = placeRef.current
    const next = prunedPlace(here, nodes)
    if (next !== here) {
      setMissed(missedTo(here, nodes))
      writePlace(next)
    }
  }, [g, nodes])
  // `/` focuses the finder when no field has the focus; Esc clears the choice
  // — a constellation, then the hops — then the query, then the kinds. The
  // finder's own Esc closes its list and clears the query — and the «Path to»
  // box's does the same with its own: the rest stands.
  useEffect(() => {
    const onKey = (e) => {
      const t = e.target
      const field = t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable)
      if (e.key === '/' && !field) {
        e.preventDefault()
        findRef.current?.focus()
        setListing(true)
      } else if (e.key === 'Escape' && t !== findRef.current && t !== toRef.current) {
        // A tour under way ends by Esc: the whole galaxy again, nothing opened.
        if (touring.current) scene.current?.tour(null)
        else if (constellationRef.current) clearConstellation()
        else if (placeRef.current.hop) writePlace({ hop: 0 })
        else if (queryRef.current) {
          setQuery('')
          setListing(false)
        } else if (placeRef.current.kinds?.length) chooseKinds([])
      }
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [drawn, three])
  const expand = async () => {
    scene.current?.input?.() // a control ends the turn and the tour
    try {
      if (expanded) await document.exitFullscreen()
      else await container.current.requestFullscreen()
    } catch {
      setCanExpand(false)
    }
  }

  // The size of the flat map's canvas follows its box; a change repaints, the
  // centre of the map kept where it was. In 3D the scene follows its box
  // itself. The canvas mounts with the data.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas || three) return undefined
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
  }, [drawn, three])

  // The flat map's layout: computed once, in idle slices; drawn when it is at
  // rest. In 3D the scene lays the graph out in its worker.
  useEffect(() => {
    setLayout(null)
    setHovered(-1)
    if (nodes.length === 0 || three) return undefined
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
      const v = fitLayout(canvasRef.current, L.x, L.y)
      if (v) view.current = v
      setLayout({ x: L.x, y: L.y })
    }
    schedule()
    return () => {
      live = false
      if (hasIdle) window.cancelIdleCallback(idle)
      else window.clearTimeout(idle)
    }
  }, [nodes, ends, three])

  // Paint the flat map after every render: the view, the hover and the search
  // each change what the canvas shows.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas || !layout || three || nodes.length !== layout.x.length) return
    drawMap(canvas, { nodes, ends, nearLines, near: showNear, pos: layout, view: view.current, match, light, picked: hops > 0 || Boolean(constellation) || Boolean(lit), hovered, selected: selectedIndex, sky, path: lit, to: toIndex })
  })

  // The wheel zooms about the pointer; a passive listener cannot keep the
  // page from scrolling, so this one is the canvas's own.
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas || three) return undefined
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
  }, [drawn, three])

  const zoomBy = (f) => {
    if (three) {
      scene.current?.zoom(f)
      return
    }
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
  const resetView = () => {
    const canvas = canvasRef.current
    if (three) {
      scene.current?.fit()
      setHovered(-1)
      return
    }
    if (!canvas || !layout) return
    view.current = fitLayout(canvas, layout.x, layout.y)
    setHovered(-1)
    bump()
  }
  const hit = (x, y) => starAt(nodes, layout, view.current, x, y, match)
  const pointOf = (e) => {
    const rect = e.currentTarget.getBoundingClientRect()
    return [e.clientX - rect.left, e.clientY - rect.top]
  }
  // A drag belongs to the pointer that started it: a second touch, pressed
  // over a star and released, neither ends the first one's drag nor selects —
  // every handler but the first's own leaves the record alone.
  // In 3D the scene owns the canvas's pointers: these are the flat map's.
  const down = (e) => {
    if (three || e.button !== 0) return
    if (drag.current) return
    pendingClick.current = null
    e.currentTarget.setPointerCapture(e.pointerId)
    drag.current = { id: e.pointerId, x: e.clientX, y: e.clientY, tx: view.current.tx, ty: view.current.ty, moved: false }
  }
  const move = (e) => {
    if (three) return
    const d = drag.current
    if (d && d.id !== e.pointerId) return
    if (!d) {
      if (layout) {
        const [px, py] = pointOf(e)
        const i = hit(px, py, e.pointerType)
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
    pendingClick.current = hit(px, py)
  }
  // Focusing the reader can scroll a narrow page. Wait for the actual
  // click so a touch cannot activate a second link under the lifted finger.
  const openHit = () => {
    const i = pendingClick.current
    pendingClick.current = null
    if (i === null) return
    openStar(i < 0 ? null : (nodes[i]?.path ?? null), false)
  }
  // A pointer the browser cancels — or takes the capture from — ends its
  // drag and selects nothing; a record left behind would refuse the next press.
  const drop = (e) => {
    if (drag.current?.id === e.pointerId) drag.current = null
  }
  const leave = () => {
    if (!drag.current) setHovered(-1)
  }
  const key = (e) => {
    if (three) {
      const m = moveOf(e.key, e.shiftKey)
      if (!m) return
      e.preventDefault()
      if (m.fit) scene.current?.fit()
      if (m.orbit) scene.current?.orbit(m.orbit[0], m.orbit[1])
      if (m.pan) scene.current?.pan(m.pan[0], m.pan[1])
      if (m.zoom) scene.current?.zoom(m.zoom)
      return
    }
    const v = view.current
    const step = 48
    if (e.key === 'Home') resetView()
    else if (e.key === 'ArrowLeft') v.tx += step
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
    show(null, null, false)
    if (canvasRef.current) canvasRef.current.focus()
  }
  // show is the way a star is opened: the reader at once and the place in the
  // address — an opened star stands at one hop — with a flight in the 3D view
  // unless the canvas was clicked. `walked` is the trail after it: the step's
  // own when Back or Forward walks it.
  const show = (path, walked, fly) => {
    setHovered(-1)
    if (walked && walked !== trailRef.current) {
      trailRef.current = walked
      setTrail(walked)
    }
    writePlace(path ? { star: path, hop: 1 } : { star: '' })
    if (fly) flyTo(path)
  }
  // openStar is every way a star is opened by hand: a click on the canvas —
  // no flight —, a match of the finder, a row of the list, the picker, an end
  // in the reader. The star joins the trail.
  const openStar = (path, fly = true) => show(path, trailPush(trailRef.current, path), fly)
  const back = () => {
    const step = trailBack(trailRef.current)
    if (step) show(step.star, step.trail, true)
  }
  const forward = () => {
    const step = trailForward(trailRef.current)
    if (step) show(step.star, step.trail, true)
  }
  // clearPath is the path's end: the second star leaves the address.
  const clearPath = () => {
    scene.current?.input?.()
    setMissed(null)
    writePlace({ to: '' })
  }
  // chooseConstellation frames a constellation and lights its stars, until
  // All or Esc; the camera returns to the whole galaxy when it is cleared.
  // A path active is cleared by the choice, as by hand: left in the address,
  // it would stay the scene's focus — the path's key stands before a
  // constellation's —, its stars lit while the legend named the constellation.
  // The flight a path queued for the graph's rest is dropped first: the
  // constellation's frame lands the graph, and the landing would take it.
  // And before clearPath, whose input lands the graph the same way: the page
  // is told at once, and would frame the path being cleared.
  const chooseConstellation = (g) => {
    pathFlight.current = null
    if (placeRef.current.to) clearPath()
    setConstellation(g)
    scene.current?.frame?.([...g.stars])
  }
  // clearConstellation clears a constellation chosen; the camera returns to the
  // whole galaxy then alone — `All` with none chosen moves nothing.
  const clearConstellation = () => {
    if (constellationRef.current && three) scene.current?.fit()
    setConstellation(null)
  }
  const chooseHops = (k) => {
    writePlace({ hop: k })
    if (k === 0) clearConstellation()
  }
  // chooseKinds is the legend's: the kinds it keeps pressed — several stand
  // at once, and none is every star again. The set is in the address, as the
  // hops are.
  const chooseKinds = (next) => {
    scene.current?.input?.() // a control ends the turn and the tour
    writePlace({ kinds: next })
  }
  // A kind pressed joins the set; pressed again, it leaves it.
  const toggleKind = (type) => chooseKinds(kinds.includes(type) ? kinds.filter((k) => k !== type) : [...kinds, type])
  // pick is a match of the finder opened: the list closes, the query stands.
  const pick = (i) => {
    setListing(false)
    openStar(nodes[i].path)
  }
  // pickTo is a star of the «Path to» list chosen: the list closes and the
  // star stands in the address as the path's second end. With no star opened
  // the star chosen is opened — a path is asked from an opened star.
  const pickTo = (i) => {
    setToListing(false)
    if (!placeRef.current.star) {
      openStar(nodes[i].path)
      return
    }
    scene.current?.input?.()
    setMissed(null)
    writePlace({ to: nodes[i].path === placeRef.current.star ? '' : nodes[i].path })
  }
  // The «Path to» keys: the arrows move the choice, Enter takes it, Esc
  // closes the list and clears its query. An Enter that ends an input method's
  // composition takes nothing — the guard the palette's keys have.
  const toKey = (e) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229) return
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!toMatches.length) return
      setToChoice((c) => (c + (e.key === 'ArrowDown' ? 1 : toMatches.length - 1)) % toMatches.length)
    } else if (e.key === 'Enter') {
      if (toMatches[toChoice] !== undefined) pickTo(toMatches[toChoice])
    } else if (e.key === 'Escape') {
      setToListing(false)
      setToQuery('')
    }
  }
  // The finder's keys: the arrows move the choice, Enter opens it, Esc closes
  // the list and clears the query. Typing alone moves nothing. An Enter that
  // ends an input method's composition opens nothing.
  const finderKey = (e) => {
    if (e.nativeEvent.isComposing || e.keyCode === 229) return
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!matches.length) return
      setChoice((c) => (c + (e.key === 'ArrowDown' ? 1 : matches.length - 1)) % matches.length)
    } else if (e.key === 'Enter') {
      if (matches[choice] !== undefined) pick(matches[choice])
    } else if (e.key === 'Escape') {
      setListing(false)
      setQuery('')
    }
  }

  const shown = nodes.filter((_, i) => match[i])
  // The list under the canvas is the order a star opened from it is walked in.
  const order = shown.map((n) => n.path).join('\n')
  useEffect(() => {
    walker.drawn({ kind: 'map', slug, items: shown.map((n) => ({ bundle: slug, path: n.path })) })
  }, [slug, order])
  const star = selectedIndex >= 0 ? nodes[selectedIndex] : null
  const under = hovered >= 0 && match[hovered] ? nodes[hovered] : null
  return (
    <View title={`${three ? 'Graph' : 'Map'} · ${slug}`}>
      <p className="lede">Choose a star to read the note. Links show references. Near shows semantic neighbours when embeddings are ready.</p>
      <FallbackLine reason={fallback} />
      <ScreenSwitch screens={MEMORY_SCREENS} />
      {!bundles.error && <Switcher slug={slug} bundles={bundles.data} />}
      {q.error && <Failure error={q.error} onRetry={q.reload} />}
      {g && nodes.length === 0 && (
        <p className="state">
          Nothing to draw: this bundle has no current or deprecated concept
          {g.tasks > 0 ? ` — its ${g.tasks} tasks are on the Board` : ''}. A concept written through memory_store or the admin API is a star.
        </p>
      )}
      {nodes.length > 0 && (
        <>
          <div className="map-bar">
            <div className="map-search">
              <label htmlFor="map-query">Find</label>
              <input
                id="map-query"
                type="search"
                role="combobox"
                aria-expanded={listed}
                aria-controls="map-matches"
                aria-autocomplete="list"
                aria-activedescendant={listed && matches[choice] !== undefined ? `map-match-${choice}` : undefined}
                ref={findRef}
                value={query}
                placeholder="A title or a path"
                onChange={(e) => {
                  setQuery(e.target.value)
                  setChoice(0)
                  setListing(true)
                }}
                onKeyDown={finderKey}
              />
              {listed && (
                <ul id="map-matches" role="listbox" aria-label="Stars that match" className="map-matches" onPointerDown={(e) => e.preventDefault()}>
                  {matches.length === 0 ? (
                    <li className="map-match is-none">No star matches</li>
                  ) : (
                    matches.map((i, k) => (
                      <li key={nodes[i].path} id={`map-match-${k}`} role="option" aria-selected={k === choice} className={`map-match${k === choice ? ' is-chosen' : ''}`} onClick={() => pick(i)}>
                        <span className="map-match-title">{nodes[i].title || '—'}</span>
                        <span className="mono map-match-path">{nodes[i].path}</span>
                      </li>
                    ))
                  )}
                </ul>
              )}
            </div>
            <div className="map-search map-to">
              <label htmlFor="map-to">Path to</label>
              <input
                id="map-to"
                ref={toRef}
                type="search"
                role="combobox"
                aria-expanded={toListing}
                aria-controls="map-to-matches"
                aria-autocomplete="list"
                aria-activedescendant={toListing && toMatches[toChoice] !== undefined ? `map-to-match-${toChoice}` : undefined}
                value={toQuery}
                placeholder="A star at the other end"
                disabled={showNear}
                title={showNear ? 'A path walks the links: choose Links' : undefined}
                onChange={(e) => {
                  setToQuery(e.target.value)
                  setToChoice(0)
                  setToListing(true)
                }}
                onKeyDown={toKey}
              />
              {toListing && !showNear && (
                <ul id="map-to-matches" role="listbox" aria-label="Stars that match" className="map-matches" onPointerDown={(e) => e.preventDefault()}>
                  {toMatches.length === 0 ? (
                    <li className="map-match is-none">No star matches</li>
                  ) : (
                    toMatches.map((i, k) => (
                      <li key={nodes[i].path} id={`map-to-match-${k}`} role="option" aria-selected={k === toChoice} className={`map-match${k === toChoice ? ' is-chosen' : ''}`} onClick={() => pickTo(i)}>
                        <span className="map-match-title">{nodes[i].title || '—'}</span>
                        <span className="mono map-match-path">{nodes[i].path}</span>
                      </li>
                    ))
                  )}
                </ul>
              )}
            </div>
            <div className="seg" role="group" aria-label="View">
              <button type="button" className="seg-btn" aria-pressed={three} onClick={() => { setFallback(null); setSpace(true) }}>3D</button>
              <button type="button" className="seg-btn" aria-pressed={!three} onClick={() => setSpace(false)}>Map</button>
            </div>
            <div className="map-zoom" role="group" aria-label="Zoom and move the map">
              <button type="button" className="btn btn-quiet" onClick={resetView}>Fit</button>
              <button type="button" className="btn btn-quiet" onClick={() => zoomBy(1.25)} aria-label="Zoom in">
                +
              </button>
              <button type="button" className="btn btn-quiet" onClick={() => zoomBy(0.8)} aria-label="Zoom out">
                −
              </button>
            </div>
            <div className="seg" role="group" aria-label="What joins the stars">
              <button type="button" className="seg-btn" aria-pressed={kind === 'links'} onClick={() => choose('links')}>
                Links
              </button>
              <button type="button" className="seg-btn" aria-pressed={kind === 'near'} onClick={() => choose('near')}>
                Near
              </button>
            </div>
            <div className="seg" role="group" aria-label="How far an opened star lights its neighbourhood">
              {HOPS.map((k) => (
                <button key={k} type="button" className="seg-btn" aria-pressed={hops === k} onClick={() => chooseHops(k)}>
                  {k === 0 ? 'All' : k === 1 ? '1 hop' : '2 hops'}
                </button>
              ))}
            </div>
            <div className="map-trail" role="group" aria-label="The stars opened in turn">
              <button type="button" className="btn btn-quiet" onClick={back} disabled={!trailBack(trail)}>
                Back
              </button>
              <button type="button" className="btn btn-quiet" onClick={forward} disabled={!trailForward(trail)}>
                Forward
              </button>
            </div>
            {three && !calm && (
              <button type="button" className="btn btn-quiet" aria-pressed={Boolean(stop)} disabled={phase !== 'rest' || !tour.length} onClick={() => scene.current?.tour(tour)}>
                Show me around
              </button>
            )}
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
            {showNear ? (
              <li>
                <span className="map-key map-key-near" aria-hidden="true" /> a concept nearest by meaning
              </li>
            ) : (
              !three && (
                <li>
                  <span className="map-key map-key-stub" aria-hidden="true" /> a link out of the view
                </li>
              )
            )}
            {lit && !three && (
              <li>
                <span className="map-key map-key-path" aria-hidden="true" /> the path between the two stars
              </li>
            )}
            {three && constellations.length > 0 && (
              <li>
                <span className="map-key map-key-haze" style={{ '--haze-hue': sky.hue }} aria-hidden="true" /> a constellation&apos;s haze
              </li>
            )}
            <li>
              <button type="button" className="map-kind" aria-pressed={kinds.length === 0} onClick={() => chooseKinds([])}>
                All kinds
              </button>
            </li>
            {types.map(([type, count]) => (
              <li key={type}>
                <button type="button" className="map-kind" aria-pressed={kinds.includes(type)} onClick={() => toggleKind(type)}>
                  <span className="map-key map-key-type" style={{ '--star-hue': hueOf(type) }} aria-hidden="true" /> {type}
                  {' · '}
                  <span className="num">{count}</span>
                </button>
              </li>
            ))}
          </ul>
          {(named.length > 0 || linked.length > 0) && (
            <div className="map-indexes">
              {named.length > 0 && (
                <details className="map-index">
                  <summary>
                    Constellations · <span className="num">{named.length}</span>
                    {constellations.length > named.length && (
                      <>
                        {' of '}
                        <span className="num">{constellations.length}</span>
                      </>
                    )}
                  </summary>
                  <ul className="map-index-list" aria-label="Constellations">
                    {named.map((g) => (
                      <li key={g.id}>
                        <button
                          type="button"
                          className="map-constellation"
                          aria-pressed={constellation?.id === g.id}
                          onClick={() => (constellation?.id === g.id ? clearConstellation() : chooseConstellation(g))}
                        >
                          {constellationNames[g.id]} · <span className="num">{g.size}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                </details>
              )}
              {linked.length > 0 && (
                <details className="map-index">
                  <summary>
                    Hubs · <span className="num">{linked.length}</span>
                  </summary>
                  <ul className="map-index-list" aria-label="The most linked stars">
                    {linked.map(({ i, links }) => (
                      <li key={nodes[i].path}>
                        <button type="button" className="map-constellation" onClick={() => openStar(nodes[i].path)}>
                          {nodes[i].title || nodes[i].path} · <span className="num">{links}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                </details>
              )}
            </div>
          )}
          <p className="help">
            <span className="num">{nodes.length}</span> stars · <span className="num">{showNear ? nearLines.length : ends.length}</span>{' '}
            {showNear ? 'near edges' : 'lines'} · <span className="num">{g.islands}</span> islands
            {three && constellations.length > 0 && (
              <>
                {' · '}
                <span className="num">{constellations.length}</span> constellations
              </>
            )}
            {said && (
              <>
                {' · '}
                <span className="map-near">{said}</span>
              </>
            )}
            {g.tasks > 0 ? ` · ${g.tasks} tasks are on the Board, not here` : ''}
            {g.truncated ? ` · the ${nodes.length} most linked of ${g.total}: ${g.left_out} are left out, links outside the view are counted below` : ''}
          </p>
          {(asked || (missed && selectedIndex >= 0 && !showNear)) && (
            <div className="map-path" role="status">
              {lit ? (
                <>
                  <span>
                    <strong>{pathSaid(true, { hops: lit.stars.length - 1, bound: PATH_HOPS })}</strong> from{' '}
                    {lit.stars.map((i, k) => (
                      <Fragment key={nodes[i].path}>
                        {k > 0 && ' → '}
                        <button
                          type="button"
                          className={hopClass(nodes[i])}
                          aria-label={`${k === 0 ? 'From' : k === lit.stars.length - 1 ? 'to' : 'via'} ${nodes[i].title || nodes[i].path}`}
                          onClick={() => openStar(nodes[i].path)}
                        >
                          {hopSaid(nodes[i])}
                        </button>
                      </Fragment>
                    ))}
                  </span>
                  <button type="button" className="btn btn-quiet" onClick={clearPath}>
                    Clear the path
                  </button>
                </>
              ) : (
                <span>
                  {pathSaid(false, { bound: PATH_HOPS, truncated: Boolean(g.truncated), drawn: nodes.length, total: g.total, undrawn: Boolean(missed) })} from{' '}
                  <button type="button" className={hopClass(star)} onClick={() => openStar(star.path)}>
                    {hopSaid(star)}
                  </button>{' '}
                  to{' '}
                  {missed ? (
                    // A star the map does not draw is named by its path alone: it opens nothing.
                    <span className="map-path-hop is-path">{missed}</span>
                  ) : (
                    <button type="button" className={hopClass(nodes[toIndex])} onClick={() => openStar(nodes[toIndex].path)}>
                      {hopSaid(nodes[toIndex])}
                    </button>
                  )}{' '}
                  along the links ·{' '}
                  <button type="button" className="map-path-hop" onClick={clearPath}>
                    clear
                  </button>
                </span>
              )}
            </div>
          )}
          <div ref={container} className={`map-split${star ? ' has-reader' : ''}`}>
            <div className="map-stage">
              <canvas
                key={three ? 'graph' : 'map'}
                ref={canvasRef}
                className={three ? 'map-canvas graph-canvas' : 'map-canvas'}
                tabIndex={0}
                aria-label={sentences([
                  `${three ? 'Graph' : 'Map'} of ${slug}: ${nodes.length} concepts as stars and ${showNear ? `${nearLines.length} near edges` : `${ends.length} links`} as lines.`,
                  three ? 'Arrow keys orbit; Shift with an arrow pans.' : 'Arrow keys pan.',
                  'Plus and minus zoom. Home fits. Slash finds a star.',
                  saidOf(kinds),
                  expanded ? 'Tab to choose a note.' : 'The list below contains the same notes.'
                ])}
                onPointerDown={down}
                onPointerMove={move}
                onPointerUp={up}
                onClick={openHit}
                onPointerCancel={drop}
                onLostPointerCapture={drop}
                onPointerLeave={leave}
                onKeyDown={key}
              />
              {three && <div ref={layer} className="graph-labels" aria-hidden="true" />}
              {three && stop && (
                <p className="graph-caption" role="status">
                  <strong>{stop.title}</strong> — {stop.line}
                </p>
              )}
              {expanded && three && (
                <select
                  className="graph-picker"
                  aria-label="Open a note"
                  value={match[selectedIndex] ? selected : ''}
                  disabled={!shown.length}
                  onChange={e => openStar(e.target.value || null)}
                >
                  <option value="">{shown.length ? 'Choose a note' : 'No matching notes'}</option>
                  {shown.map(n => (
                    <option key={n.path} value={n.path}>{n.title ? n.title + ' · ' + n.path : n.path}</option>
                  ))}
                </select>
              )}
              {three && (
                <div className="graph-controls">
                  {!calm && (
                    <button type="button" aria-pressed={turn.pressed} disabled={!turn.can} onClick={() => scene.current?.turn()}>
                      Turn
                    </button>
                  )}
                  {expanded && <button type="button" onClick={resetView}>Fit</button>}
                  {canExpand && <button type="button" onClick={expand}>{expanded ? 'Exit full screen' : 'Full screen'}</button>}
                </div>
              )}
              {three ? (
                (loading || phase === 'running' || phase === 'failed') && (
                  <p className="map-progress" role="status">
                    {loading
                      ? 'Preparing the graph…'
                      : phase === 'failed'
                        ? 'The layout did not run; Map shows the graph flat.'
                        : (
                            <>
                              Laying out <span className="num">{nodes.length}</span> stars… <span ref={progressRef}>0 %</span>
                            </>
                          )}
                  </p>
                )
              ) : (
                !layout && (
                  <p className="map-progress" role="status">
                    Laying out <span className="num">{nodes.length}</span> stars… <span ref={progressRef}>0 %</span>
                  </p>
                )
              )}
              {layout && kind === 'near' && near && near.status === 'loading' && (
                <p className="map-progress" role="status">
                  Reading the near edges…
                </p>
              )}
            </div>
            {star && (
              <StarReader
                key={star.path}
                slug={slug}
                path={star.path}
                star={star}
                lines={lines}
                nearest={nearest}
                onClose={close}
                onOpen={openStar}
                onBrowse={walker.openedBy({ kind: 'map', slug, back: `/map/${enc(slug)}` })}
              />
            )}
          </div>
          {kind === 'near' && near && near.status === 'failed' && <Failure error={near.error} onRetry={readNear} />}
          <p className="map-hover" aria-live="polite">{under ? `${under.title || under.path} — ${under.path}` : three
            ? 'Select a star to read it. Drag to orbit, right-drag or Shift-drag to pan, scroll or pinch to zoom. Arrows orbit; Shift with an arrow pans. Home fits the graph.'
            : 'Select a star to read it. Scroll to zoom and drag to pan.'}</p>
          <details className="map-list">
            <summary>
              Read it as a list — <span className="num">{shown.length}</span> of <span className="num">{nodes.length}</span> stars
            </summary>
            <div className="map-list-wrap">
              <table>
                <caption>{captionOf(kinds)}</caption>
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
                    <th scope="col" className="num">Out of view</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((n) => (
                    <tr key={n.path}>
                      <td>
                        <button type="button" className="map-open mono" onClick={() => openStar(n.path)}>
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
export default function MapScreen({ route, me }) {
  const part = route.split('/')[2]
  // A slug that does not decode — /map/%ZZ — is no bundle: the list is
  // shown, and a throw in a render takes the console down with it.
  let slug = ''
  try {
    slug = part ? decodeURIComponent(part) : ''
  } catch {
    slug = ''
  }
  // A base the session is not given is never asked: the line says so, with
  // the way back (docs/roles.md).
  if (slug && levelOn(me, slug) === null)
    return (
      <View title={`Map · ${slug}`}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          {notGiven(slug)} <Link to="/map">The list of bases</Link>.
        </p>
      </View>
    )
  return slug ? <StarMap key={slug} slug={slug} /> : <MapHead me={me} />
}
