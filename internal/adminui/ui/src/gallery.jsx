// The gallery: every base a card with a still of its own galaxy — its
// concepts as stars and its links as lines, laid out by the house's own
// layout in the module worker and seen as the 3D view frames them at rest —
// with the base's name, its counts and the way into it. A card's graph is
// read when the card comes into view, two reads at a time across the gallery,
// and a read once is kept while the page stands; nothing is polled. The
// still turns under the pointer and stays where it was; under reduced motion
// it does not turn. Every string of the API is a text node.
import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { Link } from './router.jsx'
import { STILL_STARS, cardsOf, countsOf, endsOf, islandsOf, lineOf, mayAsk, newLine, newQueue, whyOf } from './gallery-data.js'
import { REST, angleOf, frameOf, paintStill, sizesOf, stillOf } from './graph3d/still.js'

const enc = encodeURIComponent
const GAP = 1000 / 30 // the least time between two paints of a turn
const toMap = (slug) => `/map/${enc(slug)}` // a card's way into its base: the Map's, unless the gallery is given another

const withRead = (s, slug, value) => ({ ...s, reads: new Map(s.reads).set(slug, value) })
const withLayout = (s, slug, value) => ({ ...s, layouts: new Map(s.layouts).set(slug, value) })
const gone = (map, slug) => new Map([...map].filter(([key]) => key !== slug))

// Gallery is the grid of cards, in the order the list answers. into is the
// way into a base — a function of its slug; the Map's by default. cover is
// the Replay's: a card's still carries a cover — the base's sky under its
// stars and three comets over them (graph3d/still.js, paintStill).
export function Gallery({ bundles, me, into = toMap, cover = false }) {
  const cards = useMemo(() => cardsOf(bundles, me), [bundles, me])
  const [st, setSt] = useState({ reads: new Map(), layouts: new Map() })
  const queue = useRef(null)
  const line = useRef(null)
  const laid = useRef(new Set()) // the cards whose graph was handed to the worker
  const watcher = useRef(null)
  const watched = useRef(new Map()) // a card's element → what to do when it comes into view and leaves
  const live = useRef(true)
  if (!queue.current) queue.current = newQueue({ read: (slug) => api.get(`/api/admin/bundles/${enc(slug)}/graph?limit=${STILL_STARS}`) })
  if (!line.current) line.current = newLine({ make: () => new Worker(new URL('./graph3d/layout-worker.js', import.meta.url), { type: 'module' }) })

  useEffect(() => {
    live.current = true
    const worker = line.current
    return () => {
      live.current = false
      worker.stop()
      watcher.current?.disconnect()
    }
  }, [])

  // take reads a card's answer: a failure is kept for its Retry; a graph lays
  // out once, in the worker's line, and its positions are kept.
  const take = (slug, index, promise) =>
    promise.then((r) => {
      if (!live.current) return
      if (!r.ok) {
        setSt((s) => withRead(s, slug, { status: 'failed', error: r.error }))
        return
      }
      const nodes = Array.isArray(r.data?.nodes) ? r.data.nodes : []
      setSt((s) => withRead(s, slug, { status: 'ready', data: r.data }))
      if (!nodes.length || laid.current.has(slug)) return
      laid.current.add(slug)
      line.current
        .lay(index, nodes.length, endsOf(nodes, r.data?.links).flat())
        .then(
          (positions) => live.current && setSt((s) => withLayout(s, slug, { status: 'ready', positions })),
          (error) => {
            laid.current.delete(slug)
            if (live.current) setSt((s) => withLayout(s, slug, { status: 'failed', error }))
          },
        )
    })

  // seen is a card come into view: its graph is asked for — again the same
  // answer when it was read — and a base the route would refuse is not. The
  // grant is read before the read, as it is before a retry: a retry of a card
  // the session is not given asks for nothing.
  const seenRef = useRef(null)
  seenRef.current = (slug, index) => {
    if (!mayAsk(cards, slug, index)) return
    setSt((s) => (s.reads.has(slug) ? s : withRead(s, slug, { status: 'reading' })))
    take(slug, index, queue.current.ask(slug, index))
  }
  const retry = (slug, index) => {
    if (!mayAsk(cards, slug, index)) return
    laid.current.delete(slug)
    setSt((s) => ({ reads: gone(s.reads, slug), layouts: gone(s.layouts, slug) }))
    setSt((s) => withRead(s, slug, { status: 'reading' }))
    take(slug, index, queue.current.retry(slug, index))
  }
  // watch calls back when a card comes into view and when it leaves: one
  // observer serves the gallery, made at the first card. Without the
  // observer every card is asked for at once. An observation that ends —
  // the grant moved, the card became a link or ceased to be one, the card
  // or the gallery is gone — takes the card's waiting read out of the line,
  // as leaving the view does: unobserve tells nothing, so no other call would
  // come for it. A read that began is kept; a card given again and in view
  // is watched again, and so asked for again.
  const watch = (element, slug, index) => {
    const drop = () => queue.current.drop(slug)
    if (!('IntersectionObserver' in window)) {
      seenRef.current(slug, index)
      return drop
    }
    if (!watcher.current) {
      // No margin: a card is asked for when it comes into view, not before.
      watcher.current = new IntersectionObserver((entries) => {
        for (const entry of entries) {
          const card = watched.current.get(entry.target)
          if (!card) continue
          if (entry.isIntersecting) card.seen()
          else card.left()
        }
      })
    }
    watched.current.set(element, { seen: () => seenRef.current(slug, index), left: drop })
    watcher.current.observe(element)
    return () => {
      watched.current.delete(element)
      watcher.current?.unobserve(element)
      drop()
    }
  }

  return (
    <ul className="gallery" aria-label="Bases">
      {cards.map((card, index) => (
        <li key={card.slug}>
          <Card card={card} index={index} watch={watch} onRetry={retry} read={st.reads.get(card.slug)} layout={st.layouts.get(card.slug)} into={into} cover={cover} />
        </li>
      ))}
    </ul>
  )
}

// Card is one base: the still, its name, its slug and its line. The whole
// card is the way into the base — and a failed card is not a link, for a
// button never stands inside one. With cover the still is a cover of the
// base's own; without it, the Map's.
export function Card({ card, index, watch, onRetry, read, layout, into = toMap, cover = false }) {
  const canvas = useRef(null)
  const angle = useRef(REST)
  const raf = useRef(0)
  const last = useRef(0)
  const turn = useRef(false)
  const model = useRef(null) // what a paint keeps between two turns: the ends, the sizes, the screen's buffer
  const paintRef = useRef(() => {})
  const data = read?.status === 'ready' ? read.data : null
  const nodes = data && Array.isArray(data.nodes) ? data.nodes : []
  const ends = useMemo(() => endsOf(nodes, data?.links), [data])
  const positions = layout?.status === 'ready' && layout.positions.length === nodes.length * 3 ? layout.positions : null
  const has = Boolean(positions) && nodes.length > 0
  // A card the session is not given is never a failed one, whatever its last
  // read did: it holds no retry — a retry would ask for the base — and is the
  // way into it, as every card not given.
  const failed = card.given && (read?.status === 'failed' || layout?.status === 'failed')

  // The canvas is watched again when the card stops being a link or becomes
  // one again — its element is made anew — and when the session is given the
  // base or loses it: a card in view is asked for at once then, not the next
  // time it comes into view. The grant is read before every read, in `mayAsk`.
  useEffect(() => watch(canvas.current, card.slug, index), [card.slug, index, failed, card.given])
  useEffect(
    () => () => {
      if (raf.current) cancelAnimationFrame(raf.current)
    },
    [],
  )

  // A paint: the still from the angle that stands. The tokens are read once a
  // paint, the ends and the sizes once a size; a turn writes into the screen's
  // buffer and makes nothing.
  paintRef.current = () => {
    const element = canvas.current
    if (!element || !has) return
    const dpr = window.devicePixelRatio || 1
    const width = element.width / dpr
    const height = element.height / dpr
    const ctx = element.getContext('2d')
    if (!ctx || width < 1 || height < 1) return
    if (!model.current || model.current.width !== width || model.current.height !== height || model.current.positions !== positions || model.current.ends !== ends) {
      const islands = islandsOf(nodes.length, ends)
      model.current = { ends, positions, islands, radii: sizesOf(nodes, positions, islands, width, height), fit: frameOf(positions, islands, width, height).fit, screen: new Float32Array(nodes.length * 4), width, height }
    }
    const m = model.current
    stillOf(positions, m.islands, m.radii, width, height, angle.current, m.screen)
    paintStill(ctx, { nodes, ends: m.ends, screen: m.screen, fit: m.fit, width, height, dpr, cover: cover ? card.slug : undefined })
  }

  // The canvas's bitmap follows its box; a change repaints. The dark scheme
  // repaints too: the tokens are the canvas's.
  useEffect(() => {
    const element = canvas.current
    if (!element) return undefined
    const size = () => {
      const dpr = window.devicePixelRatio || 1
      const w = Math.max(1, Math.round(element.clientWidth * dpr))
      const h = Math.max(1, Math.round(element.clientHeight * dpr))
      if (w !== element.width || h !== element.height) {
        element.width = w
        element.height = h
      }
      paintRef.current()
    }
    size()
    const ro = new ResizeObserver(size)
    ro.observe(element)
    const dark = window.matchMedia('(prefers-color-scheme: dark)')
    dark.addEventListener('change', size)
    return () => {
      ro.disconnect()
      dark.removeEventListener('change', size)
    }
  }, [has, failed])

  // The still is painted when the rest positions arrive.
  useEffect(() => {
    paintRef.current()
  }, [has, positions])

  // Under reduced motion the still does not turn.
  useEffect(() => {
    const preference = window.matchMedia('(prefers-reduced-motion: reduce)')
    const sync = () => {
      turn.current = !preference.matches
      if (!turn.current) {
        angle.current = REST
        paintRef.current()
      }
    }
    sync()
    preference.addEventListener('change', sync)
    return () => preference.removeEventListener('change', sync)
  }, [])

  // The turn: the angle follows the pointer, and a paint comes at most once a
  // frame and at most thirty a second; when the pointer leaves the still
  // stays where it was.
  const over = (e) => {
    if (!turn.current || !has || !canvas.current) return
    const rect = canvas.current.getBoundingClientRect()
    angle.current = angleOf(e.clientX - rect.left, e.clientY - rect.top, rect.width, rect.height)
    if (!raf.current) raf.current = requestAnimationFrame(frame)
  }
  const frame = () => {
    raf.current = 0
    const now = performance.now()
    if (now - last.current < GAP) {
      raf.current = requestAnimationFrame(frame)
      return
    }
    last.current = now
    paintRef.current()
  }

  const said = !card.given
    ? 'Not given to you'
    : layout?.status === 'failed'
      ? 'Not drawn'
      : has || (layout?.status === 'ready' && !nodes.length)
        ? countsOf(data)
        : read?.status === 'ready' && nodes.length
          ? 'Laying out the stars…'
          : lineOf(read)
  const busy = said === 'Reading the graph…' || said === 'Laying out the stars…'
  // What capsa answered when the graph was not read — a layout that failed
  // says «Not drawn» alone: a worker's message is not shown. A card the
  // session is not given says nothing of its last read.
  const why = card.given ? whyOf(read) : ''
  const body = (
    <>
      <span className="gallery-still">
        <canvas ref={canvas} className="gallery-canvas" aria-hidden="true" />
      </span>
      <span className="gallery-title">{card.title}</span>
      <span className="gallery-slug mono">{card.slug}</span>
      <span className="gallery-line" role={busy ? 'status' : undefined}>
        {said}
      </span>
      {why && <span className="gallery-why">{why}</span>}
      {failed && (
        <button type="button" className="btn btn-quiet gallery-retry" onClick={() => onRetry(card.slug, index)}>
          Retry
        </button>
      )}
    </>
  )
  return failed ? (
    <div className="gallery-card is-failed">{body}</div>
  ) : (
    <Link to={into(card.slug)} className="gallery-card" aria-label={card.title} onPointerMove={over}>
      {body}
    </Link>
  )
}
