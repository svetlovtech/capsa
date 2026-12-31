import { useEffect, useState } from 'react'
import { api } from './api.js'
import { isAdmin, memberStatus } from './access.js'
import { Weave } from './weave.jsx'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import Misses from './misses.jsx'
import { targetOf } from './logs.jsx'
import { inspecting, withInspect } from './inspect.js'
import { PAGE, countsLine, leftOut, rowsOf, totalsOf, workOf } from './open-work.js'
import { conceptsOf, edgesOf, lineOf } from './home-data.js'
import { Failure, View, When } from './ui.jsx'
import { ExpiredLeases, NewDocuments, Stale, Trend, useGet } from './home-widgets.jsx'
import { pairOf, trendsUrl } from './home-trends.js'
import './home.css'

// All reads happen on mount or manual refresh. The board reads can fail independently.
// Beside the changes stands what the agents asked and did not find: the memory's
// gaps, each a way to read the answer. Under the open work stand the cards of
// `home-widgets.jsx`: the week's new documents, the leases that ran out and
// the stale concepts. Every read of the page carries `inspect` as the
// console's switch stands (`home-widgets.jsx`). Each number the trends' route
// answers with a pair — the bundles and the concepts, the new documents, the
// searches that found nothing — stands beside last week's: one small line
// under it, the arrow and the difference (`home-trends.js`); a number the
// store cannot answer for last week stands alone.
const CHANGES = 8

const enc = encodeURIComponent
const count = (n) => n.toLocaleString()

// Show totals only after the appropriate route for this session answers.
// An unavailable index and an empty one have different remedies. Under the
// bundles and the concepts stands the trend of each where the trends answered
// a pair (`trends`, the numbers of their answer); the edges and the indexed
// chunks have none to stand.
export function Overview({ status, live, rows, trends }) {
  const s = status.data
  const concepts = conceptsOf(rows)
  // The edges are summed over the rows shown, never kept by the page.
  const edges = edgesOf(rows)
  const total = s?.chunks_total ?? 0
  const indexed = s?.chunks_indexed ?? 0
  const pct = total ? Math.round(100 * indexed / total) : null
  return (
    <>
      {live.error && <Failure error={live.error} onRetry={live.again} />}
      {status.error && <Failure error={status.error} onRetry={status.again} />}
      {s && (
        <section className="overview" aria-label="Workspace summary">
          <Weave />
          <dl>
            <div>
              <dt><Link to="/browse">{icon('folder')}Bundles</Link></dt>
              <dd>
                {count(rows.length)}
                <Trend pair={pairOf(trends, 'bundles')} />
              </dd>
            </div>
            <div>
              <dt><Link to="/browse">{icon('stack')}Concepts</Link></dt>
              <dd>
                {count(concepts)}
                <Trend pair={pairOf(trends, 'concepts')} />
              </dd>
            </div>
            <div>
              <dt><Link to="/map">{icon('edges')}Edges</Link></dt>
              <dd>{count(edges)}</dd>
            </div>
            <div>
              <dt>{icon('activity')}Indexed chunks</dt>
              <dd>{count(indexed)} <small>of {count(total)}</small></dd>
              {/* The bar is the picture of the «of» above it; its per cent said the same figure a third time. */}
              {pct !== null && (
                <div className="fraction">
                  <progress value={indexed} max={total} aria-label="Indexed chunks" />
                </div>
              )}
            </div>
          </dl>
          <p className="overview-note">An edge is a link from one concept to another. The near edges of meaning are not counted.</p>
          <div className="service-line">
            {live.data && <span className="online">{icon('check')}Server online</span>}
            <Link to="/search">{s.member ? 'Search memory' : s.embeddings ? 'Word and vector search' : 'Word search only'}</Link>
            {!s.member && <Link to="/state">{s.stale_embeddings > 0 ? count(s.stale_embeddings) + ' stale embeddings' : 'System status'}{icon('arrow')}</Link>}
          </div>
        </section>
      )}
    </>
  )
}

function Bundles({ rows, admin }) {
  const [all, setAll] = useState(false)
  return (
    <section className="panel" aria-labelledby="today-bundles">
      <header className="panel-head">
        <h2 id="today-bundles">Knowledge bundles</h2>
        <Link to="/map" className="text-action">Graph{icon('arrow')}</Link>
        <Link to="/browse" className="text-action">Catalogue{icon('arrow')}</Link>
      </header>
      {rows.length === 0 ? (
        <p className="panel-empty">
          {admin ? <Link to="/tokens">Create your first bundle</Link> : 'Ask an owner or administrator to give you access to a base.'}
        </p>
      ) : (
        <ul className="bundle-list">
          {(all ? rows : rows.slice(0, 5)).map((row) => (
            <li key={row.slug}>
              <Link to={`/browse/${enc(row.slug)}`}>
                <span className="folder-art">{icon('folder')}</span>
                <span className="bundle-name">{row.title || row.slug}
                  <small>{row.title ? row.slug + ' · ' : ''}{lineOf(row, count)}</small>
                </span>
                {/* A base's own share; with one base it is the band's figure, said there. */}
                {rows.length > 1 && <span className="bundle-index">{count(row.indexed)} / {count(row.chunks)}<small>indexed</small></span>}
                {icon('arrow')}
              </Link>
            </li>
          ))}
        </ul>
      )}
      {rows.length > 5 && <button type="button" className="btn btn-quiet show-all" aria-expanded={all} onClick={() => setAll(!all)}>
        {all ? 'Show fewer' : 'Show all ' + count(rows.length) + ' bundles'}
      </button>}
    </section>
  )
}

function Changes() {
  const [all, setAll] = useState(false)
  const q = useGet(`/api/admin/changes?newest&limit=${CHANGES}`)
  return (
    <section className="panel" aria-labelledby="today-changes">
      <header className="panel-head">
        <h2 id="today-changes">Recent changes</h2>
        <Link to="/logs" className="text-action">
          View activity{icon('arrow')}
        </Link>
      </header>
      <div className="panel-body">
        {q.error && <Failure error={q.error} onRetry={q.again} />}
        {!q.error && !q.data && <p className="muted">Reading…</p>}
        {q.data && q.data.changes.length === 0 && <p className="muted">Changes will appear here when someone saves a note.</p>}
        {q.data && q.data.changes.length > 0 && (
          <ol className="today-rows">
            {(all ? q.data.changes : q.data.changes.slice(0, 5)).map((c) => {
              const to = targetOf(c)
              return (
                <li key={c.cursor}>
                  <span className="event-icon">{icon(c.kind.startsWith('task.') ? 'tasks' : c.kind.startsWith('bundle.') ? 'folder' : 'api')}</span>
                  <span className="today-what">
                    {to ? <Link to={to}>{c.path || c.bundle}</Link> : <strong>{c.path || c.bundle || c.kind}</strong>}
                    <small>{c.actor || 'System'} · {c.kind}</small>
                  </span>
                  <When at={c.at} />
                </li>
              )
            })}
          </ol>
        )}
        {q.data?.changes.length > 5 && <button className="btn btn-quiet show-all" aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? 'Show fewer' : 'Show all ' + count(q.data.changes.length) + ' recent changes'}
        </button>}
      </div>
    </section>
  )
}

// useOpenWork reads what the card shows: the bundles, then each bundle's
// board once — as a group of the Board's every-bundle page is read. A
// bundle's answer is its open work, or the error of the read that failed;
// `again` reads the card over. A mount reads; nothing is polled.
function useOpenWork() {
  const [bundles, setBundles] = useState(null)
  const [error, setError] = useState(null)
  const [answers, setAnswers] = useState(() => new Map())
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let on = true
    setBundles(null)
    setError(null)
    setAnswers(new Map())
    const inspect = inspecting()
    api.get(withInspect('/api/admin/bundles', inspect)).then(
      (rows) => {
        if (!on) return
        setBundles(rows)
        if (!Array.isArray(rows)) return
        for (const b of rows) {
          api.get(withInspect(`/api/admin/bundles/${enc(b.slug)}/tasks/board?limit=${PAGE}`, inspect)).then(
            (d) => on && setAnswers((m) => new Map(m).set(b.slug, { work: workOf(d) })),
            (e) => on && setAnswers((m) => new Map(m).set(b.slug, { error: e })),
          )
        }
      },
      (e) => on && setError(e),
    )
    return () => {
      on = false
    }
  }, [tick])
  return { bundles, error, answers, again: () => setTick((n) => n + 1) }
}

// Held is a task in progress as the card says it: who holds it, since when
// and until when — the Board's own words, each time an age with its stamp in
// the title. A task in progress that nobody holds says so.
function Held({ lease }) {
  if (!lease) return <span className="today-held">in progress, held by nobody</span>
  return (
    <>
      <span className="today-held">held by {lease.holder}</span>
      <span>
        since <When at={lease.claimed_at} />
      </span>
      <span>
        free <When at={lease.expires_at} />
      </span>
    </>
  )
}

// State is a task's state in words: a held task — who holds it and for how
// long; an open one — ready, or blocked by how many. An open task that is
// neither, a live lease on it, is said not ready — never ready.
function State({ card }) {
  if (card.status === 'in_progress') return <Held lease={card.lease} />
  if (card.ready) return <span className="today-held">ready</span>
  const blocked = card.blocked_by?.length ?? 0
  return <span className="today-held">{blocked > 0 ? `blocked by ${blocked}` : 'not ready'}</span>
}

// Task is a row: the title, the bundle and the path, the state — one link to
// the bundle's board, where a claim is made. Today writes nothing.
function Task({ slug, card }) {
  return (
    <li>
      <Link to={`/board/${enc(slug)}`} className="today-task">
        <span className="today-task-name">
          <span className="today-task-title">{card.title || card.path}</span>
          <span className="today-task-path">
            <span className="today-slug">{slug}</span> · {card.path}
          </span>
        </span>
        <span className={card.ready ? 'today-state ready' : 'today-state'}>
          <State card={card} />
        </span>
      </Link>
    </li>
  )
}

// OpenWork is the card of the open work: the tasks in progress of every
// bundle first, the oldest claim first, then the open ones in the board's
// order — at most eight rows, each a way to its bundle's board. The heading
// line counts the columns over the bundles that answered. A bundle whose
// read failed is named in one line; the others stand.
function OpenWork({ admin }) {
  const q = useOpenWork()
  // listed: the bundles' listing answered; until then the card says it reads.
  const listed = Array.isArray(q.bundles)
  const list = listed ? q.bundles : []
  // A bundle's answer: `work` when its board was read, `error` when the read
  // failed, neither while the read is on its way.
  const answers = list.map((b) => ({ slug: b.slug, ...(q.answers.get(b.slug) ?? {}) }))
  const read = answers.filter((b) => b.work)
  const failed = answers.filter((b) => b.error)
  const pending = answers.length > read.length + failed.length
  const rows = rowsOf(read)
  const totals = totalsOf(read)
  const quiet = list.length > 0 && !pending && failed.length === 0 && totals.inProgress + totals.open === 0
  return (
    <section className="panel" aria-labelledby="today-work">
      <header className="panel-head">
        <h2 id="today-work">Open tasks</h2>
        <Link to="/board" className="text-action">
          Task board{icon('arrow')}
        </Link>
      </header>
      <div className="panel-body">
        {q.error && <Failure error={q.error} onRetry={q.again} />}
        {!q.error && !listed && <p className="muted">Reading…</p>}
        {listed && list.length === 0 && (
          <p className="muted">
            {admin ? (
              <>
                Tasks belong to a bundle. <Link to="/tokens">Create a bundle</Link> to get started.
              </>
            ) : (
              'No boards available yet.'
            )}
          </p>
        )}
        {read.length > 0 && countsLine(totals) && (
          <p className="today-counts">
            <span className="num">{count(totals.inProgress)}</span> in progress · <span className="num">{count(totals.open)}</span> open
          </p>
        )}
        {rows.length > 0 && (
          <ol className="today-work">
            {rows.map(({ slug, card }) => (
              <Task key={`${slug}/${card.path}`} slug={slug} card={card} />
            ))}
          </ol>
        )}
        {leftOut(read, rows).map((b) => (
          <p key={b.slug} className="today-more">
            <Link to={`/board/${enc(b.slug)}`}>
              <span className="mono">{b.slug}</span> · and {count(b.more)} more{icon('arrow')}
            </Link>
          </p>
        ))}
        {failed.length > 0 && (
          <ul className="today-unread">
            {failed.map((b) => (
              <li key={b.slug}>
                <Link to={`/board/${enc(b.slug)}`} className="mono">
                  {b.slug}
                </Link>
                : its board was not read — {b.error.status ? `capsa answered ${b.error.status}.` : 'capsa did not answer.'} {b.error.detail}
              </li>
            ))}
          </ul>
        )}
        {pending && <p className="muted">Reading the boards…</p>}
        {quiet && (
          <p className="muted">
            All caught up. <Link to="/board">Open the task board</Link>.
          </p>
        )}
        {failed.length > 0 && (
          <button type="button" className="btn btn-quiet" onClick={q.again}>
            {icon('refresh')}Try again
          </button>
        )}
      </div>
    </section>
  )
}

function Sections({ sections }) {
  return (
    <details className="workspace-guide">
      <summary>Workspace guide</summary>
      <ul className="contents">
        {sections.map((section) => (
          <li key={section.path}>
            <Link to={section.path}>{section.label}</Link>
            <span>{section.task}</span>
          </li>
        ))}
      </ul>
    </details>
  )
}

export default function Home({ sections, me }) {
  const [refresh, setRefresh] = useState(0)
  return (
    <View title="Workspace overview">
      <div className="today-head">
        <span>{new Date().toLocaleDateString('en-US', { weekday: 'long', day: 'numeric', month: 'long' })}</span>
        <button className="btn" type="button" onClick={() => setRefresh(n => n + 1)}>{icon('refresh')}Refresh</button>
      </div>
      <Snapshot key={refresh} sections={sections} me={me} />
    </View>
  )
}

function Snapshot({ sections, me }) {
  const live = useGet('/healthz')
  const admin = isAdmin(me)
  // `rows=1` walks every chunk, so it is asked on a mount and on a refresh
  // alone, never on a poll. /status is the installation's: an administrator's
  // route alone — a user's Today asks their bases and nothing more.
  const whole = useGet(admin ? '/api/admin/status?rows=1' : null)
  const own = useGet(admin ? null : '/api/admin/bundles')
  const status = admin ? whole : { data: memberStatus(own.data), error: own.error, again: own.again }
  const rows = status.data?.bundles || []
  // The trends are the whole installation's too: one read of the page, asked of an administrator alone. A
  // read that failed leaves every number as it stands — nothing is compared.
  const trend = useGet(admin ? trendsUrl(inspecting()) : null)
  const trends = trend.data?.numbers
  // The trend of the misses stands under the counts of its card, as every line of Home stands under its number.
  const misses = pairOf(trends, 'misses')
  return (
    <>
      <Overview status={status} live={live} rows={rows} trends={trends} />
      <div className="today today-trio">
        {status.data ? <Bundles rows={rows} admin={admin} /> : <p className="muted" role="status">{status.error ? 'Bundle totals unavailable' : 'Reading bundles…'}</p>}
        <Changes />
        <Misses
          heading="What the agents asked and did not find"
          id="today-misses"
          limit={5}
          paged={false}
          underCounts={misses ? <Trend pair={misses} /> : undefined}
          foot={
            <Link to="/search" className="text-action">
              Every one{icon('arrow')}
            </Link>
          }
        />
      </div>
      <div className="today today-wide">
        <OpenWork admin={admin} />
      </div>
      <div className="today today-trio">
        <NewDocuments admin={admin} trends={trends} />
        <ExpiredLeases />
        <Stale />
      </div>
      <Sections sections={sections.filter((section) => section.path !== '/')} />
    </>
  )
}
