import { useCallback, useEffect, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Failure, Loading, View } from './ui.jsx'

// The state of the instance: the strip's figures, the indexing a bundle a
// row, capsa's own memory and the tools' averages. A figure that is wrong
// carries its reason and its way forward. Every number carries its age.
//
// What is asked: /healthz and /status while the tab is visible, every
// POLL_MS; /stats once a mount and on a refresh — its averages are read off
// the query log's counters, and no percentile is computed here from a sample.

const POLL_MS = 5000

const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')

const bytes = (n) => {
  if (typeof n !== 'number') return '—'
  return n >= 1024 * 1024 * 1024 ? `${(n / (1024 * 1024 * 1024)).toFixed(1)} GiB` : `${(n / (1024 * 1024)).toFixed(1)} MiB`
}

// ago is an age in words: never a pulsing dot.
function ago(ms) {
  if (ms < 5000) return 'just now'
  if (ms < 60000) return `${Math.round(ms / 1000)} s ago`
  return `${Math.round(ms / 60000)} min ago`
}

// Issue is the line under a wrong figure: the reason, and what to do.
function Issue({ children }) {
  return (
    <p className="issue">
      <strong>Issue:</strong> {children}
    </p>
  )
}

// A figure of the strip: its value, and under it its note or its issue.
function Figure({ term, value, children }) {
  return (
    <div className="figure">
      <dt>{term}</dt>
      <dd>
        <span className="num figure-value">{value}</span>
        {children}
      </dd>
    </div>
  )
}

export default function StateScreen() {
  // health and status: { data, at } | null; stats is asked on a refresh alone.
  const [health, setHealth] = useState(null)
  const [status, setStatus] = useState(null)
  const [stats, setStats] = useState(null)
  const [error, setError] = useState(null)
  const [statsError, setStatsError] = useState(null)
  const [refresh, setRefresh] = useState(0)
  const [now, setNow] = useState(() => Date.now())

  const load = useCallback(async () => {
    const at = Date.now()
    try {
      const [h, s] = await Promise.all([api.get('/healthz'), api.get('/api/admin/status')])
      setHealth({ data: h, at })
      setStatus({ data: s, at })
      setError(null)
    } catch (err) {
      setError(err)
    }
  }, [])

  const loadStats = useCallback(async () => {
    try {
      setStats({ data: await api.get('/api/admin/stats'), at: Date.now() })
      setStatsError(null)
    } catch (err) {
      setStatsError(err)
    }
  }, [])

  // The poll runs while the tab is visible and pauses when it is hidden.
  useEffect(() => {
    let timer = null
    const run = () => {
      load()
      timer = setTimeout(run, POLL_MS)
    }
    const visible = () => {
      clearTimeout(timer)
      if (document.visibilityState === 'visible') run()
    }
    visible()
    document.addEventListener('visibilitychange', visible)
    return () => {
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', visible)
    }
  }, [load])

  // The age of every figure moves once a second, while the tab is visible.
  useEffect(() => {
    const tick = () => setNow(Date.now())
    const timer = setInterval(tick, 1000)
    document.addEventListener('visibilitychange', tick)
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', tick)
    }
  }, [])

  useEffect(() => {
    loadStats()
  }, [loadStats, refresh])

  if (!health && !status && !error) {
    return (
      <View title="State">
        <Loading what="the state of the instance" />
      </View>
    )
  }

  const s = status?.data
  const rows = s?.bundles || []
  const pending = rows.reduce((sum, r) => sum + (r.pending || 0), 0)
  const concepts = rows.reduce((sum, r) => sum + (r.concepts || 0), 0)
  const share = s && s.chunks_total > 0 ? Math.round((100 * s.chunks_indexed) / s.chunks_total) : null
  const fresh = (o) => (o ? ago(now - o.at) : 'not yet')

  return (
    <View title="State">
      <p className="lede">
        {health?.data?.status === 'ok' ? 'capsa is answering' : 'capsa is not answering'}. Version <span className="num">{health?.data?.version || '—'}</span>. Updated{' '}
        {fresh(status)}.
      </p>
      <div className="state-actions">
        <button type="button" className="btn btn-quiet" onClick={() => setRefresh(refresh + 1)}>
          {icon('refresh')}Refresh
        </button>
      </div>

      {error && (
        <Failure error={error} onRetry={load}>
          <p>The figures below are the last ones capsa answered.</p>
        </Failure>
      )}

      <dl className="figures">
        <Figure term="Search" value={s?.embeddings ? 'vector and word' : 'word only'}>
          {s?.reranker ? <p>Reranker: {s.reranker}.</p> : <p>No reranker is configured.</p>}
          {s && !s.embeddings && (
            <Issue>
              embeddings: none — set <code>CAPSA_EMBEDDINGS_BASE_URL</code> and <code>CAPSA_EMBEDDINGS_MODEL</code>.
            </Issue>
          )}
        </Figure>
        <Figure term="Chunks indexed of all" value={s ? `${count(s.chunks_indexed)} of ${count(s.chunks_total)}${share === null ? '' : ` · ${share}%`}` : '—'}>
          {s && s.stale_embeddings > 0 && (
            <Issue>
              {count(s.stale_embeddings)} chunks of another model — run <code>capsa index</code>.
            </Issue>
          )}
          {pending > 0 && (
            <Issue>
              {count(pending)} chunks wait for a vector — run <code>capsa index</code>, or the worker makes them.
            </Issue>
          )}
        </Figure>
        <Figure term="Episodes waiting" value={s ? count(s.episodes_waiting) : '—'}>
          {s && s.episodes_waiting > 0 && (
            <Issue>
              {count(s.episodes_waiting)} episodes wait — <Link to="/queue">the queue</Link>.
            </Issue>
          )}
        </Figure>
        <Figure term="Bundles" value={count(rows.length)} />
        <Figure term="Concepts" value={count(concepts)} />
        <Figure term="Chunks pending" value={count(pending)} />
        <Figure term="Tokens" value={count(stats?.data?.tokens)}>{statsError && <Issue>capsa answered {statsError.status || 'nothing'} for /stats.</Issue>}</Figure>
        <Figure term="Memory" value={s ? `${bytes(s.memory?.heap_in_use_bytes)} heap · ${bytes(s.memory?.resident_bytes)} resident` : '—'}>
          <p>capsa&apos;s own process. The engine&apos;s memory is its own to report (docs/helixdb.md).</p>
        </Figure>
      </dl>

      <h2>Indexing by bundle</h2>
      {rows.length === 0 ? (
        <p className="state">No bundle yet. <Link to="/browse">Browse</Link> makes one.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Bundle</th>
                <th scope="col" className="num">Concepts</th>
                <th scope="col" className="num">Chunks</th>
                <th scope="col" className="num">Indexed</th>
                <th scope="col" className="num">Pending</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.slug}>
                  <td>
                    <Link to={`/browse/${r.slug}`}>{r.slug}</Link>
                  </td>
                  <td className="num">{count(r.concepts)}</td>
                  <td className="num">{count(r.chunks)}</td>
                  <td className="num">{count(r.indexed)}</td>
                  <td className="num">{count(r.pending)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <h2>Latency by tool</h2>
      {!stats && !statsError && <Loading what="the tools' averages" />}
      {statsError && <Failure error={statsError} onRetry={() => setRefresh(refresh + 1)} />}
      {stats && stats.data?.queries?.length === 0 && <p className="state">No tool was called yet.</p>}
      {stats && stats.data?.queries?.length > 0 && (
        <>
          <p className="help">
            Averages only ({fresh(stats)}): the query log does not answer p50 / p95 yet, and no percentile is computed here from a sample.
          </p>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Tool</th>
                  <th scope="col" className="num">Calls</th>
                  <th scope="col" className="num">Vector calls</th>
                  <th scope="col" className="num">Avg latency, ms</th>
                  <th scope="col" className="num">Avg results</th>
                </tr>
              </thead>
              <tbody>
                {stats.data.queries.map((q) => (
                  <tr key={q.tool}>
                    <td className="mono">{q.tool}</td>
                    <td className="num">{count(q.calls)}</td>
                    <td className="num">{count(q.vector_calls)}</td>
                    <td className="num">{typeof q.avg_latency_ms === 'number' ? q.avg_latency_ms.toFixed(1) : '—'}</td>
                    <td className="num">{typeof q.avg_results === 'number' ? q.avg_results.toFixed(1) : '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </View>
  )
}
