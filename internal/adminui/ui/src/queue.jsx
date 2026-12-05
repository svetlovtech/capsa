// The consolidation queue: what waits to be consolidated, and with which
// candidates — the agent's inbox as memory_inbox answers it — beside the
// episode log and the mark bar of the old page. Routes: /queue (the head:
// how many wait over every bundle, and the bundles) and /queue/<slug> (a
// bundle's queue: the groups of waiting episodes, each with its suggestion —
// a heuristic — and its candidates, best first).
//
// The console consolidates nothing: a concept written from an episode is the
// agent's work, and the screen says so. A person reads, and clears junk with
// the mark. Every string of the API is a text node; nothing here reaches for
// an HTML sink.
import { useEffect, useState } from 'react'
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

// OUTCOMES is what a mark can say, in the words the console and the tools
// share, with a line of help for a person deciding and what else the
// outcome names — the old page's bar, carried as it was.
const OUTCOMES = [
  { value: 'noop', label: 'Nothing to add', input: null, help: 'noise, or what a concept says already: the note stays, listed as noop' },
  { value: 'applied', label: 'Concepts written', input: 'Concept paths', help: 'the concepts written for these episodes, their paths separated by commas' },
  { value: 'review', label: 'Needs a review', input: 'Review task', help: 'the path of the task that holds them' },
]

const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')
const bytes = (n) => (typeof n === 'number' ? `${count(n)} B` : '—')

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

// useFetch reads one route into state: data, error, and a reload. key is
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

// BundleQueue is /queue/<slug>: the inbox (the groups of waiting episodes
// with their suggestion and their candidates) and, below, the episode log
// with the mark bar. Asked in one go: the inbox's page and the log's page.
function BundleQueue({ slug }) {
  const [after, setAfter] = useState(0)
  const [revision, setRevision] = useState(0)
  const inbox = useFetch(`${apiBase(slug)}/episodes/inbox?limit=${PAGE}${after ? `&after=${after}` : ''}`, revision)
  const log = useFetch(`${apiBase(slug)}/episodes?limit=${LOG}`, revision)
  const [open, setOpen] = useState(null) // the episode open in the dialog
  const [notice, setNotice] = useState(null) // what the last mark did
  const [ticked, setTicked] = useState(() => [])
  const reload = () => setRevision((n) => n + 1)

  if ((!inbox.data && !inbox.error) || (!log.data && !log.error)) {
    return (
      <View title={`Queue · ${slug}`}>
        <Loading what={`the queue of ${slug}`} />
      </View>
    )
  }
  const page = inbox.data
  const entry = log.data
  const waiting = entry?.episodes?.filter((e) => !e.outcome) || []
  const item = (id) => page?.episodes?.find((e) => e.id === id)
  const candidate = (path) => page?.candidates?.find((c) => c.path === path)

  // marked is what a mark did: an alert with the counts, then both pages
  // are read again.
  function marked(out) {
    const n = (out.marked || []).length
    const already = (out.already || []).length
    setNotice(
      <>
        Marked {count(n)} episode{n === 1 ? '' : 's'} as {out.outcome}.{' '}
        {already > 0 ? `${count(already)} were consolidated already.` : `${count(out.remaining)} still waiting.`}
      </>,
    )
    setTicked([])
    reload()
  }

  return (
    <View title={`Queue · ${slug}`}>
      <p className="lede">
        <Link to="/queue">Queue</Link> › <span className="mono">{slug}</span>
      </p>
      {inbox.error && (
        <Failure error={inbox.error} onRetry={inbox.reload}>
          <p>The queue of this bundle was not answered.</p>
        </Failure>
      )}
      {notice && page && <Alert tone="info">{notice}</Alert>}
      {page && (
        <>
          <div className="queue-head">
            <p className="queue-figures">
              <span className="num queue-value">{count(page.remaining)}</span> episode{page.remaining === 1 ? '' : 's'} wait
              {page.remaining === 1 ? 's' : ''}
              {page.oldest_at ? (
                <>
                  , the oldest since{' '}
                  <span className="num">
                    {when(page.oldest_at)} ({age(page.oldest_at)})
                  </span>
                </>
              ) : null}
              .{' '}
              {after > 0 && (
                <button type="button" className="btn btn-quiet btn-sm" onClick={() => setAfter(0)}>
                  Back to the head
                </button>
              )}
            </p>
            <p className="help">
              The console consolidates nothing: a concept written from an episode is the agent&apos;s work — <span className="mono">memory_inbox</span>, then a write
              with <span className="mono">derived_from</span>. Here a person reads, and clears junk with the mark.
            </p>
          </div>

          {page.mode === 'time' ? (
            <Alert tone="info">
              <p>
                <strong>By time, without candidates.</strong> {page.fallback_reason || 'No embedding provider answered.'} The episodes are in the order they came; an agent
                searches for itself what they are near.
              </p>
            </Alert>
          ) : (
            page.fallback_reason && (
              <Alert tone="info">
                <p>{page.fallback_reason}.</p>
              </Alert>
            )
          )}

          <h2>What waits</h2>
          {page.episodes.length === 0 ? (
            <p className="state">
              Nothing waits in {slug}. Agents add episodes through <span className="mono">memory_remember</span>; they are listed here until an agent or a person
              marks them.
            </p>
          ) : page.mode === 'time' ? (
            <ul className="group-episodes">
              {page.episodes.map((e) => (
                <li key={e.id}>
                  <EpisodeButton item={e} onOpen={setOpen} />
                </li>
              ))}
            </ul>
          ) : (
            <ol className="groups">
              {page.clusters.map((group, k) => {
                const items = group.episodes.map(item).filter(Boolean)
                return (
                  <li key={group.episodes[0]} className="group">
                    <h3 className="group-title">
                      <span className="num">{k + 1}</span> · {items.length} episode{items.length === 1 ? '' : 's'}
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
                          <EpisodeButton item={e} onOpen={setOpen} />
                        </li>
                      ))}
                    </ul>
                    {group.candidates.length === 0 ? (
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
                    )}
                  </li>
                )
              })}
            </ol>
          )}
          {page.truncated && page.next_cursor > 0 && (
            <p className="state-actions">
              <button type="button" className="btn btn-quiet" onClick={() => setAfter(page.next_cursor)}>
                Next page
                {icon('arrow')}
              </button>
            </p>
          )}
        </>
      )}

      <h2>Episode log</h2>
      {!entry && log.error && (
        <Failure error={log.error} onRetry={log.reload}>
          <p>The log was not answered; the queue above is the agent&apos;s inbox.</p>
        </Failure>
      )}
      {entry && entry.episodes.length === 0 && <p className="state">No episode yet in {slug}.</p>}
      {entry && entry.episodes.length > 0 && (
        <>
          <MarkBar slug={slug} waiting={waiting} ticked={ticked} setTicked={setTicked} onMarked={marked} />
          <div className="table-wrap">
            <table className="table queue-log">
              <thead>
                <tr>
                  <th scope="col">Mark</th>
                  <th scope="col" className="num">#</th>
                  <th scope="col">Happened</th>
                  <th scope="col">Actor</th>
                  <th scope="col">Content</th>
                  <th scope="col">State</th>
                  <th scope="col">Cited by</th>
                </tr>
              </thead>
              <tbody>
                {entry.episodes.map((e) => {
                  const isWaiting = !e.outcome
                  const long = e.content.length > 100 || e.content.includes('\n')
                  const line = (e.content.split('\n')[0] || '').slice(0, 80)
                  return (
                    <tr key={e.id}>
                      <td>
                        {isWaiting && (
                          <input
                            type="checkbox"
                            aria-label={`Select episode ${e.id}`}
                            checked={ticked.includes(e.id)}
                            onChange={(ev) => setTicked(ev.target.checked ? [...ticked, e.id] : ticked.filter((id) => id !== e.id))}
                          />
                        )}
                      </td>
                      <td className="num">{count(e.id)}</td>
                      <td className="nowrap">{when(e.happened_at)}</td>
                      <td className="mono">{e.actor || '—'}</td>
                      <td className="log-content">
                        {long ? (
                          <details>
                            <summary>{line || '…'}</summary>
                            <div className="pre">{e.content}</div>
                          </details>
                        ) : (
                          <div className="pre">{e.content}</div>
                        )}
                      </td>
                      <td className="nowrap">
                        <span className={`chip${e.outcome === 'applied' ? ' chip-ok' : isWaiting || e.outcome === 'review' ? ' chip-warn' : ''}`}>
                          {isWaiting ? 'waiting' : e.outcome}
                        </span>
                      </td>
                      <td>
                        {e.cited_by?.length ? (
                          e.cited_by.map((path, i) => (
                            <span key={path} className="nowrap">
                              {i > 0 && ', '}
                              <Link className="mono" to={browseTo(slug, path)}>
                                {path}
                              </Link>
                            </span>
                          ))
                        ) : (
                          <span className="queue-none">—</span>
                        )}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        </>
      )}
      {open > 0 && <EpisodeDialog key={open} slug={slug} id={open} onOpen={setOpen} onClose={() => setOpen(null)} />}
    </View>
  )
}

// EpisodeButton is one waiting episode of a group: its number, who
// remembered it, when, and how long it is — a button that opens it whole.
function EpisodeButton({ item: e, onOpen }) {
  return (
    <button type="button" className="episode" onClick={() => onOpen(e.id)} aria-label={`Open episode ${e.id} whole`}>
      <span className="num">#{count(e.id)}</span>
      <span>{e.actor || '—'}</span>
      <span className="num">{when(e.happened_at)}</span>
      <span className="num">{bytes(e.bytes)}</span>
    </button>
  )
}

// EpisodeDialog opens one waiting episode whole: the text (at most 64 KiB,
// asked for in one answer), who and when, the episodes near it and the
// concepts that cite it. A text longer than the answer's window is paged by
// its next_offset; the windows are kept, so the episode reads whole.
function EpisodeDialog({ slug, id, onOpen, onClose }) {
  const ep = useFetch(`${apiBase(slug)}/episodes/${id}?limit=${WHOLE}`, 0)
  const [tail, setTail] = useState([]) // the windows past the first
  const [restError, setRestError] = useState(null)
  const data = ep.data
  const last = tail.length > 0 ? tail[tail.length - 1] : data
  const text = (data?.text || '') + tail.map((t) => t.text).join('')

  async function more() {
    setRestError(null)
    try {
      const next = await api.get(`${apiBase(slug)}/episodes/${id}?offset=${last.next_offset}&limit=${WHOLE}`)
      setTail((t) => [...t, next])
    } catch (err) {
      setRestError(err)
    }
  }

  return (
    <Dialog
      title={`Episode #${count(id)}`}
      onClose={onClose}
      actions={
        <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus>
          Close
        </button>
      }
    >
      {!data && !ep.error && <Loading what="the episode" />}
      {ep.error && (
        <Failure error={ep.error} onRetry={ep.reload}>
          <p>An episode opens from here while it waits; a consolidated one is in the log below.</p>
        </Failure>
      )}
      {data && (
        <>
          <dl className="episode-facts">
            <dt>Actor</dt>
            <dd className="mono">{data.actor || '—'}</dd>
            <dt>Happened</dt>
            <dd className="num">
              {when(data.happened_at)} ({age(data.happened_at)})
            </dd>
            <dt>Size</dt>
            <dd className="num">{bytes(data.bytes)}</dd>
            {data.related?.length > 0 && (
              <>
                <dt>Near</dt>
                <dd className="episode-near">
                  {data.related.map((r, i) => (
                    <span key={r.id} className="nowrap">
                      {i > 0 && ', '}
                      <button type="button" className="episode-link" onClick={() => onOpen(r.id)}>
                        #{count(r.id)}
                      </button>{' '}
                      <span className="num">{typeof r.score === 'number' ? r.score.toFixed(2) : ''}</span>
                    </span>
                  ))}
                </dd>
              </>
            )}
            {data.cited_by?.length > 0 && (
              <>
                <dt>Cited by</dt>
                <dd>
                  {data.cited_by.map((path, i) => (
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
          <pre className="episode-text">{text}</pre>
          {last.truncated && last.next_offset > last.offset && (
            <p className="state-actions">
              <button type="button" className="btn btn-quiet" onClick={more}>
                Show the rest
              </button>
            </p>
          )}
          {restError && <Failure error={restError} onRetry={more} />}
        </>
      )}
    </Dialog>
  )
}

// MarkBar is how a person clears the queue: the waiting episodes ticked in
// the log, an outcome with one line of help, and what the outcome names.
// One question per decision: the dialog asks before the mark, and the
// answer is an alert with the counts. A refused mark stays in the dialog
// with its reason, and the form keeps what was typed.
function MarkBar({ slug, waiting, ticked, setTicked, onMarked }) {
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

  const lead =
    current.value === 'noop'
      ? 'They leave the queue and are listed as noop. The notes stay, and nothing else changes.'
      : current.value === 'applied'
        ? 'They leave the queue, listed as applied with the concepts named.'
        : 'They leave the queue, listed as review with the task named.'

  return (
    <div className="mark-bar" role="group" aria-label="Mark waiting episodes">
      <div className="fields-row">
        <div className="field">
          <label htmlFor="queue-outcome">Outcome</label>
          <select id="queue-outcome" value={outcome} onChange={(e) => setOutcome(e.target.value)} aria-describedby="queue-outcome-help">
            {OUTCOMES.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
        </div>
        {current.input && (
          <div className="field">
            <label htmlFor="queue-names">{current.input}</label>
            <input id="queue-names" type="text" className="mono" autoComplete="off" spellCheck="false" placeholder="notes/deploy, runbooks/rollback" value={names} onChange={(e) => setNames(e.target.value)} />
          </div>
        )}
        <div className="field">
          <span className="queue-count num">{count(ticked.length)} selected</span>
          <span className="state-actions">
            <button
              type="button"
              className="btn btn-quiet"
              disabled={waiting.length === 0}
              onClick={() => setTicked(ticked.length === waiting.length ? [] : waiting.map((e) => e.id))}
            >
              {ticked.length === waiting.length && waiting.length > 0 ? 'Clear the lot' : 'Select all waiting'}
            </button>
            <button type="button" className="btn" disabled={ticked.length === 0} onClick={() => setAsking(true)}>
              Mark selected
            </button>
          </span>
        </div>
      </div>
      <p className="help" id="queue-outcome-help">
        {current.help}
      </p>
      {asking && (
        <Dialog
          title={`Mark ${count(ticked.length)} episode${ticked.length === 1 ? '' : 's'}`}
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
          <p>{lead}</p>
          <p className="help">
            The mark is <span className="mono">memory_consolidate</span> through the admin route, audited under your name. It changes no concept, and the notes stay.
          </p>
          {error && (
            <Failure error={error}>
              <p>
                {error.status === 400
                  ? 'capsa refused the mark: the outcome names something that is not there, or names nothing. Close this and name the paths or the task, or choose another outcome.'
                  : error.status === 404
                    ? 'An episode is not waiting in this bundle any more — an agent may have marked it. Close this: the log is read again.'
                    : 'Nothing was marked. Close this and try again.'}
              </p>
            </Failure>
          )}
        </Dialog>
      )}
    </div>
  )
}

export default function QueueScreen({ route }) {
  const parts = route.split('/')
  const slug = parts.length > 2 && parts[2] ? decodeURIComponent(parts[2]) : ''
  return slug ? <BundleQueue key={slug} slug={slug} /> : <QueueHead />
}
