// Files (/files, /files/<slug>): the files of a base and the connections that follow a folder. An
// administrator's alone: every route the page asks is the admin API's, held to admin — a session that is
// not one is told so in one line and the page asks nothing. /files is one line a base; /files/<slug> is two
// panels. The files are as GET /api/admin/bundles/{slug}/assets answers them — the newest row first, a page
// of a hundred and more by the cursor, which stays in the page's memory; the filter is the address's — and
// a row is the row alone: never a byte of the file. The connections are as GET …/connections answers them,
// in one read, with the admin API's actions and no more: Sync now, Pause, Resume, Forget behind a destructive
// dialog, a new secret for a refused one, and the make. A secret is typed unseen, sent in a body and dropped
// with the answer — no state keeps it, no address carries it, no line says it. The reads are asked inspected
// while the switch is on, as every read of the console.
import { Fragment, useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { isAdmin, levelOn, notGiven } from './access.js'
import { icon } from './icons.jsx'
import { InspectSwitch, useInspect } from './inspect.jsx'
import { browseTo } from './reader.jsx'
import { Link } from './router.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { Dialog, Failure, Loading, View, When } from './ui.jsx'
import { withInspect } from './inspect.js'
import {
  ASSET_STATES,
  assetsURL,
  basesOf,
  connectionTitle,
  connectionURL,
  connectionsOf,
  connectionsURL,
  cursorWords,
  filterOf,
  filesTo,
  hasDocument,
  maxMBOf,
  mergePage,
  mimeTypesOf,
  newSecretBody,
  nextOf,
  pathSegments,
  providersOf,
  secretOf,
  sizeWords,
  syncURL,
  syncWords,
} from './files-data.js'
import './files.css'

// segments draws a file's path as its segments: each a box of its own (`.files-seg`), so the path breaks
// after a slash alone and a segment wider than the row scrolls inside its box.
const segments = (p) =>
  pathSegments(p).map((seg, i) => (
    <Fragment key={i}>
      {i > 0 && '/'}
      <span className="files-seg">{seg}</span>
    </Fragment>
  ))

// SecretField is the one field a secret is typed into: unseen, as the Users type a password, filled by no
// browser — the value lives in the dialog's state and is dropped with it.
function SecretField({ id, value, onChange }) {
  return (
    <div className="field">
      <label htmlFor={id}>Secret</label>
      <input id={id} type="password" autoComplete="new-password" spellCheck={false} className="mono" value={value} onChange={onChange} />
      <p className="help">The provider’s JSON, as its page gives it. It is shown nowhere, sent once and kept by no page.</p>
    </div>
  )
}

// Told is a refusal inside a dialog, or the page's own rule: the API's detail with its status, or the
// problem the form found before any request.
function Told({ problem, error }) {
  return (
    <>
      {problem && (
        <p className="state" role="alert">
          {problem}
        </p>
      )}
      {error && <Failure error={error} />}
    </>
  )
}

// FileRow is one file of the base: its path as its source knows it, the state as the store names it — a chip
// of no colour of good or bad, and a state the page does not know is drawn as it came — its size, its media
// type, the connection it came through and the ref, and the document it made, by the concept's path the
// listing carries — the concept's key, of which browseTo makes the address once: made twice, a key ending in
// `.md` reached another concept. A file the source lost has its concept in the trash: no way to it.
function FileRow({ slug, row, connections }) {
  return (
    <li className="files-row">
      <p className="files-path mono">{segments(row.path)}</p>
      <p className="files-meta">
        <span className="chip">{ASSET_STATES.includes(row.state) ? row.state : String(row.state || '—')}</span>
        <span>{row.media_type || '—'}</span>
        <span className="num files-size">{sizeWords(row.size)}</span>
      </p>
      <p className="files-meta">
        <span>{connectionTitle(row, connections)}</span>
        {row.external_id && <span className="mono">{row.external_id}</span>}
        <span>
          First seen <When at={row.created_at} />
        </span>
        <span>
          Changed <When at={row.updated_at} />
        </span>
      </p>
      {hasDocument(row) && (
        <p className="files-doc">
          <Link to={browseTo(slug, row.concept_path)}>{row.concept_path}</Link>
        </p>
      )}
    </li>
  )
}

// FilesPanel is the files of the base, read once and paged on the page by the route's cursor — the newest
// row first. The filter is the address's: the two controls write it as the Board's table does, and a change
// reads again from the first page. The panel fails alone: the connections' stands. A «More» asked of one
// list lands on that list alone: the read a change starts moves a counter, and an answer that comes back
// behind it is dropped.
function FilesPanel({ slug, filter, onFilter, connections, inspect }) {
  const [rows, setRows] = useState(null)
  const [next, setNext] = useState(null)
  const [error, setError] = useState(null)
  const [moreError, setMoreError] = useState(null)
  const [loading, setLoading] = useState(false)
  const [revision, setRevision] = useState(0)
  const flight = useRef(0)
  const { state, connection } = filter

  useEffect(() => {
    let live = true
    flight.current += 1
    setRows(null)
    setError(null)
    setNext(null)
    setMoreError(null)
    api.get(assetsURL(slug, { state, connection, inspect })).then(
      (page) => {
        if (!live) return
        setRows(mergePage([], page))
        setNext(nextOf(page))
      },
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [slug, state, connection, inspect, revision])

  async function more() {
    if (loading || !next) return
    const asked = flight.current
    setLoading(true)
    try {
      const page = await api.get(assetsURL(slug, { state, connection, cursor: next, inspect }))
      if (asked === flight.current) {
        setRows((shown) => mergePage(shown, page))
        setNext(nextOf(page))
        setMoreError(null)
      }
    } catch (err) {
      if (asked === flight.current) setMoreError(err)
    }
    setLoading(false)
  }

  const links = Array.isArray(connections) ? connections : []
  return (
    <section className="files-section" aria-labelledby="files-list-title">
      <h2 id="files-list-title">Files</h2>
      <p className="help">The newest first. A row is what the base keeps of a file: its bytes are never read here.</p>
      <div className="files-filter">
        <label htmlFor="files-state">
          State
          <select id="files-state" value={state} onChange={(e) => onFilter({ state: e.target.value, connection })}>
            <option value="">Every state</option>
            {ASSET_STATES.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </select>
        </label>
        <label htmlFor="files-connection">
          Connection
          <select id="files-connection" value={connection} onChange={(e) => onFilter({ state, connection: e.target.value })}>
            <option value="">Every connection</option>
            {links.map((c) => (
              <option key={c.id} value={String(c.id)}>
                {c.title || c.provider}
              </option>
            ))}
          </select>
        </label>
        {(state || connection) && (
          <button type="button" className="btn btn-quiet" onClick={() => onFilter({ state: '', connection: '' })}>
            Clear
          </button>
        )}
      </div>
      {state === 'gone' && (
        <p className="help files-gone-note">
          A file the source lost has its concept in the trash, and the listing stands on live concepts alone: a gone row is listed
          once its concept is restored.
        </p>
      )}
      {error && <Failure error={error} onRetry={() => setRevision(revision + 1)} />}
      {!error && !rows && <Loading what={`the files of ${slug}`} />}
      {rows && rows.length === 0 && (
        <p className="state">{`No file in this base yet. A file comes in through the HTTP API’s door of an upload, POST /api/v1/bundles/{slug}/files, or by a connection that follows a folder.`}</p>
      )}
      {rows && rows.length > 0 && (
        <ol className="files-list">
          {rows.map((row) => (
            <FileRow key={row.id} slug={slug} row={row} connections={connections} />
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
  )
}

// ForgetDialog asks before the one destructive call: the assets stay and lose their connection. Locked while
// the answer comes; a refusal is told inside, and the dialog stays.
function ForgetDialog({ row, onForget, onClose }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)

  async function confirm() {
    if (busy) return
    setBusy(true)
    setError(null)
    try {
      await onForget(row)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title="Forget this connection?"
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Keep it
          </button>
          <button type="button" className="btn btn-danger" onClick={confirm} disabled={busy}>
            {busy ? 'Forgetting…' : 'Forget'}
          </button>
        </>
      }
    >
      <p>
        <strong>{row.title}</strong> ({row.provider}) stops being followed. The files it brought stay, and lose their connection: no
        row names it any more.
      </p>
      <Told error={error} />
    </Dialog>
  )
}

// SecretDialog gives a refused connection its new secret: the one call is the change through the same PATCH
// the pause goes by, the body the secret and the state `active` — the row was refused, and the store makes it
// active only where the body says so: it is due for a pass now. What the body leaves out stays the
// connection's. The text is dropped with the answer, a refusal or the row; the dialog closes on the row and
// stays on a refusal.
function SecretDialog({ slug, row, onChanged, onClose }) {
  const [secret, setSecret] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState(null)
  const [error, setError] = useState(null)

  async function save() {
    if (busy) return
    const s = secretOf(secret)
    if (s.problem) {
      setProblem(s.problem)
      return
    }
    setBusy(true)
    setProblem(null)
    setError(null)
    setSecret('')
    try {
      onChanged(await api.patch(connectionURL(slug, row.id), newSecretBody(s.value)))
      onClose()
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title="A new secret"
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="button" className="btn" onClick={save} disabled={busy || secret === ''}>
            {busy ? 'Saving…' : 'Save'}
          </button>
        </>
      }
    >
      <p>
        <strong>{row.title}</strong> ({row.provider}) was refused: its token ran out or was taken. The secret replaces the one it keeps, and
        the connection is made active again — due for a pass now; the other settings stay.
      </p>
      <SecretField id="files-secret" value={secret} onChange={(e) => setSecret(e.target.value)} />
      <Told problem={problem} error={error} />
    </Dialog>
  )
}

// AddDialog makes a connection: the provider chosen from the list the server names, the settings as the door
// takes them, and the secret typed unseen. A refusal is told inside and the dialog stays; the secret is dropped
// with the answer.
function AddDialog({ slug, providers, onAdded, onClose }) {
  const [form, setForm] = useState({ provider: '', title: '', root: '', mimes: '', max: '' })
  const [secret, setSecret] = useState('')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState(null)
  const [error, setError] = useState(null)
  const set = (key) => (e) => setForm((old) => ({ ...old, [key]: e.target.value }))

  async function add() {
    if (busy) return
    const s = secretOf(secret)
    const max = maxMBOf(form.max)
    const missing = !form.provider
      ? 'The provider is due.'
      : !form.title.trim()
        ? 'The title is due.'
        : !form.root.trim()
          ? 'The root is due: the folder as the provider names it.'
          : max < 1
            ? 'The bound is due: a megabyte at least.'
            : s.problem
    if (missing) {
      setProblem(missing)
      return
    }
    setBusy(true)
    setProblem(null)
    setError(null)
    setSecret('')
    try {
      onAdded(
        await api.post(connectionsURL(slug), {
          provider: form.provider,
          title: form.title.trim(),
          root: form.root.trim(),
          mime_types: mimeTypesOf(form.mimes),
          max_mb: max,
          secret: s.value,
        }),
      )
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title="Add a connection"
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Cancel
          </button>
          <button type="button" className="btn" onClick={add} disabled={busy}>
            {busy ? 'Adding…' : 'Add'}
          </button>
        </>
      }
    >
      {providers.length === 0 && <p className="state">No source provider stands on this server: nothing can be followed yet.</p>}
      <div className="field">
        <label htmlFor="files-add-provider">Provider</label>
        <select id="files-add-provider" value={form.provider} onChange={set('provider')}>
          <option value="">Choose one</option>
          {providers.map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </select>
      </div>
      <div className="field">
        <label htmlFor="files-add-title">Title</label>
        <input id="files-add-title" value={form.title} onChange={set('title')} />
      </div>
      <div className="field">
        <label htmlFor="files-add-root">Root</label>
        <input id="files-add-root" className="mono" autoComplete="off" spellCheck={false} value={form.root} onChange={set('root')} />
        <p className="help">The folder as the provider names it — never a path of a machine.</p>
      </div>
      <div className="field">
        <label htmlFor="files-add-mimes">Mime types</label>
        <input id="files-add-mimes" className="mono" autoComplete="off" spellCheck={false} placeholder="application/pdf, text/markdown" value={form.mimes} onChange={set('mimes')} />
        <p className="help">By commas. Empty takes every type the provider keeps.</p>
      </div>
      <div className="field">
        <label htmlFor="files-add-max">Bound, MB</label>
        <input id="files-add-max" className="num" autoComplete="off" inputMode="numeric" value={form.max} onChange={set('max')} />
      </div>
      <SecretField id="files-add-secret" value={secret} onChange={(e) => setSecret(e.target.value)} />
      <Told problem={problem} error={error} />
    </Dialog>
  )
}

// ConnectionRow is one connection: the provider, the title, the root as the provider names it, the mime
// types and the bound, the state as the API names it, the backoff and the cursor's place — never its value.
// The actions are the admin API's: Sync now for an active row alone, Pause and Resume, Forget behind its
// dialog, and a new secret for a refused one. One click is one call; a refusal is told in the row, which
// stays, and the counts of a sync are said under it. The counts do not say where the pass left the row —
// refused when the provider turned its credential away — so the row is read again after a sync.
function ConnectionRow({ slug, row, onChanged, onRemoved, onSynced }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const [dialog, setDialog] = useState(null)
  const [synced, setSynced] = useState(null)

  async function run(call) {
    if (busy) return null
    setBusy(true)
    setError(null)
    let out = null
    try {
      out = await call()
    } catch (err) {
      setError(err)
    }
    setBusy(false)
    return out
  }

  async function sync() {
    const counts = await run(() => api.post(syncURL(slug, row.id)))
    if (counts) setSynced(syncWords(counts))
    onSynced(row.id)
  }

  async function toggle() {
    const answer = await run(() => api.patch(connectionURL(slug, row.id), { state: row.state === 'paused' ? 'active' : 'paused' }))
    if (answer) onChanged(answer)
  }

  async function forget() {
    await api.del(connectionURL(slug, row.id))
    onRemoved(row)
  }

  const mimes = Array.isArray(row.mime_types) ? row.mime_types.join(', ') : ''
  return (
    <li className="files-row files-conn">
      <div className="files-row-main">
        <p className="files-name">
          <strong>{row.title || row.provider}</strong>
          <span className="chip">{String(row.state || '—')}</span>
          <span className="mono">{row.provider}</span>
        </p>
        <p className="files-meta">
          <span className="mono">{row.root}</span>
          <span>{mimes || 'every type'}</span>
          <span className="num">{row.max_mb} MB</span>
          {row.backoff > 0 && <span className="num">backoff {row.backoff}</span>}
        </p>
        <p className="files-meta">
          <span>{cursorWords(row.cursor_at)}</span>
          <span>
            Next pass <When at={row.next_pass_at} />
          </span>
        </p>
        {error && (
          <p className="files-error" role="alert">
            <strong>capsa answered {error.status || 'nothing'}.</strong> {error.detail}
          </p>
        )}
        {synced && (
          <p className="files-synced" role="status">
            {icon('check')}
            {synced}
          </p>
        )}
      </div>
      <div className="files-act">
        {row.state === 'active' && (
          <>
            <button type="button" className="btn btn-quiet" onClick={sync} disabled={busy}>
              Sync now
            </button>
            <button type="button" className="btn btn-quiet" onClick={toggle} disabled={busy}>
              Pause
            </button>
          </>
        )}
        {row.state === 'paused' && (
          <button type="button" className="btn btn-quiet" onClick={toggle} disabled={busy}>
            Resume
          </button>
        )}
        {row.state === 'refused' && (
          <button type="button" className="btn btn-quiet" onClick={() => setDialog('secret')} disabled={busy}>
            New secret
          </button>
        )}
        <button type="button" className="btn btn-quiet" onClick={() => setDialog('forget')} disabled={busy}>
          Forget
        </button>
      </div>
      {dialog === 'forget' && <ForgetDialog row={row} onForget={forget} onClose={() => setDialog(null)} />}
      {dialog === 'secret' && <SecretDialog slug={slug} row={row} onChanged={onChanged} onClose={() => setDialog(null)} />}
    </li>
  )
}

// ConnectionsPanel is the base's connections, in one read and no cursor. A write's answer replaces its row;
// a forgotten one leaves the list, and after a sync its row is read again. A read that was in flight while
// a write landed answers a snapshot older than the list: it is dropped and the list is read again, never
// shown over the write. The panel fails alone: the files' stands.
function ConnectionsPanel({ slug, inspect, onConnections }) {
  const [answer, setAnswer] = useState(null)
  const [error, setError] = useState(null)
  const [revision, setRevision] = useState(0)
  const [adding, setAdding] = useState(false)
  const writes = useRef(0)

  useEffect(() => {
    let live = true
    const asked = writes.current
    setAnswer(null)
    setError(null)
    api.get(connectionsURL(slug, { inspect })).then(
      (a) => {
        if (!live) return
        if (writes.current !== asked) {
          setRevision((r) => r + 1)
          return
        }
        setAnswer(a)
      },
      (e) => {
        if (!live) return
        setError(e)
      },
    )
    return () => {
      live = false
    }
  }, [slug, inspect, revision])

  // The files' panel hears of the rows as they stand — a read's answer, a write's, or none where the read
  // failed — so a file names its connection by the title of its row.
  useEffect(() => {
    onConnections(answer ? connectionsOf(answer) : null)
  }, [answer, onConnections])

  // A write's answer replaces its row, a forgotten one leaves the list — each from the list as it stands at
  // that answer, so two writes within one latency do not undo each other in the view. Each moves the counter
  // the read compares its start with: an answer older than a write is not shown over it.
  const rows = connectionsOf(answer)
  const upsert = (row) => {
    writes.current += 1
    setAnswer((old) => ({ ...old, connections: [...connectionsOf(old).filter((c) => c.id !== row.id), row] }))
  }
  const remove = (row) => {
    writes.current += 1
    setAnswer((old) => ({ ...old, connections: connectionsOf(old).filter((c) => c.id !== row.id) }))
  }
  const added = (row) => {
    upsert(row)
    setAdding(false)
  }
  // A sync's row is read again and replaces its own where the list stands; a list being read again carries
  // it in its answer. A read that fails leaves the row as it stands.
  const reread = (id) =>
    api
      .get(connectionsURL(slug, { inspect }))
      .then((a) => {
        const fresh = connectionsOf(a).find((c) => c.id === id)
        if (!fresh) return
        writes.current += 1
        setAnswer((old) => (old ? { ...old, connections: connectionsOf(old).map((c) => (c.id === id ? fresh : c)) } : old))
      })
      .catch(() => {})

  return (
    <section className="files-section" aria-labelledby="files-conn-title">
      <h2 id="files-conn-title">Connections</h2>
      <p className="help">What is followed, folder by folder, and how the last pass left it. A secret is never shown here.</p>
      {error && <Failure error={error} onRetry={() => setRevision(revision + 1)} />}
      {!error && !answer && <Loading what={`the connections of ${slug}`} />}
      {answer && rows.length === 0 && (
        <p className="state">No connection: nothing is followed. One is made here, and its first pass runs at once.</p>
      )}
      {answer && rows.length > 0 && (
        <ol className="files-list">
          {rows.map((c) => (
            <ConnectionRow key={c.id} slug={slug} row={c} onChanged={upsert} onRemoved={remove} onSynced={reread} />
          ))}
        </ol>
      )}
      <div className="state-actions">
        <button type="button" className="btn" onClick={() => setAdding(true)} disabled={adding}>
          Add a connection
        </button>
      </div>
      {adding && <AddDialog slug={slug} providers={providersOf(answer)} onAdded={added} onClose={() => setAdding(false)} />}
    </section>
  )
}

// Base is /files/<slug>: the two panels under the one switch of Inspect — the files, then the connections. The connections' rows, once read,
// are handed to the files' panel — a file names its connection by the title of its row.
function Base({ slug }) {
  const inspect = useInspect()
  const [filter, setFilter] = useState(() => filterOf(window.location.search))
  const [connections, setConnections] = useState(null)

  // The filter is written to the address as the Board's table writes its query: the same page, another query.
  function onFilter(next) {
    setFilter(next)
    const q = new URLSearchParams()
    if (next.state) q.set('state', next.state)
    if (next.connection) q.set('connection', next.connection)
    const s = q.toString()
    window.history.replaceState(null, '', `${window.location.pathname}${s ? `?${s}` : ''}${window.location.hash}`)
  }

  return (
    <View title={`Files · ${slug}`}>
      <p className="lede">The files of {slug} and the connections that bring them.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="files-back">
        <Link to="/files">All bases</Link>
      </p>
      <div className="files-toolbar">
        <InspectSwitch />
      </div>
      <FilesPanel slug={slug} filter={filter} onFilter={onFilter} connections={connections} inspect={inspect} />
      <ConnectionsPanel slug={slug} inspect={inspect} onConnections={setConnections} />
    </View>
  )
}

// Bases is /files: one line a base the session is answered — a way to its files. The read is asked inspected
// while the switch is on, as every read of the console: the switch is one state for every page, and this
// page draws none of its own.
function Bases() {
  const [rows, setRows] = useState(null)
  const [error, setError] = useState(null)
  const [revision, setRevision] = useState(0)
  const inspect = useInspect()
  useEffect(() => {
    let live = true
    setRows(null)
    setError(null)
    api.get(withInspect('/api/admin/bundles', inspect)).then(
      (list) => live && setRows(basesOf(list)),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [revision, inspect])
  return (
    <View title="Files">
      <p className="lede">The files of each base and the connections that follow a folder for it.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      {error && <Failure error={error} onRetry={() => setRevision(revision + 1)} />}
      {!error && !rows && <Loading what="the bases" />}
      {rows && rows.length === 0 && <p className="state">No base to read yet. One is made behind a token that may — through memory_store, or the admin API&apos;s POST /bundles.</p>}
      {rows && rows.length > 0 && (
        <ul className="files-bases">
          {rows.map((b) => (
            <li key={b.slug}>
              <Link to={filesTo(b.slug)}>{b.slug}</Link>
              {b.title ? ` — ${b.title}` : ''}
            </li>
          ))}
        </ul>
      )}
    </View>
  )
}

// Files is the screen: the bases, then one base's. An administrator's alone. A base the session is not given
// is never asked: the line says so, with the way back (docs/roles.md).
export default function Files({ route, me }) {
  const rest = route.slice('/files'.length).replace(/^\//, '')
  const slug = rest ? rest.split('/')[0] : ''
  if (!isAdmin(me)) {
    return (
      <View title="Files">
        <p className="lede">The files of each base and the connections that follow a folder for it.</p>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          The files and the connections of a base are an administrator’s alone.
        </p>
      </View>
    )
  }
  if (!slug) return <Bases />
  const name = decodeURIComponent(slug)
  if (levelOn(me, name) === null)
    return (
      <View title={`Files · ${name}`}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          {notGiven(name)} <Link to="/files">All bases</Link>.
        </p>
      </View>
    )
  return <Base key={slug} slug={name} />
}
