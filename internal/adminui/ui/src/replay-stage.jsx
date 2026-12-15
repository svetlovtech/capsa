import { useEffect, useMemo, useRef, useState } from 'react'
import { galaxyPaint } from './graph3d/galaxy.js'
import { SKY_SIZE } from './graph3d/sky.js'
import { icon } from './icons.jsx'
import { eventStrip } from './replay-data.js'

// Covers are illustrations. Opening the list must never fetch each graph
// or log. Only allocate a bitmap for a cover near the viewport.
export function Sky({ slug, cover = false }) {
  const ref = useRef(null)
  useEffect(() => {
    const canvas = ref.current
    const draw = () => {
      canvas.width = cover ? 384 : SKY_SIZE[0]
      canvas.height = cover ? 192 : SKY_SIZE[1]
      const ctx = canvas.getContext('2d')
      if (ctx) galaxyPaint(ctx, slug, getComputedStyle(canvas).getPropertyValue('--poster').trim(), cover)
    }
    if (!cover || !window.IntersectionObserver) {
      draw()
      return
    }
    const observer = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting) draw()
      else canvas.width = canvas.height = 0
    })
    observer.observe(canvas)
    return () => observer.disconnect()
  }, [slug, cover])
  return <canvas ref={ref} className={cover ? 'replay-cover' : 'replay-sky'} width="0" height="0" aria-hidden="true" />
}

function Caption({ model, index }) {
  const e = model.events[index]
  if (!e) return <span>{model.events.length ? 'Start of replay' : 'No events in this window'}</span>
  const name = e.actor >= 0 ? model.actors[e.actor].name : ''
  const text = e.kind === 'search'
    ? `${e.mode || 'Search'} · ${e.results || 0} ${e.results === 1 ? 'result' : 'results'}`
    : [e.feed, e.path].filter(Boolean).join(' · ')
  return (
    <span className="replay-caption" title={name ? name + ' · ' + text : text}>
      {name && <strong>{name}</strong>} {text}
    </span>
  )
}

// The ruler is by event, as is the native range underneath. Each column
// represents the same share of the log, even when the dates are irregular.
export function Controls({ model, clock, speeds, player }) {
  const { events } = model
  const n = events.length
  const index = clock.applied
  const at = events[index]?.at
  const strip = useMemo(() => eventStrip(events), [events])
  const [expanded, setExpanded] = useState(false)
  useEffect(() => {
    const change = () => setExpanded(document.fullscreenElement === player.current)
    document.addEventListener('fullscreenchange', change)
    return () => document.removeEventListener('fullscreenchange', change)
  }, [player])
  const expand = () => {
    if (expanded) document.exitFullscreen().catch(() => {})
    else player.current.requestFullscreen().catch(() => {})
  }
  const nextMiss = () => {
    const next = strip.misses.find((i) => i > index)
    clock.goTo(next ?? strip.misses[0])
  }
  return (
    <div className="replay-controls">
      <div className="replay-now">
        <Caption model={model} index={index} />
        <span className="num">{index + 1} / {n}</span>
      </div>
      {n > 0 && (
        <>
          <label className="replay-scrub">
            <span className="replay-strip" aria-hidden="true">
              {strip.bars.map((kind, i) => (
                <i key={i} className={kind} data-ahead={(i + 0.5) * n > (index + 1) * strip.bars.length} />
              ))}
            </span>
            <input aria-label="Event" type="range" min={-1} max={n - 1} step={1} value={index}
              aria-valuetext={at ? `Event ${index + 1} of ${n}, ${new Date(at).toLocaleString()}` : 'Start of replay'}
              onChange={(e) => clock.goTo(Number(e.target.value))} />
          </label>
          <div className="replay-deck">
            <div className="replay-buttons">
              <button type="button" aria-label="Previous event" title="Previous event" onClick={clock.prev} disabled={clock.k < 0}>{icon('previous')}</button>
              <button type="button" className="replay-play" onClick={clock.toggle}>
                {clock.playing ? icon('pause') : icon('play')} {clock.playing ? 'Pause' : 'Play'}
              </button>
              <button type="button" aria-label="Next event" title="Next event" onClick={clock.next} disabled={clock.k + 1 >= n}>{icon('next')}</button>
            </div>
            <select aria-label="Events per second" value={clock.speed} onChange={(e) => clock.setSpeed(Number(e.target.value))}>
              {speeds.map((s) => <option key={s} value={s}>{s} / sec</option>)}
            </select>
            <div className="replay-key">
              <span className="write">Write</span>
              {!model.noSearches && <span className="search">Search</span>}
              {strip.misses.length > 0 && <button type="button" className="empty" onClick={nextMiss}>Next empty search</button>}
            </div>
            {document.fullscreenEnabled && (
              <button type="button" className="replay-expand" onClick={expand} aria-label={expanded ? 'Exit full screen' : 'Full screen'} title={expanded ? 'Exit full screen' : 'Full screen'}>
                {expanded ? icon('shrink') : icon('expand')}
              </button>
            )}
          </div>
        </>
      )}
    </div>
  )
}
