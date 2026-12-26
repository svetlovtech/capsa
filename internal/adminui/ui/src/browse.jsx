// The content browser: a bundle's catalogue on the left, a concept on the
// right — read, its chunks and versions under the facts, and the editor.
// Routes: /browse (the bundles), /browse/<slug> (the catalogue), and
// /browse/<slug>/<path…> (one concept open; #chunk-<ord> names a chunk).
// The catalogue's prefix and type are a query on its route (?prefix=<folder>/,
// ?type=<type>): the URL is the filter (Catalogue).
// Every string of the API is a text node; nothing here reaches for an HTML
// sink. A write goes through the editor's path alone: the content with the
// version the screen opened, a 409 answered with its two ways out.
// The curator's mode (?curator=1, an administrator's alone) is the checklist
// over the catalogue: the open document's bar of three verdicts and the rows'
// checkboxes (CuratorBar, MassBar; curator-data.js holds the texts and the
// fold). The mode writes one document one request; the editor's paths stand.
import { Fragment, useContext, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { icon } from './icons.jsx'
import { api, ApiError } from './api.js'
import { isAdmin, levelOn, mayUse, NO_BASE, notGiven, refused } from './access.js'
import { Link, NavContext, addressOf, setLeaveGuard } from './router.jsx'
import { byStatus, byType, foldersOf } from './glance-data.js'
import {
  ALREADY, barWords, checkedIn, clean, dialogOf, DUPLICATE, firstFailure, lineOf, MASS, massDialog, mayCheck,
  massItems, massOf, nextOf, outcomeOf, putMass, reasonOf, requestOf, restItems, restOf, runMass, skipped, snapshotted, standing, stateWords,
  STALE, tally, toggleChecked, twinsOf, CURRENT, VERDICTS, watchMass, WRITTEN,
} from './curator-data.js'
import { asksSuccession, chainLine, stopLine, successionURL } from './succession-data.js'
import { targetOf } from './logs.jsx'
import { Frontmatter, Reader, browseTo, isCurrent, splitFile, statusKind, statusWord } from './reader.jsx'
import { Alert, Dialog, Failure, Loading, Panes, View, When } from './ui.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import { CONTEXT, diffLines, rowsOf } from './diff.js'
import { followScroll, highlightNodes, tokenClass } from './markdown-tokens.js'
import * as walker from './walker.js'
import { InspectSwitch, useInspect } from './inspect.jsx'
import { withInspect } from './inspect.js'
import './browse.css'
import './walker.css'
import './curator.css'

const enc = (s) => encodeURIComponent(s)
const encPath = (p) => String(p || '').split('/').map(enc).join('/')
// The reads of the concept at a route name its key as it reads back as that
// key (addressOf): one ending in `.md` is asked for by its file's address.
const encKey = (p) => encPath(addressOf(String(p || '')))
const apiBase = (slug) => `/api/admin/bundles/${enc(slug)}`
const NEW_CONCEPT = '---\ntype: How-to\ntitle: \ndescription: \ntags: []\nstatus: draft\n---\n\n# Title\n\nBody.\n'
// A filter that lives in the address, as Pulse's ?day= does: read from the
// URL, written into it in place (an empty value is the plain route).
const queryParam = (name) => new URLSearchParams(window.location.search).get(name) ?? ''
function setQueryParam(name, value) {
  const url = new URL(window.location.href)
  if (value) url.searchParams.set(name, value)
  else url.searchParams.delete(name)
  window.history.replaceState(null, '', url)
}
// The columns in their order: the chip follows the title, so it is never the
// column a narrow pane hides (browse.css).
const SORTS = [
  ['path', 'Path'],
  ['status', 'Status'],
  ['type', 'Type'],
  ['version', 'Version'],
]

const bytes = (n) => (typeof n === 'number' ? `${n.toLocaleString('en-US')} B` : '—')

// fetchOne reads one route into state: data, error, and a reload. key is
// what makes the same route read again (a write the screen made).
function useFetch(url, key) {
  const [data, setData] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    setData(null)
    setError(null)
    api.get(url).then(
      (d) => live && setData(d),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [url, key, tick])
  return { data, error, reload: () => setTick((n) => n + 1) }
}

function Chip({ status, type }) {
  const kind = statusKind(status, type)
  return <span className={`chip${kind ? ` chip-${kind}` : ''}`}>{statusWord(status, type)}</span>
}

// useSave is the one way out of a write: the content with the version the
// screen opened. A 409 is kept as the conflict with its two ways out, each
// asking once (ask: 'reload' | 'overwrite').
function useSave(onSaved, onDiscard) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const [conflict, setConflict] = useState(null)
  const [ask, setAsk] = useState(null)
  async function put(slug, path, body, label) {
    setBusy(true)
    setError(null)
    setConflict(null)
    try {
      const res = await api.put(`${apiBase(slug)}/concepts/${encPath(path)}`, body)
      await onSaved(res.path || path, `${label} ${res.path || path} as version ${res.version}.`)
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) setConflict(err)
      else setError(err)
    } finally {
      setBusy(false)
    }
  }
  return {
    busy,
    error,
    conflict,
    ask,
    setAsk,
    save: (slug, path, content, version, label) => put(slug, path, { content, expected_version: version }, label),
    overwrite: (slug, path, content) => put(slug, path, { content }, 'Overwrote'),
    discard: onDiscard,
  }
}

// SaveProblem is a refused write: the API's detail, or a 409 with the two
// ways out. Each asks once, here; the editor's guard does not ask again. The
// two dialogs stand on ask alone, outside the conflict's branch: the overwrite
// clears the conflict as it starts, and its dialog stays, locked, until the
// write is answered.
function SaveProblem({ st }) {
  return (
    <>
      {st.conflict && (
        <Alert tone="warn">
          <p>
            <strong>The concept changed while you edited it.</strong> {st.conflict.detail}
          </p>
          <div className="btn-row">
            <button type="button" className="btn btn-quiet" onClick={() => st.setAsk('reload')}>
              Load the stored version
            </button>
            <button type="button" className="btn btn-quiet" onClick={() => st.setAsk('overwrite')}>
              Overwrite anyway
            </button>
          </div>
        </Alert>
      )}
      {st.ask === 'reload' && (
        <Dialog
          title="Load the stored version?"
          onClose={() => st.setAsk(null)}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={() => st.setAsk(null)} autoFocus>
                Keep editing
              </button>
              <button type="button" className="btn btn-danger" onClick={st.discard}>
                Discard my edits
              </button>
            </>
          }
        >
          <p>Your text in the editor is replaced by what is stored now. Copy anything you want to keep first.</p>
        </Dialog>
      )}
      {st.ask === 'overwrite' && (
        <Dialog
          title="Overwrite anyway?"
          onClose={() => st.setAsk(null)}
          locked={st.busy}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={() => st.setAsk(null)} autoFocus disabled={st.busy}>
                Keep editing
              </button>
              <OverwriteButton st={st} />
            </>
          }
        >
          <p>Your text replaces the stored version as a new version. The version that changed meanwhile stays in the history.</p>
        </Dialog>
      )}
      {st.error ? <Failure error={st.error}>{
        // The way forward is the same Save, once the cause is seen to.
        null
      }</Failure> : null}
    </>
  )
}

// OverwriteButton runs the overwrite st names; it lives in its own node so
// the dialog's other button keeps the focus it was given.
function OverwriteButton({ st }) {
  return (
    <button type="button" className="btn btn-danger" disabled={st.busy} onClick={() => st.runOverwrite()}>
      Overwrite
    </button>
  )
}

// useGuard asks before an edited concept is left: a link in the console
// (router.jsx asks), and the tab (the browser's own).
function useGuard(dirty, what) {
  useEffect(() => {
    setLeaveGuard(dirty ? () => window.confirm(`Discard your unsaved changes to ${what}?`) : null)
    return () => setLeaveGuard(null)
  }, [dirty, what])
  useEffect(() => {
    if (!dirty) return
    const ask = (event) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', ask)
    return () => window.removeEventListener('beforeunload', ask)
  }, [dirty])
}

// Editor is the whole file in a monospace textarea over the highlight of its
// Markdown (markdown-tokens.js): the overlay draws the tokens, the textarea
// alone holds the text. Save and Ctrl+S send the content with
// expected_version, the version the editor opened.
function Highlight({ nodes }) {
  return nodes.map((node, i) =>
    node.type ? (
      <span key={i} className={tokenClass(node.type)}>
        <Highlight nodes={node.nodes} />
      </span>
    ) : (
      node.text
    ),
  )
}

function Editor({ slug, initial, onSaved, onClosed }) {
  const isNew = !initial
  const original = initial ? initial.content : NEW_CONCEPT
  const path = initial ? initial.path : ''
  const version = initial ? initial.version : 0
  const [content, setContent] = useState(original)
  const [typed, setTyped] = useState('')
  const [invalid, setInvalid] = useState(false)
  const st = useSave(onSaved, () => onClosed(path, true))
  const dirty = content !== original || (isNew && typed.trim() !== '')
  useGuard(dirty, path || 'the new concept')
  // The overlay follows the textarea's scroll: it has none of its own.
  const layer = useRef(null)
  // The overwrite needs the editor's text at the moment of the answer. The
  // dialog stays, locked, while the write is in flight: its answer closes it
  // — a saved concept closes the editor with it, a refusal is the editor's
  // to tell, where the conflict stood.
  const target = () => typed.trim().replace(/\\/g, '/').replace(/\.md$/i, '').replace(/^\/+|\/+$/g, '')
  const to = isNew ? target() : path
  st.runOverwrite = async () => {
    await st.overwrite(slug, to, content)
    st.setAsk(null)
  }

  function submit(event) {
    event.preventDefault()
    if (st.busy) return
    // A path with a reserved or an escaping segment is refused by the API;
    // the editor says so before the request.
    if (isNew && (!to || to.split('/').some((s) => !s || s === '.' || s === '..'))) {
      setInvalid(true)
      return
    }
    setInvalid(false)
    st.save(slug, to, content, version, isNew ? 'Created' : 'Saved')
  }

  return (
    <form
      className="editor"
      noValidate
      onSubmit={submit}
      onKeyDown={(event) => {
        if ((event.ctrlKey || event.metaKey) && event.key === 's') {
          event.preventDefault()
          event.currentTarget.requestSubmit()
        }
      }}
    >
      <p className="doc-path mono">{isNew ? `in ${slug}` : path}</p>
      <h2 className="doc-title" tabIndex={-1}>
        {isNew ? 'New concept' : 'Edit'}
      </h2>
      {isNew && (
        <div className="field">
          <label htmlFor="edit-path">Concept path</label>
          <input
            id="edit-path"
            className="mono"
            type="text"
            maxLength={500}
            value={typed}
            autoComplete="off"
            spellCheck={false}
            placeholder="howto/deploy"
            aria-describedby="edit-path-help"
            onChange={(e) => setTyped(e.target.value)}
          />
          <p className="help" id="edit-path-help">
            Bundle-relative, without .md{invalid && '; a segment may not be empty, "." or ".."'}.
          </p>
        </div>
      )}
      <div className="field">
        <label htmlFor="edit-content">The whole file</label>
        <div className="editor-stack">
          <textarea
            id="edit-content"
            className="editor-area mono"
            rows={24}
            spellCheck={false}
            autoComplete="off"
            required
            value={content}
            aria-describedby="edit-help"
            onChange={(e) => setContent(e.target.value)}
            onScroll={(e) => followScroll(e.currentTarget, layer.current)}
          />
          {/* The overlay is drawn over the textarea, whose text is transparent: no control, no selection, nothing for a screen reader. */}
          <pre className="editor-highlight mono" aria-hidden="true" ref={layer}>
            <Highlight nodes={highlightNodes(content)} />
            {'\n'}
          </pre>
        </div>
        <p className="help" id="edit-help">
          YAML frontmatter with a non-empty type, then markdown. Ctrl+S saves.{' '}
          {isNew ? 'Creates the concept at the path you give.' : `Saving stores version ${version + 1}; version ${version} stays in the history.`}
        </p>
      </div>
      <SaveProblem st={st} />
      <div className="form-actions">
        <button type="submit" className="btn btn-primary" disabled={st.busy}>
          {st.busy ? 'Saving' : isNew ? 'Create concept' : 'Save'}
        </button>
        <button type="button" className="btn btn-quiet" onClick={() => onClosed(path, false)}>
          Cancel
        </button>
      </div>
    </form>
  )
}

// Chunks are a concept's chunks under its facts: the ordinal, the heading,
// the size of the text and the model that made its vector — never the text,
// never the vector. #chunk-<ord> names one: a link that carries it scrolls
// there and moves the focus.
function Chunks({ slug, path }) {
  // Inspect: the facts are asked with `inspect=true` while the switch is on — no row in the journal —
  // and the first page is asked again when the switch moves, as the concept's GET is: the address
  // changes with it. A next page is asked as the switch stands when it is asked for.
  const inspect = useInspect()
  const first = useFetch(withInspect(`${apiBase(slug)}/chunks/${encKey(path)}`, inspect))
  // The pages after the first, in the order they came.
  const [pages, setPages] = useState([])
  const tail = pages.length ? pages[pages.length - 1].next_after : first.data?.next_after
  useEffect(() => {
    if (!first.data || !window.location.hash.startsWith('#chunk-')) return
    const el = document.getElementById(window.location.hash.slice(1))
    if (el) {
      el.scrollIntoView({ block: 'center' })
      el.focus()
    }
  }, [first.data])
  if (first.error) return <Failure error={first.error} onRetry={first.reload} />
  if (!first.data) return <Loading what="the chunks" />
  const rows = [ ...(first.data.chunks || []), ...pages.flatMap((p) => p.chunks || []) ]
  return (
    <section className="parts" aria-labelledby="chunks-title">
      <h2 id="chunks-title">Chunks</h2>
      {rows.length === 0 ? (
        <p className="state">No chunk yet — a concept is chunked when it is stored; run capsa lint, then save the file again.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col" className="num">
                  #
                </th>
                <th scope="col">Heading</th>
                <th scope="col" className="num">
                  Text
                </th>
                <th scope="col">Vector</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((c) => (
                <tr id={`chunk-${c.ord}`} key={c.ord} tabIndex={-1}>
                  <td className="num">{c.ord}</td>
                  <td>{c.heading || <span className="muted">— before the first heading</span>}</td>
                  <td className="num">{bytes(c.size)}</td>
                  <td>{c.pending ? 'pending' : c.embedding_model || <span className="muted">none recorded</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {tail && (
        <button
          type="button"
          className="btn btn-quiet btn-sm"
          onClick={async () => {
            const page = await api.get(withInspect(`${apiBase(slug)}/chunks/${encKey(path)}?after=${enc(tail)}`, inspect))
            setPages((all) => [...all, page])
          }}
        >
          More chunks
        </button>
      )}
    </section>
  )
}

// Versions lists a concept's versions, newest first, without their content.
// A version chosen in the list is «from» and the current is «to» — the first
// choice — and two selects choose both again. The two are compared in one of
// two ways: side by side, two whole texts; or as a diff, every line added and
// every line removed (Changes). «Restore» asks once and writes «from» as a new
// version through the editor's path.
// may is whether the session stores in the bundle: a reader lists and compares
// the versions and is not offered the restore.
const SIDE = 'side'
const CHANGES = 'changes'

// Column is one version as the comparison shows it whole.
function Column({ title, note, content }) {
  return (
    <div className="compare-col">
      <h3>{title}</h3>
      <p className="help">{note}</p>
      <pre className="raw mono">{content}</pre>
    </div>
  )
}

// Changes is the diff of two versions — the frontmatter and the body apart,
// the frontmatter's first (splitFile, as the reader splits a file). The facts
// stand above: the two versions, the lines added and removed, and which is
// the newer. A line added or removed carries its sign in the margin and is
// named to a screen reader by the same word: the wash alone says nothing. The
// lines that stand in both are kept three at each end of a run, and the rest
// is folded behind a button that opens and closes it.
function Changes({ fromVersion, toVersion, fromText, toText }) {
  const [open, setOpen] = useState(() => new Set())
  const a = splitFile(fromText)
  const b = splitFile(toText)
  const parts = [
    ['Frontmatter', a.frontmatter, b.frontmatter],
    ['Body', a.body, b.body],
  ]
    .map(([name, from, to]) => ({ name, ...diffLines(from, to) }))
    .filter((part) => part.same + part.added + part.removed > 0)
  const added = parts.reduce((n, part) => n + part.added, 0)
  const removed = parts.reduce((n, part) => n + part.removed, 0)
  const newer = fromVersion < toVersion ? toVersion : fromVersion
  const toggle = (key) =>
    setOpen((was) => {
      const next = new Set(was)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  return (
    <div className="diff">
      <p className="diff-facts num">
        v{fromVersion} → v{toVersion} · +{added} −{removed}
      </p>
      <p className="help">v{newer} is the newer version.</p>
      {added + removed === 0 ? (
        <p className="state">
          No line changed between v{fromVersion} and v{toVersion}.
        </p>
      ) : (
        parts.map((part) => <DiffPart key={part.name} part={part} open={open} onToggle={toggle} />)
      )}
    </div>
  )
}

// DiffPart is one part of the diff — its lines, or the line that says none
// changed in it. A fold is named by the part and its number in it.
function DiffPart({ part, open, onToggle }) {
  const key = (fold) => `${part.name}/${fold}`
  const rows = rowsOf(part.hunks, (fold) => open.has(key(fold)), CONTEXT)
  return (
    <section className="diff-part" aria-label={part.name}>
      <h3>
        {part.name}
        <span className="num">
          {' '}
          +{part.added} −{part.removed}
        </span>
      </h3>
      {part.added + part.removed === 0 ? (
        <p className="state">No line changed in the {part.name.toLowerCase()}.</p>
      ) : (
        <ol className="diff-lines" role="list" aria-label={`${part.name}, line by line`}>
          {/* A fold is keyed by its number: opened, it keeps its node, and the
              focus a keyboard left on it. */}
          {rows.map((row, i) =>
            row.kind === 'fold' ? (
              <li key={`f${row.fold}`} className="diff-fold">
                <button
                  type="button"
                  className="diff-toggle"
                  aria-expanded={open.has(key(row.fold))}
                  onClick={() => onToggle(key(row.fold))}
                >
                  … {row.count} {row.count === 1 ? 'line' : 'lines'} the same …
                </button>
              </li>
            ) : row.kind === 'pair' ? (
              [
                <DiffLine key={`pd${i}`} kind="del" line={row.del} paired />,
                <DiffLine key={`pa${i}`} kind="add" line={row.add} paired />,
              ]
            ) : (
              <DiffLine key={`${row.kind}${row.line.n}`} kind={row.kind} line={row.line} />
            ),
          )}
        </ol>
      )}
    </section>
  )
}

// DiffLine is one line of a diff: its number in its version, its sign — the
// sign is drawn, and the word is the line's name to a screen reader — and its
// text as it stands, its spaces kept. paired: one of a line changed, drawn
// beside the other where the width allows.
function DiffLine({ kind, line, paired }) {
  const word = kind === 'add' ? 'Added' : kind === 'del' ? 'Removed' : null
  return (
    <li
      className={`diff-line diff-${kind}${paired ? ` is-pair-${kind}` : ''}`}
      {...(word ? { 'aria-label': `${word} line ${line.n}: ${line.text}` } : {})}
    >
      <span className="diff-num num" aria-hidden="true">
        {line.n}
      </span>
      <span className="diff-sign" aria-hidden="true">
        {word ? (kind === 'add' ? '+' : '−') : ''}
      </span>
      <span className="diff-text">{line.text}</span>
    </li>
  )
}

function Versions({ slug, view, onSaved, may }) {
  // Inspect, as in Chunks: the list and the two versions of the compare are asked inspected while the
  // switch is on, and the list again when it moves.
  const inspect = useInspect()
  const list = useFetch(withInspect(`${apiBase(slug)}/versions/${encKey(view.path)}`, inspect))
  // picked is «from»; other is «to» — null, the current version.
  const [picked, setPicked] = useState(null)
  const [other, setOther] = useState(null)
  const [way, setWay] = useState(SIDE)
  const one = useFetch(picked ? withInspect(`${apiBase(slug)}/version/${picked}/${encPath(view.path)}`, inspect) : null)
  const two = useFetch(other ? withInspect(`${apiBase(slug)}/version/${other}/${encPath(view.path)}`, inspect) : null)
  const [confirming, setConfirming] = useState(null)
  const st = useSave(onSaved, (path) => setPicked(null))
  // The restore's dialog stays, locked, while the write is in flight: its
  // answer closes it — the versions are read again — and a refusal is told
  // under them.
  st.runOverwrite = async () => {
    await st.overwrite(slug, view.path, one.data.content)
    st.setAsk(null)
  }
  if (list.error) return <Failure error={list.error} onRetry={list.reload} />
  if (!list.data) return <Loading what="the versions" />
  const rows = list.data.versions || []
  const only = rows.length === 1
  const to = other ?? view.version
  // The text of «to»: the current's is in view, another version's is read.
  const toText = other === null ? view.content : two.data?.content
  const written = (n) => rows.find((v) => v.version === n)
  const note = (n, data) => (
    <>
      {data.actor || '—'} · <When at={data.created_at} /> · {bytes(written(n)?.size)}
    </>
  )
  const pick = (who) => (
    <select
      id={`ver-${who}`}
      value={who === 'from' ? picked : to}
      onChange={(e) =>
        who === 'from' ? setPicked(Number(e.target.value)) : setOther(e.target.value === String(view.version) ? null : Number(e.target.value))
      }
    >
      {rows.map((v) => (
        <option key={v.version} value={v.version}>
          v{v.version}
          {v.version === view.version ? ' · current' : ''}
        </option>
      ))}
    </select>
  )
  return (
    <section className="parts" aria-labelledby="versions-title">
      {/* The line of a concept with one version stands in the heading, in the
          body's size: with the compare closed the reader's boxes are as they
          were. */}
      {only ? (
        <h2 id="versions-title" className="parts-title" title={`v${rows[0].version} is the only version: nothing to compare.`}>
          Versions
          <span className="parts-note">
            {' '}
            v{rows[0].version} is the only version: nothing to compare.
          </span>
        </h2>
      ) : (
        <h2 id="versions-title">Versions</h2>
      )}
      {rows.length === 0 ? (
        <p className="state">No version yet.</p>
      ) : (
        <ol className="version-list">
          {rows.map((v) => (
            <li key={v.version}>
              <button
                type="button"
                className={`version-pick${picked === v.version ? ' is-picked' : ''}`}
                aria-pressed={picked === v.version}
                disabled={only}
                onClick={() => {
                  setPicked(v.version)
                  setOther(null)
                }}
              >
                <span className="num">v{v.version}</span>
                {v.version === view.version && <span className="chip">current</span>}
                <span>{v.actor || '—'}</span>
                <span className="num">
                  <When at={v.created_at} />
                </span>
                <span className="num">{bytes(v.size)}</span>
              </button>
            </li>
          ))}
        </ol>
      )}
      {picked !== null && (
        <>
          <div className="compare-bar">
            <div className="field">
              <label htmlFor="ver-from">From</label>
              {pick('from')}
            </div>
            <span className="compare-arrow" aria-hidden="true">
              →
            </span>
            <div className="field">
              <label htmlFor="ver-to">To</label>
              {pick('to')}
            </div>
            <div className="seg" role="group" aria-label="How to compare">
              <button type="button" className="seg-btn" aria-pressed={way === SIDE} onClick={() => setWay(SIDE)}>
                Side by side
              </button>
              <button type="button" className="seg-btn" aria-pressed={way === CHANGES} onClick={() => setWay(CHANGES)}>
                Changes
              </button>
            </div>
          </div>
          {one.error ? (
            <Failure error={one.error} onRetry={one.reload} />
          ) : !one.data ? (
            <Loading what={`version ${picked}`} />
          ) : (
            <>
              {way === SIDE ? (
                <div className="compare">
                  <Column title={`Version ${one.data.version}`} note={note(one.data.version, one.data)} content={one.data.content} />
                  {/* A read of «to» that fails or waits is said in its column:
                      the column of «from» stands. */}
                  {toText === undefined ? (
                    two.error ? (
                      <Failure error={two.error} onRetry={two.reload} />
                    ) : (
                      <Loading what={`version ${other}`} />
                    )
                  ) : (
                    <Column
                      title={other === null ? `Current · version ${view.version}` : `Version ${two.data.version}`}
                      note={other === null ? 'As the reader shows it now.' : note(two.data.version, two.data)}
                      content={toText}
                    />
                  )}
                </div>
              ) : toText === undefined ? (
                two.error ? (
                  <Failure error={two.error} onRetry={two.reload} />
                ) : (
                  <Loading what={`version ${other}`} />
                )
              ) : one.data.version === to ? (
                <p className="state">
                  Version {to} is picked twice: choose another version to compare.
                </p>
              ) : (
                <Changes fromVersion={one.data.version} toVersion={to} fromText={one.data.content} toText={toText} />
              )}
              {may && one.data.version !== view.version && (
                <>
                  <button type="button" className="btn btn-quiet" onClick={() => setConfirming(one.data.version)}>
                    Restore this version
                  </button>
                  {confirming !== null && (
                    <Dialog
                      title={`Restore version ${confirming}?`}
                      onClose={() => setConfirming(null)}
                      locked={st.busy}
                      actions={
                        <>
                          <button type="button" className="btn btn-quiet" onClick={() => setConfirming(null)} autoFocus disabled={st.busy}>
                            Keep the current version
                          </button>
                          <button
                            type="button"
                            className="btn btn-danger"
                            onClick={async () => {
                              if (st.busy) return
                              await st.save(slug, view.path, one.data.content, view.version, 'Restored')
                              setConfirming(null)
                            }}
                          >
                            Restore
                          </button>
                        </>
                      }
                    >
                      <p>The text of version {confirming} is stored as version {view.version + 1}. The current version stays in the history.</p>
                    </Dialog>
                  )}
                  <SaveProblem st={st} />
                </>
              )}
            </>
          )}
        </>
      )}
    </section>
  )
}

// Succession is the line of a deprecated concept's facts: the way into the
// successor the walk reached — with the chain in one line when it is longer,
// the nearest concepts first — or the sentence of a walk that stopped, saying
// which and why. A concept the line names is a link, and every string of the
// answer is a text node. A read that waits or fails is said as the reader
// says any other.
function Succession({ slug, read }) {
  if (read.error) return <Failure error={read.error} onRetry={read.reload} />
  if (!read.data) return <Loading what="the succession" />
  const answer = read.data
  const to = (p) => (
    <Link key={p} to={browseTo(slug, p)}>
      {p}
    </Link>
  )
  const said = (parts) =>
    parts.map((part, i) => (part.path === undefined ? <Fragment key={i}>{part.text}</Fragment> : <Fragment key={i}>{to(part.path)}</Fragment>))
  const stop = stopLine(answer)
  if (stop) return <>{said(stop)}</>
  if (!answer.successor) return null
  const chain = chainLine(answer)
  if (!chain) return to(answer.successor.path)
  return (
    <>
      {to(answer.successor.path)}
      <span className="muted">
        {' '}
        via {chain.via.map((p, i) => (
          <Fragment key={p}>
            {i > 0 && ' → '}
            {to(p)}
          </Fragment>
        ))}
        {chain.more > 0 && ` and ${chain.more} more`}
      </span>
    </>
  )
}

// Facts are a concept's own: its type, status, trust, version, tags, the
// concepts it links to, and — a task — its lease as data.
function Facts({ view, lease, leaseError, slug, succession }) {
  const file = splitFile(view.content)
  return (
    <dl className="doc-facts">
      <dt className="mono">Path</dt>
      <dd className="mono">{view.path}</dd>
      <dt>Type</dt>
      <dd>{view.type || '—'}</dd>
      <dt>Status</dt>
      <dd>
        <Chip status={view.status} type={view.type} />
        {view.stale && <span className="muted"> · stale</span>}
      </dd>
      {view.status === 'deprecated' && (
        <>
          <dt>Superseded by</dt>
          <dd>
            <Succession slug={slug} read={succession} />
          </dd>
        </>
      )}
      <dt>Trust tier</dt>
      <dd>{view.trust_tier || '—'}</dd>
      <dt>Version</dt>
      <dd className="num">{view.version}</dd>
      {view.tags && view.tags.length > 0 && (
        <>
          <dt>Tags</dt>
          <dd>{view.tags.join(', ')}</dd>
        </>
      )}
      {view.type === 'Task' && (
        <>
          <dt>Lease</dt>
          <dd>
            {leaseError && <span className="muted">not read now — try again below</span>}
            {lease && !lease.lease && <span>none — the task is open to a claim</span>}
            {lease && lease.lease && (
              <span>
                held by <strong>{lease.lease.holder}</strong> since <When at={lease.lease.claimed_at} />, free{' '}
                <When at={lease.lease.expires_at} />
                {lease.lease.live ? '' : ' — ran out; the server returns the task to open'}
              </span>
            )}
          </dd>
        </>
      )}
      {view.neighbors && view.neighbors.length > 0 && (
        <>
          <dt>Links</dt>
          <dd>
            <ul className="link-list">
              {view.neighbors.map((n, i) => (
                <li key={`${n.path}/${n.kind}/${i}`}>
                  <Link className="link" to={browseTo(view.bundle, n.path)}>
                    {n.path}
                  </Link>
                  <span className="muted"> · {n.out ? 'links to' : 'linked from'}</span>
                </li>
              ))}
            </ul>
          </dd>
        </>
      )}
    </dl>
  )
}

// WalkerLine is the way through the list the concept was opened from: where
// it stands, and Previous and Next by the list's order. j and k are the two
// ways, Escape returns to the list, and the focus stays on the button a move
// was made from. A key does nothing while the focus is in a text control or a
// dialog is open. The editor never shows the line, so no key leaves unsaved
// work behind.
const TEXT = 'input, textarea, select, [contenteditable]:not([contenteditable="false"])'

function WalkerLine({ place, slug, keep }) {
  const navigate = useContext(NavContext)
  const nav = useRef(null)
  useEffect(() => {
    const want = walker.takeFocus()
    if (!want) return
    requestAnimationFrame(() => {
      const el = nav.current
      const button = el && el.querySelector(`[data-way="${want}"]:not(:disabled)`)
      ;(button || el)?.focus()
    })
  }, [])
  const go = (delta) => {
    const target = walker.step(delta)
    if (target) navigate(keep ? keep(browseTo(target.bundle, target.path)) : browseTo(target.bundle, target.path))
  }
  useEffect(() => {
    function key(event) {
      if (document.querySelector('dialog[open]')) return
      if (event.target instanceof Element && event.target.closest(TEXT)) return
      if (event.key === 'Escape') {
        const back = walker.leave()
        if (!back) return
        event.preventDefault()
        if (back.route) navigate(keep ? keep(back.route) : back.route)
        else document.querySelector('.catalogue a[aria-current="page"]')?.focus()
        return
      }
      if (event.ctrlKey || event.metaKey || event.altKey) return
      if (event.key === 'j') go(1)
      else if (event.key === 'k') go(-1)
      else return
      event.preventDefault()
    }
    window.addEventListener('keydown', key)
    return () => window.removeEventListener('keydown', key)
  }, [navigate])
  const named = (item) => (item.bundle === slug ? item.path : `${item.bundle}/${item.path}`)
  const way = (which, word, keyName) => {
    const item = place[which]
    const name = item ? `${word}: ${named(item)} (${keyName})` : `Nothing ${which} in the list`
    return (
      <button
        type="button"
        className="btn btn-quiet btn-sm"
        data-way={which}
        disabled={!item}
        aria-label={item ? `${word}: ${named(item)}` : word}
        title={name}
        onClick={() => go(which === 'next' ? 1 : -1)}
      >
        {word}
      </button>
    )
  }
  return (
    <nav className="walker" aria-label="In the list" tabIndex={-1} ref={nav}>
      <p className="walker-count num" title="Escape returns to the list">
        {place.index + 1} of {place.count}
      </p>
      {way('previous', 'Previous', 'k')}
      {way('next', 'Next', 'j')}
    </nav>
  )
}

// ConceptPane is one concept: the facts, the text (read, or the raw file),
// the chunks and the versions; or the editor in its place.
// may is whether the session stores in the bundle (access.js): the editor, and
// so the Edit button, are a writer's; a reader is told in a line who stores.
function ConceptPane({ slug, path, refreshKey, editing, onEdit, onEditEnd, onSaved, notice, may, why, curator = false, rows = [], onVerdict, keep }) {
  // Inspect: the concept is asked with `inspect=true` while the switch is on —
  // read as it stands, counted nowhere — and asked again when the switch moves.
  const inspect = useInspect()
  const q = useFetch(withInspect(`${apiBase(slug)}/concepts/${encKey(path)}`, inspect), refreshKey)
  const lease = useFetch(q.data?.type === 'Task' ? `${apiBase(slug)}/lease/${encKey(path)}` : null)
  // A deprecated concept's facts read its succession: the walk to what
  // replaces it. A current concept asks for none — it gains nothing.
  const succession = useFetch(q.data && asksSuccession(q.data) ? successionURL(slug, addressOf(q.data.path)) : null)
  const [mode, setMode] = useState('read')
  useEffect(() => setMode('read'), [path])
  // The list the concept was opened from is read on the first render, and
  // again when that list draws another order. A concept with no list takes
  // no focus a move left.
  // The third is the server renderer's read (inspect.jsx's): a document's route is among the tests', and
  // it is how the ordinary document's branch, which read a name it did not have, was reached.
  useSyncExternalStore(walker.subscribe, walker.current, walker.current)
  const item = { bundle: slug, path }
  walker.arrive(item)
  const place = walker.place(item)
  useEffect(() => {
    // A move to a concept that does not open leaves its focus unclaimed.
    if (!walker.place(item) || q.error) walker.takeFocus()
  }, [q.error])
  if (editing && q.data) {
    return (
      <Editor
        slug={slug}
        initial={q.data}
        onSaved={(saved, line) => {
          onEditEnd()
          onSaved(saved, line)
        }}
        onClosed={(left, forced) => {
          onEditEnd()
          if (forced) q.reload()
        }}
      />
    )
  }
  if (q.error)
    return (
      <Failure error={q.error} onRetry={q.reload}>
        {q.error.status === 404 && <p className="help">No concept lives at this path — it was deleted, renamed, or never written.</p>}
      </Failure>
    )
  if (!q.data) return <Loading what={path} />
  const view = q.data
  const file = splitFile(view.content)
  return (
    <article className="doc" aria-labelledby="doc-title">
      <header className="doc-head">
        <p className="doc-path mono">{view.path}</p>
        <h2 id="doc-title" className="doc-title" tabIndex={-1}>
          {view.title || view.path.split('/').pop()}
        </h2>
        {view.description && <p className="doc-lede">{view.description}</p>}
        <div className="doc-tools">
          <div className="seg" role="group" aria-label="How to read">
            <button type="button" className="seg-btn" aria-pressed={mode === 'read'} onClick={() => setMode('read')}>
              Reader
            </button>
            <button type="button" className="seg-btn" aria-pressed={mode === 'raw'} onClick={() => setMode('raw')}>
              Raw file
            </button>
          </div>
          {may && (
            <button type="button" className="btn btn-quiet" onClick={onEdit}>
              Edit
            </button>
          )}
          <InspectSwitch />
        </div>
      </header>
      {!may && <p className="state">{why}</p>}
      {place && <WalkerLine place={place} slug={slug} keep={keep} />}
      {notice && <Alert tone="info">{notice}</Alert>}
      {curator &&
        (view.type === 'Task' ? (
          <p className="curator-task">A Task’s body is the task tools’ to write: the mode offers no verdict on it.</p>
        ) : (
          <CuratorBar slug={slug} view={view} rows={rows} onWritten={onVerdict} />
        ))}
      <Facts view={view} lease={lease.data} leaseError={lease.error} slug={slug} succession={succession} />
      {mode === 'raw' ? <pre className="raw mono">{view.content}</pre> : <Reader body={file.body} source={view.source} slug={slug} path={view.path} title={view.title} />}
      {mode === 'read' && file.frontmatter.trim() && <Frontmatter raw={file.frontmatter} />}
      <Chunks slug={slug} path={view.path} />
      <Versions slug={slug} view={view} onSaved={onSaved} may={may} />
    </article>
  )
}

// Catalogue is the bundle, whole: its concepts and its tasks, each with its
// chip. The listing is always read whole (include_deprecated=true carries the
// deprecated and the tasks), and the filters are the page's own over the rows
// it read — type, status and prefix, and «Current only» (isCurrent), off by
// default — sorted in place. The prefix and the type are the address's: a
// link that names one (a folder's or a type's row on Hygiene) opens the
// catalogue filtered, and typing writes the address.
// The catalogue is the frame of the screen: the bar above the two panes — the
// base's name with the way back, and the filters in one row — the list in the
// pane at the left, and the document beside it. children is the document, or
// a function of the rows the listing read and the way to a folder: the base
// at a glance (Glance). To the function the rows are null while the listing
// is read or has failed — its line is the list's own.
function Catalogue({ slug, current, refreshKey, head, children, curator = false, admin = false, onCurator, checked, onCheck, mass, onMass, onResume, rowsRef, link = (r) => r }) {
  const [typed, setTyped] = useState(() => queryParam('prefix'))
  // The mass's one confirmation: the verdict and the checked rows it takes, in the catalogue's order; started,
  // the dialog is the run's — it stays until the run stops or ends and the administrator closes it.
  const [massAsked, setMassAsked] = useState(null)
  const [prefix, setPrefixState] = useState(() => queryParam('prefix'))
  const [type, setTypeState] = useState(() => queryParam('type'))
  const [status, setStatus] = useState('')
  const [currentOnly, setCurrentOnly] = useState(false)
  const [sort, setSort] = useState({ key: 'path', dir: 1 })
  const q = useFetch(`${apiBase(slug)}/concepts?prefix=${enc(prefix)}&include_deprecated=true`, refreshKey)
  // Back and forward: an address that names a filter applies it. One that
  // names none leaves the catalogue as it is — a concept's link carries no
  // query, and the catalogue would else change under the concept it opened.
  useEffect(() => {
    const onPop = () => {
      const p = queryParam('prefix')
      const t = queryParam('type')
      if (p) {
        setTyped(p)
        setPrefixState(p)
      }
      if (t) setTypeState(t)
    }
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])
  const setPrefix = (next) => {
    setPrefixState(next)
    setQueryParam('prefix', next)
  }
  // goFolder is a folder's line in the base at a glance: the prefix is set
  // and the field says it.
  const goFolder = (next) => {
    setTyped(next)
    setPrefix(next)
  }
  const setType = (next) => {
    setTypeState(next)
    setQueryParam('type', next)
  }
  useEffect(() => setSort({ key: 'path', dir: 1 }), [slug])
  const read = q.data?.concepts || []
  const filtered = Boolean(prefix || type || status || currentOnly)
  const types = [...new Set(read.map((c) => c.type).filter(Boolean))].sort()
  const statuses = [...new Set(read.map((c) => statusWord(c.status, c.type)).filter(Boolean))].sort()
  const rows = read
    .filter(
      (c) =>
        (!type || c.type === type) &&
        (!status || statusWord(c.status, c.type) === status) &&
        (!currentOnly || isCurrent(c.status, c.type)),
    )
    .sort((a, b) => {
      const x = a[sort.key]
      const y = b[sort.key]
      const cmp = typeof x === 'number' && typeof y === 'number' ? x - y : String(x ?? '').localeCompare(String(y ?? ''))
      return cmp * sort.dir
    })
  // The walk follows the rows as they stand: sorted and filtered. The mode's
  // checked are the rows' own: a Task is never among them (curator-data.js).
  const live = standing(checked || new Set(), rows)
  const marked = checkedIn(live, rows)
  const order = rows.map((c) => c.path).join('\n')
  useEffect(() => {
    walker.drawn({ kind: 'catalogue', slug, items: rows.map((c) => ({ bundle: slug, path: c.path })) })
  }, [slug, order])
  // The rows as the screen holds them stand in Bundle's ref after every commit: the walk after a verdict reads
  // them when the answer comes, never the rows its request started under.
  useEffect(() => {
    if (rowsRef) rowsRef.current = q.data ? rows : null
  })
  return (
    <div className="catalogue-frame">
      <div className="cat-bar">
        {head}
        <form
          className="filters cat-filters"
          onSubmit={(event) => {
            event.preventDefault()
            setPrefix(typed.trim())
          }}
        >
          <div className="field">
            <label htmlFor="cat-prefix">Prefix</label>
            <input id="cat-prefix" className="mono" type="search" value={typed} placeholder="howto/" onChange={(e) => setTyped(e.target.value)} />
          </div>
          <div className="field">
            <label htmlFor="cat-type">Type</label>
            <select id="cat-type" value={type} onChange={(e) => setType(e.target.value)}>
              <option value="">Every type</option>
              {types.map((t) => (
                <option key={t}>{t}</option>
              ))}
              {/* An address may name a type the bundle has no concept of. */}
              {type && !types.includes(type) && <option value={type}>{type}</option>}
            </select>
          </div>
          <div className="field">
            <label htmlFor="cat-status">Status</label>
            <select id="cat-status" value={status} onChange={(e) => setStatus(e.target.value)}>
              <option value="">Every status</option>
              {statuses.map((s) => (
                <option key={s}>{s}</option>
              ))}
            </select>
          </div>
          <label className="check" title="Draft and stable concepts; a task's status is its lifecycle, so no task is current">
            <input type="checkbox" checked={currentOnly} onChange={(e) => setCurrentOnly(e.target.checked)} />
            Current only
          </label>
        </form>
        {/* The mode is an administrator's alone: a reader sees no trace of it. */}
        {admin && (
          <label className="check curator-toggle" title="The checklist over this catalogue: a verdict on the open document, and a mass on the checked rows">
            <input type="checkbox" checked={curator} onChange={(e) => onCurator(e.target.checked)} />
            Curator
          </label>
        )}
      </div>
      {curator && (
        <MassBar
          count={marked.length}
          mass={mass}
          onMass={(verdict) => setMassAsked({ verdict, paths: marked, items: snapshotted(marked, rows) })}
          onResume={() => {
            // The rest goes on under the dialog, locked from the first request: the run lives there.
            const items = restItems(mass)
            setMassAsked({ verdict: mass.verdict, paths: items.map((i) => i.path), items, started: true })
            onResume()
          }}
          onClear={() => onMass(null)}
        />
      )}
      {curator && massAsked && (
        <MassDialog
          asked={massAsked}
          mass={mass}
          onClose={() => setMassAsked(null)}
          onConfirm={() => {
            // The items are the snapshot the dialog opened with — never a lookup in the rows, which a reload
            // under it empties for a moment: an undefined version would go as an unchecked write. The dialog
            // stays: the run is its own from here.
            setMassAsked({ ...massAsked, started: true })
            onMass(massAsked.verdict, massAsked.items)
          }}
          onContinue={onResume}
        />
      )}
      <Panes
        aside={
          <nav className="catalogue" aria-label="Catalogue">
      {q.error && <Failure error={q.error} onRetry={q.reload} />}
      {!q.error && !q.data && <Loading what="the catalogue" />}
      {q.data && rows.length === 0 && (
        <p className="state">
          {filtered
            ? 'Nothing matches these filters. Clear them to see the whole bundle.'
            : 'This bundle has no concept yet. New concept is the way in.'}
        </p>
      )}
      {q.data && rows.length === 0 && filtered && (
        <button
          type="button"
          className="btn btn-quiet"
          onClick={() => {
            setTyped('')
            setPrefix('')
            setType('')
            setStatus('')
            setCurrentOnly(false)
          }}
        >
          Clear the filters
        </button>
      )}
      {rows.length > 0 && (
        // Every table of the console scrolls inside its pane (table-wrap); the
        // catalogue's was the one that widened the page when a pane was narrower
        // than its least width (390px, a task «in progress» among the rows). A
        // column the pane cannot hold whole is not shown at all (browse.css).
        <div className="table-wrap">
          <table className="table catalogue-table">
            <thead>
              <tr>
                {curator && (
                  <th scope="col" className="curator-check">
                    Check
                  </th>
                )}
                {SORTS.map(([key, label]) => (
                  <th key={key} scope="col" aria-sort={sort.key === key ? (sort.dir > 0 ? 'ascending' : 'descending') : 'none'} className={key === 'version' ? 'num' : undefined}>
                    <button
                      type="button"
                      className="sort-btn"
                      onClick={() => setSort((s) => ({ key, dir: s.key === key ? -s.dir : 1 }))}
                    >
                      {label}
                      {sort.key === key && (sort.dir > 0 ? ' ↑' : ' ↓')}
                    </button>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((c) => (
                <tr key={c.path} className={c.path === current ? 'is-current' : undefined}>
                  {curator && (
                    <td className="curator-check">
                      {mayCheck(c) && (
                        <input
                          type="checkbox"
                          checked={live.has(c.path)}
                          aria-label={`Check ${c.path}`}
                          onChange={() => onCheck(c.path)}
                        />
                      )}
                    </td>
                  )}
                  {/* Path and Status in one cell: the title, its chip at the
                      row's right, and the path under both (browse.css). */}
                  <td colSpan={2} onClick={walker.openedBy({ kind: 'catalogue', slug, back: null })}>
                    <div className="cat-cell">
                      <Link to={link(browseTo(slug, c.path))} aria-current={c.path === current ? 'page' : undefined} title={c.title || undefined}>
                        {c.title || c.path.split('/').pop()}
                      </Link>
                      <Chip status={c.status} type={c.type} />
                      <span className="cat-path mono" title={c.path}>
                        {c.path}
                      </span>
                    </div>
                  </td>
                  <td>{c.type || '—'}</td>
                  <td className="num">{c.version}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
          </nav>
        }
      >
        {typeof children === 'function' ? children(q.data ? read : null, goFolder, prefix, q.data ? rows : null) : children}
      </Panes>
    </div>
  )
}

// CuratorBar is the open document's checklist in the curator's mode: its
// standing and the three verdicts, each one click. Current writes at once —
// the same login the same day is the same success on the server; Stale and
// Duplicate open their dialog, a replacement or a kept one named over the
// catalogue's paths (the review's shared_title candidates first). A write is
// the document's own request, with the version the screen opened; onWritten
// is called with its path and the line to say over the next document.
export function CuratorBar({ slug, view, rows, onWritten }) {
  const [asked, setAsked] = useState(null) // { verdict, replacement, keep }
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null) // { error, in }: the verdict whose write was refused
  useEffect(() => {
    setAsked(null)
    setError(null)
  }, [view.path])
  // The kept one's start: the candidates of shared_title, asked when the
  // dialog opens and nowhere else.
  const twins = useFetch(asked?.verdict === DUPLICATE ? `${apiBase(slug)}/review?reason=shared_title` : null)
  const others = rows.map((r) => r.path).filter((p) => p !== view.path)
  const starts = twinsOf(twins.data?.candidates, view.path, view.title, rows)
  const versions = new Map(rows.map((r) => [r.path, r.version]))
  const write = async (verdict, o) => {
    setBusy(true)
    setError(null)
    try {
      const req = requestOf(verdict, slug, view.path, { keyOf: encKey, version: view.version, ...o })
      if (!req) throw { status: 0, detail: 'The document has no version to write under: read it again.' }
      const answer = req.method === 'DELETE' ? await api.del(req.url) : await api.post(req.url, req.body)
      onWritten(view.path, lineOf(verdict, answer, o))
    } catch (e) {
      setError({ error: e, in: verdict })
    } finally {
      setBusy(false)
    }
  }
  // The dialog's lines and the words of its button follow the field as it is typed.
  const text = asked && dialogOf(asked.verdict, { path: view.path, replacement: clean(asked.replacement), keep: clean(asked.keep) })
  return (
    <section className="curator-bar" aria-label="Curator">
      <p className="curator-state">{stateWords(view)}</p>
      <div className="seg" role="group" aria-label="The verdicts">
        {VERDICTS.map((v) => (
          <button
            key={v.id}
            type="button"
            className="seg-btn"
            disabled={busy}
            title={v.what}
            onClick={() => {
              if (v.id === CURRENT) write(CURRENT)
              else {
                setError(null)
                setAsked({ verdict: v.id, replacement: '', keep: '' })
              }
            }}
          >
            {v.label}
          </button>
        ))}
      </div>
      {/* The immediate Current's refusal stands on the bar; a dialog's stands inside it, which stays open. */}
      {error && error.in === CURRENT && <Failure error={error.error} onRetry={() => setError(null)} />}
      {text && asked.verdict === STALE && (
        <Dialog title={text.title} onClose={() => setAsked(null)} locked={busy} className="curator-dialog"
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={() => setAsked(null)} autoFocus disabled={busy}>
                Keep it as it is
              </button>
              <button
                type="button"
                className="btn btn-danger"
                disabled={busy}
                onClick={() => write(STALE, { replacement: clean(asked.replacement) })}
              >
                {text.confirm}
              </button>
            </>
          }
        >
          {error?.in === STALE && <Failure error={error.error} onRetry={() => setError(null)} />}
          {text.body.map((line, i) => (
            <p key={i}>{line}</p>
          ))}
          <label className="field">
            Replaced by — a path of this bundle, or empty for none
            <input className="mono" list="curator-paths" value={asked.replacement} placeholder="howto/other" disabled={busy} onChange={(e) => setAsked({ ...asked, replacement: e.target.value })} />
          </label>
          <datalist id="curator-paths">
            {others.map((p) => (
              <option key={p} value={p} />
            ))}
          </datalist>
        </Dialog>
      )}
      {text && asked.verdict === DUPLICATE && (
        <Dialog title={text.title} onClose={() => setAsked(null)} locked={busy} className="curator-dialog"
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={() => setAsked(null)} autoFocus disabled={busy}>
                Keep both
              </button>
              <button type="button" className="btn btn-quiet" disabled={busy || !clean(asked.keep)} onClick={() => write(DUPLICATE, { keep: clean(asked.keep), merge: false })}>
                {text.other}
              </button>
              {/* A merge writes under the kept path's version as the catalogue read it: a kept path outside the rows has none. */}
              <button
                type="button"
                className="btn btn-danger"
                title="Merge needs the kept path among the catalogue’s rows: its version is the merge’s check"
                disabled={busy || !clean(asked.keep) || !versions.has(clean(asked.keep))}
                onClick={() => write(DUPLICATE, { keep: clean(asked.keep), merge: true, keepVersion: versions.get(clean(asked.keep)) })}
              >
                {text.confirm}
              </button>
            </>
          }
        >
          {error?.in === DUPLICATE && <Failure error={error.error} onRetry={() => setError(null)} />}
          {text.body.map((line, i) => (
            <p key={i}>{i === 0 ? `${view.path} is the duplicate. ${clean(asked.keep) ? `${clean(asked.keep)} is kept.` : 'Name the one kept.'}` : line}</p>
          ))}
          <label className="field">
            Kept — the document this one duplicates
            <input className="mono" list="curator-paths" value={asked.keep} placeholder="howto/kept" disabled={busy} onChange={(e) => setAsked({ ...asked, keep: e.target.value })} />
          </label>
          <datalist id="curator-paths">
            {[...starts, ...others.filter((p) => !starts.includes(p))].map((p) => (
              <option key={p} value={p} />
            ))}
          </datalist>
          {twins.error && <p className="help">The review’s candidates could not be read: the catalogue’s paths are the field’s start.</p>}
        </Dialog>
      )}
    </section>
  )
}

// MassDialog is the mass's own. It opens as the one confirmation — the count, the first five paths and what
// each write does (massDialog), in the catalogue's order — and from the confirm it is the run's lifetime:
// it stays open and locked while its requests go, a modal over the screen, so no click unmounts the catalogue under
// the run and no count is lost; its body is the live figures — written, already (gone or changed since, each
// named), failed — and at a stop the first failure with the way on. Close is enabled only at a stop or at the end.
// Browser Back still leaves the screen under the modal: the run stops there, after the request in flight, and its
// answers stay — the rest is the bar's when the mode is entered again (curator-data.js, masses). Before the confirm the run
// on the bar, if one stands, is an earlier mass's and is not shown.
export function MassDialog({ asked, mass, onClose, onConfirm, onContinue }) {
  const text = massDialog(asked.verdict, asked.paths)
  const run = asked.started ? mass : null
  const answers = run?.answers || []
  const running = Boolean(run?.running)
  const failure = firstFailure(answers)
  const gone = skipped(answers)
  const rest = run && !running ? restOf(run.queue, answers) : []
  return (
    <Dialog
      title={asked.started && text.title.endsWith('?') ? text.title.slice(0, -1) : text.title}
      onClose={onClose}
      locked={running}
      className="curator-dialog"
      actions={
        run ? (
          <>
            {rest.length > 0 && (
              <button type="button" className="btn" onClick={onContinue}>
                Continue with the rest
              </button>
            )}
            {running ? (
              <button key="waiting" type="button" className="btn btn-quiet" disabled>
                Close
              </button>
            ) : (
              <button key="close" type="button" className="btn btn-quiet" onClick={onClose} autoFocus>
                Close
              </button>
            )}
          </>
        ) : (
          <>
            <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus>
              Do nothing
            </button>
            <button type="button" className={asked.verdict === STALE ? 'btn btn-danger' : 'btn'} onClick={onConfirm}>
              {text.confirm}
            </button>
          </>
        )
      }
    >
      {text.body.map((line, i) => (
        <p key={i}>{line}</p>
      ))}
      {run ? (
        <>
          <p className="curator-count" aria-live="polite">
            {barWords(answers)}
          </p>
          {gone.length > 0 && <p className="curator-skipped">Gone or changed since, skipped: {gone.map((a) => a.path).join(', ')}</p>}
          {failure && <p className="curator-fail">First failure — {failure.reason}</p>}
        </>
      ) : (
        <ul className="curator-paths mono">
          {text.paths.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      )}
    </Dialog>
  )
}

// MassBar is the checked rows' bar: how many are checked and the two verdicts a mass takes; after a mass, the
// summary of the last run — written, already (gone or changed since: skipped and named), failed with the path
// and the reason of the first — and the way on: «Continue with the rest» opens the dialog on the rest, and the
// run is its own from there.
export function MassBar({ count, mass, onMass, onResume, onClear }) {
  if (!mass)
    return (
      <div className="curator-mass" role="status">
        <span className="curator-count">{count} checked</span>
        {MASS.map((v) => (
          <button key={v} type="button" className="btn btn-quiet btn-sm" disabled={!count} onClick={() => onMass(v)}>
            {VERDICTS.find((x) => x.id === v)?.label}
          </button>
        ))}
      </div>
    )
  const failure = firstFailure(mass.answers)
  const rest = restOf(mass.queue, mass.answers)
  const gone = skipped(mass.answers)
  return (
    <div className="curator-mass" role="status" aria-busy={mass.running || undefined}>
      {/* A run stopped with a rest names how many are left; the rest is what «Continue with the rest» takes. */}
      <span className="curator-count">
        {barWords(mass.answers)}
        {!mass.running && rest.length > 0 ? ` · ${rest.length} left` : ''}
      </span>
      {gone.length > 0 && <span className="curator-skipped">Gone or changed since, skipped: {gone.map((a) => a.path).join(', ')}</span>}
      {failure && <span className="curator-fail">First failure — {failure.reason}</span>}
      {!mass.running && rest.length > 0 && (
        <button type="button" className="btn btn-sm" onClick={onResume}>
          Continue with the rest
        </button>
      )}
      {!mass.running && rest.length === 0 && (
        <button type="button" className="btn btn-quiet btn-sm" onClick={onClear}>
          Dismiss
        </button>
      )}
    </div>
  )
}

// Glance is the base at a glance: the right pane on arrival, where nothing is
// open — a way in, never a dead end. Three reads stand in it. The record is
// the base's row of /api/admin/bundles, its title and its description; the
// counts by type and by status and the folders are the rows the catalogue
// read (glance-data.js), a level at a time: a folder's line sets the prefix,
// and under a prefix the lines are that folder's own — the line above them
// says so and is the way to the whole base; the last changes are the base's
// five of the change feed. rows is null while the listing is read or has
// failed: its line is the list's own. A read of the glance that fails is one line of its
// own; the pane stands. Nothing here is asked of a base the session is not
// given: the glance is the catalogue's child, and the catalogue is drawn for
// a base the session holds alone.
const GLANCE_CHANGES = 5
const GLANCE_FOLDERS = 12

// Unread is a read of the glance that failed: one line — the status, the
// API's detail, and the way to read it again.
function Unread({ what, error, retry }) {
  return (
    <p className="state">
      <strong>{what} was not read.</strong> {error.status ? `capsa answered ${error.status}.` : 'capsa did not answer.'} {error.detail}{' '}
      <button type="button" className="btn btn-quiet btn-sm" onClick={retry}>
        Try again
      </button>
    </p>
  )
}

// Counts is one column of the glance's figures: a name and how many, the
// many first.
function Counts({ lines }) {
  return (
    <ul className="glance-list">
      {lines.map((line) => (
        <li key={line.name}>
          <span>{line.name}</span>
          <span className="num">{line.count}</span>
        </li>
      ))}
    </ul>
  )
}

function Glance({ slug, rows, prefix, goFolder, may, why, onNew, refreshKey }) {
  const record = useFetch('/api/admin/bundles', refreshKey)
  const changes = useFetch(`/api/admin/changes?newest&limit=${GLANCE_CHANGES}&bundle=${enc(slug)}`, refreshKey)
  const [more, setMore] = useState(false)
  // The route answers the list itself; a base it does not carry stands by its slug.
  const row = Array.isArray(record.data) ? record.data.find((b) => b.slug === slug) : null
  const title = row?.title || slug
  const folders = foldersOf(rows ?? [], prefix)
  const shown = more || folders.length <= GLANCE_FOLDERS ? folders : folders.slice(0, GLANCE_FOLDERS)
  const changesRows = Array.isArray(changes.data?.changes) ? changes.data.changes : []
  return (
    <article className="glance" aria-labelledby="glance-title">
      <header className="doc-head">
        <h2 id="glance-title" className="doc-title" tabIndex={-1}>
          {title}
        </h2>
        {row?.description && <p className="doc-lede">{row.description}</p>}
        <div className="doc-tools">
          {may && (
            <button type="button" className="btn btn-primary" onClick={onNew}>
              New concept
            </button>
          )}
        </div>
      </header>
      {!may && <p className="state">{why}</p>}
      {record.error && <Unread what="The record of the base" error={record.error} retry={record.reload} />}
      {rows && rows.length === 0 && (
        <p className="state">{prefix ? 'Nothing stands under this folder.' : 'Nothing to count yet: the base has no concept.'}</p>
      )}
      {rows && rows.length > 0 && (
        <>
          {prefix && (
            <p className="state">
              The counts and the folders are of <span className="mono">{prefix}</span>.{' '}
              <button type="button" className="btn btn-quiet btn-sm" onClick={() => goFolder('')}>
                The whole base
              </button>
            </p>
          )}
          <div className="glance-counts">
            <section aria-labelledby="glance-type-title">
              <h3 id="glance-type-title">By type</h3>
              <Counts lines={byType(rows)} />
            </section>
            <section aria-labelledby="glance-status-title">
              <h3 id="glance-status-title">By status</h3>
              <Counts lines={byStatus(rows, statusWord)} />
            </section>
          </div>
        </>
      )}
      <div className="glance-pair">
        {rows && rows.length > 0 && (
          <section aria-labelledby="glance-folders-title">
            <h3 id="glance-folders-title">Folders</h3>
            {folders.length === 0 && <p className="state">{prefix ? 'No folder below this one.' : 'Every concept stands at the root of the base.'}</p>}
            {folders.length > 0 && (
              <ol className="glance-folders">
                {shown.map((f) => (
                  <li key={f.prefix}>
                    <button type="button" className="glance-folder" title={f.prefix} onClick={() => goFolder(f.prefix)}>
                      <span className="mono">{f.name}/</span>
                      <span className="num">{f.count}</span>
                    </button>
                  </li>
                ))}
              </ol>
            )}
            {folders.length > shown.length && (
              <button type="button" className="btn btn-quiet btn-sm" onClick={() => setMore(true)}>
                More folders ({shown.length} of {folders.length})
              </button>
            )}
          </section>
        )}
        <section aria-labelledby="glance-changes-title">
          <div className="glance-head">
            <h3 id="glance-changes-title">Last changes</h3>
            <Link to="/logs" className="text-action">
              Every change
            </Link>
          </div>
          {changes.error && <Unread what="The last changes" error={changes.error} retry={changes.reload} />}
          {changes.data && changesRows.length === 0 && <p className="state">Nothing changed yet: the first write is a row here.</p>}
          {changesRows.length > 0 && (
            <ol className="glance-changes">
              {changesRows.map((c) => {
                const to = targetOf(c)
                return (
                  <li key={c.cursor}>
                    {to ? <Link to={to}>{c.path || 'the whole base'}</Link> : <span>{c.path || 'the whole base'}</span>}
                    <span className="glance-meta">
                      <When at={c.at} /> · <span className="mono">{c.kind}</span> · <span className="mono">{c.actor || '—'}</span>
                    </span>
                  </li>
                )
              })}
            </ol>
          )}
        </section>
      </div>
    </article>
  )
}

// Bundle is one bundle: the bar, then the catalogue and a concept beside it,
// under the screen's h1. A write the screen made reaches the catalogue through
// refreshKey, and its line is kept here: a new concept changes the route.
function Bundle({ slug, path, me }) {
  const navigate = useContext(NavContext)
  // The curator's mode lives in the address (?curator=1) and is an
  // administrator's alone: a reader is shown no trace of it. The toggle
  // writes the address in place, so a tick reads it again.
  const admin = isAdmin(me)
  const [, setUrlTick] = useState(0)
  const curator = admin && queryParam('curator') === '1'
  const setCurator = (on) => {
    setQueryParam('curator', on ? '1' : '')
    setUrlTick((n) => n + 1)
  }
  // to is a route of this screen with the mode kept in its address.
  const to = (route) => (curator ? `${route}${route.includes('?') ? '&' : '?'}curator=1` : route)
  // The checked rows, and the mass over them: its queue, its answers, whether
  // it runs. Each document its own request, in the catalogue's order. The run
  // lives in its dialog (MassDialog): a modal stands over the screen until it
  // stops or ends. A run that goes on from a stop takes the mass before it
  // (before): the figures and the first failure stay the mass's own, never the
  // rest's alone.
  // The mass stands in the bundle's own record (curator-data.js, masses): a route change
  // that leaves the screen that showed it — Back to another section under a
  // running mass, a modal's equal — stops the run, and its answers stay with
  // the rest, which the bar carries when the mode is entered again: nothing
  // runs unobserved and nothing is lost. A Bundle mounted while the run's
  // request is in flight — Forward inside one request — reads the record as it
  // stands and is told of every write after it, as the screen that began the
  // run was. alive says whether that screen stands.
  const [checked, setChecked] = useState(() => new Set())
  const mass = useSyncExternalStore(watchMass, () => massOf(slug), () => massOf(slug))
  const setMass = (next) => putMass(slug, next)
  const alive = useRef(curator)
  useEffect(() => {
    alive.current = curator
    return () => {
      alive.current = false
    }
  }, [curator])
  const startMass = async (verdict, items, before = null) => {
    // Every item is the snapshot the confirmation opened with — a path and the version the screen read then —
    // and one with no version is never asked: it stands among the answers as changed from the start, with no
    // request.
    const { asked, changed } = massItems(items)
    const fresh = asked.map((i) => i.path)
    const queue = [...(before?.queue || []), ...fresh]
    const versionOf = new Map(asked.map((i) => [i.path, i.version]))
    const ask = async (p) => {
      const req = requestOf(verdict, slug, p, { keyOf: encKey, version: versionOf.get(p) })
      try {
        return { outcome: WRITTEN, answer: req.method === 'DELETE' ? await api.del(req.url) : await api.post(req.url, req.body) }
      } catch (e) {
        return { outcome: outcomeOf(e.status), reason: [404, 409].includes(e.status) ? null : reasonOf(e, p) }
      }
    }
    const show = (answers, running) =>
      setMass({ verdict, queue, items: [...(before?.items || []), ...asked], answers: [...(before?.answers || []), ...changed, ...answers], running })
    show([], true)
    // The request in flight ends; where the screen that showed the run has left, no next one goes.
    const answers = await runMass(fresh, ask, (soFar) => show(soFar, true), () => !alive.current)
    show(answers, false)
  }
  // A base the session is not given is never asked: the line says so, with the
  // way back — the server would answer 404, as for an unknown one.
  const given = levelOn(me, slug) !== null
  // may: whether the session stores in the bundle; why: the line of a reader.
  const may = mayUse(me, slug, 'write', 'memory')
  const why = refused(me, slug, 'write', 'memory', 'a concept', 'stored by a writer or an owner of the base')
  // editAt is the path the editor is open on ('' a new concept); a route
  // change ends it — the editor never follows a concept it was not opened on.
  const [editAt, setEditAt] = useState(null)
  const [refreshKey, setRefreshKey] = useState(0)
  // The end of a run reaches the screen through the record alone: a screen mounted while a request was in flight —
  // Forward inside one request — is told of the end as the screen that began the run was, and reads its rows again.
  const runningNow = !!mass?.running
  const wasRunning = useRef(runningNow)
  useEffect(() => {
    if (wasRunning.current && !runningNow) setRefreshKey((n) => n + 1)
    wasRunning.current = runningNow
  }, [runningNow])
  const [notice, setNotice] = useState(null)
  // onSaved is called with the path a write stored and its line.
  const onSaved = (saved, line) => {
    setNotice(line)
    setRefreshKey((n) => n + 1)
    if (saved && saved !== path) navigate(to(browseTo(slug, saved)))
  }
  // listed is the catalogue's rows as the screen holds them — Catalogue writes them after each of its commits —
  // read when a verdict's answer comes: a sort reversed while the request waited sends the walk by the order shown.
  const listed = useRef(null)
  // onVerdict is a verdict written on the open document: its line over the
  // next document of the catalogue as the screen holds it when the answer
  // comes — sorted and filtered, read from the rows as they stand then, never
  // the rows the request started under — or, outside the mode, over the page's
  // own next from the list that opened it; over itself where none stands. In
  // the mode the walker's list is followed only where it is the catalogue:
  // after a reload, or from Search, no list of the catalogue stands, and the
  // walk goes on by the rows alone. The document leaves the checked.
  const onVerdict = (written, line) => {
    setNotice(line)
    setRefreshKey((n) => n + 1)
    setChecked((prev) => {
      const next = new Set(prev)
      next.delete(written)
      return next
    })
    const here = walker.place({ bundle: slug, path })
    const byRows = curator && here?.kind !== 'catalogue'
    const next = byRows ? nextOf(listed.current, path) : null
    const target = byRows ? (next && { bundle: slug, path: next.path }) : walker.step(1)
    if (target) navigate(to(browseTo(target.bundle, target.path)))
  }
  let main
  if (editAt === '' && !path)
    main = <Editor slug={slug} initial={null} onSaved={onSaved} onClosed={() => setEditAt(null)} />
  else if (!given)
    main = (
      <div className="doc-placeholder">
        <h2>Nothing open</h2>
        <p className="state">{notGiven(slug)}</p>
      </div>
    )
  else if (path)
    // The document is a function of the rows the listing read — null while they are read or have failed. In the
    // mode they are the open document's: the next of a mass, the versions of a merge and the paths of a field are
    // theirs; outside it the pane asks for none.
    main = (rows, goFolder, prefix) => (
      <ConceptPane
        key={`${slug}/${path}`}
        slug={slug}
        path={path}
        refreshKey={refreshKey}
        editing={editAt === path}
        notice={notice}
        may={may}
        why={why}
        curator={curator}
        rows={rows || []}
        keep={to}
        onVerdict={onVerdict}
        onEdit={() => setEditAt(path)}
        onEditEnd={() => setEditAt(null)}
        onSaved={onSaved}
      />
    )
  else
    // Nothing is open: the right pane is the base at a glance — a way in.
    main = (rows, goFolder, prefix) => (
      <Glance
        slug={slug}
        rows={rows}
        prefix={prefix}
        goFolder={goFolder}
        may={may}
        why={why}
        onNew={() => setEditAt('')}
        refreshKey={refreshKey}
      />
    )
  const head = (
    <div className="cat-head">
      <p className="cat-back">
        <Link to="/browse">All bundles</Link>
      </p>
      <h2 className="cat-title mono">{slug}</h2>
    </div>
  )
  return (
    <View title="Browse">
      <ScreenSwitch screens={MEMORY_SCREENS} />
      {given && <Catalogue
        slug={slug}
          current={path}
          refreshKey={refreshKey}
          head={head}
          curator={curator}
          admin={admin}
          onCurator={setCurator}
          checked={checked}
          onCheck={(p) => setChecked((prev) => toggleChecked(prev, p))}
          rowsRef={listed}
          mass={mass}
          onMass={(verdict, items) => (verdict ? startMass(verdict, items) : setMass(null))}
          onResume={() => mass && startMass(mass.verdict, restItems(mass), mass)}
          link={to}
        >
        {main}
      </Catalogue>}
      {!given && (
        <div className="catalogue-frame">
          <div className="cat-bar">{head}</div>
          <Panes aside={null}>{main}</Panes>
        </div>
      )}
    </View>
  )
}

// Browse is the screen: the bundles, then one bundle — its catalogue, and
// a concept under it by its path, every segment decoded.
export default function Browse({ route, me }) {
  const rest = route.slice('/browse'.length).replace(/^\//, '')
  const segs = rest ? rest.split('/').map(decodeURIComponent) : []
  if (segs.length === 0) return <Bundles me={me} />
  if (segs.length === 1) return <Bundle key={segs[0]} slug={segs[0]} path={null} me={me} />
  return <Bundle key={segs[0]} slug={segs[0]} path={segs.slice(1).join('/')} me={me} />
}

// Bundles are the installation's bundles, each one screen.
function Bundles({ me }) {
  const admin = isAdmin(me)
  const [filter, setFilter] = useState('')
  const q = useFetch('/api/admin/bundles')
  // The route answers the list itself, not an envelope around it.
  const list = Array.isArray(q.data) ? q.data : []
  const needle = filter.trim().toLowerCase()
  const matches = list.filter(b => [b.slug, b.title, b.description].some(value => value?.toLowerCase().includes(needle)))
  return (
      <View title="Knowledge bundles">
        <p className="lede">Open a bundle to explore its folders, read notes and review past versions.</p>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        {q.error && <Failure error={q.error} onRetry={q.reload} />}
        {!q.error && !q.data && <Loading what="the bundles" />}
        {q.data && list.length === 0 && (
          <p className="state">
            {admin ? (
              <>
                No bundle yet. <Link to="/tokens">New bundle</Link> makes the first.
              </>
            ) : (
              NO_BASE
            )}
          </p>
        )}
        {q.data && list.length > 0 && (
          <div className="catalogue-list">
            <label className="field">
              Filter bundles
              <input type="search" placeholder="Name, slug or description" value={filter} autoComplete="off" onChange={e => setFilter(e.target.value)} />
            </label>
            <ul className="bundle-list panel">
              {matches.map((b) => (
                <li key={b.slug}>
                  <Link to={`/browse/${enc(b.slug)}`}>
                    <span className="folder-art">{icon('folder')}</span>
                    <span className="bundle-name">{b.title || b.slug}<small>{b.title && b.slug}{b.title && b.description && ' · '}{b.description}</small></span>
                    <span className="bundle-index">{b.concepts}<small>{b.concepts === 1 ? 'concept' : 'concepts'}</small></span>
                    {icon('arrow')}
                  </Link>
                </li>
              ))}
            </ul>
            {matches.length === 0 && <p role="status">No bundles match. <button type="button" className="btn" onClick={() => setFilter('')}>Clear filter</button></p>}
          </div>
        )}
      </View>
  )
}
