// Hygiene's page of duplicates (/hygiene/<slug>/duplicates): the pairs of near documents of a base, the heaviest
// first — a page of the screen, not a screen beside it: hygiene.jsx draws it where the rest names it. One read of
// the admin API (GET …/hygiene/duplicates) brings a page and its figures, a hundred by the cursor, which stays in
// the page's memory. Two actions, and no third: each path opens its document in Browse, and one document of a pair
// may be deprecated, superseded by the other, behind the console's confirm — the curator's one spelling of the
// deprecation, the standing DELETE route of a concept: never the trash, never a merge. The page computes nothing: no
// verdict, no threshold, no bulk. Identifiers and figures alone are on it; every string of the API is a text node.
import { useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { mayUse, refused } from './access.js'
import {
  CHANGED,
  HELP,
  MERGE,
  NO_EDGE,
  NO_IDENTITY,
  WRITER,
  WRITTEN,
  deprecateDialog,
  deprecateOf,
  documentsOf,
  duplicatesURL,
  figuresOf,
  lineOf,
  mayRetire,
  mergePage,
  nextOf,
  outcomeOf,
  readMore,
  rowsOf,
  weightOf,
} from './duplicates-data.js'
import { withInspect } from './inspect.js'
import { useInspect } from './inspect.jsx'
import { browseTo } from './reader.jsx'
import { Link } from './router.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { Dialog, Failure, Loading, View, When } from './ui.jsx'
import './duplicates.css'

const enc = encodeURIComponent
const count = (n) => n.toLocaleString('en-US')

// Document is one document of a pair: its path as the way into Browse, its version and status under it, and — to a
// session that may write, on one not already deprecated — the one button. A deprecated document stands as the
// other's replacement and wears none.
function Document({ slug, doc, mayWrite, onRetire }) {
  return (
    <span className="dup-doc">
      <Link to={browseTo(slug, doc.path)} className="mono dup-path">
        {doc.path}
      </Link>
      <span className="dup-sub">
        v{doc.version} · {doc.status}
      </span>
      {mayWrite && mayRetire(doc) && (
        <button type="button" className="btn btn-quiet dup-retire" onClick={() => onRetire(doc)}>
          Deprecate, superseded by the other
        </button>
      )}
    </span>
  )
}

// RetireDialog is the console's confirm of one deprecation: what it does and the two ways out, the safe one focused.
// A refusal that wrote nothing (403) and a failure stay in the dialog with the API's detail; a document changed since
// the page was read, or gone already (409, 404), closes the dialog and reads the page again — as a write does.
function RetireDialog({ slug, doc, onClose, onEnded }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const { title, body, confirm } = deprecateDialog(doc)
  const apply = async () => {
    setBusy(true)
    setError(null)
    try {
      const req = deprecateOf(slug, doc)
      // No version the page read: no request — the document is named as changed.
      if (!req) onEnded(lineOf(CHANGED, doc))
      else {
        await api.del(req.url)
        onEnded(lineOf(WRITTEN, doc))
      }
    } catch (err) {
      if (outcomeOf(err.status) === CHANGED) onEnded(lineOf(CHANGED, doc))
      else setError(err)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      title={title}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus disabled={busy}>
            Not now
          </button>
          <button type="button" className="btn btn-primary" onClick={apply} disabled={busy}>
            {busy ? 'Deprecating…' : confirm}
          </button>
        </>
      }
    >
      {body.map((line, i) => (
        <p key={i}>{line}</p>
      ))}
      {error && (
        <Failure error={error} onRetry={apply}>
          {error.status === 403 && <p>This sign-in may not write that bundle. Nothing changed.</p>}
        </Failure>
      )}
    </Dialog>
  )
}

// Pairs is the page of one base: the line of what a pair is, the figures, the rows — a page of a hundred, «More» by
// the cursor — and the confirm of one deprecation. A read is inspected while the switch is on; a write never is: it
// is a row of the journal and of the audit log, as every deprecation is.
function Pairs({ slug, me }) {
  const inspect = useInspect()
  const url = duplicatesURL(slug, { inspect })
  const mayWrite = mayUse(me, slug, 'write', 'memory')
  const [st, setSt] = useState({ url: '', data: null, error: null, tick: 0 })
  const [rows, setRows] = useState([])
  const [next, setNext] = useState(null)
  const [more, setMore] = useState({ loading: false, error: null })
  // The document whose deprecation is asked; the line the last one left.
  const [asking, setAsking] = useState(null)
  const [notice, setNotice] = useState(null)
  // The generation of the page's read: every read of the first page — a mount, the switch of Inspect, a write that
  // ended the dialog — is another. A page asked for under the one before is taken by nobody (readMore): its pairs
  // would come back over the page the write reloaded.
  const read = useRef(0)
  useEffect(() => {
    read.current += 1
    let live = true
    setRows([])
    setNext(null)
    setMore({ loading: false, error: null })
    api.get(url).then(
      (d) => {
        if (!live) return
        setRows(rowsOf(d))
        setNext(nextOf(d))
        setSt((s) => ({ ...s, url, data: d, error: null, at: Date.now() }))
      },
      (e) => live && setSt((s) => ({ ...s, url, data: null, error: e })),
    )
    return () => {
      live = false
    }
  }, [url, st.tick])
  const reload = () => setSt((s) => ({ ...s, tick: s.tick + 1 }))
  const loadMore = async () => {
    const mine = read.current
    setMore({ loading: true, error: null })
    await readMore(api.get, duplicatesURL(slug, { cursor: next, inspect }), {
      shown: rows,
      current: () => read.current === mine,
      take: (taken) => {
        if (taken.error) {
          setMore({ loading: false, error: taken.error })
          return
        }
        setRows(taken.rows)
        setNext(taken.next)
        setMore({ loading: false, error: null })
      },
    })
  }
  // A write that ended the dialog leaves its line and reads the page again.
  const ended = (line) => {
    setAsking(null)
    setNotice(line)
    reload()
  }

  const title = `Hygiene · ${slug}`
  const head = (
    <>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="dup-back">
        <Link to={`/hygiene/${enc(slug)}`}>The counts of {slug}</Link>
      </p>
    </>
  )
  const loaded = st.url === url ? st : { data: null, error: null }
  if (!loaded.data && !loaded.error)
    return (
      <View title={title}>
        {head}
        <Loading what="the duplicates of the base" />
      </View>
    )
  if (loaded.error)
    return (
      <View title={title}>
        {head}
        {loaded.error.status === 404 ? (
          <p className="state" role="status">
            {loaded.error.detail} <Link to="/hygiene">All bundles</Link>.
          </p>
        ) : (
          <Failure error={loaded.error} onRetry={reload} />
        )}
      </View>
    )

  const figures = figuresOf(loaded.data)
  return (
    <View title={title}>
      {head}
      <p className="lede">{HELP}</p>
      {notice && (
        <p className="state" role="status">
          {notice}
        </p>
      )}
      <p className="state">
        {count(figures.total)} {figures.total === 1 ? 'pair' : 'pairs'} · {count(figures.mutual)} both ways · read <When at={loaded.data && st.at} />
      </p>
      <p className="help">{MERGE}</p>
      {!mayWrite && rows.length > 0 && <p className="state">{WRITER}</p>}
      {rows.length === 0 ? (
        <p className="state" role="status">
          {figures.identity ? NO_EDGE : NO_IDENTITY}
        </p>
      ) : (
        <div className="table-wrap">
          <table className="table dup-table">
            <thead>
              <tr>
                <th className="num">Weight</th>
                <th>Documents</th>
                <th>Edge</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.key} className="dup-row">
                  <td className="num" data-label="Weight">
                    <span className="dup-weight">{weightOf(row.score)}</span>
                  </td>
                  <td data-label="Documents">
                    <span className="dup-docs">
                      {documentsOf(row).map((doc) => (
                        <Document key={doc.path} slug={slug} doc={doc} mayWrite={mayWrite} onRetire={setAsking} />
                      ))}
                    </span>
                  </td>
                  <td data-label="Edge">{row.both ? 'both ways' : 'one way'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {next && (
        <div className="state-actions">
          <button type="button" className="btn btn-quiet" onClick={loadMore} disabled={more.loading}>
            {more.loading ? 'Loading…' : 'More'}
          </button>
        </div>
      )}
      {more.error && <Failure error={more.error} onRetry={loadMore} />}
      {asking && <RetireDialog slug={slug} doc={asking} onClose={() => setAsking(null)} onEnded={ended} />}
    </View>
  )
}

// HygieneDuplicates is the page as Hygiene draws it where the rest names it: the class «A base, at read», of the
// `lint` group — read where the session may use the group on the base at read, and another is told so in one line,
// as the Review is (docs/roles.md).
export default function HygieneDuplicates({ slug, me }) {
  const why = refused(me, slug, 'read', 'lint', 'the page of duplicates')
  if (why)
    return (
      <View title={`Hygiene · ${slug}`}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          {why} <Link to="/hygiene">All bundles</Link>.
        </p>
      </View>
    )
  return <Pairs key={slug} slug={slug} me={me} />
}
