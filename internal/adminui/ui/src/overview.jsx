import { useState } from 'react'
import { icon } from './icons.jsx'
import { IndexStack } from './identity.jsx'
import { Timestamp } from './management.jsx'
import { useRead } from './resource.js'
import { Link } from './router.jsx'
import { Failure, Loading, View } from './ui.jsx'

const count = (n) => n.toLocaleString()

function PanelHead({ title, to, label }) {
  return <header className="panel-head"><h2>{title}</h2>
    <Link className="text-action" to={to}>{label}{icon('arrow')}</Link>
  </header>
}

function IndexPanel({ status }) {
  const total = status.chunks_total
  const indexed = status.chunks_indexed
  const percent = total > 0 ? Math.round(100 * indexed / total) : null
  return <section className="index-panel">
    <div className="index-info">
      <h2>{icon('stack')} Knowledge index</h2>
      <div className="coverage">{percent === null ? 'Empty' : <>{percent}<span>%</span></>}</div>
      <p>{total === 0 ? 'No chunks in this workspace yet.' : `${count(indexed)} of ${count(total)} chunks indexed`}</p>
      {total > 0 && <progress value={indexed} max={total} aria-label="Indexed chunks" />}
      <Link to="/state">Inspect indexing {icon('arrow')}</Link>
    </div>
    <IndexStack />
  </section>
}

function Summary({ status }) {
  const rows = status.bundles || []
  const concepts = rows.reduce((n, row) => n + row.concepts, 0)
  const metrics = [
    ['folder', 'Bundles', rows.length, '/browse'],
    ['document', 'Concepts', concepts, '/browse'],
    ['queue', 'Episodes waiting', status.episodes_waiting, '/queue'],
  ]
  return <section className="panel summary">
    <h2>Workspace totals</h2>
    <dl>{metrics.map(([glyph, label, value, to]) =>
      <div key={label}><dt><Link to={to}>{icon(glyph)}{label}</Link></dt><dd>{count(value)}</dd></div>)}</dl>
  </section>
}

function BundlesPanel({ rows }) {
  return <section className="panel">
    <PanelHead title="Bundles" to="/browse" label="Browse all" />
    {rows.length ? <div className="table-wrap"><table className="table bundle-table">
      <thead><tr><th scope="col">Name</th><th scope="col" className="num">Concepts</th><th scope="col" className="num">Indexed chunks</th></tr></thead>
      <tbody>{rows.slice(0, 6).map((row) => <tr key={row.slug}>
        <td><Link to={'/browse/' + encodeURIComponent(row.slug)} className="bundle-link"><span className="folder-tile">{icon('folder')}</span>{row.slug}</Link></td>
        <td className="num">{count(row.concepts)}</td><td className="num">{count(row.indexed)} <span className="muted">/ {count(row.chunks)}</span></td>
      </tr>)}</tbody>
    </table></div> : <div className="panel-empty">{icon('folder')}<p>No bundles yet.</p><Link to="/browse">Create your first bundle</Link></div>}
  </section>
}

function Activity({ resource }) {
  const events = resource.data?.audit || []
  return <section className="panel">
    <PanelHead title="Recent activity" to="/logs" label="View logs" />
    {resource.error ? <Failure error={resource.error} onRetry={resource.reload} /> : !resource.data ? <Loading what="activity" /> :
      events.length ? <ol className="activity">{events.map((row) => <li key={row.id}>
        <span className="event-dot" aria-hidden="true" />
        <div><strong>{row.action}</strong><small>{row.actor} · <Timestamp value={row.created_at} /></small></div>
      </li>)}</ol> : <div className="panel-empty">{icon('logs')}<p>No changes recorded yet.</p></div>}
  </section>
}

export default function Overview() {
  const [revision, setRevision] = useState(0)
  const status = useRead('/api/admin/status', revision)
  const audit = useRead('/api/admin/audit?limit=5', revision)
  return <View title="Workspace overview" actions={<button type="button" className="btn" onClick={() => setRevision(n => n + 1)}>{icon('refresh')}Refresh</button>}>
    <p className="lede">Index coverage, pending work and recent changes.</p>
    {status.error && <Failure error={status.error} onRetry={status.reload} />}
    {!status.data && !status.error && <Loading what="the workspace" />}
    {status.data && <div className="overview-row"><IndexPanel status={status.data} /><Summary status={status.data} /></div>}
    <div className="overview-row overview-lists">
      {status.data && <BundlesPanel rows={status.data.bundles || []} />}
      <Activity resource={audit} />
    </div>
  </View>
}
