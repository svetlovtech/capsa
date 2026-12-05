import { useContext, useEffect, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { browseTo } from './reader.jsx'
import { Link, NavContext } from './router.jsx'
import { Alert, Dialog, Failure, Loading, View } from './ui.jsx'
import './board.css'

const COLUMNS = [
  ['open', 'Open'],
  ['in_progress', 'In progress'],
  ['done', 'Done'],
  ['failed', 'Failed'],
  ['cancelled', 'Cancelled'],
]
const taskUrl = (slug) => `/api/admin/bundles/${encodeURIComponent(slug)}/tasks`

function TaskCard({ task, slug }) {
  const blocked = task.blocked_by || []
  return (
    <li className="board-card">
      <Link className="board-card-title" to={browseTo(slug, task.path)}>{task.title || task.path}</Link>
      {task.title && <span className="board-path">{task.path}</span>}
      {task.ready && <span className="board-ready">Ready to claim</span>}
      {blocked.length > 0 && (
        <div className="board-deps">
          <strong>Waiting for</strong>
          <ul>
            {blocked.map((path) => <li key={path}><Link to={browseTo(slug, path)}>{path}</Link></li>)}
          </ul>
        </div>
      )}
      {task.lease && (
        <div className="board-lease">
          <strong>Held by {task.lease.holder}</strong>
          <span>Until <time dateTime={task.lease.expires_at}>{new Date(task.lease.expires_at).toLocaleString()}</time></span>
        </div>
      )}
    </li>
  )
}

// The listing is in path order. Keep its cursor on the server's terms, even
// though the loaded rows are displayed by status, with ready work first.
function TaskLanes({ slug }) {
  const [request, setRequest] = useState({ cursor: '' })
  const [tasks, setTasks] = useState([])
  const [next, setNext] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(null)

  useEffect(() => {
    let live = true
    const query = new URLSearchParams({ status: 'all', limit: '50' })
    if (request.cursor) query.set('cursor', request.cursor)
    api.get(`${taskUrl(slug)}?${query}`).then((page) => {
      if (!live) return
      setTasks((previous) => request.cursor ? [...previous, ...page.tasks] : page.tasks)
      setNext(page.next_cursor || '')
      setLoading(false)
    }, (err) => {
      if (!live) return
      setError(err)
      setLoading(false)
    })
    return () => { live = false }
  }, [slug, request])

  function load(cursor) {
    setLoading(true)
    setError(null)
    setRequest({ cursor })
  }

  const columns = new Map(COLUMNS.map(([status, label]) => [status, { label, rows: [] }]))
  for (const task of tasks) {
    // Imports may carry an OKF status outside capsa's task vocabulary.
    if (!columns.has(task.status)) columns.set(task.status, { label: task.status, rows: [] })
    columns.get(task.status).rows.push(task)
  }
  columns.get('open').rows.sort((a, b) => Number(b.ready) - Number(a.ready))

  return (
    <>
      {error && <Failure error={error} onRetry={() => load(request.cursor)} />}
      {loading && <Loading what={tasks.length ? 'more tasks' : 'tasks'} />}
      {!loading && !error && !tasks.length && <p className="state">No tasks in this bundle. Create a task to start its board.</p>}
      {tasks.length > 0 && (
        <>
          <p className="board-total" role="status">
            {tasks.length} {tasks.length === 1 ? 'task' : 'tasks'} {next ? 'loaded · more available' : 'in this bundle'}
          </p>
          <div className="board-lanes">
            {Array.from(columns, ([status, { label, rows }]) => (
              <section className="board-lane" key={status} aria-label={label}>
                <h2>{label}<span className="board-count">{rows.length}</span></h2>
                {rows.length > 0 ? (
                  <ul className="board-cards">
                    {rows.map((task) => <TaskCard key={task.path} task={task} slug={slug} />)}
                  </ul>
                ) : <p className="board-empty">{next ? 'None loaded' : 'No tasks'}</p>}
              </section>
            ))}
          </div>
          {next && !error && (
            <button type="button" className="btn board-more" disabled={loading} onClick={() => load(next)}>Load more tasks</button>
          )}
        </>
      )}
    </>
  )
}

function NewTask({ slug, onClose, onCreated }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)

  async function create(event) {
    event.preventDefault()
    const fields = new FormData(event.currentTarget)
    setBusy(true)
    setError(null)
    try {
      const task = await api.post(taskUrl(slug), {
        title: fields.get('title').trim(),
        body: fields.get('body'),
        depends_on: fields.get('dependencies').split(/\r?\n/).map((path) => path.trim()).filter(Boolean),
      })
      onCreated(task)
    } catch (err) {
      setError(err)
      setBusy(false)
    }
  }

  return (
    <Dialog title="Create a task" onClose={() => { if (!busy) onClose() }} actions={
      <>
        <button type="button" className="btn btn-quiet" disabled={busy} onClick={onClose}>Cancel</button>
        <button type="submit" className="btn btn-primary" form="board-create-form" disabled={busy}>{busy ? 'Creating…' : 'Create task'}</button>
      </>
    }>
      <form id="board-create-form" onSubmit={create}>
        {error && <Failure error={error} />}
        <div className="field">
          <label htmlFor="board-title">Task title</label>
          <input id="board-title" name="title" required autoFocus />
        </div>
        <div className="field">
          <label htmlFor="board-body">Instructions (optional)</label>
          <textarea id="board-body" name="body" rows={4} />
        </div>
        <div className="field">
          <label htmlFor="board-dependencies">Dependency paths (optional)</label>
          <textarea id="board-dependencies" name="dependencies" rows={2} aria-describedby="board-dependency-help" />
          <span className="help" id="board-dependency-help">Enter one task path per line from the same bundle.</span>
        </div>
      </form>
    </Dialog>
  )
}

function BundleBoard({ slug }) {
  const [generation, setGeneration] = useState(0)
  const [creating, setCreating] = useState(false)
  const [created, setCreated] = useState(null)
  const refresh = () => setGeneration((value) => value + 1)

  return (
    <>
      <div className="board-actions">
        <button type="button" className="btn btn-primary" onClick={() => setCreating(true)}>New task</button>
        <button type="button" className="btn" onClick={refresh}>{icon('refresh')}Refresh</button>
      </div>
      {created && <Alert>Created <Link to={browseTo(slug, created.path)}>{created.title || created.path}</Link>.</Alert>}
      <TaskLanes slug={slug} key={generation} />
      {creating && <NewTask slug={slug} onClose={() => setCreating(false)} onCreated={(task) => {
        setCreating(false)
        setCreated(task)
        refresh()
      }} />}
    </>
  )
}

export default function Board({ route }) {
  const navigate = useContext(NavContext)
  const [bundles, setBundles] = useState(null)
  const [error, setError] = useState(null)
  const [retry, setRetry] = useState(0)
  useEffect(() => {
    let live = true
    setError(null)
    api.get('/api/admin/bundles').then(
      (rows) => { if (live) setBundles(rows || []) },
      (err) => { if (live) setError(err) },
    )
    return () => { live = false }
  }, [retry])

  const boardRoute = (slug) => '/board/' + encodeURIComponent(slug)
  const selected = route === '/board' ? bundles?.[0] : bundles?.find((bundle) => boardRoute(bundle.slug) === route)
  return (
    <View title="Task board">
      <p className="lede">Track work across a bundle, see who holds a task and open the dependencies it needs.</p>
      {error && <Failure error={error} onRetry={() => setRetry((value) => value + 1)} />}
      {!bundles && !error && <Loading what="bundles" />}
      {bundles?.length === 0 && <p className="state">No bundles yet. <Link to="/browse">Open the bundle library</Link> to get started.</p>}
      {bundles?.length > 0 && (
        <div className="task-board">
          <div className="board-picker field">
            <label htmlFor="board-bundle">Bundle</label>
            <select id="board-bundle" value={selected?.slug || ''} onChange={(event) => navigate(boardRoute(event.target.value))}>
              {!selected && <option value="" disabled>Choose a bundle</option>}
              {bundles.map((bundle) => <option key={bundle.slug} value={bundle.slug}>{bundle.slug}</option>)}
            </select>
          </div>
          {selected ? <BundleBoard key={selected.slug} slug={selected.slug} /> : <p className="state">This bundle is unavailable. Choose another bundle.</p>}
        </div>
      )}
    </View>
  )
}
