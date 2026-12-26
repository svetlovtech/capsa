import { useEffect, useState } from 'react'
import { api } from './api.js'
import { Dialog, Failure, When } from './ui.jsx'
import { caseKeep, caseLine, caseUrl, casesUrl, conceptUrl, conceptsUrl, fileLine, filesOf, headingsOf, previewOf } from './misses-data.js'

// The reviewed set on the Misses screen: a dialog that keeps a case from a row of the list, and the block
// that lists a base's cases with the drop. A case is kept from a logged search: the row of the list carries
// `entry`, the id of its newest ask, and the dialog sends it with the intended file and its section — the
// question, the base, the tool and the mode are the service's to read from the log — and shows exactly what
// will be kept before Save. The dialog reads no page of the log. What is not drawing — the addresses, the
// headings of a file, the picker's list — is in `misses-data.js`.

// KeepCaseDialog keeps one row's case. The file is chosen among the base's concepts, a section among the
// file's headings when it has any; the preview is what will be kept, and Save alone sends it — the row's own
// `entry`, never an id looked for on the log's pages. While the
// save is in flight the dialog stays, locked — Escape and the backdrop do nothing — and a Cancel before
// it keeps nothing. A refusal stays in the dialog with its buttons back. Each read is a state — `reading`
// while it is on its way, what it answers, or the failure as the API gives it, with its read asked again.
export function KeepCaseDialog({ row, onClose, onKept }) {
  const [files, setFiles] = useState('reading')
  // again counts the reads of the concepts and of the headings: a failed one is asked over.
  const [filesAgain, setFilesAgain] = useState(0)
  const [concepts, setConcepts] = useState([])
  const [words, setWords] = useState('')
  const [path, setPath] = useState('')
  // headings is the chosen file's: null while none is chosen, then its reading.
  const [headings, setHeadings] = useState(null)
  const [headingsAgain, setHeadingsAgain] = useState(0)
  const [section, setSection] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)

  useEffect(() => {
    let live = true
    api.get(conceptsUrl(row.bundle)).then(
      (d) => live && (setConcepts(d?.concepts || []), setFiles('ready')),
      (e) => live && setFiles(e || 'failed'),
    )
    return () => {
      live = false
    }
  }, [filesAgain])

  // The headings follow the file; a new file starts with the whole of it.
  useEffect(() => {
    setSection('')
    if (!path) {
      setHeadings(null)
      return
    }
    let live = true
    setHeadings('reading')
    api.get(conceptUrl(row.bundle, path)).then(
      (c) => live && setHeadings(headingsOf(c?.content)),
      (e) => live && setHeadings(e || 'failed'),
    )
    return () => {
      live = false
    }
  }, [path, headingsAgain])

  // A failed read is asked again in place: the dialog need not be reopened nor another file chosen.
  const readFiles = () => {
    setFiles('reading')
    setFilesAgain((n) => n + 1)
  }
  const readHeadings = () => {
    setHeadings('reading')
    setHeadingsAgain((n) => n + 1)
  }

  const shown = filesOf(concepts, words)
  const ready = !!path && row.entry > 0 && Array.isArray(headings)
  const isFailure = (read) => read instanceof Error

  const save = () => {
    setBusy(true)
    setError(null)
    api
      .post('/api/admin/eval/cases', caseKeep(row.entry, path, section))
      .then(onKept, (e) => {
        setBusy(false)
        setError(e)
      })
  }

  return (
    <Dialog
      title="Keep as a regression case"
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy} autoFocus>
            Cancel
          </button>
          <button type="button" className="btn btn-primary" onClick={save} disabled={busy || !ready}>
            Save
          </button>
        </>
      }
    >
      <p className="help">
        The question, the base, the tool and the mode are the log’s. Choose the file that holds the answer the search
        missed; a section narrows it to a heading.
      </p>
      {files === 'reading' && <p className="muted">Reading the base’s concepts…</p>}
      {isFailure(files) && <Failure error={files} onRetry={readFiles} />}
      {files === 'ready' && (
        <>
          <div className="field">
            <label htmlFor="case-file-words">File</label>
            <input
              id="case-file-words"
              type="search"
              value={words}
              placeholder="a path or a title"
              onChange={(event) => {
                setWords(event.target.value)
                setPath('')
              }}
            />
          </div>
          <div className="field">
            <label htmlFor="case-file">{words.trim() ? `${shown.length} concepts` : 'The base’s concepts'}</label>
            <select id="case-file" className="case-picker" size={8} value={path} onChange={(event) => setPath(event.target.value)}>
              <option value="">Choose a file</option>
              {shown.map((c) => (
                <option key={c.path} value={c.path}>
                  {fileLine(c)}
                </option>
              ))}
            </select>
          </div>
        </>
      )}
      {path && (
        <div className="field">
          <label htmlFor="case-section">Section</label>
          {headings === 'reading' && <p className="muted">Reading the file’s headings…</p>}
          {isFailure(headings) && <Failure error={headings} onRetry={readHeadings} />}
          {Array.isArray(headings) && headings.length === 0 && (
            <p className="help">The file has no heading: the case is of the file as a whole.</p>
          )}
          {Array.isArray(headings) && headings.length > 0 && (
            <select id="case-section" className="case-section" value={section} onChange={(event) => setSection(event.target.value)}>
              <option value="">The whole file</option>
              {headings.map((h) => (
                <option key={h} value={h}>
                  {h}
                </option>
              ))}
            </select>
          )}
        </div>
      )}
      {path && Array.isArray(headings) && (
        <dl className="case-preview">
          {previewOf(row, path, section).map((part) => (
            <div key={part.label}>
              <dt>{part.label}</dt>
              <dd>{part.value}</dd>
            </div>
          ))}
        </dl>
      )}
      {error && <Failure error={error} />}
    </Dialog>
  )
}

// EvalCases lists one base's cases — the base chosen among the session's, never one it is not given —
// with the drop: a line says how the last run over the reviewed set found it, and a case that regressed
// says so first. `slug` is the base a keep named, read before the chooser's first; `tick` counts the
// keeps, and the list is read again on either. A drop asks its confirmation on the row, and the list is
// read again when it is answered. Reading, empty and failed are its three states. A base's rows are shown
// under that base alone: another base chosen, they go, and the base's own stand when it answers — a read
// that fails leaves the base without another's rows beside its failure.
export function EvalCases({ slug = '', tick = 0 }) {
  // bases is null while the session's bases are read, the list as they answer, or the failure as the API
  // gives it: a failed read is not a session without a base.
  const [bases, setBases] = useState(null)
  const [basesAgain, setBasesAgain] = useState(0)
  const [chosen, setChosen] = useState('')
  // page is the list as it was read, with the base it was read of.
  const [page, setPage] = useState(null)
  const [error, setError] = useState(null)
  // asked is the row whose drop is confirmed; again reads the list over after a drop.
  const [asked, setAsked] = useState(null)
  const [again, setAgain] = useState(0)
  const base = slug || chosen || bases?.[0]?.slug || ''
  const cases = page?.base === base ? page.cases : null

  useEffect(() => {
    let live = true
    api
      .get('/api/admin/bundles')
      .then((list) => live && setBases(Array.isArray(list) ? list : []), (e) => live && setBases(e || 'failed'))
    return () => {
      live = false
    }
  }, [basesAgain])

  useEffect(() => {
    // Another base: no row of the one before waits for its answer.
    setAsked(null)
    if (!base) return
    let live = true
    setError(null)
    api.get(casesUrl(base)).then(
      (d) => live && setPage({ base, cases: d?.cases || [] }),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [base, tick, again])

  const drop = (c) => {
    api.del(caseUrl(c.id)).then(
      () => {
        setAsked(null)
        setAgain((n) => n + 1)
      },
      (e) => setError(e),
    )
  }

  return (
    <div className="cases" aria-labelledby="search-cases-title">
      <div className="cases-head">
        <h3 id="search-cases-title">Regression cases</h3>
        {bases && bases.length > 1 && (
          <label className="cases-base">
            Bundle
            <select value={base} onChange={(event) => setChosen(event.target.value)}>
              {bases.map((b) => (
                <option key={b.slug} value={b.slug}>
                  {b.slug}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      <p className="help">
        Asked again by <code>capsa eval run --cases &lt;base&gt;</code> before a retrieval change; the run names each case that regressed.
      </p>
      {bases instanceof Error && (
        <Failure
          error={bases}
          onRetry={() => {
            setBases(null)
            setBasesAgain((n) => n + 1)
          }}
        />
      )}
      {error && <Failure error={error} onRetry={() => setAgain((n) => n + 1)} />}
      {Array.isArray(bases) && bases.length === 0 && <p className="muted">No base is given to this session.</p>}
      {base && cases === null && !error && <p className="muted">Reading the cases…</p>}
      {cases !== null && cases.length === 0 && <p className="muted">No regression case of this base yet.</p>}
      {cases !== null && cases.length > 0 && (
        <ol className="case-list">
          {cases.map((c) => (
            <li key={c.id} className="case">
              <span className="case-words">{c.query}</span>
              <span className="miss-meta">
                <span className={c.regressed ? 'case-flag' : ''}>{caseLine(c)}</span>
                <span>{c.path}</span>
                {c.section && <span>{c.section}</span>}
                <span>
                  {c.tool} · {c.mode}
                </span>
                <span>
                  kept <When at={c.kept_at} className="num" />
                </span>
              </span>
              {asked === c.id ? (
                <span className="case-actions">
                  Drop this case?
                  <button type="button" className="btn btn-danger btn-sm" onClick={() => drop(c)} autoFocus>
                    Drop it
                  </button>
                  <button type="button" className="btn btn-quiet btn-sm" onClick={() => setAsked(null)}>
                    Keep
                  </button>
                </span>
              ) : (
                <span className="case-actions">
                  <button type="button" className="btn btn-quiet btn-sm" onClick={() => setAsked(c.id)}>
                    Drop
                  </button>
                </span>
              )}
            </li>
          ))}
        </ol>
      )}
    </div>
  )
}
