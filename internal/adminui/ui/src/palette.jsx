import { useEffect, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { browseTo, isCurrent, statusKind, statusWord } from './reader.jsx'
import { Link } from './router.jsx'
import { Dialog, Failure } from './ui.jsx'
import { findRows, fit, locateConcepts, queryVariants, splitMatch } from './locator.js'
import './palette.css'

// The palette: Ctrl+K, / or «Find…» opens one field over every concept,
// bundle and screen — whatever a page's filter hides (a deprecated concept
// and a task are found; the catalogue's chips hide nothing here). It is the
// third way to a screen and the shortest to a concept (DESIGN.md, «The
// navigation»). What a query finds and in what order is locator.js's; the
// dialog is the browser's own, as every dialog of the console (ui.jsx).

// The index — the bundles and every bundle's concepts — is read at the first
// opening and kept in memory for sixty seconds, and no longer than the page's
// life. Nothing is asked while the palette is closed, and nothing is kept in
// the browser: the recent ones are a list in memory.
const SIXTY_SECONDS = 60000
const RECENT = 5
let index = null
let reading = null
let recent = []

const keyOf = (concept) => `${concept.bundle}/${concept.path}`

// readIndex reads the index — the bundles, then each bundle's concepts,
// whatever their status — and tells `progress` after each bundle. A bundle
// that cannot be read is named in `failed` and the rest answer; a list of
// bundles that cannot be read fails the whole read.
async function readIndex(progress) {
  const at = Date.now()
  const bundles = await api.get('/api/admin/bundles')
  const concepts = []
  const failed = []
  for (const [i, bundle] of bundles.entries()) {
    try {
      const { concepts: list } = await api.get(`/api/admin/bundles/${encodeURIComponent(bundle.slug)}/concepts?include_deprecated=true`)
      for (const c of list || []) {
        concepts.push({ bundle: bundle.slug, path: c.path, type: c.type, title: c.title, description: c.description, status: c.status, current: isCurrent(c.status, c.type), updated_at: c.updated_at })
      }
    } catch {
      failed.push(bundle.slug)
    }
    progress({ done: i + 1, total: bundles.length })
  }
  index = { at, bundles, concepts, failed }
  return index
}

// ensureIndex answers the index: the one kept while it is under sixty seconds
// old, a read in flight's, or a new one — the one kept answering until the
// new one is in. fresh reads again whatever is kept.
function ensureIndex(progress, fresh) {
  if (!fresh && index && Date.now() - index.at < SIXTY_SECONDS) return Promise.resolve(index)
  if (!reading) reading = readIndex(progress).finally(() => {
    reading = null
  })
  return reading
}

// remember puts a concept first among the recent ones.
function remember(concept) {
  const key = keyOf(concept)
  recent = [key, ...recent.filter((k) => k !== key)].slice(0, RECENT)
}

// screensOf is the flat list of the screens: each section's own, found by its
// label and by the task it answers (and by the name its switcher gives it),
// then those beside it, under their section.
function screensOf(sections) {
  return sections.flatMap((section) => [
    { path: section.path, label: section.label, task: section.task, own: true, texts: [section.label, section.task, section.screens?.[0]?.label] },
    ...(section.screens || []).slice(1).map((screen) => ({ path: screen.path, label: screen.label, section: section.label, texts: [screen.label, section.label] })),
  ])
}

// pageOf is what the field shows: nothing typed — the recent ones above the
// rail's seven sections; under two characters — the screens alone; then
// every group to its most.
function pageOf(screens, kept, typed, variants) {
  const bundles = kept?.bundles || []
  const concepts = kept?.concepts || []
  if (!typed) return { recent: recent.map((k) => concepts.find((c) => keyOf(c) === k)).filter(Boolean), screens: screens.filter((s) => s.own).map((item) => ({ item, needles: [] })), bundles: [], concepts: [] }
  const short = typed.length < 2
  return { recent: [], ...fit(findRows(screens, (s) => s.texts, variants), short ? [] : findRows(bundles, (b) => [b.slug, b.title, b.description], variants), short ? [] : locateConcepts(concepts, variants)) }
}

// rowsOfPage is the page's rows in the order the list draws them and the
// keyboard walks them, each with the row of the index it shows (`item`), the
// hit that found it when a query did, and the route it opens.
function rowsOfPage(page) {
  return [
    ...page.recent.map((item) => ({ kind: 'recent', item, hit: null, to: browseTo(item.bundle, item.path) })),
    ...page.screens.map((hit) => ({ kind: 'screen', item: hit.item, hit, to: hit.item.path })),
    ...page.bundles.map((hit) => ({ kind: 'bundle', item: hit.item, hit, to: `/browse/${encodeURIComponent(hit.item.slug)}` })),
    ...page.concepts.map((hit) => ({ kind: 'concept', item: hit.item, hit, to: browseTo(hit.item.bundle, hit.item.path) })),
  ]
}

const GROUPS = [
  ['Recent', 'recent'],
  ['Screens', 'screen'],
  ['Bundles', 'bundle'],
  ['Concepts', 'concept'],
]

// Marked is a text with the matched part marked — a background that reads in
// both themes, never a colour of the text alone.
function Marked({ text, needles }) {
  const parts = needles.length ? splitMatch(text, needles) : null
  if (!parts) return text
  return (
    <>
      {parts[0]}
      <mark className="palette-mark">{parts[1]}</mark>
      {parts[2]}
    </>
  )
}

// Row is one line of the list: a link, as every way to a screen is — its own
// onClick asks the console's leave guard and changes the route — with the
// matched part marked and what stands beside it: a screen's task, a bundle's
// title, a concept's title and its status when it is not current.
function Row({ row, i, at, refs, onActive, onLeave }) {
  const { item, hit } = row
  const needles = hit?.needles || []
  let name
  let note
  if (row.kind === 'screen') {
    name = <Marked text={item.label} needles={needles} />
    note = item.own ? item.task : item.section
  } else {
    name = (
      <span className="mono">
        <Marked text={row.kind === 'bundle' ? item.slug : `${item.bundle}/${item.path}`} needles={needles} />
      </span>
    )
    note = <Marked text={item.title || item.description} needles={needles} />
  }
  // A concept that is not current — deprecated, a task — says its status.
  const stale = (row.kind === 'concept' || row.kind === 'recent') && !item.current
  const tone = stale ? statusKind(item.status, item.type) : ''
  return (
    <Link
      id={`palette-row-${i}`}
      to={row.to}
      ref={(el) => {
        refs[i] = el
      }}
      role="option"
      aria-selected={i === at}
      className="palette-row"
      onClickCapture={() => onLeave(row)}
      onMouseEnter={() => onActive(i)}
    >
      {name}
      <span className="palette-note">{note}</span>
      {stale && <span className={`chip${tone ? ` chip-${tone}` : ''}`}>{statusWord(item.status, item.type)}</span>}
    </Link>
  )
}

export function Palette({ sections, onClose }) {
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  // kept: the index the page holds — the last one read, answered while a
  // new one is read.
  const [kept, setKept] = useState(index)
  const [progress, setProgress] = useState(null)
  const [error, setError] = useState(null)
  const [attempt, setAttempt] = useState(0)
  const field = useRef(null)
  const links = useRef([])

  // The index is read at the opening; a second attempt reads again.
  useEffect(() => {
    let live = true
    setError(null)
    setProgress(null)
    ensureIndex((step) => live && setProgress(step), attempt > 0).then(
      (d) => {
        if (live) {
          setKept(d)
          setProgress(null)
        }
      },
      (e) => {
        if (live) {
          setError(e)
          setProgress(null)
        }
      },
    )
    return () => {
      live = false
    }
  }, [attempt])

  // The focus is in the field: the dialog opens on it, whoever opened it.
  useEffect(() => field.current?.focus(), [])

  const typed = query.trim()
  const variants = useMemo(() => queryVariants(query), [query])
  const screens = useMemo(() => screensOf(sections), [sections])
  const page = useMemo(() => pageOf(screens, kept, typed, variants), [screens, kept, typed, variants])
  const rows = useMemo(() => rowsOfPage(page), [page])
  const at = Math.min(active, Math.max(0, rows.length - 1))

  const groups = []
  for (const [label, kind] of GROUPS) {
    const list = rows.filter((r) => r.kind === kind)
    if (list.length) groups.push({ label, list, from: rows.indexOf(list[0]) })
  }

  // The active row stays in view.
  useEffect(() => {
    document.getElementById(`palette-row-${at}`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [at, rows.length])

  // A choice closes the dialog first — its own return of the focus would
  // take it back to where the palette was opened — and then the link is
  // followed, as every link is: through the leave guard. The route's change
  // puts the focus on the view's heading, as every route change does.
  function leave(row) {
    if (!row) return
    const before = `${window.location.pathname}${window.location.search}`
    if (row.kind === 'concept') remember(row.item)
    onClose()
    requestAnimationFrame(() => {
      if (`${window.location.pathname}${window.location.search}` !== before) document.getElementById('view-title')?.focus()
    })
  }

  // The keyboard in the field: the arrows walk the rows, wrapping; Home and
  // End go to the first and the last; Enter follows the active row — the
  // link's own click. An Enter that ends an IME's composition opens nothing.
  function onKeyDown(event) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return
    const last = rows.length - 1
    if (event.key === 'ArrowDown' && last >= 0) {
      event.preventDefault()
      setActive(at >= last ? 0 : at + 1)
    } else if (event.key === 'ArrowUp' && last >= 0) {
      event.preventDefault()
      setActive(at <= 0 ? last : at - 1)
    } else if (event.key === 'Home' && last >= 0) {
      event.preventDefault()
      setActive(0)
    } else if (event.key === 'End' && last >= 0) {
      event.preventDefault()
      setActive(last)
    } else if (event.key === 'Enter') {
      event.preventDefault()
      links.current[at]?.click()
    }
  }

  const retry = () => setAttempt((n) => n + 1)

  return (
    <Dialog
      title="Find a concept, a bundle or a screen"
      className="palette"
      onClose={onClose}
      actions={
        <>
          <p className="palette-hint">
            <kbd className="kbd">↑</kbd> <kbd className="kbd">↓</kbd> choose · <kbd className="kbd">Enter</kbd> open · <kbd className="kbd">Esc</kbd> close
          </p>
          {rows.length > 0 && <p className="palette-hint num">{rows.length}</p>}
        </>
      }
    >
      <input
        ref={field}
        className="palette-field"
        type="text"
        role="combobox"
        aria-expanded="true"
        aria-controls="palette-list"
        aria-autocomplete="list"
        aria-labelledby="dialog-title"
        aria-activedescendant={rows[at] ? `palette-row-${at}` : undefined}
        autoComplete="off"
        spellCheck={false}
        placeholder="A path, a title or a description — of any bundle; or a screen"
        value={query}
        onChange={(event) => {
          setQuery(event.target.value)
          setActive(0)
        }}
        onKeyDown={onKeyDown}
      />
      <div id="palette-list" role="listbox" aria-labelledby="dialog-title" className="palette-list">
        {groups.map((group, n) => (
          <div key={group.label} role="group" aria-labelledby={`palette-group-${n}`}>
            <p id={`palette-group-${n}`} className="palette-group">
              {group.label}
            </p>
            {group.list.map((row, i) => (
              <Row key={row.to} row={row} i={group.from + i} at={at} refs={links.current} onActive={setActive} onLeave={leave} />
            ))}
          </div>
        ))}
        {error && <Failure error={error} onRetry={retry} />}
        {progress && (
          <p className="palette-status" role="status">
            Reading {progress.total ? `${progress.done} of ${progress.total}` : 'the'} bundles…
          </p>
        )}
        {!progress && kept?.failed?.length > 0 && (
          <p className="palette-status">
            Could not read {kept.failed.join(', ')}.
            <button type="button" className="btn btn-quiet btn-sm" onClick={retry}>
              Try again
            </button>
          </p>
        )}
        {typed && rows.length === 0 && !error && !progress && (
          <p className="palette-status">
            Nothing found for «{typed}».
          </p>
        )}
      </div>
    </Dialog>
  )
}
