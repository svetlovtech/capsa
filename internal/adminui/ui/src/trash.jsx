// Trash (/trash, /trash/<slug>): what a base lost, and the way back. /trash is one row a base the session
// may read; /trash/<slug> is the base's trash as GET /api/admin/bundles/{slug}/trash answers it — the deleted
// documents, the newest deletion first, a page of a hundred and more by the cursor — each with the day of its
// deletion and its days left to the purge. «Restore» is one click and no confirmation: a restore loses
// nothing. It goes through the standing route, POST …/restore/{path}; the row leaves the list and a line
// says what came back, with a way to it, and takes the focus the button held. A document the restore would
// not take — a live concept stands on its path, or a task's live lease sits on it — is shown with its reason
// and no button. The purge is the worker's pass behind CAPSA_TRASH_DAYS: one line says what it will do, by
// the days the route answers, and nothing on the page purges. The reads are asked inspected while the
// switch is on, as every read of the console.
import { Fragment, useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { levelOn, mayUse, notGiven, refused } from './access.js'
import { icon } from './icons.jsx'
import { InspectSwitch, useInspect } from './inspect.jsx'
import { browseTo } from './reader.jsx'
import { Link, addressOf } from './router.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { Failure, Loading, View, When } from './ui.jsx'
import { basesOf, dayOf, leftWords, mergePage, nextOf, purgeLine, reasonWords, restoredWords, restoreOne, rowName, trashURL, withoutRow } from './trash-data.js'
import './trash.css'

// pathSegments draws a concept's path as its segments: each a box of its own (`.trash-seg`), so the path
// breaks after a slash alone and a segment wider than the row scrolls inside its box.
const pathSegments = (p) =>
  String(p || '')
    .split('/')
    .map((seg, i) => (
      <Fragment key={i}>
        {i > 0 && '/'}
        <span className="trash-seg">{seg}</span>
      </Fragment>
    ))

// Row is one deleted document: its name, its path, the day it was deleted on and how long ago, the version
// it was deleted at, and its days left to the purge. The button stands where the session may write and the
// route says the restore would take it; a row it would not take shows the reason alone. While the request is
// in flight the button is disabled — one click is one call — and a refusal is told in the row, which stays.
export function Row({ slug, row, may, onRestored }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const why = reasonWords(row.reason)

  async function restore() {
    if (busy) return
    setBusy(true)
    setError(null)
    try {
      onRestored(row, await restoreOne((method, url) => api.post(url), slug, addressOf(row.path)))
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <li className="trash-row">
      <div className="trash-row-main">
        <p className="trash-name">
          <strong>{rowName(row)}</strong>
          <span className="mono trash-path">{pathSegments(row.path)}</span>
        </p>
        <p className="trash-meta">
          <span className="chip">{row.type}</span>
          <span className="mono">v{row.version}</span>
          <span>
            Deleted <time dateTime={row.deleted_at}>{dayOf(row.deleted_at)}</time> (<When at={row.deleted_at} />)
          </span>
        </p>
        <p className="trash-left">{leftWords(row.days_left)}</p>
        {why && <p className="trash-why">{why}</p>}
        {error && (
          <p className="trash-error" role="alert">
            <strong>capsa answered {error.status || 'nothing'}.</strong> {error.detail}
          </p>
        )}
      </div>
      {may && row.restorable && (
        <div className="trash-act">
          <button type="button" className="btn btn-quiet" onClick={restore} disabled={busy}>
            {busy ? 'Restoring…' : 'Restore'}
          </button>
        </div>
      )}
    </li>
  )
}

// Base is /trash/<slug>: the base's trash, read once and paged on the page by the route's cursor. A restore
// takes its row out and says what came back — the focus was on a button that is gone, so the line takes it.
function Base({ slug, me }) {
  const inspect = useInspect()
  const [rows, setRows] = useState(null)
  const [days, setDays] = useState(undefined)
  const [next, setNext] = useState(null)
  const [error, setError] = useState(null)
  const [moreError, setMoreError] = useState(null)
  const [loading, setLoading] = useState(false)
  const [restored, setRestored] = useState(null)
  const [revision, setRevision] = useState(0)
  const status = useRef(null)
  const may = Boolean(mayUse(me, slug, 'write', 'memory'))
  const why = may ? null : refused(me, slug, 'write', 'memory', 'the restore', 'a writer’s')

  // A mount reads, and the switch of Inspect reads again as it moves: a read is a look while it is on.
  useEffect(() => {
    let live = true
    setRows(null)
    setError(null)
    setNext(null)
    setMoreError(null)
    api.get(trashURL(slug, { inspect })).then(
      (page) => {
        if (!live) return
        setRows(mergePage([], page))
        setDays(page?.days)
        setNext(nextOf(page))
      },
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [slug, inspect, revision])

  useEffect(() => {
    if (restored) status.current?.focus()
  }, [restored])

  async function more() {
    if (loading || !next) return
    setLoading(true)
    try {
      const page = await api.get(trashURL(slug, { cursor: next, inspect }))
      setRows((shown) => mergePage(shown, page))
      setNext(nextOf(page))
      setMoreError(null)
    } catch (err) {
      setMoreError(err)
    }
    setLoading(false)
  }

  const cameBack = (row, answer) => {
    setRows((shown) => withoutRow(shown, row.path))
    setRestored({ path: row.path, words: restoredWords(answer) })
  }

  return (
    <View title={`Trash · ${slug}`}>
      <p className="lede">What was deleted from {slug}, the newest deletion first. A restore loses nothing.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="trash-back">
        <Link to="/trash">All bases</Link>
      </p>
      <div className="trash-toolbar">
        <InspectSwitch />
      </div>
      {error && <Failure error={error} onRetry={() => setRevision(revision + 1)} />}
      {!error && !rows && <Loading what={`the trash of ${slug}`} />}
      {rows && (
        <section className="trash-section" aria-labelledby="trash-list-title">
          <h2 id="trash-list-title">Deleted documents</h2>
          <p className="help">{purgeLine(days)}</p>
          {restored && (
            <p className="trash-restored" role="status" tabIndex={-1} ref={status}>
              {icon('check')}Restored <Link to={browseTo(slug, restored.path)}>{restored.path}</Link> — {restored.words}
            </p>
          )}
          {why && rows.length > 0 && <p className="state">{why}</p>}
          {rows.length === 0 ? (
            <p className="state">The trash of {slug} is empty: nothing was deleted, or everything in it was restored or taken by the purge.</p>
          ) : (
            <ol className="trash-list">
              {rows.map((row) => (
                <Row key={row.path} slug={slug} row={row} may={may} onRestored={cameBack} />
              ))}
            </ol>
          )}
          {next && (
            <div className="state-actions">
              <button type="button" className="btn btn-quiet" onClick={more} disabled={loading}>
                {loading ? 'Loading…' : 'More'}
              </button>
            </div>
          )}
          {moreError && <Failure error={moreError} onRetry={more} />}
        </section>
      )}
    </View>
  )
}

// Bases is /trash: one row a base the session may read — its slug and its title — a way to its trash.
function Bases() {
  const [rows, setRows] = useState(null)
  const [error, setError] = useState(null)
  const [revision, setRevision] = useState(0)
  useEffect(() => {
    let live = true
    setRows(null)
    setError(null)
    api.get('/api/admin/bundles').then(
      (list) => live && setRows(basesOf(list)),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [revision])
  return (
    <View title="Trash">
      <p className="lede">What was deleted, base by base: bring a document back before the purge takes it.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      {error && <Failure error={error} onRetry={() => setRevision(revision + 1)} />}
      {!error && !rows && <Loading what="the bases" />}
      {rows && rows.length === 0 && <p className="state">No base to read yet. One is made behind a token that may — through memory_store, or the admin API&apos;s POST /bundles.</p>}
      {rows && rows.length > 0 && (
        <ul className="trash-bases">
          {rows.map((b) => (
            <li key={b.slug}>
              <Link to={`/trash/${encodeURIComponent(b.slug)}`}>{b.slug}</Link>
              {b.title ? ` — ${b.title}` : ''}
            </li>
          ))}
        </ul>
      )}
    </View>
  )
}

// Trash is the screen: the bases, then one base's. A base the session is not given is never asked: the
// line says so, with the way back (docs/roles.md).
export default function Trash({ route, me }) {
  const rest = route.slice('/trash'.length).replace(/^\//, '')
  const slug = rest ? rest.split('/')[0] : ''
  if (!slug) return <Bases />
  const name = decodeURIComponent(slug)
  if (levelOn(me, name) === null)
    return (
      <View title={`Trash · ${name}`}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          {notGiven(name)} <Link to="/trash">All bases</Link>.
        </p>
      </View>
    )
  return <Base key={slug} slug={name} me={me} />
}
