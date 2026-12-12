import { useEffect, useState } from 'react'
import { api } from './api.js'
import { isAdmin, memberStatus } from './access.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import Misses from './misses.jsx'
import { targetOf } from './logs.jsx'
import { PAGE, countsLine, leftOut, rowsOf, totalsOf, workOf } from './open-work.js'
import { Failure, View, When } from './ui.jsx'
import './home.css'

// Today — the first screen. The owner's case is a person who works through
// agents and comes back weeks later: the page answers, before any section is
// chosen, is it healthy, what the agents changed, which task is open and who
// holds it — each row a way into the screen that holds the whole of it. Beside
// the changes stands what the agents asked and did not find: the memory's
// gaps, each a way to read the answer. Then the bundles, and the five sections
// after Today — this page is the sixth — with the task each answers.
//
// Nothing here is computed from a sample and nothing is stored: the figures
// are /status's for an administrator and their bases' counts for a user — the
// installation's route is never asked of a session it would refuse — the rows
// are the newest the routes answer, read on a mount and on a refresh.
const CHANGES = 8

const enc = encodeURIComponent
const count = (n) => n.toLocaleString()

// useGet reads one route: the answer, its error, when it came; `again` re-reads.
// No url — a route the session is not answered — is never asked: the answer
// stays empty and no error comes of it.
function useGet(url) {
  const [state, setState] = useState({ data: null, error: null, at: 0 })
  const [tick, setTick] = useState(0)
  useEffect(() => {
    if (!url) return undefined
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
// a vector, the open tasks — each a way to the screen that says more. For a
// user the sentence names what their session is answered: their bases' chunks,
// the search and the tasks. The search's legs and the chunks to make again are
// the installation's figures — /status is an administrator's route — and are
// not asked for; System is not their screen, so nothing leads there.
function Health({ live, status }) {
  if (live.error) return <Failure error={live.error} onRetry={live.again} />
  if (!live.data || (status.data === null && !status.error)) return <p className="today-health">Asking capsa…</p>
  const s = status.data
  return (
    <p className="today-health">
      <span className="today-ok">capsa is answering.</span>{' '}
      {status.error ? (
        <Failure error={status.error} onRetry={status.again} />
      ) : s.member ? (
        <>
          <Link to="/search">Search</Link>
          {s.chunks_total > 0 && (
            <>
              {' · '}
              {count(s.chunks_indexed)} of {count(s.chunks_total)} chunks with a vector
            </>
          )}
          {' · '}
          <Link to="/board">the tasks</Link>
        </>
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
        {/* The indexing is inspected on System — an administrator's screen. */}
        {!status.data?.member && (
          <Link to="/state" className="text-action">
            Inspect indexing{icon('arrow')}
          </Link>
        )}
      </div>
      <IndexStack />
    </section>
  )
}

function Totals({ rows }) {
  const concepts = rows.reduce((n, row) => n + row.concepts, 0)
  const metrics = [
    ['folder', 'Bundles', rows.length, '/browse'],
    ['stack', 'Concepts', concepts, '/browse'],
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

function Bundles({ rows, admin }) {
  return (
    <section className="panel" aria-labelledby="today-bundles">
      <header className="panel-head">
        <h2 id="today-bundles">Bundles</h2>
        <Link to="/browse" className="text-action">
          The catalogue{icon('arrow')}
        </Link>
      </header>
      {rows.length === 0 ? (
        // A base is made on Tokens, by an administrator: a user is not led to that form.
        admin ? (
          <p className="panel-empty">
            No bundle yet. <Link to="/tokens">New bundle</Link> makes the first.
          </p>
        ) : (
          <p className="panel-empty">No base is given to you yet: an administrator makes one, or an owner of one gives it.</p>
        )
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
    api.get('/api/admin/bundles').then(
      (rows) => {
        if (!on) return
        setBundles(rows)
        if (!Array.isArray(rows)) return
        for (const b of rows) {
          api.get(`/api/admin/bundles/${enc(b.slug)}/tasks/board?limit=${PAGE}`).then(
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
        <span className="today-state">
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
        <h2 id="today-work">The open work</h2>
        <Link to="/board" className="text-action">
          Every board{icon('arrow')}
        </Link>
      </header>
      <div className="panel-body">
        {q.error && <Failure error={q.error} onRetry={q.again} />}
        {!q.error && !listed && <p className="muted">Reading…</p>}
        {listed && list.length === 0 && (
          <p className="muted">
            {admin ? (
              <>
                No bundle yet. <Link to="/tokens">New bundle</Link> makes the first.
              </>
            ) : (
              'No base is given to you yet: an administrator makes one, or an owner of one gives it.'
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
            No task is open. A task is made on <Link to="/board">a bundle&apos;s board</Link>.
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

export default function Home({ sections, me }) {
  const live = useGet('/healthz')
  const admin = isAdmin(me)
  // `rows=1` walks every chunk, so it is asked on a mount and on a refresh
  // alone, never on a poll. /status is the installation's: an administrator's
  // route alone — a user's Today asks their bases and nothing more.
  const whole = useGet(admin ? '/api/admin/status?rows=1' : null)
  const own = useGet(admin ? null : '/api/admin/bundles')
  const status = admin ? whole : { data: memberStatus(own.data), error: own.error, again: own.again }
  const rows = status.data?.bundles || []
  return (
    <View title="Today">
      <div className="today today-top">
        <Index live={live} status={status} />
        <Totals rows={rows} />
      </div>
      <div className="today">
        <Changes />
        <Misses
          heading="What the agents asked and did not find"
          id="today-misses"
          limit={5}
          paged={false}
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
      <div className="today">
        <Bundles rows={rows} admin={admin} />
        <Sections sections={sections.filter((section) => section.path !== '/')} />
      </div>
    </View>
  )
}
