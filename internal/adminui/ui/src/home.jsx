import { useEffect, useState } from 'react'
import { api } from './api.js'
import { Link } from './router.jsx'
import { targetOf } from './logs.jsx'
import { Failure, View } from './ui.jsx'
import './home.css'

// Today — the first screen. The owner's case is a person who works through
// agents and comes back weeks later: the page answers, before any section is
// chosen, is it healthy, what the agents changed, and what they remembered —
// each row a way into the screen that holds the whole of it. The sections
// follow, with the task each answers.
//
// Nothing here is computed from a sample and nothing is stored: the figures
// are /status's, the rows are the newest the routes answer, read on a mount
// and on a refresh. The note's text is the API's string in a text node.
const CHANGES = 8
const NOTES = 3

const enc = encodeURIComponent

// useGet reads one route: the answer, its error, when it came; `again` re-reads.
function useGet(url) {
  const [state, setState] = useState({ data: null, error: null, at: 0 })
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    api.get(url).then(
      (d) => live && setState({ data: d, error: null, at: Date.now() }),
      (e) => live && setState((s) => ({ ...s, error: e })),
    )
    return () => {
      live = false
    }
  }, [url, tick])
  return { ...state, again: () => setTick((n) => n + 1) }
}

// ago says how long ago a stamp is, in the words of a person back after weeks;
// the stamp itself stays in the title, in UTC.
function ago(t, now) {
  const ms = now - new Date(t).getTime()
  if (!Number.isFinite(ms)) return '—'
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return `${s} s ago`
  const m = Math.round(s / 60)
  if (m < 60) return `${m} min ago`
  const h = Math.round(m / 60)
  if (h < 48) return `${h} h ago`
  const d = Math.round(h / 24)
  return d < 60 ? `${d} d ago` : `${Math.round(d / 30)} mo ago`
}

function When({ at, now }) {
  return (
    <time dateTime={at} title={new Date(at).toISOString()}>
      {ago(at, now)}
    </time>
  )
}

// Health is one sentence: capsa answering, the search's legs, the chunks with
// a vector, the notes that wait — each a way to the screen that says more.
function Health({ live, status }) {
  if (live.error) return <Failure error={live.error} onRetry={live.again} />
  if (!live.data || (status.data === null && !status.error)) return <p className="today-health">Asking capsa…</p>
  const s = status.data
  return (
    <p className="today-health">
      <span className="today-ok">capsa is answering.</span>{' '}
      {status.error ? (
        <Failure error={status.error} onRetry={status.again} />
      ) : (
        <>
          Search <Link to="/search">{s.embeddings ? 'by meaning and by words' : 'by words alone — no embeddings provider'}</Link>
          {' · '}
          <Link to="/state" className={s.chunks_total > 0 && s.chunks_indexed < s.chunks_total ? 'today-warn' : ''}>
            {s.chunks_indexed} of {s.chunks_total} chunks with a vector
          </Link>
          {s.stale_embeddings > 0 && (
            <>
              {' · '}
              <Link to="/state" className="today-warn">
                {s.stale_embeddings} to make again
              </Link>
            </>
          )}
          {' · '}
          <Link to="/queue">
            {s.episodes_waiting} {s.episodes_waiting === 1 ? 'note waits' : 'notes wait'}
          </Link>
          {' · '}
          <Link to="/board">the tasks</Link>
        </>
      )}
    </p>
  )
}

function Changes({ now }) {
  const q = useGet(`/api/admin/changes?newest&limit=${CHANGES}`)
  return (
    <section className="today-part" aria-labelledby="today-changes">
      <h2 id="today-changes">What the agents changed</h2>
      {q.error && <Failure error={q.error} onRetry={q.again} />}
      {!q.error && !q.data && <p className="muted">Reading…</p>}
      {q.data && q.data.changes.length === 0 && <p className="muted">Nothing yet: the first write is a row here.</p>}
      {q.data && q.data.changes.length > 0 && (
        <ol className="today-rows today-changes">
          {q.data.changes.map((c) => {
            const to = targetOf(c)
            return (
              <li key={c.cursor}>
                <span className="num">
                  <When at={c.at} now={now} />
                </span>
                <span className="mono">{c.actor || '—'}</span>
                <span className="today-what">
                  <span className="mono">{c.kind}</span>
                  {to ? <Link to={to}>{c.path || c.bundle}</Link> : <span className="mono">{c.path || c.bundle}</span>}
                </span>
              </li>
            )
          })}
        </ol>
      )}
      <p className="today-more">
        <Link to="/logs">Every change, with the filters</Link>
      </p>
    </section>
  )
}

// Notes is a bundle's newest remembered episodes: the first line of each, who
// remembered it, how long ago — the queue holds the whole of them.
function Notes({ slug, now }) {
  const q = useGet(`/api/admin/bundles/${enc(slug)}/episodes?limit=${NOTES}`)
  if (q.error) return <Failure error={q.error} onRetry={q.again} />
  if (!q.data) return <p className="muted">Reading…</p>
  if (q.data.episodes.length === 0) return <p className="muted">{slug}: nothing remembered yet.</p>
  return (
    <>
      <ol className="today-rows today-notes">
        {q.data.episodes.map((e) => (
          <li key={e.id}>
            <span className="num">
              <When at={e.happened_at} now={now} />
            </span>
            <span className="mono">{e.actor || '—'}</span>
            <Link to={`/queue/${enc(slug)}`} className="today-note">
              {e.content.split('\n')[0]}
            </Link>
          </li>
        ))}
      </ol>
    </>
  )
}

function Remembered({ now, waiting }) {
  const bundles = useGet('/api/admin/bundles')
  const slugs = (bundles.data || []).map((b) => b.slug)
  return (
    <section className="today-part" aria-labelledby="today-notes">
      <h2 id="today-notes">What the agents remembered</h2>
      <p className="muted">
        The notes an agent left in the episode log: a queue for the agent that consolidates them, not knowledge yet
        {waiting > 0 && ` — ${waiting} waiting`}.
      </p>
      {bundles.error && <Failure error={bundles.error} onRetry={bundles.again} />}
      {bundles.data && slugs.length === 0 && <p className="muted">No bundle yet: an import makes one.</p>}
      {slugs.map((slug) => (
        <div key={slug} className="today-bundle">
          <h3>
            <Link to={`/queue/${enc(slug)}`}>{slug}</Link>
          </h3>
          <Notes slug={slug} now={now} />
        </div>
      ))}
      <p className="today-more">
        <Link to="/queue">The queue of every bundle</Link>
      </p>
    </section>
  )
}

export default function Home({ sections }) {
  const live = useGet('/healthz')
  const status = useGet('/api/admin/status')
  const now = Date.now()
  return (
    <View title="Today">
      <Health live={live} status={status} />
      <div className="today">
        <Changes now={now} />
        <Remembered now={now} waiting={status.data?.episodes_waiting || 0} />
      </div>
      <section className="today-part" aria-labelledby="today-sections">
        <h2 id="today-sections">The sections</h2>
        <ul className="contents">
          {sections.map((section) => (
            <li key={section.path}>
              <Link to={section.path}>{section.label}</Link>
              <span>{section.task}</span>
            </li>
          ))}
        </ul>
      </section>
    </View>
  )
}
