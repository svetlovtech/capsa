// Notes: the episode log is the screen — a note's text on its row, a window,
// an actor, the tick on the row and the outcome in words. Routes: /queue
// (every bundle: how many wait, and the bundles) and /queue/<slug> (the log
// under a bar, «Nearby» — the groups by likeness with their candidates, as
// memory_inbox answers an agent — and the mark).
//
// The console consolidates nothing: a concept written from an episode is the
// agent's work, and the screen says so. A person reads, and clears junk with
// the mark. Every string of the API is a text node; nothing here reaches for
// an HTML sink.
// memory_put with derived_from. The funnel between the head and the list
// counts the queue — what waits, by age, and what came out of it, by outcome
// and by day — from GET …/episodes/funnel: identifiers and counters only.
import { Fragment, useEffect, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { browseTo } from './reader.jsx'
import { Alert, Dialog, Failure, Loading, View } from './ui.jsx'
import './queue.css'

const enc = (s) => encodeURIComponent(s)
const apiBase = (slug) => `/api/admin/bundles/${enc(slug)}`
const PAGE = 50
const LOG = 50
// An episode is at most 64 KiB (Remember's bound): asked for whole.
const WHOLE = 65536

// OUTCOMES is what a mark can say, in the design's words — the label on the
// radio, a line of help for a person deciding, the outcome in words on a
// marked row (said), what the mark's dialog says (lead) and what else the
// outcome names (input).
const OUTCOMES = [
  { value: 'applied', label: 'Written into a concept', said: 'Written into a concept', lead: 'They leave the queue, listed as written into the concepts named.', input: 'Concept paths', help: 'the concepts written for these notes: their paths, separated by commas' },
  { value: 'noop', label: 'No change', said: 'No change — junk, or already said', lead: 'They leave the queue and are listed as no change. The notes stay, and nothing else changes.', input: null, help: 'junk, or what a concept says already' },
  { value: 'review', label: 'Review', said: 'Review — a person should read it', lead: 'They leave the queue, listed as review, with the task named.', input: 'Review task', help: 'a person should read it: the path of the task that holds them' },
]

// AGES is the service's four classes of age, in the order the funnel draws
// them; days is the class in words for a person, label the short one under a
// column. STACK is the outcomes from the top of a day's column down.
const AGES = [
  { age: 'under_a_day', label: 'under a day', days: 'less than a day old' },
  { age: 'day_to_week', label: 'a day to a week', days: 'one to seven days old' },
  { age: 'week_to_month', label: 'a week to a month', days: 'seven to thirty days old' },
  { age: 'over_a_month', label: 'over a month', days: 'thirty days old or more' },
]
const STACK = ['review', 'noop', 'applied']

const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')
const pct = (n, of) => (of ? `${Math.round((100 * n) / of)}%` : '—')

// when is a time of the API as a line of a table: ISO, UTC, to the minute.
function when(t) {
  const d = t instanceof Date ? t : new Date(t)
  return Number.isNaN(d.getTime()) ? String(t ?? '—') : d.toISOString().slice(0, 16).replace('T', ' ') + ' UTC'
}

// age is how long ago a time was, in words, to the larger unit.
function age(t) {
  const ms = Date.now() - new Date(t).getTime()
  if (!Number.isFinite(ms) || ms < 45000) return 'just now'
  const units = [
    [86400000, 'day'],
    [3600000, 'hour'],
    [60000, 'minute'],
  ]
  for (const [size, name] of units) {
    if (ms >= size) {
      const n = Math.round(ms / size)
      return `${n} ${name}${n === 1 ? '' : 's'} ago`
    }
  }
  return 'just now'
}

// ageClass is the service's four classes, on the client's clock: the first
// class an episode's age is under — a day, a week, a month — and the last
// takes every age. It filters the page the inbox answered; the counts
// above it are the server's.
function ageClass(t) {
  const ms = Date.now() - new Date(t).getTime()
  if (!Number.isFinite(ms) || ms < 86400000) return 'under_a_day'
  if (ms < 7 * 86400000) return 'day_to_week'
  if (ms < 30 * 86400000) return 'week_to_month'
  return 'over_a_month'
}

// useFetch reads one route into state: data, error, and a reload. key is
// what makes the same route read again (a write the screen made). keep holds
// the last answer on the screen while the route is read again — a bar's
// filter moved — and busy says so; without it the screen waits as before.
function useFetch(url, key, keep = false) {
  const [data, setData] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!url) return
    let live = true
    if (!keep) {
      setData(null)
      setError(null)
    }
    setBusy(true)
    api.get(url).then(
      (d) => {
        if (!live) return
        setData(d)
        setError(null)
        setBusy(false)
      },
      (e) => {
        if (!live) return
        setError(e)
        setBusy(false)
      },
    )
    return () => {
      live = false
    }
  }, [url, key, tick])
  return { data, error, busy, reload: () => setTick((n) => n + 1) }
}

// QueueHead is /queue: how many episodes wait over every bundle, and the
// bundles — a bundle's own count and age are on its queue. The figure is
// /status's, the installation's.
function QueueHead() {
  const status = useFetch('/api/admin/status', 0)
  const bundles = useFetch('/api/admin/bundles', 0)
  if ((!status.data && !status.error) || (!bundles.data && !bundles.error)) {
    return (
      <View title="Queue">
        <Loading what="the queue" />
      </View>
    )
  }
  const waiting = status.data?.episodes_waiting
  const rows = Array.isArray(bundles.data) ? bundles.data : []
  return (
    <View title="Queue">
      <p className="lede">
        {status.data &&
          (waiting > 0
            ? `${count(waiting)} episode${waiting === 1 ? '' : 's'} wait${waiting === 1 ? 's' : ''} to be consolidated, over every bundle.`
            : 'Nothing waits to be consolidated, over every bundle.')}
      </p>
      <p className="help">The console consolidates nothing: a concept written from an episode is the agent&apos;s work. A person reads the queue, and clears junk with the mark.</p>
      {status.error && <Failure error={status.error} onRetry={status.reload} />}
      {bundles.error && (
        <Failure error={bundles.error} onRetry={bundles.reload}>
          <p>
            The bundles were not answered; a bundle&apos;s queue is at <code>/queue/&lt;slug&gt;</code>.
          </p>
        </Failure>
      )}
      <h2>Bundles</h2>
      {bundles.data && rows.length === 0 && (
        <p className="state">
          No bundle yet. <Link to="/browse">Browse</Link> makes one; agents add episodes to it through <span className="mono">memory_remember</span>.
        </p>
      )}
      {rows.length > 0 && (
        <ul className="queue-bundles">
          {rows.map((b) => (
            <li key={b.slug}>
              <Link to={`/queue/${enc(b.slug)}`} className="mono">
                {b.slug}
              </Link>
              <span>
                {b.title || '—'} · {count(b.concepts)} concepts
              </span>
            </li>
          ))}
        </ul>
      )}
    </View>
  )
}

// BundleQueue is /queue/<slug> — Notes: the episode log is the screen. Under
// the head (how many wait, the oldest since when) and the funnel's two
// figures, a bar — a window, an actor, a text, «waiting only» — and the log:
// a row a note with its text on the row, the tick on the same row, a marked
// note with its outcome in words and the concept the mark named. The bar
// asks the server: a window, an actor, a text and «waiting only» go to the
// log's route, which answers the page and how many notes the same filters
// match — the page filters nothing of its own but the funnel's outcome.
// Below, «Nearby» — the groups by likeness with their candidates when a
// provider makes them, by time without — and the mark: three outcomes with a
// line of help. The whole of a note is in the dialog, from the row itself.
function BundleQueue({ slug }) {
  const [limit, setLimit] = useState(LOG)
  const [revision, setRevision] = useState(0)
  const inbox = useFetch(`${apiBase(slug)}/episodes/inbox?limit=${PAGE}`, revision)
  // window is the bar's window as the route takes it: its start fixed when
  // it was chosen (a start that moved with the clock would read again on
  // every render).
  const [window, setWindow] = useState({ days: 0, at: 0 }) // 0 days: every time
  const [actor, setActor] = useState('') // '': every actor
  const [text, setText] = useState('')
  const [words, setWords] = useState('') // the text asked of the server, after a pause in typing
  const [waitingOnly, setWaitingOnly] = useState(true)
  const query = new URLSearchParams({ limit: String(limit), waiting: String(waitingOnly) })
  if (window.days) query.set('since', new Date(window.at - window.days * 86400000).toISOString())
  if (actor) query.set('actor', actor)
  if (words) query.set('q', words)
  const log = useFetch(`${apiBase(slug)}/episodes?${query}`, revision, true)
  const funnel = useFetch(`${apiBase(slug)}/episodes/funnel`, revision)
  const [open, setOpen] = useState(null) // the episode open in the dialog
  const [notice, setNotice] = useState(null) // what the last mark did
  const [ticked, setTicked] = useState(() => [])
  const [ageFilter, setAgeFilter] = useState(null) // a class of age: Nearby keeps its episodes alone
  const [logFilter, setLogFilter] = useState(null) // an outcome: the log keeps its rows alone
  const reload = () => setRevision((n) => n + 1)
  useEffect(() => {
    const t = setTimeout(() => setWords(text.trim()), 250)
    return () => clearTimeout(t)
  }, [text])

  // An answer belongs to the bundle it names: under another slug the screen
  // waits, as on a first read.
  const entry = log.data?.bundle === slug ? log.data : null
  if ((!entry && !log.error) || (!inbox.data && !inbox.error)) {
    return (
      <View title={`Notes · ${slug}`}>
        <Loading what={`the notes of ${slug}`} />
      </View>
    )
  }
  const page = inbox.data
  const every = entry?.episodes || []
  // The actors offered are those of the notes on the screen — the inbox's
  // and, while the bar names none, the log's — and the one chosen, so the
  // list keeps it while the route answers its notes alone.
  const actors = [...new Set([...(page?.episodes || []).map((e) => e.actor), ...(actor ? [] : every.map((e) => e.actor)), actor])].filter(Boolean).sort()
  const windowDays = window.days
  // The funnel's outcome keeps rows of the page: the one filter left here.
  const rows = logFilter ? every.filter((e) => e.outcome === logFilter) : every
  const waiting = every.filter((e) => !e.outcome)
  const live = ticked.filter((id) => waiting.some((e) => e.id === id))
  const item = (id) => page?.episodes?.find((e) => e.id === id)
  const candidate = (path) => page?.candidates?.find((c) => c.path === path)
  const inClass = (e) => !ageFilter || ageClass(e.happened_at) === ageFilter
  const ageWords = AGES.find((c) => c.age === ageFilter)?.days
  const windowWords = WINDOWS.find((w) => w.days === windowDays)?.label.toLowerCase()
  // asked is what the bar asks of the server, in words — the sentence of the
  // page and of its empty state.
  const asked = [windowWords, actor, words && `«${words}»`, waitingOnly && 'waiting only'].filter(Boolean)
  const outcomeWords = OUTCOMES.find((o) => o.value === logFilter)?.said
  // total is the server's: how many notes the bar's filters match, without
  // the limit.
  const total = typeof entry?.total === 'number' ? entry.total : every.length
  // An empty page is one of three: the bundle has no note (nothing is asked),
  // nothing waits («waiting only» alone is asked), or the bar's other filters
  // match nothing — each says its own sentence.
  const noNote = every.length === 0 && asked.length === 0
  const none = every.length === 0 && asked.length === 1 && asked[0] === 'waiting only'

  // marked is what a mark did: an alert with the counts, then the pages are
  // read again.
  function marked(out) {
    const n = (out.marked || []).length
    const already = (out.already || []).length
    setNotice(
      <>
        Marked {count(n)} note{n === 1 ? '' : 's'} as {(OUTCOMES.find((o) => o.value === out.outcome) || OUTCOMES[0]).said}.{' '}
        {already > 0 ? `${count(already)} were marked already.` : `${count(out.remaining)} still waiting.`}
      </>,
    )
    setTicked([])
    reload()
  }

  function toggle(id, on) {
    setTicked((t) => (on ? [...t, id] : t.filter((x) => x !== id)))
  }

  const groups = page?.mode === 'time' || !page ? null : page

  return (
    <View title={`Notes · ${slug}`}>
      <p className="lede">
        <Link to="/queue">Notes</Link> › <span className="mono">{slug}</span>
      </p>
      {inbox.error && (
        <Failure error={inbox.error} onRetry={inbox.reload}>
          <p>The queue of this bundle was not answered: how many wait and the groups by likeness are not here.</p>
        </Failure>
      )}
      {notice && <Alert tone="info">{notice}</Alert>}
      {page && (
        <div className="queue-head">
          <p className="queue-figures">
            {page.remaining > 0 ? (
              <>
                <span className="num queue-value">{count(page.remaining)}</span> note{page.remaining === 1 ? '' : 's'} wait{page.remaining === 1 ? 's' : ''}
                {page.oldest_at ? (
                  <>
                    , the oldest <span className="num" title={when(page.oldest_at)}>{age(page.oldest_at)}</span>
                  </>
                ) : null}
                .
              </>
            ) : (
              'Nothing waits in this bundle.'
            )}
          </p>
        </div>
      )}
      <Funnel read={funnel} ageFilter={ageFilter} onAge={setAgeFilter} logFilter={logFilter} onOutcome={setLogFilter} />

      {log.error && (
        <Failure error={log.error} onRetry={log.reload}>
          <p>The notes of this bundle were not answered.</p>
        </Failure>
      )}
      {entry && (
        <>
          <section className="notes-block" aria-labelledby="notes-h" aria-busy={log.busy}>
            <div className="notes-bar">
              <h2 id="notes-h">The notes</h2>
              <div className="notes-controls">
                <label className="bar-field">
                  <span>Window</span>
                  <select value={windowDays} onChange={(e) => setWindow({ days: Number(e.target.value), at: Date.now() })}>
                    {WINDOWS.map((w) => (
                      <option key={w.days} value={w.days}>
                        {w.label}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="bar-field">
                  <span>Actor</span>
                  <select value={actor} onChange={(e) => setActor(e.target.value)}>
                    <option value="">Every actor</option>
                    {actors.map((a) => (
                      <option key={a} value={a}>
                        {a}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="bar-field bar-text">
                  <span>Text</span>
                  <input type="search" autoComplete="off" placeholder="words of the note" value={text} onChange={(e) => setText(e.target.value)} />
                </label>
                <label className="bar-check">
                  <input type="checkbox" checked={waitingOnly} onChange={(e) => setWaitingOnly(e.target.checked)} />
                  <span>waiting only</span>
                </label>
              </div>
            </div>
            <p className="help" role="status">
              {noNote
                ? `No note yet in ${slug}.`
                : none
                  ? `No note of ${slug} waits.`
                  : total === 0
                    ? `No note of ${slug} is ${asked.join(' · ')}.`
                  : `${total > every.length ? `The newest ${count(every.length)} of ${count(total)} notes` : `${count(total) === 1 ? 'The one note' : `All ${count(total)} notes`}, the newest first`}${asked.length > 0 ? `: ${asked.join(' · ')}` : ''}.`}
              {!waitingOnly && waiting.length > 0 ? ` ${count(waiting.length)} of this page wait.` : ''}
              {logFilter ? ` The funnel keeps this page's rows marked ${outcomeWords}: ${count(rows.length)}.` : ''}
            </p>
            {rows.length === 0 ? (
              <p className="state">
                {noNote ? (
                  <>
                    No note yet in this bundle. Agents add notes through <span className="mono">memory_remember</span>; they are listed here until an agent or a person marks them.
                  </>
                ) : none ? (
                  <>
                    Nothing waits in this bundle: every note is marked.{' '}
                    <button type="button" className="btn btn-quiet btn-sm" onClick={() => setWaitingOnly(false)}>
                      Every note
                    </button>
                  </>
                ) : every.length === 0 ? (
                  <>
                    Nothing in {slug} is {asked.join(', ')}. An older note is found by widening the window; another actor&apos;s, or another wording, by the bar.
                    <button type="button" className="btn btn-quiet btn-sm" onClick={() => {
                      setWindow({ days: 0, at: 0 })
                      setActor('')
                      setText('')
                      setWords('')
                      setWaitingOnly(false)
                      setLogFilter(null)
                    }}>
                      Every note
                    </button>
                  </>
                ) : (
                  <>No note of this page is marked {outcomeWords}.</>
                )}
              </p>
            ) : (
              <ul className="notes">
                {rows.map((e) => (
                  <NoteRow key={e.id} slug={slug} note={e} ticked={live.includes(e.id)} onTick={toggle} onOpen={setOpen} />
                ))}
              </ul>
            )}
            {total > every.length && limit < MOST && (
              <p className="state-actions">
                <button type="button" className="btn btn-quiet" onClick={() => setLimit(MOST)}>
                  More — the newest {count(MOST)} of {count(total)}
                </button>
              </p>
            )}
            {limit === MOST && total > every.length && (
              <p className="help">
                The newest {count(every.length)} of {count(total)} are on this page, the most the log&apos;s route answers; an older note is found by a narrower window, an actor or a text.
              </p>
            )}
          </section>
          <MarkBar slug={slug} waiting={waiting} ticked={live} onTick={toggle} onMarked={marked} />
        </>
      )}

      {page && page.episodes.length > 0 && (
        <details className="nearby" open={Boolean(groups)}>
          <summary>Nearby — the notes by likeness, with candidates</summary>
          {groups === null ? (
            <p className="help">
              By time, without candidates: {page.fallback_reason || 'no embedding provider answered'}. The notes are in the order they came.
            </p>
          ) : (
            <ol className="groups">
              {page.clusters.map((group, k) => {
                const items = group.episodes.map(item).filter(Boolean).filter(inClass)
                return (
                  <li key={group.episodes[0]} className="group">
                    <h3 className="group-title">
                      <span className="num">{k + 1}</span> · {items.length} note{items.length === 1 ? '' : 's'}
                      {group.suggest && (
                        <>
                          {' '}
                          · <span className="chip chip-source">{group.suggest}</span> <span className="heuristic">heuristic</span>
                        </>
                      )}
                    </h3>
                    <ul className="group-episodes">
                      {items.map((e) => (
                        <li key={e.id}>
                          <NearbyNote item={e} onOpen={setOpen} />
                        </li>
                      ))}
                    </ul>
                    {items.length > 0 &&
                      (group.candidates.length === 0 ? (
                        <p className="help">No concept of the bundle is near: a new concept, if anything.</p>
                      ) : (
                        <ol className="candidates">
                          {group.candidates.map((path, i) => {
                            const c = candidate(path)
                            return c ? (
                              <li key={path} className="candidate">
                                <span className="num candidate-score">
                                  {i === 0 ? 'best' : ''} {typeof c.score === 'number' ? c.score.toFixed(3) : '—'}
                                </span>
                                <div className="candidate-body">
                                  <Link className="mono" to={browseTo(slug, c.path)}>
                                    {c.path}
                                  </Link>
                                  {c.title && <span className="candidate-title">{c.title}</span>}
                                  {c.heading && <p className="candidate-heading">{c.heading}</p>}
                                  <p className="candidate-excerpt">{c.excerpt}</p>
                                </div>
                              </li>
                            ) : null
                          })}
                        </ol>
                      ))}
                  </li>
                )
              })}
            </ol>
          )}
        </details>
      )}
      {open && <NoteDialog key={open.id} slug={slug} note={open} onClose={() => setOpen(null)} />}
    </View>
  )
}

// WINDOWS is the bar's window, in days: 0 is every time.
const WINDOWS = [
  { days: 1, label: 'A day' },
  { days: 7, label: 'A week' },
  { days: 30, label: 'A month' },
  { days: 0, label: 'All' },
]
// MOST is the most the route answers (its limit is 200 at the most).
const MOST = 200

// NoteRow is one note of the log: the tick on the row (a waiting note
// alone), then its age, its actor, its state in words — waiting, or the
// outcome and the concepts that cite it — and its text, two lines, the whole
// one click away in the dialog. The row is a button with its text on it.
function NoteRow({ slug, note: e, ticked, onTick, onOpen }) {
  const isWaiting = !e.outcome
  const out = OUTCOMES.find((o) => o.value === e.outcome)
  // said is a marked note's outcome in words; named is the concept the mark
  // itself named — the paths of an applied mark, the task of a review — and,
  // failing that, the concepts that cite it (cited_by); an applied mark that
  // names none says so.
  const said = !isWaiting && out ? `${e.outcome === 'applied' ? '✓ ' : e.outcome === 'review' ? '? ' : ''}${out.said}` : ''
  const named = e.paths?.length ? e.paths.join(', ') : e.task ? e.task : ''
  const became = named || (e.cited_by?.length ? `cited by ${e.cited_by.join(', ')}` : e.outcome === 'applied' ? 'the concept is not named on this row' : '')
  return (
    <li className={`note-row${isWaiting ? '' : ' note-marked'}`}>
      <span className="note-tick">
        {isWaiting && <input type="checkbox" aria-label={`Select note #${count(e.id)}`} checked={ticked} onChange={(ev) => onTick(e.id, ev.target.checked)} />}
      </span>
      <button type="button" className="note-main" onClick={() => onOpen(e)} aria-label={`Open note #${count(e.id)} whole`}>
        <span className="note-meta">
          <span className="note-age num" title={when(e.happened_at)}>
            {age(e.happened_at)}
          </span>
          <span className="note-actor">{e.actor || '—'}</span>
        </span>
        <span className="note-text">
          {said && (
            <span className="note-done">
              {said}
              {became && ` · ${became}`}
            </span>
          )}
          {said && ' · '}
          {e.content}
        </span>
      </button>
    </li>
  )
}

// NearbyNote is a waiting note under Nearby: a button with its text on it.
function NearbyNote({ item: e, onOpen }) {
  const line = (e.text || '').split('\n')[0] || `#${count(e.id)}`
  return (
    <button type="button" className="episode" onClick={() => onOpen({ id: e.id, content: e.text, actor: e.actor, happened_at: e.happened_at, cited_by: e.cited_by })}>
      <span className="num">#{count(e.id)}</span>
      <span>{e.actor || '—'}</span>
      <span className="num">{age(e.happened_at)}</span>
      <span className="episode-line">{line}</span>
    </button>
  )
}

// NoteDialog opens one note whole — the text the row carries (an episode is
// at most 64 KiB, asked for whole by the log) — who, when, the concepts that
// cite it; a waiting one is asked its neighbours by the inbox's route.
function NoteDialog({ slug, note, onClose }) {
  const ep = useFetch(note.outcome ? null : `${apiBase(slug)}/episodes/${note.id}?limit=${WHOLE}`, 0)
  const data = ep.data
  return (
    <Dialog
      title={`Note #${count(note.id)}`}
      onClose={onClose}
      actions={
        <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus>
          Close
        </button>
      }
    >
      <dl className="episode-facts">
        <dt>Actor</dt>
        <dd className="mono">{note.actor || '—'}</dd>
        <dt>Happened</dt>
        <dd className="num" title={when(note.happened_at)}>
          {age(note.happened_at)}
        </dd>
        <dt>State</dt>
        <dd>
          {note.outcome ? OUTCOMES.find((o) => o.value === note.outcome)?.said || note.outcome : 'waiting'}
          {note.consolidated_at && ` · marked ${age(note.consolidated_at)}`}
        </dd>
        {data?.related?.length > 0 && (
          <>
            <dt>Near</dt>
            <dd className="episode-near">
              {data.related.map((r, i) => (
                <span key={r.id} className="nowrap">
                  {i > 0 && ', '}#{count(r.id)} <span className="num">{typeof r.score === 'number' ? r.score.toFixed(2) : ''}</span>
                </span>
              ))}
            </dd>
          </>
        )}
        {note.paths?.length > 0 && (
          <>
            <dt>Written into</dt>
            <dd>
              {note.paths.map((path, i) => (
                <span key={path} className="nowrap">
                  {i > 0 && ', '}
                  <Link className="mono" to={browseTo(slug, path)}>
                    {path}
                  </Link>
                </span>
              ))}
            </dd>
          </>
        )}
        {note.task && (
          <>
            <dt>Review task</dt>
            <dd className="mono">{note.task}</dd>
          </>
        )}
        {note.cited_by?.length > 0 && (
          <>
            <dt>Cited by</dt>
            <dd>
              {note.cited_by.map((path, i) => (
                <span key={path} className="nowrap">
                  {i > 0 && ', '}
                  <Link className="mono" to={browseTo(slug, path)}>
                    {path}
                  </Link>
                </span>
              ))}
            </dd>
          </>
        )}
      </dl>
      <pre className="episode-text">{note.content}</pre>
      {!note.outcome && !data && ep.error && (
        <p className="help">The note&apos;s neighbours were not answered; the note itself is whole above.</p>
      )}
    </Dialog>
  )
}

// MarkBar is how a person clears the queue: the notes ticked on their rows,
// and the outcome as three radios, each with a line of help — written into a
// concept (the paths are named), no change (junk, or already said), review (a
// person should read it). One question per decision: the dialog asks before
// the mark, the answer is an alert with the counts. A refused mark stays in
// the dialog with its reason, and the form keeps what was typed.
function MarkBar({ slug, waiting, ticked, onTick, onMarked }) {
  const [outcome, setOutcome] = useState('noop')
  const [names, setNames] = useState('')
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const current = OUTCOMES.find((o) => o.value === outcome) || OUTCOMES[0]

  function close() {
    if (busy) return
    setAsking(false)
    setError(null)
  }

  async function mark() {
    setBusy(true)
    setError(null)
    try {
      const out = await api.post(`${apiBase(slug)}/episodes/consolidate`, {
        episodes: ticked,
        outcome: current.value,
        paths: current.value === 'applied' ? names.split(',').map((p) => p.trim()).filter(Boolean) : [],
        task: current.value === 'review' ? names.trim() : '',
      })
      setAsking(false)
      onMarked({ ...out, outcome: current.value })
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <div className="mark-bar" role="group" aria-label="Mark waiting notes">
      <p className="mark-lead num">
        <strong>{count(ticked.length)} selected</strong> of {count(waiting.length)} waiting
        <button type="button" className="btn btn-quiet btn-sm" disabled={waiting.length === 0} onClick={() => waiting.forEach((e) => onTick(e.id, ticked.length !== waiting.length))}>
          {ticked.length === waiting.length && waiting.length > 0 ? 'Clear the lot' : 'Select all waiting'}
        </button>
      </p>
      <fieldset className="mark-outcomes">
        <legend>Mark selected as</legend>
        {OUTCOMES.map((o) => (
          <label key={o.value} className={`mark-option${current.value === o.value ? ' mark-on' : ''}`}>
            <input type="radio" name="queue-outcome" value={o.value} checked={current.value === o.value} onChange={() => setOutcome(o.value)} />
            <span className="mark-label">{o.label}</span>
            <span className="help" id={`queue-outcome-${o.value}-help`}>
              {o.help}
            </span>
          </label>
        ))}
      </fieldset>
      {current.input && (
        <div className="field">
          <label htmlFor="queue-names">{current.input}</label>
          <input id="queue-names" type="text" className="mono" autoComplete="off" spellCheck="false" placeholder="notes/deploy, runbooks/rollback" value={names} onChange={(e) => setNames(e.target.value)} />
        </div>
      )}
      <p className="state-actions">
        <button type="button" className="btn" disabled={ticked.length === 0} onClick={() => setAsking(true)}>
          Mark
        </button>
      </p>
      {asking && (
        <Dialog
          title={`Mark ${count(ticked.length)} note${ticked.length === 1 ? '' : 's'}`}
          onClose={close}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={close} autoFocus>
                Keep them waiting
              </button>
              <button type="button" className="btn btn-primary" onClick={mark} disabled={busy}>
                Mark
              </button>
            </>
          }
        >
          <p>{current.lead}</p>
          <p className="help">
            The mark is <span className="mono">memory_consolidate</span> through the admin route, audited under your name. It changes no concept, and the notes stay.
          </p>
          {error && (
            <Failure error={error}>
              <p>
                {error.status === 400
                  ? 'capsa refused the mark: the outcome names something that is not there, or names nothing. Close this and name the paths or the task, or choose another outcome.'
                  : error.status === 404
                    ? 'A note is not waiting in this bundle any more — an agent may have marked it. Close this: the log is read again.'
                    : 'Nothing was marked. Close this and try again.'}
              </p>
            </Failure>
          )}
        </Dialog>
      )}
    </div>
  )
}


// Funnel is the queue counted, between the head and the list: what waits, by
// age, as four columns — the count as the height, on a linear scale, since
// the four are shares of one whole — and, beside them, what came out of the
// queue a day, as a stacked row: a segment an outcome, a day's height on a
// square-root scale (one busy day would flatten the rest). The line above
// names the two figures: how long the oldest has waited, and what share of
// what came out went to review. A pointer over a mark names its count. A
// column keeps, in the list under it, the episodes of its class of age; a
// segment — or its key — keeps, in the episode log, the rows of its outcome:
// both filter what the page already holds, with no request. The tables under
// it are the same numbers, and a keyboard reaches them.
function Funnel({ read, ageFilter, onAge, logFilter, onOutcome }) {
  if (read.error) {
    return (
      <Failure error={read.error} onRetry={read.reload}>
        <p>The queue was not counted; the lists below are what the inbox and the log answered.</p>
      </Failure>
    )
  }
  const f = read.data
  if (!f) return null
  const said = { noop: 'nothing to add', applied: 'written into concepts', review: 'sent to review' }
  const counted = new Map((Array.isArray(f.ages) ? f.ages : []).map((a) => [a.age, a.count || 0]))
  const classes = AGES.map((c) => ({ ...c, n: counted.get(c.age) || 0 }))
  const peak = Math.max(1, ...classes.map((c) => c.n))
  const outcomes = f.outcomes && typeof f.outcomes === 'object' ? f.outcomes : {}
  const cameOut = OUTCOMES.reduce((sum, o) => sum + (outcomes[o.value] || 0), 0)
  const days = Array.isArray(f.days) ? f.days : []
  const peakDay = Math.max(1, ...days.map((d) => d.total || 0))
  const window = `${count(days.length)} day${days.length === 1 ? '' : 's'}`
  let namedMonth = null // the month of the last day the axis named
  return (
    <section className="funnel" aria-labelledby="queue-funnel-h">
      <h2 id="queue-funnel-h">What waits, how old — and what came out of it</h2>
      <p className="funnel-lede">
        {cameOut > 0 ? (
          <>
            Of the <span className="num">{count(cameOut)}</span> episode{cameOut === 1 ? '' : 's'} that came out in the last {window},{' '}
            <strong>{pct(outcomes.review, cameOut)}</strong> went to review.
          </>
        ) : (
          <>Nothing came out of the queue in the last {window}.</>
        )}
      </p>
      <div className="funnel-line">
        <span className="funnel-line-part">
          <span className="funnel-line-name">By age:</span>{' '}
          {classes.map((cl) => {
            const on = ageFilter === cl.age
            return (
              <button
                key={cl.age}
                type="button"
                className={`funnel-key${on ? ' funnel-on' : ''}`}
                aria-pressed={on}
                title={`${cl.days}: ${count(cl.n)} of ${count(f.waiting)} waiting`}
                onClick={() => onAge(on ? null : cl.age)}
              >
                <span className="num">{count(cl.n)}</span> {cl.label}
              </button>
            )
          })}
        </span>
        <span className="funnel-line-part">
          <span className="funnel-line-name">Out in {window}:</span>{' '}
          {OUTCOMES.map((o) => {
            const on = logFilter === o.value
            return (
              <button key={o.value} type="button" className={`funnel-key${on ? ' funnel-on' : ''}`} aria-pressed={on} onClick={() => onOutcome(on ? null : o.value)}>
                <span className={`funnel-swatch funnel-${o.value}`} aria-hidden="true" />
                <span className="num">{count(outcomes[o.value] || 0)}</span> {o.said}
              </button>
            )
          })}
        </span>
      </div>
      <details className="funnel-tables">
        <summary>The same numbers as charts and tables</summary>
      <div className="funnel-figure">
        <div className="funnel-part">
          <h3>What waits, by age</h3>
          <div className="funnel-ages" role="group" aria-label={`Waiting episodes by age: ${count(f.waiting)} in all`}>
            {classes.map((c) => {
              const on = ageFilter === c.age
              return (
                <button
                  key={c.age}
                  type="button"
                  className={`funnel-age${on ? ' funnel-on' : ''}`}
                  aria-pressed={on}
                  title={`${c.days}: ${count(c.n)} of ${count(f.waiting)} waiting, ${pct(c.n, f.waiting)}`}
                  onClick={() => onAge(on ? null : c.age)}
                >
                  <span className="funnel-age-plot" aria-hidden="true">
                    <span className={`funnel-age-bar${c.n ? '' : ' funnel-zero'}`} style={{ '--h': `${((100 * c.n) / peak).toFixed(1)}%` }} />
                  </span>
                  <span className="funnel-age-label">
                    <span className="num">{count(c.n)}</span>
                    {c.label}
                  </span>
                </button>
              )
            })}
          </div>
          <p className="help">A column a class of age, its height the count. Choose one to keep, in the list below, the episodes of that age.</p>
        </div>
        <div className="funnel-part">
          <h3>What came out, a day</h3>
          <div
            className="funnel-days"
            role="img"
            aria-label={`What came out of the queue a day over the last ${window}, in UTC: ${count(cameOut)} episodes in all — ${OUTCOMES.map((o) => `${count(outcomes[o.value] || 0)} ${said[o.value]}`).join(', ')}`}
          >
            {days.map((d, i) => {
              // Every fifth day and the last are named; the first and the
              // first named day of a month carry the month, the rest the day
              // alone — a column is narrower than a date.
              const named = i % 5 === 0 || i === days.length - 1
              const month = d.day.slice(5, 7)
              const withMonth = named && month !== namedMonth
              if (named) namedMonth = month
              return (
                <Fragment key={d.day}>
                  <span className="funnel-day">
                    <span className="funnel-day-plot" style={{ '--h': `${(Math.sqrt((d.total || 0) / peakDay) * 100).toFixed(1)}%` }}>
                      {STACK.map((name) => {
                        const n = d.outcomes?.[name] || 0
                        return n ? (
                          <span key={name} className={`funnel-seg funnel-${name}`} style={{ flexGrow: n }} title={`${d.day}: ${count(n)} ${said[name]}`} onClick={() => onOutcome(name)} />
                        ) : null
                      })}
                    </span>
                  </span>
                  <span className="funnel-axis" aria-hidden="true">
                    {named ? d.day.slice(withMonth ? 5 : 8) : ''}
                  </span>
                </Fragment>
              )
            })}
          </div>
          <div className="funnel-legend" role="group" aria-label="What came out, by outcome: a key keeps, in the episode log, the rows of that outcome">
            {OUTCOMES.map((o) => {
              const on = logFilter === o.value
              return (
                <button key={o.value} type="button" className={`funnel-key${on ? ' funnel-on' : ''}`} aria-pressed={on} onClick={() => onOutcome(on ? null : o.value)}>
                  <span className={`funnel-swatch funnel-${o.value}`} aria-hidden="true" />
                  {o.label} <span className="num">{count(outcomes[o.value] || 0)}</span>
                </button>
              )
            })}
          </div>
          <p className="help">The last {window}, in UTC, a column a day: its height the episodes that came out, a colour an outcome. A segment — or its key — keeps, in the log below, the rows of that outcome.</p>
        </div>
      </div>
      {f.cut && <p className="help">More rows than the count reads: the ages are of the oldest episodes, the outcomes of the newest marks.</p>}
        <div className="table-wrap">
          <table className="table">
            <caption>Waiting episodes by age — {count(f.waiting)} in all{f.oldest_at ? `, the oldest since ${when(f.oldest_at)}` : ''}</caption>
            <thead>
              <tr>
                <th scope="col">Age</th>
                <th scope="col" className="num">
                  Waiting
                </th>
                <th scope="col" className="num">
                  Share
                </th>
              </tr>
            </thead>
            <tbody>
              {classes.map((c) => (
                <tr key={c.age}>
                  <td>{c.days}</td>
                  <td className="num">{count(c.n)}</td>
                  <td className="num">{pct(c.n, f.waiting)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <div className="table-wrap">
          <table className="table">
            <caption>What came out of the queue in the last {window}, by outcome — {count(cameOut)} episodes in {count(f.marks)} marks</caption>
            <thead>
              <tr>
                <th scope="col">Outcome</th>
                <th scope="col" className="num">
                  Episodes
                </th>
                <th scope="col" className="num">
                  Share
                </th>
              </tr>
            </thead>
            <tbody>
              {OUTCOMES.map((o) => (
                <tr key={o.value}>
                  <td>{o.label}</td>
                  <td className="num">{count(outcomes[o.value] || 0)}</td>
                  <td className="num">{pct(outcomes[o.value] || 0, cameOut)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <div className="table-wrap">
          <table className="table">
            <caption>A day of the window, in UTC — from {f.from}</caption>
            <thead>
              <tr>
                <th scope="col">Day</th>
                {OUTCOMES.map((o) => (
                  <th key={o.value} scope="col" className="num">
                    {o.label}
                  </th>
                ))}
                <th scope="col" className="num">
                  All
                </th>
              </tr>
            </thead>
            <tbody>
              {days.map((d) => (
                <tr key={d.day}>
                  <td className="nowrap num">{d.day}</td>
                  {OUTCOMES.map((o) => (
                    <td key={o.value} className="num">
                      {count(d.outcomes?.[o.value] || 0)}
                    </td>
                  ))}
                  <td className="num">{count(d.total || 0)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </section>
  )
}
export default function QueueScreen({ route }) {
  const parts = route.split('/')
  const slug = parts.length > 2 && parts[2] ? decodeURIComponent(parts[2]) : ''
  return slug ? <BundleQueue key={slug} slug={slug} /> : <QueueHead />
}
