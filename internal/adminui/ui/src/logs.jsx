// Activity, The feed (/logs): a head of figures over the last 30 days (Figures,
// read as Pulse reads), then three lists, each one request with one bound —
// the change feed, the query log, the audit rows, in that order.
// - The change feed (Service.Changes over /api/admin/changes): what changed
//   in the knowledge this session may see — time, kind, actor, bundle, path,
//   version — filtered by kind, by bundle (the route's own filter) and by
//   actor. «Live» polls the route from its cursor while the tab is shown;
//   off, nothing is asked.
// - The audit rows with their detail (/api/admin/audit), the whole
//   installation's: read again only when the feed saw the log move.
// - The query log (/api/admin/queries): tool, mode, latency, results, top
//   score, at and the text — filtered by tool and by mode (the log carries no
//   bundle) — the query log's one home. A row re-runs in the playground by
//   its number: the URL carries the id, never the text. Every string of the
//   API is a text node.
import { useCallback, useContext, useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { isAdmin } from './access.js'
import { icon } from './icons.jsx'
import { Link, NavContext } from './router.jsx'
import { browseTo } from './reader.jsx'
import { Failure, Figure, Reading, View, When } from './ui.jsx'
import { ACTIVITY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { Timeline, emptyCells, loadPulse, pct } from './pulse.jsx'
import './logs.css'

const enc = encodeURIComponent
// PAGE is what one list shows at most; a live feed keeps MAX_ROWS.
const PAGE = 100
const MAX_ROWS = 200
const POLL_MS = 5000
// AUDIT_PAGES is how many pages of the audit one poll reads on at most.
const AUDIT_PAGES = 5
// DAYS is the window of the head: the last 30 days.
const DAYS = 30

// The kinds of the feed by what they change: a filter names a group or one kind.
const KINDS = [
  { group: 'Concepts', prefix: 'concept.', kinds: ['concept.put', 'concept.edit', 'concept.deprecate', 'concept.delete'] },
  { group: 'Tasks', prefix: 'task.', kinds: ['task.create', 'task.claim', 'task.complete', 'task.fail', 'task.release'] },
  { group: 'Bundles', prefix: 'bundle.', kinds: ['bundle.import', 'bundle.delete'] },
  { group: 'Plugins', prefix: 'plugin.', kinds: ['plugin.enable', 'plugin.disable'] },
]

const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')

const number = (n, digits = 3) => (typeof n === 'number' ? n.toFixed(digits) : '—')

// since is how long ago a moment was: the age of a list's last read.
function since(ms) {
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000))
  if (s < 45) return `${s} s ago`
  if (s < 3600) return `${Math.round(s / 60)} min ago`
  return `${Math.round(s / 3600)} h ago`
}

// merge puts the fresh rows (newest first) over the old ones, once each, and
// drops the oldest past MAX_ROWS.
function merge(fresh, old, key) {
  const seen = new Set()
  const out = []
  for (const row of [...fresh, ...(old || [])]) {
    const id = key(row)
    if (seen.has(id)) continue
    seen.add(id)
    out.push(row)
    if (out.length >= MAX_ROWS) break
  }
  return out
}

// feedKey tells two logs' rows of one number apart: over several logs a row
// carries its log — the home's is absent — and its number is its own log's.
const feedKey = (r) => `${r.log ?? ''}:${r.cursor}`

// targetOf is where a change opens: a concept in the reader, a task on its
// board, a bundle in the browser — null when nothing is left to open.
export function targetOf(change) {
  const { kind, bundle, path } = change
  if (!bundle) return null
  if (kind.startsWith('bundle.')) return kind === 'bundle.delete' ? null : `/browse/${enc(bundle)}`
  if (!path) return null
  if (kind.startsWith('task.')) return `/board/${enc(bundle)}`
  if (kind.startsWith('episode.')) return null
  return browseTo(bundle, path)
}

// useVisible says whether the tab is shown: a poll runs only while it is.
function useVisible() {
  const [visible, setVisible] = useState(() => document.visibilityState !== 'hidden')
  useEffect(() => {
    const on = () => setVisible(document.visibilityState !== 'hidden')
    document.addEventListener('visibilitychange', on)
    return () => document.removeEventListener('visibilitychange', on)
  }, [])
  return visible
}

// LiveLine is the live line of the feed: the age of the last read, no pulsing
// dot. It re-renders alone.
function LiveLine({ at, error, off, onRetry }) {
  const [, setTick] = useState(0)
  useEffect(() => {
    const timer = setInterval(() => setTick((n) => n + 1), 1000)
    return () => clearInterval(timer)
  }, [])
  if (off) return <p className="logs-live">Live is off: nothing is asked. Refresh reads the lists again.</p>
  if (error)
    return (
      <p className="logs-live logs-live-failed" role="status">
        Not kept current since {since(at)}: capsa answered {error.status || 'nothing'}
        {error.detail ? ` — ${error.detail}` : ''}. <button type="button" className="btn btn-quiet btn-sm" onClick={onRetry}>Try again</button>
      </p>
    )
  return <p className="logs-live">Updated {since(at)} ago · checked every {POLL_MS / 1000} s while this tab is shown</p>
}

function ChangeRow({ change }) {
  const to = targetOf(change)
  const group = KINDS.find((g) => change.kind.startsWith(g.prefix))
  return (
    <tr>
      <td className="nowrap">
        <When at={change.at} />
      </td>
      <td>
        <span className="chip">{group ? group.group.slice(0, -1) : 'Other'}</span> <span className="mono">{change.kind}</span>
      </td>
      <td className="mono">{change.actor || '—'}</td>
      <td className="mono">{change.bundle || '—'}</td>
      <td className="logs-path">{to ? <Link to={to}>{change.path || 'the whole bundle'}</Link> : change.path || '—'}</td>
      <td className="num">{change.version ? `v${change.version}` : '—'}</td>
      <td className="num">{count(change.cursor)}</td>
    </tr>
  )
}

// KindPicker is the filter by kind: a group (every kind of it) or one kind,
// and any kind the rows carry that the list does not name.
function KindPicker({ value, rows, onChange }) {
  const known = new Set(KINDS.flatMap((g) => g.kinds))
  const others = [...new Set(rows.map((r) => r.kind).filter((k) => !known.has(k)))].sort()
  return (
    <label>
      Kind
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Every change</option>
        {KINDS.map((g) => (
          <optgroup key={g.prefix} label={g.group}>
            <option value={g.prefix}>Every {g.group.toLowerCase()} change</option>
            {g.kinds.map((k) => (
              <option key={k} value={k}>
                {k}
              </option>
            ))}
          </optgroup>
        ))}
        {others.length > 0 && (
          <optgroup label="Other">
            {others.map((k) => (
              <option key={k} value={k}>
                {k}
              </option>
            ))}
          </optgroup>
        )}
      </select>
    </label>
  )
}

// AuditRow is one row of the audit log with its detail, as the store wrote
// it: identifiers only (the service's rule), shown as text.
function AuditRow({ row }) {
  return (
    <tr>
      <td className="num">{count(row.id)}</td>
      <td className="nowrap">
        <When at={row.created_at} />
      </td>
      <td className="mono">{row.actor || '—'}</td>
      <td className="mono">{row.action}</td>
      <td className="logs-path">{row.path || '—'}</td>
      <td className="logs-detail">
        {row.detail === null || row.detail === undefined ? '—' : <details>
          <summary>detail</summary>
          <pre className="mono">{typeof row.detail === 'string' ? row.detail : JSON.stringify(row.detail)}</pre>
        </details>}
      </td>
    </tr>
  )
}

// QueryLog is the query log: one page newest first, older rows on request,
// filtered by tool and by mode on the route. The options are every tool and
// mode the log has shown, so narrowing loses none. refresh is the screen's
// generation: Refresh reads the first page again, the filter kept.
function QueryLog({ refresh = 0 }) {
  const [rows, setRows] = useState(null) // null until read
  const [next, setNext] = useState(0)
  const [hasMore, setHasMore] = useState(false)
  const [tools, setTools] = useState([])
  const [modes, setModes] = useState([])
  const [tool, setTool] = useState('')
  const [mode, setMode] = useState('')
  const [error, setError] = useState(null)
  const [moreError, setMoreError] = useState(null)
  const [busy, setBusy] = useState(false)
  const [revision, setRevision] = useState(0)
  // generation names the listing the reads belong to: a filter or a refresh
  // starts another, and an answer of the one before is dropped — a page of
  // «Older searches» read under the last filter appends nothing here.
  const generation = useRef(0)

  const url = useCallback(
    (before) => {
      const p = new URLSearchParams({ limit: String(PAGE) })
      if (before) p.set('before', String(before))
      // A mode is «vector+rerank»: encoded, or the route reads a space.
      if (tool) p.set('tool', tool)
      if (mode) p.set('mode', mode)
      return `/api/admin/queries?${p}`
    },
    [tool, mode],
  )

  const remember = useCallback((list) => {
    const names = (key) => [...new Set(list.map((r) => r?.[key]).filter(Boolean))].sort()
    setTools((old) => [...new Set([...old, ...names('tool')])].sort())
    setModes((old) => [...new Set([...old, ...names('mode')])].sort())
  }, [])

  useEffect(() => {
    let alive = true
    generation.current += 1
    setRows(null)
    setError(null)
    setMoreError(null)
    setBusy(false)
    setHasMore(false)
    api.get(url(0)).then(
      (d) => {
        if (!alive) return
        setRows(Array.isArray(d?.queries) ? d.queries : [])
        setNext(d?.next ?? 0)
        setHasMore(Boolean(d?.has_more))
        remember(d?.queries || [])
      },
      (e) => alive && setError(e),
    )
    return () => {
      alive = false
    }
  }, [url, refresh, revision, remember])

  async function more() {
    const mine = generation.current
    setBusy(true)
    setMoreError(null)
    try {
      const d = await api.get(url(next))
      if (mine !== generation.current) return
      setRows((old) => [...(old || []), ...(Array.isArray(d?.queries) ? d.queries : [])])
      setNext(d?.next ?? 0)
      setHasMore(Boolean(d?.has_more))
      remember(d?.queries || [])
    } catch (err) {
      if (mine === generation.current) setMoreError(err)
    } finally {
      if (mine === generation.current) setBusy(false)
    }
  }

  // The filters stay while a page is read: a select that vanished under the
  // pointer would lose the focus and the choice.
  return (
    <>
      <div className="filters">
        <label>
          Tool
          <select value={tool} onChange={(e) => setTool(e.target.value)}>
            <option value="">Every tool</option>
            {tools.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </select>
        </label>
        <label>
          Mode
          <select value={mode} onChange={(e) => setMode(e.target.value)}>
            <option value="">Every mode</option>
            {modes.map((m) => (
              <option key={m} value={m}>
                {m}
              </option>
            ))}
          </select>
        </label>
        <span className="help">
          The newest {count(rows?.length)} searches{tool || mode ? ' of this filter' : ''}. The log keeps no bundle.
        </span>
      </div>
      {error && <Failure error={error} onRetry={() => setRevision(revision + 1)} />}
      {!rows && !error && <Reading what="the query log" />}
      {rows && rows.length === 0 ? (
        <p className="state">No search in the log matches.</p>
      ) : rows ? (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">When</th>
                <th scope="col">Tool</th>
                <th scope="col">Mode</th>
                <th scope="col" className="num">ms</th>
                <th scope="col" className="num">hits</th>
                <th scope="col" className="num">top</th>
                <th scope="col">Query</th>
                <th scope="col">Again</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.id}>
                  <td className="nowrap">
                    <When at={row.created_at} />
                  </td>
                  <td className="mono">{row.tool}</td>
                  <td className="mono">{row.mode}</td>
                  <td className="num">{row.latency_ms}</td>
                  <td className="num">{row.results}</td>
                  <td className="num">{number(row.top_score)}</td>
                  <td className="query-cell">{row.query}</td>
                  <td>
                    <Link className="btn btn-quiet btn-sm" to={`/search#again-${row.id}`} aria-label="Run this query again in the playground">
                      {icon('refresh')}Run again
                    </Link>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      {moreError && <Failure error={moreError} onRetry={more} />}
      {hasMore && (
        <p className="logs-more">
          <button type="button" className="btn btn-quiet" onClick={more} disabled={busy}>
            {busy ? 'Reading…' : 'Older searches'}
          </button>
        </p>
      )}
    </>
  )
}

// Figures is the head of Activity: the last DAYS days in four figures and the
// change feed's timeline, read as Pulse reads them (loadPulse of pulse.jsx:
// the two listings, counted on the page while they are whole; the server's
// own count when one is cut or may not be read) — no count is made twice,
// and no figure is made here: the writes, the empty searches and the
// latency's p50 and p95 are the pulse's own (`queries.p50_ms`, `p95_ms`: the
// nearest rank over every search of the window), so they hold where the
// listing is cut and the server counted. A window without a search says «—»,
// the reason under the pointer. Each figure carries the age of its read; the
// screen's Refresh reads them again. A day of the timeline opens Pulse on
// that day.
function Figures({ refresh, admin }) {
  const [data, setData] = useState(null)
  const [at, setAt] = useState(null)
  const [error, setError] = useState(null)
  const [again, setAgain] = useState(0)
  const navigate = useContext(NavContext)
  useEffect(() => {
    let live = true
    loadPulse(DAYS, { listings: admin }).then(
      (d) => {
        if (!live) return
        setData(d)
        setAt(Date.now())
      },
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [refresh, again, admin])
  if (error) return <Failure error={error} onRetry={() => setAgain(again + 1)} />
  if (!data) return <Reading what={`the figures of the last ${DAYS} days`} />
  const { pulse, byServer, listingError } = data
  const changes = pulse?.changes
  const hours = pulse?.queries
  const empty = hours ? emptyCells(hours.cells) : 0
  // The latency's sample is the pulse's count: every search of the window —
  // the newest of them when the server's walk was cut.
  const searches = hours?.rows || 0
  // A window without a search says so once: under Searches empty, the figure
  // whose cause it is. The latencies answer «—» and point there — and p95 to
  // p50, over the same searches.
  const latencyNote = searches
    ? `Over ${hours.cut ? `the newest ${count(searches)}` : count(searches)} searches, the nearest rank.`
    : 'As Searches empty: no search in the window.'
  const latency = (p) => (searches ? `${hours[p]} ms` : '—')
  return (
    <section className="logs-head" aria-labelledby="logs-head-title">
      <h2 id="logs-head-title">The last {DAYS} days</h2>
      {byServer && (
        <p className="state">
          Counted by capsa{!admin
            ? ' — over the bases you are given.'
            : listingError
              ? ` — the rows are an administrator’s to read (capsa answered ${listingError.status}).`
              : ' — a listing is cut at its page.'}
        </p>
      )}
      <dl className="figures">
        <Figure term="The change feed" value={changes ? `${changes.cut ? 'over ' : ''}${count(changes.rows)} writes` : '—'} at={at}>
          {changes?.cut && <p>The window holds more changes than capsa read: the newest {count(changes.rows)} are counted, from {changes.oldest}.</p>}
        </Figure>
        <Figure term="Searches empty" value={hours?.rows ? pct(empty, hours.rows) : '—'} at={at}>
          <p>
            {hours?.rows ? `${count(empty)} of ${count(hours.rows)} searches came back with nothing.` : 'No search in the window.'}
            {hours?.cut && ` The window holds more searches than capsa read: the newest ${count(hours.rows)} are counted, from ${hours.oldest}.`}
          </p>
        </Figure>
        <Figure term="Latency, p50" value={latency('p50_ms')} at={at}>
          <p>{latencyNote}</p>
        </Figure>
        <Figure term="Latency, p95" value={latency('p95_ms')} at={at}>
          <p>{searches ? 'The same searches.' : 'As p50.'}</p>
        </Figure>
      </dl>
      {changes && <Timeline counts={changes} day={null} onDay={(day) => navigate(`/pulse?day=${day}`)} />}
      <p className="help">
        A day of the timeline opens <Link to="/pulse">Pulse</Link> on it — the kinds, the hours and their tables are there.
      </p>
    </section>
  )
}

export default function LogsScreen({ me }) {
  // The audit log and the query log are the installation's: an administrator's to read. A user is asked neither — the feed, the figures over their bases and the boards are what their session is answered.
  const admin = isAdmin(me)
  // The feed: rows newest first; cursor is where a poll resumes.
  const [rows, setRows] = useState(null)
  const [bundles, setBundles] = useState([])
  const [bundle, setBundle] = useState('')
  const [kind, setKind] = useState('')
  const [actor, setActor] = useState('')
  const [live, setLive] = useState(true)
  const [error, setError] = useState(null)
  const [pollError, setPollError] = useState(null)
  const [pollOff, setPollOff] = useState(false)
  const [updatedAt, setUpdatedAt] = useState(null)
  const [revision, setRevision] = useState(0)
  const cursor = useRef(0)
  // The audit rows: newest first; auditNext is where a read after the cursor
  // resumes (0 before the first row). A page over several logs answers where
  // it stopped in next_cursor, a text — sent back as cursor.
  const [auditRows, setAuditRows] = useState(null)
  const [auditError, setAuditError] = useState(null)
  const [auditOff, setAuditOff] = useState(!admin)
  const auditNext = useRef(0)
  // auditGen names the last audit read started; auditPending says its page
  // said more rows wait.
  const auditGen = useRef(0)
  const auditPending = useRef(false)
  const visible = useVisible()

  // A page over several logs answers where it stopped in next_cursor, a text
  // — sent back as cursor. Over one log next is the log's number, sent as
  // since.
  const feedURL = useCallback(
    (at) =>
      typeof at === 'string'
        ? `/api/admin/changes?cursor=${enc(at)}&limit=${PAGE}${bundle ? `&bundle=${enc(bundle)}` : ''}`
        : `/api/admin/changes?since=${at}&limit=${PAGE}${bundle ? `&bundle=${enc(bundle)}` : ''}`,
    [bundle],
  )

  // readAudit reads the first page (the newest rows, newest first) or the
  // rows after the cursor (oldest first on the route — reversed here), and
  // says whether more rows wait. An answer is applied only while its read is
  // the last one started: of two refreshes that overlap, the newer stands.
  const readAudit = useCallback(async (first = false) => {
    const mine = ++auditGen.current
    try {
      const at = auditNext.current
      const page = await api.get(
        first
          ? `/api/admin/audit?limit=${PAGE}`
          : typeof at === 'string'
            ? `/api/admin/audit?cursor=${enc(at)}&limit=${PAGE}`
            : `/api/admin/audit?since=${at}&limit=${PAGE}`,
      )
      if (mine !== auditGen.current) return false
      const list = Array.isArray(page?.audit) ? page.audit : []
      auditNext.current = page?.next_cursor ?? page?.next ?? auditNext.current
      setAuditRows((old) => (first ? list : merge(list.slice().reverse(), old, (r) => r.id)))
      setAuditError(null)
      setAuditOff(false)
      return Boolean(page?.has_more)
    } catch (err) {
      if (mine !== auditGen.current) return false
      if (err.status === 403) setAuditOff(true)
      else setAuditError(err)
      return false
    }
  }, [])

  // The first page is one request: the newest PAGE rows of the page's own
  // filter, newest first — read backwards under the filter, so a bundle shows
  // its newest changes whatever other bundles wrote after them. Its next is
  // the head of the whole log, where the poll resumes: the past is shown once
  // and a poll replays none of it.
  useEffect(() => {
    let alive = true
    setRows(null)
    setError(null)
    setPollError(null)
    setPollOff(false)
    if (admin) readAudit(true)
    api
      .get('/api/admin/bundles')
      .then((list) => alive && setBundles(Array.isArray(list) ? list : []))
      .catch(() => alive && setBundles([]))
    ;(async () => {
      try {
        const page = await api.get(`/api/admin/changes?newest&limit=${PAGE}${bundle ? `&bundle=${enc(bundle)}` : ''}`)
        if (!alive) return
        cursor.current = page?.next_cursor ?? page?.next ?? 0
        setRows(Array.isArray(page?.changes) ? page.changes : [])
        setUpdatedAt(Date.now())
      } catch (err) {
        if (alive) setError(err)
      }
    })()
    return () => {
      alive = false
    }
  }, [bundle, revision, feedURL, readAudit])

  // The poll: the feed from its cursor while the tab is visible and Live is
  // on. The audit is read again only when the feed saw the log move — with
  // nothing changed, a poll is one request.
  useEffect(() => {
    if (!live || !visible || pollOff || rows === null) return
    let alive = true
    let timer
    const tick = async () => {
      try {
        const before = cursor.current
        const page = await api.get(feedURL(before))
        if (!alive) return
        setPollError(null)
        const fresh = (page?.changes || []).slice().reverse()
        cursor.current = page?.next_cursor ?? page?.next ?? before
        if (fresh.length > 0) setRows((old) => merge(fresh, old, feedKey))
        setUpdatedAt(Date.now())
        // The feed's page skips what this session may not see, so its cursor
        // can pass audit rows that were never read: the audit is read on
        // while its own page says more wait, moved the feed or not — a few
        // pages a poll, the rest at the next one.
        if ((cursor.current !== before || auditPending.current) && !auditOff) {
          for (let i = 0; i < AUDIT_PAGES && alive; i++) {
            auditPending.current = await readAudit(false)
            if (!auditPending.current) break
          }
        }
      } catch (err) {
        if (!alive) return
        // A 403 or a 404 ends the polling, and the line says what capsa
        // answered with a way forward: a bundle deleted under the screen is
        // a failure to show, not Live being off.
        if (err.status === 403 || err.status === 404) setPollOff(true)
        setPollError(err)
      }
      if (alive) timer = setTimeout(tick, POLL_MS)
    }
    timer = setTimeout(tick, POLL_MS)
    return () => {
      alive = false
      clearTimeout(timer)
    }
  }, [live, visible, pollOff, auditOff, rows === null, feedURL, readAudit])

  const actors = [...new Set((rows || []).map((r) => r.actor).filter(Boolean))].sort()
  const shown = (rows || []).filter((r) => (!kind || r.kind === kind || r.kind.startsWith(kind)) && (!actor || r.actor === actor))

  return (
    <View title="Logs">
      <p className="lede">Review edits, audit events and the searches your agents ran.</p>
      <ScreenSwitch screens={ACTIVITY_SCREENS} />
      <div className="state-actions">
        <button type="button" className="btn btn-quiet" onClick={() => setRevision(revision + 1)}>
          {icon('refresh')}Refresh
        </button>
      </div>
      <Figures refresh={revision} admin={admin} />

      <section className="logs-section" aria-labelledby="feed-title">
        <h2 id="feed-title">Changes</h2>
        <div className="logs-toolbar">
          <label className="logs-switch">
            <input type="checkbox" role="switch" checked={live} onChange={(e) => setLive(e.target.checked)} />
            Live
          </label>
          {updatedAt !== null && <LiveLine at={updatedAt} error={pollError} off={live === false} onRetry={() => setRevision(revision + 1)} />}
        </div>
        <div className="filters">
          <KindPicker value={kind} rows={rows || []} onChange={setKind} />
          <label>
            Bundle
            <select value={bundle} onChange={(e) => setBundle(e.target.value)}>
              <option value="">Every bundle</option>
              {bundles.map((b) => (
                <option key={b.slug} value={b.slug}>
                  {b.slug}
                </option>
              ))}
            </select>
          </label>
          <label>
            Actor
            <select value={actor} onChange={(e) => setActor(e.target.value)}>
              <option value="">Every actor</option>
              {actors.map((a) => (
                <option key={a} value={a}>
                  {a}
                </option>
              ))}
            </select>
          </label>
          <span className="help">
            {/* No count before the feed is read: «0 of 0» reads as empty while the list loads. */}
            {rows && <>The newest {count(shown.length)} of {count(rows.length)} changes read. </>}A row opens what it changed.
          </span>
        </div>
        {error && <Failure error={error} onRetry={() => setRevision(revision + 1)} />}
        {!rows && !error && <Reading what="the change feed" />}
        {rows && shown.length === 0 && <p className="state">Nothing changed yet{kind || bundle || actor ? ' in this filter' : ''}. The feed carries a write the moment it commits.</p>}
        {shown.length > 0 && (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">When</th>
                  <th scope="col">Kind</th>
                  <th scope="col">Actor</th>
                  <th scope="col">Bundle</th>
                  <th scope="col">Path</th>
                  <th scope="col" className="num">Version</th>
                  <th scope="col" className="num">#</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((change) => (
                  <ChangeRow key={feedKey(change)} change={change} />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section className="logs-section" aria-labelledby="queries-title">
        <h2 id="queries-title">What was asked</h2>
        {admin ? (
          <>
            <p className="help">The query log’s one home — it left Search. «Run again» opens Search with the query run in the leg, and with the reranker, the row was logged with.</p>
            <QueryLog refresh={revision} />
          </>
        ) : (
          <p className="state">The query log is the whole installation&apos;s: a user is not answered it. What the agents changed is in the feed above.</p>
        )}
      </section>

      <section className="logs-section" aria-labelledby="audit-title">
        <h2 id="audit-title">Audit rows</h2>
        <p className="help">Every row of the installation with the detail the store wrote — identifiers, never a body. Read again when the feed sees a change.</p>
        {auditOff && <p className="state">The audit log is the whole installation&apos;s: this session may not read it. The feed above is what it may.</p>}
        {auditError && !auditOff && <Failure error={auditError} onRetry={() => readAudit(true)} />}
        {!auditRows && !auditError && !auditOff && <Reading what="the audit rows" />}
        {auditRows && auditRows.length === 0 && <p className="state">No row yet.</p>}
        {auditRows && auditRows.length > 0 && (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col" className="num">#</th>
                  <th scope="col">When</th>
                  <th scope="col">Actor</th>
                  <th scope="col">Action</th>
                  <th scope="col">Path</th>
                  <th scope="col">Detail</th>
                </tr>
              </thead>
              <tbody>
                {auditRows.map((row) => (
                  <AuditRow key={row.id} row={row} />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

    </View>
  )
}
