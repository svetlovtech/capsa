import { Fragment, useEffect, useState } from 'react'
import { api } from './api.js'
import { isAdmin } from './access.js'
import { icon } from './icons.jsx'
import { Failure, Loading, View, When, dayKey } from './ui.jsx'
import { ACTIVITY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { Link } from './router.jsx'
import { ANOMALY_DAYS, anomalies, dayWords, standOutWords } from './pulse-anomalies.js'
import { browseTo } from './reader.jsx'
import './pulse.css'

// The pulse: is the memory alive — who writes, when, how much — and what do
// the queries fail to find. The last N days (UTC), counted off the two
// listings whose rows the page shows under the canvas (/api/admin/audit and
// /api/admin/queries, a page of LIMIT rows each); when a listing is cut at
// its limit, opens at the heads of several logs — a base in a database of
// its own: no row and a cursor —, or a restricted token may not read it, the
// counts come from /api/admin/pulse — the server's own count of the token's
// bundles. The timeline's number is the server's whenever the listing cannot
// count the window: the page never shows no write beside a server that
// counted them. The page costs no request beyond its two listings unless one
// of the three stands — with one exception: «The queries by day» reads its
// three lists from that route alone, and asks it once when the page does not
// hold its answer yet.
//
// What is drawn is identifiers and counters: never a query's text. A search's
// row carries its tool, mode, latency and count; the text the listing holds
// is not put on the page. A click on a day filters the rows through the
// page's own query parameter (?day=YYYY-MM-DD): the URL is the filter, and a
// reload keeps it. Every mark is a table too.

const LIMIT = 1000
const KINDS = [
  'concept.put', 'concept.edit', 'concept.deprecate', 'concept.delete',
  'task.create', 'task.claim', 'task.complete', 'task.fail', 'task.release', 'task.cancel', 'task.reopen', 'task.reorder',
  'bundle.import', 'bundle.delete',
  'plugin.enable', 'plugin.disable',
]
const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
const ROWS_SHOWN = 50

const dayOf = (iso) => dayKey(Date.parse(iso))

// windowDays is the N days of the window, oldest first, today last.
function windowDays(n) {
  const today = new Date()
  const start = Date.UTC(today.getUTCFullYear(), today.getUTCMonth(), today.getUTCDate()) - (n - 1) * 86400000
  return Array.from({ length: n }, (_, i) => dayKey(start + i * 86400000))
}

// countChanges is the service's ChangesByDay on the client: the feed's kinds
// alone, a write that changed nothing left out, a day of the window alone.
function countChanges(rows, days) {
  const byDay = new Map(days.map((d) => [d, { day: d, kinds: {}, total: 0 }]))
  const actors = new Map()
  const seen = new Set()
  let n = 0
  for (const row of rows) {
    if (!KINDS.includes(row.action) || (row.detail && row.detail.changed === false)) continue
    const d = byDay.get(dayOf(row.created_at))
    if (!d) continue
    n++
    d.kinds[row.action] = (d.kinds[row.action] || 0) + 1
    d.total++
    seen.add(row.action)
    if (row.actor) actors.set(row.actor, (actors.get(row.actor) || 0) + 1)
  }
  return {
    from: days[0],
    days: [...byDay.values()],
    kinds: KINDS.filter((k) => seen.has(k)),
    actors: [...actors]
      .map(([actor, changes]) => ({ actor, changes }))
      .sort((a, b) => b.changes - a.changes || (a.actor < b.actor ? -1 : 1))
      .slice(0, 8),
    rows: n,
    cut: false,
  }
}

// rank is a sorted sample's percentile by the nearest rank, as the service takes it.
function rank(sorted, p) {
  return sorted.length ? sorted[Math.max(0, Math.ceil(p * sorted.length) - 1)] : 0
}

// countQueries is the service's QueriesByHour on the client: the cells, the
// hours' lines, and the latency of the window whole — p50_ms and p95_ms, the
// nearest rank over every search of the window together. The head of
// Activity reads the two there, whether this page counted or the server did.
function countQueries(rows, days) {
  const cells = Array.from({ length: 7 * 24 }, (_, i) => ({ weekday: i / 24 | 0, hour: i % 24, queries: 0, empty: 0 }))
  const latency = Array.from({ length: 24 }, () => [])
  const first = days[0]
  let n = 0
  for (const row of rows) {
    const at = new Date(row.created_at)
    if (Number.isNaN(at.getTime()) || dayOf(row.created_at) < first) continue
    const c = cells[at.getUTCDay() * 24 + at.getUTCHours()]
    c.queries++
    if (!row.results) c.empty++
    latency[c.hour].push(row.latency_ms || 0)
    n++
  }
  const hours = latency.map((sample, hour) => {
    sample.sort((a, b) => a - b)
    const queries = sample.length
    const empty = cells.filter((c) => c.hour === hour).reduce((sum, c) => sum + c.empty, 0)
    return { hour, queries, empty, p50_ms: rank(sample, 0.5), p95_ms: rank(sample, 0.95) }
  })
  // The window's two figures are the hours' samples together, as the service
  // ranks them — never a figure of the listing's page alone.
  const window = latency.flat()
  window.sort((a, b) => a - b)
  return { from: first, cells, hours, rows: n, cut: false, p50_ms: rank(window, 0.5), p95_ms: rank(window, 0.95) }
}

// loadPulse reads the two listings and counts them; the server counts when a
// listing is cut, opens at the heads of several logs or may not be read. The
// listings are the installation's: with `listings` false — a user's session,
// which is not answered them — neither is asked and capsa counts alone: /pulse
// answers a session over the bases it is given.
//
// A baseline is known by its answer, never by an error: over several logs the
// audit listing, asked without a cursor, answers no row and next_cursor — the
// position at every head a poll starts from — and nothing in it counts the
// window. Its length tells nothing: a page of no row is not a window of no
// write.
export async function loadPulse(days, { listings = true } = {}) {
  let audit = []
  let queries = []
  let listingError = null
  let baseline = false
  if (listings) {
    try {
      const [a, q] = await Promise.all([api.get(`/api/admin/audit?limit=${LIMIT}`), api.get(`/api/admin/queries?limit=${LIMIT}`)])
      audit = a.audit || []
      queries = q.queries || []
      baseline = audit.length === 0 && typeof a.next_cursor === 'string' && a.next_cursor !== ''
    } catch (e) {
      listingError = e
    }
  }
  const byServer = !listings || Boolean(listingError) || baseline || audit.length >= LIMIT || queries.length >= LIMIT
  const pulse = byServer
    ? await api.get(`/api/admin/pulse?days=${days}`)
    : { changes: countChanges(audit, windowDays(days)), queries: countQueries(queries, windowDays(days)) }
  return { pulse, audit, queries, listingError, byServer, baseline }
}

const count = (n) => (n === undefined || n === null ? '—' : String(n))
export const pct = (n, of) => (of ? `${Math.round((100 * n) / of)}%` : '—')
const shortDay = (day) => day.slice(5)

// Timeline is the change feed as a row a kind and a column a day: the count
// as the height, on a square-root scale (a day of one import would flatten
// the rest). A day's cell names its numbers under the pointer; a click
// filters the rows by that day. A day whose writes stand out against the four
// weeks before («Days that stand out») carries a ring on its cell — a
// surface's muted ink, drawn for the eye alone: the block's line is its text.
const NONE = new Set()
export function Timeline({ counts, day, onDay, marked = NONE }) {
  const lanes = counts.kinds.map((kind) => ({ kind, total: counts.days.reduce((sum, d) => sum + (d.kinds[kind] || 0), 0) }))
  const peak = Math.max(1, ...counts.days.map((d) => Math.max(0, ...Object.values(d.kinds))))
  const last = counts.days.length - 1
  // The last label is anchored to the axis's right end, so it is whole at
  // every width — the timeline's edge cut it: «12-0…» at 960, «12» at 390
  // (2026-12-07). It takes the room before it: a five-day label within five
  // columns of the last is not drawn under 960, and in a window of more
  // than 60 days at every width (close); on a narrow page — the cells 119px
  // wide at 360, a column of 30 days 4px — a label whose left edge is within
  // two labels' width of it is not drawn either (near; pulse.css).
  const LABEL_WIDTH = 36
  const NARROW_CELLS = 119
  const close = (i) => i !== last && last - i < 6
  const near = (i) => i !== last && ((last - i + 1) * NARROW_CELLS) / counts.days.length < 2 * LABEL_WIDTH
  return (
    <div className={`pulse-timeline${counts.days.length > 60 ? ' pulse-timeline-long' : ''}`} role="img" aria-label={`Changes a day over ${counts.days.length} days: ${counts.rows} in all`}>
      <div className="pulse-lane pulse-lane-head" aria-hidden="true">
        <span className="pulse-lane-label" />
        <div className="pulse-cells">
          {counts.days.map((d, i) => (
            <span key={d.day} className={`pulse-axis ${i % 10 === 0 ? 'pulse-axis-major' : ''} ${i === last ? 'pulse-axis-last' : ''} ${i % 5 === 0 ? '' : 'pulse-axis-quiet'} ${close(i) ? 'pulse-axis-near-last' : ''} ${near(i) ? 'pulse-axis-near-narrow' : ''}`}>
              {i % 5 === 0 || i === counts.days.length - 1 ? shortDay(d.day) : ''}
            </span>
          ))}
        </div>
      </div>
      {lanes.map(({ kind, total }) => (
        <div key={kind} className="pulse-lane">
          <span className="pulse-lane-label">
            <span className="pulse-kind">{kind}</span> <span className="num">{total}</span>
          </span>
          <div
            className="pulse-cells pulse-hit"
            onClick={(event) => {
              const box = event.currentTarget.getBoundingClientRect()
              const i = Math.min(counts.days.length - 1, Math.max(0, Math.floor(((event.clientX - box.left) / box.width) * counts.days.length)))
              onDay(counts.days[i].day)
            }}
          >
            {counts.days.map((d) => {
              const n = d.kinds[kind] || 0
              const stands = marked.has(d.day)
              return (
                <span
                  key={d.day}
                  tabIndex={-1}
                  className={`pulse-cell ${n ? '' : 'pulse-cell-zero'} ${day === d.day ? 'pulse-cell-on' : ''} ${stands ? 'pulse-cell-stands' : ''}`}
                  style={{ '--h': `${(Math.sqrt(n / peak) * 100).toFixed(1)}%` }}
                  title={`${d.day}: ${n} ${kind}`}
                >
                  {stands && <span className="pulse-ring" aria-hidden="true" />}
                </span>
              )
            })}
          </div>
        </div>
      ))}
    </div>
  )
}

// Heat is the queries as weekday × hour: the count as the fill, and the share
// that came back empty as the danger ink from the top of the cell.
function Heat({ counts }) {
  const peak = Math.max(1, ...counts.cells.map((c) => c.queries))
  return (
    <div className="pulse-scroll">
      <div className="pulse-heat" role="img" aria-label={`Queries by weekday and hour: ${counts.rows} in all, ${counts.hours.reduce((s, h) => s + h.empty, 0)} empty`}>
        {WEEKDAYS.map((name, wd) => (
          <div key={name} className="pulse-heat-row">
            <span className="pulse-heat-label" aria-hidden="true">
              {name}
            </span>
            {counts.cells.slice(wd * 24, wd * 24 + 24).map((c) => (
              <span
                key={c.hour}
                className={`pulse-heat-cell ${c.queries ? '' : 'pulse-cell-zero'}`}
                style={{ '--fill': `${(Math.sqrt(c.queries / peak) * 100).toFixed(1)}%`, '--empty': `${c.queries ? ((100 * c.empty) / c.queries).toFixed(1) : 0}%` }}
                title={`${WEEKDAY_NAMES[wd]} ${String(c.hour).padStart(2, '0')}:00 — ${c.queries} searches, ${c.empty} empty`}
              />
            ))}
          </div>
        ))}
        <div className="pulse-heat-row pulse-lane-head" aria-hidden="true">
          <span className="pulse-heat-label" />
          {Array.from({ length: 24 }, (_, h) => (
            <span key={h} className="pulse-axis">
              {h % 6 === 0 ? String(h).padStart(2, '0') : ''}
            </span>
          ))}
        </div>
      </div>
    </div>
  )
}
const WEEKDAY_NAMES = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

// Lines is the two lines under the heat map — the latency's p50 and p95 an
// hour of the day — with the empty answers' share marked on the same hour
// axis, on its own scale at the right.
function Lines({ hours }) {
  const W = 720
  const H = 132
  const X0 = 44
  const X1 = W - 44
  const Y0 = 10
  const Y1 = H - 22
  const top = Math.max(1, ...hours.map((h) => h.p95_ms))
  const x = (h) => X0 + ((X1 - X0) * (h + 0.5)) / 24
  const y = (ms) => Y1 - ((Y1 - Y0) * ms) / top
  const yShare = (share) => Y1 - (Y1 - Y0) * share
  // path is a line's d: a subpath opens at the first hour with a search and
  // after every hour without one — the first search is rarely at hour 0, and
  // a d that opens with L is refused by the browser (the drive found it).
  const path = (pick) => {
    let d = ''
    let open = false
    for (const h of hours) {
      if (!h.queries) {
        open = false
        continue
      }
      d += `${open ? 'L' : 'M'}${x(h.hour).toFixed(1)},${y(pick(h)).toFixed(1)}`
      open = true
    }
    return d
  }
  return (
    <svg className="pulse-lines" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Latency and empty answers by hour of the day">
      <line className="pulse-grid" x1={X0} x2={X1} y1={Y1} y2={Y1} />
      <line className="pulse-grid" x1={X0} x2={X1} y1={Y0} y2={Y0} />
      {[0, 6, 12, 18].map((h) => (
        <text key={h} className="pulse-tick" x={x(h)} y={H - 6} textAnchor="middle">
          {String(h).padStart(2, '0')}
        </text>
      ))}
      <text className="pulse-tick" x={X0 - 6} y={Y1 + 4} textAnchor="end">
        0
      </text>
      <text className="pulse-tick" x={X0 - 6} y={Y0 + 4} textAnchor="end">
        {top} ms
      </text>
      <text className="pulse-tick pulse-tick-danger" x={X1 + 6} y={Y1 + 4}>
        0%
      </text>
      <text className="pulse-tick pulse-tick-danger" x={X1 + 6} y={Y0 + 4}>
        100%
      </text>
      {hours.map((h) => {
        if (!h.queries) return null
        const title = `${String(h.hour).padStart(2, '0')}:00 — ${h.queries} searches, ${h.empty} empty, p50 ${h.p50_ms} ms, p95 ${h.p95_ms} ms`
        return (
          <g key={h.hour}>
            <rect x={x(h.hour) - 15} y={Y0} width={30} height={Y1 - Y0} fill="transparent">
              <title>{title}</title>
            </rect>
            <circle className="pulse-dot" cx={x(h.hour)} cy={yShare(h.empty / h.queries)} r={h.empty ? 3.5 : 2}>
              <title>{title}</title>
            </circle>
          </g>
        )
      })}
      <path className="pulse-line pulse-line-p95" d={path((h) => h.p95_ms)} />
      <path className="pulse-line" d={path((h) => h.p50_ms)} />
    </svg>
  )
}

// dayLabel is the tick a day writes under the lines: its date every day in a
// window of two weeks, its number of the month every day up to a month — the
// date would run into its neighbour — and in a long window every seventh day
// and the last, its date.
export function dayLabel(day, i, n) {
  const date = day.slice(5)
  if (n > 31) return i % 7 === 0 || i === n - 1 ? date : ''
  return n > 14 ? String(Number(day.slice(8))) : date
}

// byDay is the route's days as the block draws them, and counts nothing: the
// shade is the day's searches against the window's busiest day, on the
// square-root scale of the page's other counts; the share is of the day's
// searches alone. A day before the answer's `oldest` is out — the walk's bound
// cut it — and is never a day without searches: a zero is a day the log holds
// and no search fell on. The day `oldest` names is counted in part: the walk
// stopped inside it, and its figures are of the searches from the cut on —
// the day's newest, never its whole. Top is the latency's scale: the largest
// p95 counted.
export function byDay(counts) {
  const days = counts?.days || []
  const oldest = counts?.cut && counts.oldest ? counts.oldest : null
  const busiest = Math.max(1, ...days.map((d) => d.queries))
  const rows = days.map((d, i) => {
    const out = Boolean(oldest) && d.day < oldest
    return {
      day: d.day,
      queries: d.queries,
      empty: d.empty,
      p50_ms: d.p50_ms,
      p95_ms: d.p95_ms,
      out,
      partial: !out && Boolean(oldest) && d.day === oldest,
      label: dayLabel(d.day, i, days.length),
      shade: out || !d.queries ? 0 : Number((Math.sqrt(d.queries / busiest) * 100).toFixed(1)),
      share: d.queries ? Number(((100 * d.empty) / d.queries).toFixed(1)) : 0,
    }
  })
  const top = Math.max(1, ...rows.filter((r) => !r.out).map((r) => r.p95_ms || 0))
  return { rows, busiest, top, oldest, uncounted: rows.filter((r) => r.out).length, partial: rows.some((r) => r.partial) }
}

// A row of the two lists under the table: a bundle unnamed is every base, a
// token unnamed is no token, and a row of others says so.
export const bundleName = (b) => (b.bundle ? b.bundle : b.others ? 'others' : 'every base')
export const tokenName = (t) => (t.token ? t.token : t.others ? 'others' : 'no token')

// DayLines is the day's latency under the cells — p50 and p95 — with a tick a
// day and the scale in milliseconds at the left. A path opens at the first day
// counted that has a search, and again after every day without one: a d that
// opens with L is refused by the browser. A day whose empty answers stand out
// against the four weeks before carries a tick on its point — muted ink, for
// the eye alone.
function DayLines({ rows, top, marked = NONE }) {
  // The box is drawn 702 wide — its greatest width without the border and the
  // padding — and the plot sits between the label column of the cells and
  // their scale, both shares of the width as the plot is: a tick stands under
  // its day at every width.
  const W = 702
  const H = 132
  const X0 = 84
  const X1 = 642
  const Y0 = 10
  const Y1 = H - 22
  const x = (i) => X0 + ((X1 - X0) * (i + 0.5)) / rows.length
  const y = (ms) => Y1 - ((Y1 - Y0) * ms) / top
  // A day's number is read under the pointer from a band a day wide, at most.
  const reach = Math.min(6, (X1 - X0) / rows.length / 2)
  const path = (pick) => {
    let d = ''
    let open = false
    rows.forEach((r, i) => {
      if (r.out || !r.queries) {
        open = false
        return
      }
      d += `${open ? 'L' : 'M'}${x(i).toFixed(1)},${y(pick(r)).toFixed(1)}`
      open = true
    })
    return d
  }
  return (
    <svg className="pulse-lines" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="The latency of a day’s searches: p50 and p95 in milliseconds">
      <line className="pulse-grid" x1={X0} x2={X1} y1={Y1} y2={Y1} />
      <line className="pulse-grid" x1={X0} x2={X1} y1={Y0} y2={Y0} />
      {rows.map((r, i) => (
        <g key={r.day}>
          <line className="pulse-grid" x1={x(i)} x2={x(i)} y1={Y1} y2={Y1 + 3} />
          {r.label && (
            <text className="pulse-tick" x={x(i)} y={H - 6} textAnchor="middle">
              {r.label}
            </text>
          )}
        </g>
      ))}
      <text className="pulse-tick" x={X0 - 6} y={Y1 + 4} textAnchor="end">
        0
      </text>
      <text className="pulse-tick" x={X0 - 6} y={Y0 + 4} textAnchor="end">
        {top} ms
      </text>
      {rows.map((r, i) => {
        if (r.out || !r.queries) return null
        const at = x(i)
        return (
          <rect key={r.day} x={at - reach} y={Y0} width={2 * reach} height={Y1 - Y0} fill="transparent">
            <title>{`${r.day} — ${r.queries} searches, ${r.empty} empty, p50 ${r.p50_ms} ms, p95 ${r.p95_ms} ms${r.partial ? ' — counted in part: the walk was cut inside this day' : ''}`}</title>
          </rect>
        )
      })}
      <path className="pulse-line pulse-line-p95" d={path((r) => r.p95_ms)} />
      <path className="pulse-line" d={path((r) => r.p50_ms)} />
      {rows.map((r, i) => {
        if (r.out || !r.queries || !marked.has(r.day)) return null
        const at = x(i).toFixed(1)
        const on = y(r.p50_ms)
        return <line key={`mark-${r.day}`} className="pulse-mark" aria-hidden="true" x1={at} x2={at} y1={on - 6} y2={on + 6} />
      })}
    </svg>
  )
}

// CountList is one of the two lists under the table — the bundles searched,
// the tokens that asked — as the route answers it: the busiest first, each
// with its searches and its empty answers.
function CountList({ title, head, rows = [], name }) {
  return (
    <div className="table-wrap">
      <table className="table">
        <caption>{title}</caption>
        <thead>
          <tr>
            <th scope="col">{head}</th>
            <th scope="col" className="num">
              Searches
            </th>
            <th scope="col" className="num">
              Empty
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 && (
            <tr>
              <td colSpan={3} className="pulse-empty">
                No search in the window.
              </td>
            </tr>
          )}
          {rows.map((row, i) => (
            <tr key={`${i}`}>
              <th scope="row">
                <span className="mono">{name(row)}</span>
                {row.others ? <span className="pulse-others"> — {row.others} more, summed</span> : null}
              </th>
              <td className="num">{row.queries}</td>
              <td className="num">{row.empty}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

// Refusal is the block's line when capsa refuses or does not answer: the API's
// detail with its status, as Failure writes it, and the way forward — the
// page's Refresh draws the page again, and the block asks anew.
export function Refusal({ error }) {
  return (
    <p className="state">
      <strong>{error.status ? `capsa answered ${error.status}.` : 'capsa did not answer.'}</strong> {error.detail} The searches by day are not
      counted — Refresh asks again.
    </p>
  )
}

// QueriesByDay is «The queries by day»: the window's days across — a cell a
// day, its shade the count against the window's busiest day; under it the
// share that came back empty, as the fill's height, so the row reads without
// colour; under both the day's p50 and p95. The block's one exception to the
// page's economy: its three lists are the route's alone (`days`, `bundles`
// and `tokens` of /api/admin/pulse) and the page counts none of them its own
// way. The page already holds that answer when a listing is cut or a user's
// session asks; else the block asks it once, when the section mounts — a
// change of the window or a refresh draws the page again, and it mounts anew.
// Until the answer comes the block says it is counting; when capsa refuses,
// the block says so — the API's detail with its status — and the rest of the
// page stands. A day in `marked` — its empty answers stand out against the
// four weeks before — carries a tick on its point in the day lines.
export function QueriesByDay({ n, day, onDay, answer, marked = NONE }) {
  const [asked, setAsked] = useState(null)
  const [error, setError] = useState(null)
  useEffect(() => {
    if (answer) return undefined
    let live = true
    setAsked(null)
    setError(null)
    api.get(`/api/admin/pulse?days=${n}`).then(
      (p) => {
        if (!live) return
        if (p?.queries?.days) setAsked(p.queries)
        else setError({ status: 200, detail: 'the answer names no day.' })
      },
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [n, answer])
  const counts = answer || asked
  const { rows, busiest, top, oldest, uncounted, partial } = byDay(counts)
  // A click on the cells is the day under the pointer, as the timeline's is.
  const pick = (event) => {
    const box = event.currentTarget.getBoundingClientRect()
    const i = Math.min(rows.length - 1, Math.max(0, Math.floor(((event.clientX - box.left) / box.width) * rows.length)))
    onDay(rows[i].day)
  }
  const cell = (r, kind) => {
    const zero = r.out || !r.queries ? 'pulse-cell-zero' : ''
    const part = r.partial ? ' — counted in part, the walk was cut inside this day' : ''
    const note = r.out ? 'outside the count' : r.queries ? `${r.queries} searches, ${r.empty} empty${part}` : 'no search'
    return (
      <span
        key={r.day}
        tabIndex={-1}
        className={`pulse-day-cell ${kind} ${zero} ${r.out ? 'pulse-day-out' : ''} ${r.partial ? 'pulse-day-partial' : ''} ${day === r.day ? 'pulse-cell-on' : ''}`}
        style={kind === 'pulse-day-share' ? { '--share': `${r.share}%` } : { '--shade': `${r.shade}%` }}
        title={`${r.day}: ${note}`}
      />
    )
  }
  return (
    <div className="pulse-by-day" aria-labelledby="pulse-by-day-h">
      <h3 id="pulse-by-day-h">The queries by day</h3>
      {!counts && !error && (
        <p className="state" role="status">
          Counting the searches by day…
        </p>
      )}
      {error && <Refusal error={error} />}
      {counts && rows.length === 0 && <p className="state">The answer names no day.</p>}
      {counts && rows.length > 0 && (
        <>
          <p>
            <span className="num">{count(counts.rows)}</span> searches in the window.
            {oldest && (
              <>
                {' '}
                The window holds more than capsa read: the newest are counted, from <span className="mono">{oldest}</span>
                {partial ? ' — that day in part: the walk was cut inside it' : ''}; the{' '}
                <span className="num">{uncounted}</span> day{uncounted === 1 ? '' : 's'} before are outside the count.
              </>
            )}
          </p>
          <div className="pulse-scroll">
            <div className="pulse-day">
              <div className="pulse-day-row" role="img" aria-label={`The searches by day over ${rows.length} days: the shade is the count against the busiest day, ${busiest}`}>
                <span className="pulse-day-label" aria-hidden="true">
                  searches
                </span>
                <div className="pulse-cells pulse-hit" onClick={pick}>
                  {rows.map((r) => cell(r, 'pulse-day-shade'))}
                </div>
                <span className="pulse-day-scale" aria-hidden="true">
                  0–{busiest}
                </span>
              </div>
              <div className="pulse-day-row" role="img" aria-label="The share of each day’s searches that came back empty, as the fill’s height on a scale of 0 to 100 percent">
                <span className="pulse-day-label" aria-hidden="true">
                  empty
                </span>
                <div className="pulse-cells pulse-hit" onClick={pick}>
                  {rows.map((r) => cell(r, 'pulse-day-share'))}
                </div>
                <span className="pulse-day-scale" aria-hidden="true">
                  0–100%
                </span>
              </div>
              <DayLines rows={rows} top={top} marked={marked} />
            </div>
          </div>
          <ul className="pulse-legend">
            <li>
              <span className="pulse-shade-key" aria-hidden="true" /> the shade: the day’s searches against the busiest day, on a square-root scale
            </li>
            <li>
              <span className="pulse-share-key" aria-hidden="true" /> the row under it: the share that came back empty, 0–100 % of the cell’s height
            </li>
            <li>
              <span className="pulse-line-key" aria-hidden="true" /> p50 of the day’s latency, in ms on the left scale
            </li>
            <li>
              <span className="pulse-line-key pulse-line-key-p95" aria-hidden="true" /> p95
            </li>
            {oldest && (
              <li>
                <span className="pulse-out-key" aria-hidden="true" /> a day outside the count: the walk was cut before it
              </li>
            )}
            {partial && (
              <li>
                <span className="pulse-partial-key" aria-hidden="true" /> a day the walk was cut inside: counted in part, from the cut on
              </li>
            )}
          </ul>
          <details className="pulse-cells-table">
            <summary>The same numbers: a day, its searches, the empty ones and the latency — and the bundles and the tokens</summary>
            <div className="table-wrap">
              <table className="table">
                <caption>The window’s days in UTC: a day outside the count says so, a day the walk was cut inside is counted in part, a day of zeros is one the log holds without a search</caption>
                <thead>
                  <tr>
                    <th scope="col">Day</th>
                    <th scope="col" className="num">
                      Searches
                    </th>
                    <th scope="col" className="num">
                      Empty
                    </th>
                    <th scope="col" className="num">
                      p50 ms
                    </th>
                    <th scope="col" className="num">
                      p95 ms
                    </th>
                    <th scope="col">Rows</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((r) => (
                    <tr key={r.day} className={day === r.day ? 'pulse-row-on' : ''}>
                      <th scope="row">
                        <span className="mono">{r.day}</span>
                        {r.partial && <span className="pulse-others"> — counted in part</span>}
                      </th>
                      <td className="num">{r.out ? 'uncounted' : r.queries}</td>
                      <td className="num">{r.out || !r.queries ? '' : `${r.empty} (${pct(r.empty, r.queries)})`}</td>
                      <td className="num">{r.out || !r.queries ? '' : r.p50_ms}</td>
                      <td className="num">{r.out || !r.queries ? '' : r.p95_ms}</td>
                      <td>
                        <button type="button" className="btn btn-quiet btn-sm" aria-pressed={day === r.day} onClick={() => onDay(day === r.day ? null : r.day)}>
                          {day === r.day ? 'Clear' : 'Rows'}
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="pulse-lists">
              <CountList title="The bundles searched — the busiest first; «every base» is a search of them all" head="Bundle" rows={counts.bundles} name={bundleName} />
              <CountList title="The tokens that asked — the busiest first, by the token’s identifier" head="Token" rows={counts.tokens} name={tokenName} />
            </div>
          </details>
        </>
      )}
    </div>
  )
}

export const emptyCells = (cells) => cells.reduce((sum, c) => sum + c.empty, 0)

// perCent is a share — 0 to 1, four decimals at the most from the server — as a percentage, one decimal at the
// most and none when it is whole: 0.087 is 8.7%, 0.5 is 50%.
export const perCent = (share) => `${Math.round(share * 1000) / 10}%`

// staleWords is the sentence beside the share: how many documents stand past their stale_after, of how many, and
// how many carry a stale_after that could not be read — the clause only when some do.
export function staleWords({ stale, documents, malformed }) {
  return `${stale} of ${documents} documents past their stale_after${malformed > 0 ? `, ${malformed} unreadable` : ''}`
}

// DaysStandOut is the block «Days that stand out»: under the writes' timeline and the day lines, a line a
// series — the days of the last week whose writes, or whose empty answers, stand out against the four weeks
// before, by the rule of pulse-anomalies.js: a count, a mean and the ratio, and no other figure. A day that
// stands out carries a ring on its cell in the timeline and a tick on its point in the day lines, in a
// surface's muted ink — no colour of good or bad; the words here are the marks' text. With nothing standing
// out the block says so, with a window too short to judge it says that; a refusal is one line, and the rest of
// the page stands.
export function DaysStandOut({ found, error }) {
  const none = found && !found.cut.writes && !found.cut.misses && found.writes.length === 0 && found.misses.length === 0
  return (
    <section className="pulse-block pulse-stand-out" aria-labelledby="pulse-stand-out-h">
      <h2 id="pulse-stand-out-h">Days that stand out</h2>
      {error ? (
        <p className="state">
          {error.status ? `capsa answered ${error.status} for the pulse: ` : 'capsa did not answer. '}
          {error.detail}
        </p>
      ) : !found ? (
        <p className="state" role="status">
          The four weeks before are asked of capsa.
        </p>
      ) : !found.judged ? (
        <p className="state" role="status">
          Four weeks before are needed to judge a week.
        </p>
      ) : none ? (
        <p className="state" role="status">
          No day stands out against the four weeks before.
        </p>
      ) : (
        <>
          <p className="state" role="status">
            {standOutWords('Writes', found.writes, found.cut.writes, 'changes')}
          </p>
          <p className="state" role="status">
            {standOutWords('Misses', found.misses, found.cut.misses, 'searches')}
          </p>
        </>
      )}
    </section>
  )
}

// useStandOut asks the pulse once more — a window of ANOMALY_DAYS, four whole weeks and the week they judge;
// the page's own listings and their window are kept as they are — when the page loads and again with
// «Refresh», whose loading draws the rest of the page again. It fails alone: a refusal is the block's one line.
function useStandOut(again) {
  const [state, setState] = useState({ answer: null, error: null })
  useEffect(() => {
    let live = true
    api.get(`/api/admin/pulse?days=${ANOMALY_DAYS}`).then(
      (a) => live && setState({ answer: a, error: null }),
      (e) => live && setState({ answer: null, error: e }),
    )
    return () => {
      live = false
    }
  }, [again])
  return state
}

// Freshness is the block «Freshness»: the share of the documents past their stale_after, measured from the rows by
// the server (GET /api/admin/pulse/freshness), a bar of two inks — the stale part in a surface's muted ink, no
// colour of good or bad —, and under it the bases, the greatest share first, each a link to its Browse. With no
// document the words say so and no bar is drawn. A share without a count behind it is never shown.
export function Freshness({ answer, error }) {
  return (
    <section className="pulse-block pulse-freshness" aria-labelledby="pulse-freshness-h">
      <h2 id="pulse-freshness-h">Freshness</h2>
      {error ? (
        <p className="state">
          capsa answered {error.status} for the freshness: {error.detail}
        </p>
      ) : !answer ? (
        <p className="state">The freshness is asked of capsa.</p>
      ) : !answer.documents ? (
        <p>No document to measure.</p>
      ) : (
        <>
          <p>
            <span className="num">{perCent(answer.share)}</span> — <span className="num">{answer.stale}</span> of{' '}
            <span className="num">{answer.documents}</span> documents past their <span className="mono">stale_after</span>
            {answer.malformed > 0 && (
              <>
                , <span className="num">{answer.malformed}</span> unreadable
              </>
            )}
            .
          </p>
          <div className="pulse-bar" role="img" aria-label={staleWords(answer)}>
            <span className="pulse-bar-stale" style={{ '--stale': `${(answer.share * 100).toFixed(2)}%` }} />
          </div>
          {answer.bases?.length > 0 && (
            <div className="table-wrap">
              <table className="table">
                <caption>The bases with a document, the greatest share first; twenty are named at the most</caption>
                <thead>
                  <tr>
                    <th scope="col">Base</th>
                    <th scope="col" className="num">
                      Share
                    </th>
                    <th scope="col" className="num">
                      Documents
                    </th>
                    <th scope="col" className="num">
                      Past
                    </th>
                    <th scope="col" className="num">
                      Unreadable
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {answer.bases.map((b) => (
                    <tr key={b.slug}>
                      <th scope="row">
                        <Link to={`/browse/${encodeURIComponent(b.slug)}`} className="pulse-base">
                          <span>{b.title || b.slug}</span>
                          <span className="mono pulse-base-slug">{b.slug}</span>
                        </Link>
                      </th>
                      <td className="num">{perCent(b.share)}</td>
                      <td className="num">{b.documents}</td>
                      <td className="num">{b.stale}</td>
                      <td className="num">{b.malformed || ''}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {answer.bases_total > answer.bases.length && (
                <p className="state">
                  {answer.bases_total - answer.bases.length} more {answer.bases_total - answer.bases.length === 1 ? 'base is' : 'bases are'} not listed.
                </p>
              )}
            </div>
          )}
        </>
      )}
    </section>
  )
}

// FreshnessBlock asks the server for the freshness once, when it mounts, and stands whatever it answered: the
// block fails alone — a refusal is a line in it, never the page's. It takes no refresh of its own, as «The
// queries by day» takes none: the page's Refresh shows the loading, which unmounts the block, and mounts it
// again when the counts are back — the mount asks. An ask of its own under the same click would be a second
// one, its answer dropped under the loading.
export function FreshnessBlock() {
  const [answer, setAnswer] = useState(null)
  const [error, setError] = useState(null)
  useEffect(() => {
    let live = true
    api.get('/api/admin/pulse/freshness?inspect=true').then(
      (a) => live && setAnswer(a),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [])
  return <Freshness answer={answer} error={error} />
}

// growthWords is a document's reads in the list: the last closed week against the week before, the ratio to one
// decimal at the most; «new in the last closed week» where the week before had none — a ratio against
// nothing is not a number —; and where the week before was not recorded, the count and the words that say so.
// The interval named is the last closed week, never «this week»: the week still open is not measured. The
// last week is always five reads or more, so the word is «reads».
export function growthWords(r) {
  if (r.new) return `${r.reads_last_week} reads, new in the last closed week`
  if (r.growth != null) return `${r.reads_last_week} reads against ${r.reads_week_before} (×${r.growth})`
  return `${r.reads_last_week} reads; the week before is not measured`
}

// pathSegments draws a document's path as its segments, as the Journal and Home draw one (DESIGN.md: a path breaks
// between its segments and never inside one): each segment a box of its own (`.pulse-seg`), the slash between them
// a text node — the place a line may break. A segment wider than the row's column scrolls inside its box.
const pathSegments = (p) =>
  String(p || '')
    .split('/')
    .map((seg, i) => (
      <Fragment key={i}>
        {i > 0 && '/'}
        <span className="pulse-seg">{seg}</span>
      </Fragment>
    ))

// Growing is the block «Growing fastest»: the documents read more in the last closed week than in the one before,
// measured from the record of the weeks the server keeps (GET /api/admin/pulse/growth) — the rows in the route's
// order, a name over its path as one link to the document in Browse, the bundle's slug, and the reads in words. A
// document stands here from five reads; the page computes nothing. Before two closed weeks stand, the words say so;
// ready with nothing, they say that too. A refusal is one line in the block, and the block fails alone.
export function Growing({ answer, error }) {
  const rows = answer?.rows ?? []
  const first = rows[0]
  return (
    <section className="pulse-block pulse-growing" aria-labelledby="pulse-growing-h">
      <h2 id="pulse-growing-h">Growing fastest</h2>
      {error ? (
        <p className="state">
          {error.status ? `capsa answered ${error.status} for the growth: ` : 'capsa did not answer. '}
          {error.detail}
        </p>
      ) : !answer ? (
        <p className="state" role="status">
          The growth is asked of capsa.
        </p>
      ) : !answer.ready ? (
        <p className="state" role="status">
          Two closed weeks are needed.
        </p>
      ) : rows.length === 0 ? (
        <p className="state" role="status">
          No document was read five times in the last closed week.
        </p>
      ) : (
        <>
          <p className="state">
            Reads of the week of <time dateTime={first.weeks.last}>{dayWords(first.weeks.last)}</time> against the week
            before; a document stands here from five reads.
          </p>
          <ol className="pulse-growing-list">
            {rows.map((r) => (
              <li key={r.bundle + '/' + r.path} className="pulse-growing-row">
                <Link to={browseTo(r.bundle, r.path)} className="pulse-doc">
                  <span className={r.title ? 'pulse-doc-name' : 'pulse-doc-name is-path'}>
                    {r.title || pathSegments(r.path)}
                  </span>
                  {r.title && <span className="mono pulse-doc-path">{pathSegments(r.path)}</span>}
                  <span className="pulse-doc-base">{r.bundle}</span>
                </Link>
                <span className="num pulse-doc-reads">{growthWords(r)}</span>
              </li>
            ))}
          </ol>
        </>
      )}
    </section>
  )
}

// GrowingBlock asks the server for the growth once, when it mounts, as the freshness's block does: it stands
// whatever it answered, takes no loading of its own, and the page's Refresh is what asks it again.
export function GrowingBlock() {
  const [answer, setAnswer] = useState(null)
  const [error, setError] = useState(null)
  useEffect(() => {
    let live = true
    api.get('/api/admin/pulse/growth?inspect=true').then(
      (a) => live && setAnswer(a),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [])
  return <Growing answer={answer} error={error} />
}

export default function PulseScreen({ me }) {
  // The two listings are the installation's: a user's session is not asked them, and capsa counts over the bases it is given.
  const admin = isAdmin(me)
  const [days, setDays] = useState(30)
  const [data, setData] = useState(null)
  const [error, setError] = useState(null)
  const [refresh, setRefresh] = useState(0)
  // The day filter is the URL's: a link with it opens the page filtered.
  const [day, setDayState] = useState(() => new URLSearchParams(window.location.search).get('day'))
  useEffect(() => {
    const onPop = () => setDayState(new URLSearchParams(window.location.search).get('day'))
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])

  useEffect(() => {
    let live = true
    setData(null)
    setError(null)
    loadPulse(days, { listings: admin }).then(
      (d) => live && setData(d),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [days, refresh, admin])
  // The days that stand out are judged on the pulse's own window of 35 days, apart from the page's.
  const stand = useStandOut(refresh)

  const setDay = (next) => {
    const url = new URL(window.location.href)
    if (next) url.searchParams.set('day', next)
    else url.searchParams.delete('day')
    window.history.replaceState(null, '', url)
    setDayState(next)
  }

  if (!data && !error) {
    return (
      <View title="Pulse">
        <Loading what="the pulse of the instance" />
      </View>
    )
  }

  const { pulse, audit, queries, listingError, byServer, baseline } = data || {}
  const changes = pulse?.changes
  const hours = pulse?.queries
  const shown = (row) => !day || dayOf(row.created_at) === day
  const auditShown = (audit || []).filter(shown)
  const queryShown = (queries || []).filter(shown)
  const auditRows = auditShown.slice(0, ROWS_SHOWN)
  const queryRows = queryShown.slice(0, ROWS_SHOWN)
  // The marks: the ring on the timeline's cell of a day whose writes stand out, the tick on the point of a day
  // whose empty answers do — none until a window that can judge has answered.
  const found = stand.answer ? anomalies(stand.answer) : null
  const rings = found?.judged ? new Set(found.writes.map((r) => r.day)) : NONE
  const ticks = found?.judged ? new Set(found.misses.map((r) => r.day)) : NONE

  return (
    <View title="Pulse">
      <p className="lede">
        Review changes and searches with no results over the last {days} days (UTC).
      </p>
      <ScreenSwitch screens={ACTIVITY_SCREENS} />
      <div className="state-actions">
        <label className="pulse-window">
          Window{' '}
          <select
            value={days}
            onChange={(e) => {
              setDay(null)
              setDays(Number(e.target.value))
            }}
          >
            <option value={7}>7 days</option>
            <option value={30}>30 days</option>
            <option value={90}>90 days</option>
          </select>
        </label>
        <button type="button" className="btn btn-quiet" onClick={() => setRefresh(refresh + 1)}>
          {icon('refresh')}Refresh
        </button>
      </div>

      {error && (
        <Failure error={error} onRetry={() => setRefresh(refresh + 1)}>
          <p>The counts are asked of capsa again with the retry.</p>
        </Failure>
      )}

      {byServer && (
        <p className="state">
          Counted by capsa{!admin
            ? ' — over the bases you are given.'
            : listingError
              ? ` — the rows are an administrator’s to read (capsa answered ${listingError.status}).`
              : baseline
                ? ' — the change feed is over several logs, and the listing opens at their heads: it holds no row to count.'
                : ' — a listing is cut at its page.'}
          {changes?.cut ? ` The window holds more changes than capsa read: the newest ${changes.rows} are counted, from ${changes.oldest}.` : ''}
          {hours?.cut ? ` The window holds more searches than capsa read: the newest ${hours.rows} are counted, from ${hours.oldest}.` : ''}
        </p>
      )}

      {changes && (
        <section className="pulse-block" aria-labelledby="pulse-changes-h">
          <h2 id="pulse-changes-h">Changes a day, a row a kind</h2>
          <p>
            <span className="num">{count(changes.rows)}</span> changes in the window.
            {changes.actors?.length > 0 && (
              <>
                {' '}
                Who: {changes.actors.map((a, i) => (
                  <span key={a.actor} className="pulse-actor">
                    {i > 0 && ' · '}
                    <span className="mono">{a.actor}</span> <span className="num">{a.changes}</span>
                  </span>
                ))}
              </>
            )}
          </p>
          <Timeline counts={changes} day={day} onDay={setDay} marked={rings} />
          {/* Closed until asked, like the cells below: thirty days of zeros
              between the two charts kept the heat map off the first screen. */}
          <details className="pulse-cells-table">
            <summary>The same numbers: a day, its changes, a column a kind — and its rows</summary>
            <div className="table-wrap">
              <table className="table">
                <caption>The same numbers: a day, its changes, and a column a kind</caption>
                <thead>
                  <tr>
                    <th scope="col">Day</th>
                    <th scope="col" className="num">
                      Changes
                    </th>
                    {changes.kinds.map((k) => (
                      <th key={k} scope="col" className="num">
                        {k}
                      </th>
                    ))}
                    <th scope="col">Rows</th>
                  </tr>
                </thead>
                <tbody>
                  {changes.days.map((d) => (
                    <tr key={d.day} className={day === d.day ? 'pulse-row-on' : ''}>
                      <th scope="row">
                        <span className="mono">{d.day}</span>
                      </th>
                      <td className="num">{d.total}</td>
                      {changes.kinds.map((k) => (
                        <td key={k} className="num">
                          {d.kinds[k] || ''}
                        </td>
                      ))}
                      <td>
                        <button
                          type="button"
                          className="btn btn-quiet btn-sm"
                          aria-pressed={day === d.day}
                          onClick={() => setDay(day === d.day ? null : d.day)}
                        >
                          {day === d.day ? 'Clear' : 'Rows'}
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            </details>
        </section>
      )}

      {hours && (
        <section className="pulse-block" aria-labelledby="pulse-queries-h">
          <h2 id="pulse-queries-h">The queries: when, and what came back empty</h2>
          <QueriesByDay n={days} day={day} onDay={setDay} answer={byServer && hours.days ? hours : null} marked={ticks} />
          <p>
            <span className="num">{count(hours.rows)}</span> searches, <span className="num">{emptyCells(hours.cells)}</span> empty (
            {pct(emptyCells(hours.cells), hours.rows)}). The fill is the count on a square-root scale; the red from the top of a cell is the share
            that came back empty.
          </p>
          <Heat counts={hours} />
          <div className="pulse-scroll">
            <Lines hours={hours.hours} />
          </div>
          <ul className="pulse-legend">
            <li>
              <span className="pulse-line-key" aria-hidden="true" /> p50 of the latency, an hour of the day
            </li>
            <li>
              <span className="pulse-line-key pulse-line-key-p95" aria-hidden="true" /> p95
            </li>
            <li>
              <span className="pulse-dot-key" aria-hidden="true" /> the empty answers’ share, on the right-hand scale
            </li>
          </ul>
          <div className="table-wrap">
            <table className="table">
              <caption>The hours of the day over the window: searches, the empty ones, the latency</caption>
              <thead>
                <tr>
                  <th scope="col">Hour (UTC)</th>
                  <th scope="col" className="num">
                    Searches
                  </th>
                  <th scope="col" className="num">
                    Empty
                  </th>
                  <th scope="col" className="num">
                    p50 ms
                  </th>
                  <th scope="col" className="num">
                    p95 ms
                  </th>
                </tr>
              </thead>
              <tbody>
                {hours.hours.map((h) => (
                  <tr key={h.hour}>
                    <th scope="row">
                      <span className="mono">{String(h.hour).padStart(2, '0')}:00</span>
                    </th>
                    <td className="num">{h.queries}</td>
                    <td className="num">{h.queries ? `${h.empty} (${pct(h.empty, h.queries)})` : ''}</td>
                    <td className="num">{h.queries ? h.p50_ms : ''}</td>
                    <td className="num">{h.queries ? h.p95_ms : ''}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <details className="pulse-cells-table">
            <summary>The weekday × hour cells ({hours.cells.length})</summary>
            <div className="table-wrap">
              <table className="table">
                <caption>Every cell of the heat map</caption>
                <thead>
                  <tr>
                    <th scope="col">Weekday</th>
                    <th scope="col">Hour</th>
                    <th scope="col" className="num">
                      Searches
                    </th>
                    <th scope="col" className="num">
                      Empty
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {hours.cells.map((c) => (
                    <tr key={`${c.weekday}-${c.hour}`}>
                      <th scope="row">{WEEKDAY_NAMES[c.weekday]}</th>
                      <th scope="row">
                        <span className="mono">{String(c.hour).padStart(2, '0')}:00</span>
                      </th>
                      <td className="num">{c.queries}</td>
                      <td className="num">{c.empty}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </details>
        </section>
      )}

      {/* The block of the marks: the days of the last week that stand out against the four weeks before, judged
          on a window of the pulse's own — the timeline and the day lines above carry its marks. */}
      <DaysStandOut found={found} error={stand.error} />

      {/* The fourth block: the documents' freshness, asked of the server on its own — the three blocks above
          stand as they were, and the block fails alone. */}
      <FreshnessBlock />

      {/* The fifth block: the documents that grow fastest, read week over week from the record the worker makes —
          asked of the server on its own, as the freshness is, and failing alone. */}
      <GrowingBlock />

      {/* The rows are the two listings — the installation's, an administrator's to read. A user sees
      the figures and the timeline over the bases they are given, and the feed on the Logs screen. */}
      {admin ? (
        <section className="pulse-block" aria-labelledby="pulse-rows-h">
          <h2 id="pulse-rows-h">The rows</h2>
          <p>
            {day ? (
              <>
                Filtered to <span className="mono">{day}</span>.{' '}
                <button type="button" className="btn btn-quiet btn-sm" onClick={() => setDay(null)}>
                  Clear the day
                </button>
              </>
            ) : (
              'The newest of each listing; a click on a day above filters them.'
            )}
          </p>
          {listingError && (
            <p className="state">
              capsa answered {listingError.status} for the listings: {listingError.detail}
            </p>
          )}
          <div className="pulse-lists">
            <div className="table-wrap">
              <table className="table">
                <caption>The change feed — identifiers only</caption>
                <thead>
                  <tr>
                    <th scope="col">At</th>
                    <th scope="col">Kind</th>
                    <th scope="col">Actor</th>
                    <th scope="col">Path</th>
                  </tr>
                </thead>
                <tbody>
                  {auditRows.length === 0 && (
                    <tr>
                      <td colSpan={4} className="pulse-empty">
                        No change {day ? 'on this day' : 'in the listing'}.
                      </td>
                    </tr>
                  )}
                  {auditRows.map((row) => (
                    <tr key={row.id}>
                      <th scope="row">
                        <When at={row.created_at} />
                      </th>
                      <td>
                        <span className="mono">{row.action}</span>
                      </td>
                      <td>
                        <span className="mono">{row.actor || '—'}</span>
                      </td>
                      <td>
                        <span className="mono">{row.path || '—'}</span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {auditShown.length > auditRows.length && (
                <p className="state">
                  {auditRows.length} of {auditShown.length} changes shown; {auditShown.length - auditRows.length} more are not listed.
                </p>
              )}
            </div>
            <div className="table-wrap">
              <table className="table">
                <caption>The query log — a search’s tool, mode, latency and count; never its text</caption>
                <thead>
                  <tr>
                    <th scope="col">At</th>
                    <th scope="col">Tool</th>
                    <th scope="col">Mode</th>
                    <th scope="col" className="num">
                      ms
                    </th>
                    <th scope="col" className="num">
                      Results
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {queryRows.length === 0 && (
                    <tr>
                      <td colSpan={5} className="pulse-empty">
                        No search {day ? 'on this day' : 'in the listing'}.
                      </td>
                    </tr>
                  )}
                  {queryRows.map((row) => (
                    <tr key={row.id} className={row.results ? '' : 'pulse-row-empty'}>
                      <th scope="row">
                        <When at={row.created_at} />
                      </th>
                      <td>
                        <span className="mono">{row.tool}</span>
                      </td>
                      <td>
                        <span className="mono">{row.mode}</span>
                      </td>
                      <td className="num">{row.latency_ms}</td>
                      <td className="num">{row.results === 0 ? '0 — empty' : row.results}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {queryShown.length > queryRows.length && (
                <p className="state">
                  {queryRows.length} of {queryShown.length} searches shown; {queryShown.length - queryRows.length} more are not listed.
                </p>
              )}
            </div>
          </div>
        </section>
      ) : (
        <p className="state">The rows are the installation's listings, an administrator's to read. The figures and the timeline above are counted over the bases you are given; the feed of your bases is on the Logs screen.</p>
      )}
    </View>
  )
}
