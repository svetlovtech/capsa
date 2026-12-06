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

// OUTCOMES is what a mark can say, in the words the console and the tools
// share, with a line of help for a person deciding and what else the
// outcome names — the old page's bar, carried as it was.
const OUTCOMES = [
  { value: 'noop', label: 'Nothing to add', input: null, help: 'noise, or what a concept says already: the note stays, listed as noop' },
  { value: 'applied', label: 'Concepts written', input: 'Concept paths', help: 'the concepts written for these episodes, their paths separated by commas' },
  { value: 'review', label: 'Needs a review', input: 'Review task', help: 'the path of the task that holds them' },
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
const bytes = (n) => (typeof n === 'number' ? `${count(n)} B` : '—')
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

// waited is how long the oldest has waited, in words: the age without its
// «ago» — the figure the funnel names at a glance.
function waited(t) {
  const a = age(t)
  return a === 'just now' ? 'under a minute' : a.replace(/ ago$/, '')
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
  const funnel = useFetch(`${apiBase(slug)}/episodes/funnel`, revision)
  const [open, setOpen] = useState(null) // the episode open in the dialog
  const [notice, setNotice] = useState(null) // what the last mark did
  const [ticked, setTicked] = useState(() => [])
  const [ageFilter, setAgeFilter] = useState(null) // a class of age: the list below keeps its episodes alone
  const [logFilter, setLogFilter] = useState(null) // an outcome: the episode log keeps its rows alone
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
  // inClass keeps an episode of the chosen class of age: the page the inbox
  // answered, filtered here — no request. The counts above are the server's.
  const inClass = (e) => !ageFilter || ageClass(e.happened_at) === ageFilter
  const listed = page ? page.episodes.filter(inClass) : []
  const rows = entry ? (logFilter ? entry.episodes.filter((e) => e.outcome === logFilter) : entry.episodes) : []
  const ageWords = AGES.find((c) => c.age === ageFilter)?.days
  const outcomeWords = OUTCOMES.find((o) => o.value === logFilter)?.label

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

          <Funnel read={funnel} ageFilter={ageFilter} onAge={setAgeFilter} logFilter={logFilter} onOutcome={setLogFilter} />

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
          {ageFilter && (
            <p className="state-actions funnel-filter" role="status">
              <span>
                Only those {ageWords}: {count(listed.length)} of the {count(page.episodes.length)} waiting episodes on this page.
              </span>
              <button type="button" className="btn btn-quiet btn-sm" onClick={() => setAgeFilter(null)}>
                Show every age
              </button>
            </p>
          )}
          {page.episodes.length === 0 ? (
            <p className="state">
              Nothing waits in {slug}. Agents add episodes through <span className="mono">memory_remember</span>; they are listed here until an agent or a person
              marks them.
            </p>
          ) : listed.length === 0 ? (
            <p className="state">
              No episode of this page is {ageWords}. <button type="button" className="btn btn-quiet btn-sm" onClick={() => setAgeFilter(null)}>Show every age</button>
            </p>
          ) : page.mode === 'time' ? (
            <ul className="group-episodes">
              {listed.map((e) => (
                <li key={e.id}>
                  <EpisodeButton item={e} onOpen={setOpen} />
                </li>
              ))}
            </ul>
          ) : (
            <ol className="groups">
              {page.clusters.map((group, k) => {
                const items = group.episodes.map(item).filter(Boolean).filter(inClass)
                return (
                  <li key={group.episodes[0]} className="group">
                    <h3 className="group-title">
                      <span className="num">{k + 1}</span> ·{' '}
                      {ageFilter ? `${items.length} of ${group.episodes.length} episode${group.episodes.length === 1 ? '' : 's'}` : `${items.length} episode${items.length === 1 ? '' : 's'}`}
                      {group.suggest && (
                        <>
                          {' '}
                          · <span className="chip chip-source">{group.suggest}</span> <span className="heuristic">heuristic</span>
                        </>
                      )}
                    </h3>
                    {items.length === 0 && <p className="help">None of its episodes are {ageWords}.</p>}
                    <ul className="group-episodes">
                      {items.map((e) => (
                        <li key={e.id}>
                          <EpisodeButton item={e} onOpen={setOpen} />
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
          {logFilter && (
            <p className="state-actions funnel-filter" role="status">
              <span>
                Episode log, {outcomeWords.toLowerCase()} only: {count(rows.length)} of the {count(entry.episodes.length)} newest rows.
              </span>
              <button type="button" className="btn btn-quiet btn-sm" onClick={() => setLogFilter(null)}>
                Show every outcome
              </button>
            </p>
          )}
          {rows.length === 0 && <p className="state">None of the {count(entry.episodes.length)} newest rows of the log is {outcomeWords.toLowerCase()}.</p>}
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
                {rows.map((e) => {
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
        {f.waiting > 0 ? (
          f.oldest_at ? (
            <>
              The oldest of the <span className="num">{count(f.waiting)}</span> waiting has waited <strong>{waited(f.oldest_at)}</strong> — since{' '}
              <span className="num">{when(f.oldest_at)}</span>.{' '}
            </>
          ) : (
            <>
              <span className="num">{count(f.waiting)}</span> episodes wait.{' '}
            </>
          )
        ) : (
          'Nothing waits in this bundle. '
        )}
        {cameOut > 0 ? (
          <>
            Of the <span className="num">{count(cameOut)}</span> episode{cameOut === 1 ? '' : 's'} that came out in the last {window},{' '}
            <strong>{pct(outcomes.review, cameOut)}</strong> went to review.
          </>
        ) : (
          <>Nothing came out of the queue in the last {window}.</>
        )}
      </p>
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
      <details className="funnel-tables">
        <summary>The same numbers: the ages, the outcomes, a day of the window</summary>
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
