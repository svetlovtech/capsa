import { useState } from 'react'
import { icon } from './icons.jsx'
import { Timestamp } from './management.jsx'
import { useRead as useAdminList } from './resource.js'
import { Link } from './router.jsx'
import { Failure, Loading, View } from './ui.jsx'

function AuditTable({ rows }) {
  return (
    <table className="table">
      <thead><tr>
        <th scope="col">Event</th><th scope="col">Actor</th><th scope="col">Path</th>
        <th scope="col">Time</th><th scope="col">Details</th>
      </tr></thead>
      <tbody>{rows.map((row) => (
        <tr key={row.id}>
          <td><strong className="mono">{row.action}</strong></td>
          <td>{row.actor || '—'}</td>
          <td className="mono">{row.path || '—'}</td>
          <td><Timestamp value={row.created_at} /></td>
          <td>
            <details className="agent-answer">
              <summary>Event #{row.id}</summary>
              {row.detail && Object.keys(row.detail).length > 0
                ? <pre>{JSON.stringify(row.detail, null, 2)}</pre>
                : <p className="help">No additional details.</p>}
            </details>
          </td>
        </tr>
      ))}</tbody>
    </table>
  )
}

function QueryTable({ rows }) {
  return (
    <table className="table">
      <thead><tr>
        <th scope="col">Query</th><th scope="col">Tool</th><th scope="col">Mode</th>
        <th scope="col" className="num">Hits</th><th scope="col" className="num">Latency (ms)</th>
        <th scope="col" className="num">Top score</th><th scope="col">Time</th>
      </tr></thead>
      <tbody>{rows.map((row) => (
        <tr key={row.id}>
          <td className="query-cell">{row.query}</td>
          <td className="mono">{row.tool}</td>
          <td><span className="chip">{row.mode}</span></td>
          <td className="num">{row.results}</td>
          <td className="num">{row.latency_ms}</td>
          <td className="num">{typeof row.top_score === 'number' ? row.top_score.toFixed(3) : '—'}</td>
          <td><Timestamp value={row.created_at} /></td>
        </tr>
      ))}</tbody>
    </table>
  )
}

function LogList({ source }) {
  const audit = source === 'audit'
  const [limit, setLimit] = useState(50)
  const [filter, setFilter] = useState('')
  const { data, error, reload } = useAdminList(`/api/admin/${source}?limit=${limit}`)
  const rows = data?.[source] || []
  const match = filter.trim().toLowerCase()
  const visible = rows.filter((row) => {
    const fields = audit ? [row.id, row.actor, row.action, row.path] : [row.tool, row.mode, row.query]
    return fields.some((value) => String(value ?? '').toLowerCase().includes(match))
  })
  return (
    <section aria-label={audit ? 'Audit events' : 'Search queries'}>
      <div className="filters">
        <label className="field">
          Filter loaded {audit ? 'events' : 'queries'}
          <input type="search" value={filter} placeholder={audit ? 'Event, actor or path' : 'Query, tool or mode'}
            onChange={(event) => setFilter(event.target.value)} />
        </label>
        <label>Latest rows
          <select value={limit} onChange={(event) => setLimit(Number(event.target.value))}>
            {[25, 50, 100, 250, 1000].map((n) => <option key={n}>{n}</option>)}
          </select>
        </label>
        <button type="button" className="btn btn-quiet" onClick={reload}>{icon('refresh')}Refresh</button>
      </div>
      {error && <Failure error={error} onRetry={reload} />}
      {!data && !error && <Loading what={audit ? 'audit events' : 'search queries'} />}
      {data && (
        <>
          <p className="help" role="status">
            {visible.length === rows.length ? `${rows.length} rows` : `${visible.length} of ${rows.length} rows`} · Newest first
          </p>
          {visible.length > 0
            ? <div className="table-wrap">{audit ? <AuditTable rows={visible} /> : <QueryTable rows={visible} />}</div>
            : <p className="state">{rows.length ? 'No rows match this filter.' : audit ? 'No audit events recorded yet.' : 'No searches recorded yet.'}</p>}
        </>
      )}
      {!audit && <p className="help"><Link to="/state">View latency by tool</Link></p>}
    </section>
  )
}

export default function LogsScreen() {
  const [source, setSource] = useState('audit')
  return (
    <View title="Logs">
      <p className="lede">Inspect changes to this installation and the queries agents ran.</p>
      <div className="seg" role="group" aria-label="Log source">
        <button type="button" className="seg-btn" aria-pressed={source === 'audit'} onClick={() => setSource('audit')}>Audit log</button>
        <button type="button" className="seg-btn" aria-pressed={source === 'queries'} onClick={() => setSource('queries')}>Query log</button>
      </div>
      <LogList key={source} source={source} />
    </View>
  )
}
