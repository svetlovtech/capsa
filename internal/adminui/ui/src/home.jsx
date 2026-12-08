import { useEffect, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { targetOf } from './logs.jsx'
import { Failure, View, When } from './ui.jsx'
import './home.css'

// Today — the first screen. The owner's case is a person who works through
// agents and comes back weeks later: the page answers, before any section is
// chosen, is it healthy, what the agents changed, and what they remembered —
// each row a way into the screen that holds the whole of it. The six sections
// after Today — this page is the seventh — follow, with the task each answers.
//
// Nothing here is computed from a sample and nothing is stored: the figures
// are /status's, the rows are the newest the routes answer, read on a mount
// and on a refresh. The note's text is the API's string in a text node.
const CHANGES = 8
const NOTES = 3

const enc = encodeURIComponent
const count = (n) => n.toLocaleString()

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

// A stack of index sheets: the hero card's artwork. It is decoration and
// says nothing about how far the indexing is — the figure beside it does.
function IndexStack() {
  return (
    <svg className="index-stack" aria-hidden="true" focusable="false" viewBox="0 0 300 230">
      <g fill="none" stroke="currentColor" opacity=".19" strokeDasharray="2 6">
        <path d="m2 136 178-103 116 67M4 168 184 64l114 65M23 197l175-101 99 57M34 84l199 116M65 66l198 114M96 48l197 115" />
      </g>
      {[0, 1, 2, 3].map((i) => (
        <g key={i} transform={`translate(0 ${-i * 19})`} strokeLinejoin="round">
          <path className="sheet-edge" d="m36 145 118 67 113-66v-6L150 80 36 139z" />
          <path className={i === 3 ? 'sheet-cover' : 'sheet'} d="m36 139 114-66 117 67-113 66z" />
          {i === 3 && (
            <g className="sheet-print">
              <path d="m64 137 53-31m-44 36 53-31m-43 36 29-17" />
              <path d="m164 167 18-10m-14 13 18-10m-14 12 18-10" />
              <path d="m137 90 12-7 99 56-12 7z" />
            </g>
          )}
        </g>
      ))}
    </svg>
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
            {count(s.chunks_indexed)} of {count(s.chunks_total)} chunks with a vector
          </Link>
          {s.stale_embeddings > 0 && (
            <>
              {' · '}
              <Link to="/state" className="today-warn">
                {count(s.stale_embeddings)} to make again
              </Link>
            </>
          )}
          {' · '}
          <Link to="/queue">
            {count(s.episodes_waiting)} {s.episodes_waiting === 1 ? 'note waits' : 'notes wait'}
          </Link>
          {' · '}
          <Link to="/board">the tasks</Link>
        </>
      )}
    </p>
  )
}

// Index is the hero card: the share of the chunks with a vector of the
// configured identity, the health sentence as its lede, and the way to System.
function Index({ live, status }) {
  const total = status.data?.chunks_total ?? 0
  const indexed = status.data?.chunks_indexed ?? 0
  const percent = total > 0 ? Math.round((100 * indexed) / total) : null
  return (
    <section className="panel index" aria-labelledby="today-index">
      <div className="index-info">
        <h2 id="today-index">{icon('stack')}Knowledge index</h2>
        <Health live={live} status={status} />
        <p className="coverage">{percent === null ? 'Empty' : `${percent}%`}</p>
        <p>
          {count(indexed)} of {count(total)} chunks indexed
        </p>
        {total > 0 && <progress value={indexed} max={total} aria-label="Indexed chunks" />}
        <Link to="/state" className="text-action">
          Inspect indexing{icon('arrow')}
        </Link>
      </div>
      <IndexStack />
    </section>
  )
}

function Totals({ rows, waiting }) {
  const concepts = rows.reduce((n, row) => n + row.concepts, 0)
  const metrics = [
    ['folder', 'Bundles', rows.length, '/browse'],
    ['stack', 'Concepts', concepts, '/browse'],
    ['notes', 'Notes waiting', waiting, '/queue'],
  ]
  return (
    <section className="panel" aria-labelledby="today-totals">
      <header className="panel-head">
        <h2 id="today-totals">Totals</h2>
      </header>
      <dl className="today-totals">
        {metrics.map(([glyph, label, value, to]) => (
          <div key={label}>
            <dt>
              <Link to={to}>
                {icon(glyph)}
                {label}
              </Link>
            </dt>
            <dd className="num">{count(value)}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

function Bundles({ rows }) {
  return (
    <section className="panel" aria-labelledby="today-bundles">
      <header className="panel-head">
        <h2 id="today-bundles">Bundles</h2>
        <Link to="/browse" className="text-action">
          The catalogue{icon('arrow')}
        </Link>
      </header>
      {rows.length === 0 ? (
        <p className="panel-empty">No bundle yet: an import makes one.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col" className="num">
                  Concepts
                </th>
                <th scope="col" className="num">
                  Indexed chunks
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((row) => (
                <tr key={row.slug}>
                  <td>
                    <Link to={`/browse/${enc(row.slug)}`} className="bundle">
                      {icon('folder')}
                      {row.slug}
                    </Link>
                  </td>
                  <td className="num">{count(row.concepts)}</td>
                  <td className="num">
                    {count(row.indexed)} <span className="muted">/ {count(row.chunks)}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

function Changes() {
  const q = useGet(`/api/admin/changes?newest&limit=${CHANGES}`)
  return (
    <section className="panel" aria-labelledby="today-changes">
      <header className="panel-head">
        <h2 id="today-changes">What the agents changed</h2>
        <Link to="/logs" className="text-action">
          Every change{icon('arrow')}
        </Link>
      </header>
      <div className="panel-body">
        {q.error && <Failure error={q.error} onRetry={q.again} />}
        {!q.error && !q.data && <p className="muted">Reading…</p>}
        {q.data && q.data.changes.length === 0 && <p className="muted">Nothing yet: the first write is a row here.</p>}
        {q.data && q.data.changes.length > 0 && (
          <ol className="today-rows">
            {q.data.changes.map((c) => {
              const to = targetOf(c)
              return (
                <li key={c.cursor}>
                  <When at={c.at} className="num" />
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
      </div>
    </section>
  )
}

// Notes is a bundle's newest remembered episodes: the first line of each, who
// remembered it, how long ago — the queue holds the whole of them.
function Notes({ slug }) {
  const q = useGet(`/api/admin/bundles/${enc(slug)}/episodes?limit=${NOTES}`)
  if (q.error) return <Failure error={q.error} onRetry={q.again} />
  if (!q.data) return <p className="muted">Reading…</p>
  if (q.data.episodes.length === 0) return <p className="muted">{slug}: nothing remembered yet.</p>
  return (
    <ol className="today-rows">
      {q.data.episodes.map((e) => (
        <li key={e.id}>
          <When at={e.happened_at} className="num" />
          <span className="mono">{e.actor || '—'}</span>
          <Link to={`/queue/${enc(slug)}`} className="today-note">
            {e.content.split('\n')[0]}
          </Link>
        </li>
      ))}
    </ol>
  )
}

function Remembered({ waiting }) {
  const bundles = useGet('/api/admin/bundles')
  const slugs = (bundles.data || []).map((b) => b.slug)
  return (
    <section className="panel" aria-labelledby="today-notes">
      <header className="panel-head">
        <h2 id="today-notes">What the agents remembered</h2>
        <Link to="/queue" className="text-action">
          The notes of every bundle{icon('arrow')}
        </Link>
      </header>
      <div className="panel-body">
        <p className="muted">
          The notes an agent left in the episode log: a queue for the agent that consolidates them, not knowledge yet
          {waiting > 0 && ` — ${count(waiting)} waiting`}.
        </p>
        {bundles.error && <Failure error={bundles.error} onRetry={bundles.again} />}
        {bundles.data && slugs.length === 0 && <p className="muted">No bundle yet: an import makes one.</p>}
        {slugs.map((slug) => (
          <div key={slug} className="today-bundle">
            <h3>
              <Link to={`/queue/${enc(slug)}`}>{slug}</Link>
            </h3>
            <Notes slug={slug} />
          </div>
        ))}
      </div>
    </section>
  )
}

function Sections({ sections }) {
  return (
    <section className="panel" aria-labelledby="today-sections">
      <header className="panel-head">
        <h2 id="today-sections">The sections</h2>
      </header>
      <div className="panel-body">
        <ul className="contents">
          {sections.map((section) => (
            <li key={section.path}>
              <Link to={section.path}>{section.label}</Link>
              <span>{section.task}</span>
            </li>
          ))}
        </ul>
      </div>
    </section>
  )
}

export default function Home({ sections }) {
  const live = useGet('/healthz')
  // `rows=1` walks every chunk, so it is asked on a mount and on a refresh
  // alone, never on a poll.
  const status = useGet('/api/admin/status?rows=1')
  const rows = status.data?.bundles || []
  const waiting = status.data?.episodes_waiting || 0
  return (
    <View title="Today">
      <div className="today today-top">
        <Index live={live} status={status} />
        <Totals rows={rows} waiting={waiting} />
      </div>
      <div className="today">
        <Bundles rows={rows} />
        <Changes />
      </div>
      <div className="today">
        <Remembered waiting={waiting} />
        <Sections sections={sections.filter((section) => section.path !== '/')} />
      </div>
    </View>
  )
}
