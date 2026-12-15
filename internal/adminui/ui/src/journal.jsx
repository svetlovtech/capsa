// Activity, Journal (/journal): the calls of the tools and of the admin API,
// one row a call, identifiers alone. One request with one bound: the screen
// reads the baseline first (limit 1, no since — its next is the head) and
// then the window since the head minus 100 with the route's limit — at most
// the last 100 rows, shown newest first. A filter — the kind, a token's id,
// a bundle — goes to the route's own and reads again. «Live» polls the route
// from the head while the tab is shown; off, nothing is asked. The route
// stores no argument, no query's text and no body, and the screen asks for
// none: what a row holds is identifiers, and what the accounts changed is
// the feed's audit rows. The one concept a call read is a row's key
// (`target`, `slug/path`): its path is shown in the column of the call, a
// way to the concept — an identifier, never an argument.
import { Fragment, useCallback, useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { browseTo } from './reader.jsx'
import { Link } from './router.jsx'
import { Failure, Figure, Loading, View, When } from './ui.jsx'
import { ACTIVITY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { MAX_ROWS, figures, mergeFresh, nextCursor, outcomeOf, pageURL, targetOf, windowSince } from './journal-data.js'
import './journal.css'

const POLL_MS = 5000

const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')

// since is how long ago a moment was: the age of the list's last read.
function since(ms) {
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000))
  if (s < 45) return `${s} s ago`
  if (s < 3600) return `${Math.round(s / 60)} min ago`
  return `${Math.round(s / 3600)} h ago`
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

// LiveLine is the live line: the age of the last read, no pulsing dot. It
// re-renders alone; the failed line is the polite region, the normal one
// would be read aloud every second.
function LiveLine({ at, error, off, onRetry }) {
  const [, setTick] = useState(0)
  useEffect(() => {
    const timer = setInterval(() => setTick((n) => n + 1), 1000)
    return () => clearInterval(timer)
  }, [])
  if (off) return <p className="journal-live">Live is off: nothing is asked. Refresh reads the window again.</p>
  if (error)
    return (
      <p className="journal-live journal-live-failed" role="status">
        Not kept current since {since(at)}: capsa answered {error.status || 'nothing'}
        {error.detail ? ` — ${error.detail}` : ''}. <button type="button" className="btn btn-quiet btn-sm" onClick={onRetry}>Try again</button>
      </p>
    )
  return <p className="journal-live">Updated {since(at)} ago · checked every {POLL_MS / 1000} s while this tab is shown</p>
}

// OutcomeCell is one row's outcome: the word the row carries, or the three
// digits with their class in the title.
function OutcomeCell({ status }) {
  const kind = outcomeOf(status)
  return (
    <span className="mono" title={status === kind ? undefined : `${status} — ${kind}`}>
      {status}
    </span>
  )
}

// pathSegments draws a concept's path as its segments: each a box of its own (`.journal-seg`), so
// the path breaks after a slash alone and a segment wider than the cell scrolls inside its box.
const pathSegments = (p) =>
  String(p || '')
    .split('/')
    .map((seg, i) => (
      <Fragment key={i}>
        {i > 0 && '/'}
        <span className="journal-seg">{seg}</span>
      </Fragment>
    ))

// Row is one call. In the column of the call, under the tool's name or the
// route's pattern, the path of the concept the call read — where the row
// keeps one — is a link to the concept: the bundle and each segment of the
// path encoded on its own, each segment drawn a box, the path text nodes. A
// row that read none shows the name alone, and a key that is not one links
// nothing.
export function Row({ row }) {
  const read = targetOf(row.target)
  return (
    <tr>
      <td className="nowrap">
        <When at={row.at} />
      </td>
      <td>
        <span className="chip">{row.kind}</span>
      </td>
      <td className="mono journal-name">
        {row.name || '—'}
        {read && <Link className="journal-target" to={browseTo(read.slug, read.path)}>{pathSegments(read.path)}</Link>}
      </td>
      <td className="mono">{row.actor || '—'}</td>
      <td className="mono">
        {row.bundle ? <Link to={`/browse/${encodeURIComponent(row.bundle)}`}>{row.bundle}</Link> : '—'}
      </td>
      <td>
        <OutcomeCell status={row.status} />
      </td>
      <td className="num">{count(row.ms)}</td>
    </tr>
  )
}

export default function JournalScreen() {
  // The window: rows newest first; cursor is where a poll resumes (the head
  // of the journal as the last answer gave it).
  const [rows, setRows] = useState(null)
  const [error, setError] = useState(null)
  const [pollError, setPollError] = useState(null)
  const [pollOff, setPollOff] = useState(false)
  const [updatedAt, setUpdatedAt] = useState(null)
  const [revision, setRevision] = useState(0)
  const cursor = useRef(0)
  // generation names the read the answers belong to: a filter or a refresh
  // starts another, and an answer of the one before lands nowhere.
  const generation = useRef(0)
  // The filters, the route's own; the token options are what the rows read
  // have shown, named as the audit log names them, the bundle options the
  // bundles.
  const [kind, setKind] = useState('')
  const [token, setToken] = useState('')
  const [bundle, setBundle] = useState('')
  const [tokens, setTokens] = useState([])
  const [bundles, setBundles] = useState([])
  const [live, setLive] = useState(true)
  const visible = useVisible()

  // remember keeps the tokens the rows have shown as the filter's options:
  // the id is the option's value, the actor its name while one was read.
  const remember = useCallback((list) => {
    setTokens((old) => {
      const labels = new Map(old.map((t) => [t.id, t.label]))
      for (const r of list || []) {
        if (!r?.token_id) continue
        const named = labels.get(r.token_id)
        const actor = r.actor || r.token_id
        if (!named || named === r.token_id) labels.set(r.token_id, actor)
      }
      return [...labels.entries()]
        .map(([id, label]) => ({ id, label }))
        .sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
    })
  }, [])

  // read takes the baseline (limit 1, no since — its next is the head) and
  // then the window after the head minus 100: at most the last 100 rows,
  // shown newest first. The filters go on both requests.
  const read = useCallback(async () => {
    const mine = ++generation.current
    const filters = { kind, token, bundle }
    try {
      const base = await api.get(pageURL({ ...filters, limit: 1 }))
      if (mine !== generation.current) return
      const head = base?.next ?? 0
      const page = await api.get(pageURL({ ...filters, since: windowSince(head) }))
      if (mine !== generation.current) return
      cursor.current = nextCursor(page, head)
      setRows(mergeFresh([], page?.journal))
      setUpdatedAt(Date.now())
      setError(null)
      setPollError(null)
      setPollOff(false)
      remember(page?.journal || [])
    } catch (err) {
      if (mine !== generation.current) return
      setError(err)
    }
  }, [kind, token, bundle, remember])

  // A mount reads, a filter or a refresh reads again.
  useEffect(() => {
    setRows(null)
    setError(null)
    read()
  }, [read, revision])

  useEffect(() => {
    let alive = true
    api
      .get('/api/admin/bundles')
      .then((list) => alive && setBundles((Array.isArray(list) ? list : []).map((b) => b.slug).filter(Boolean).sort()))
      .catch(() => alive && setBundles([]))
    return () => {
      alive = false
    }
  }, [])

  // The poll: from the head while the tab is shown and Live is on. The
  // journal's own read writes no row, so a poll between calls finds an empty
  // page — and its next is the head, which the cursor takes.
  useEffect(() => {
    if (!live || !visible || pollOff || rows === null) return
    let alive = true
    let timer
    const tick = async () => {
      try {
        const page = await api.get(pageURL({ since: cursor.current, kind, token, bundle }))
        if (!alive) return
        setPollError(null)
        cursor.current = nextCursor(page, cursor.current)
        if (page?.journal?.length > 0) setRows((old) => mergeFresh(page.journal, old))
        setUpdatedAt(Date.now())
        remember(page?.journal || [])
      } catch (err) {
        if (!alive) return
        // A refusal ends the polling, and the line says what capsa answered
        // with a way forward — a failure to show, not Live being off.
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
  }, [live, visible, pollOff, rows === null, kind, token, bundle, remember])

  const sum = figures(rows || [])
  const shown = rows || []

  return (
    <View title="Journal">
      <p className="lede">Inspect calls by tool, route, token and response. Account changes appear in the <Link to="/logs">audit log</Link>.</p>
      <ScreenSwitch screens={ACTIVITY_SCREENS} />
      <div className="state-actions">
        <button type="button" className="btn btn-quiet" onClick={() => setRevision(revision + 1)}>
          {icon('refresh')}Refresh
        </button>
      </div>

      {rows && (
        <section className="journal-head" aria-labelledby="journal-figures-title">
          <h2 id="journal-figures-title">The window in figures</h2>
          <dl className="figures">
            <Figure term="Calls" value={count(sum.calls)} at={updatedAt} />
            <Figure term="Answered" value={count(sum.answered)} at={updatedAt} />
            <Figure term="Refused" value={count(sum.refused)} at={updatedAt} />
            <Figure term="Errors" value={count(sum.errors)} at={updatedAt} />
            <Figure term="Slowest" value={sum.slowestMs ? `${count(sum.slowestMs)} ms` : '—'} at={updatedAt} />
          </dl>
          <p className="help">The figures are of the rows shown — the screen reads a window of the journal, at most its last {MAX_ROWS} rows, never the whole of it.</p>
        </section>
      )}

      <section className="journal-section" aria-labelledby="journal-list-title">
        <h2 id="journal-list-title">Calls</h2>
        <div className="journal-toolbar">
          <label className="journal-switch">
            <input type="checkbox" role="switch" checked={live} onChange={(e) => setLive(e.target.checked)} />
            Live
          </label>
          {updatedAt !== null && <LiveLine at={updatedAt} error={pollError} off={live === false} onRetry={() => setRevision(revision + 1)} />}
        </div>
        <div className="filters">
          <label>
            Kind
            <select value={kind} onChange={(e) => setKind(e.target.value)}>
              <option value="">Every call</option>
              <option value="tool">Tools</option>
              <option value="api">Routes</option>
            </select>
          </label>
          <label>
            Token
            <select value={token} onChange={(e) => setToken(e.target.value)}>
              <option value="">Every token</option>
              {tokens.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.label}
                </option>
              ))}
            </select>
          </label>
          <label>
            Bundle
            <select value={bundle} onChange={(e) => setBundle(e.target.value)}>
              <option value="">Every bundle</option>
              {bundles.map((slug) => (
                <option key={slug} value={slug}>
                  {slug}
                </option>
              ))}
            </select>
          </label>
          <span className="help" role="status">
            The newest {count(shown.length)} calls{kind || token || bundle ? ' of this filter' : ''}. A row holds identifiers alone.
          </span>
        </div>

        {error && <Failure error={error} onRetry={() => setRevision(revision + 1)} />}
        {!rows && !error && <Loading what="the journal" />}
        {rows && shown.length === 0 && <p className="state">No call is recorded yet{kind || token || bundle ? ' in this filter' : ''}. The journal carries a call the moment its answer goes out.</p>}
        {shown.length > 0 && (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">When</th>
                  <th scope="col">Kind</th>
                  <th scope="col">Name</th>
                  <th scope="col">Actor</th>
                  <th scope="col">Base</th>
                  <th scope="col">Outcome</th>
                  <th scope="col" className="num">ms</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((row) => (
                  <Row key={row.seq} row={row} />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </View>
  )
}
