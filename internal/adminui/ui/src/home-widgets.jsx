import { Fragment, useEffect, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { inspecting } from './inspect.js'
import { Link } from './router.jsx'
import { Failure, When } from './ui.jsx'
import {
  ADMIN_NEW,
  PARTIAL_LEASES,
  QUIET_LEASES,
  QUIET_NEW,
  QUIET_STALE,
  boardUrl,
  hygieneUrl,
  newOf,
  ofBundles,
  ranOut,
  recentUrl,
  staleOf,
} from './home-widgets.js'
import { pairOf, trendOf, trendWords } from './home-trends.js'

// The cards under the open work on Today (`home-widgets.js` says what each
// keeps of the API's answer). Each loads on its own: a failure is the card's
// own line and the page's other cards stand; a mount reads and nothing is
// polled — the page's Refresh mounts the snapshot again. Every read carries
// `inspect` as the console's switch stands.

const enc = encodeURIComponent
const count = (n) => n.toLocaleString()

// useGet reads one route: the answer, its error, when it came; `again` re-reads.
// No url — a route the session is not answered — is never asked: the answer
// stays empty and no error comes of it. The read is inspected as the switch
// stands when it is made.
export function useGet(url) {
  const [state, setState] = useState({ data: null, error: null, at: 0 })
  const [tick, setTick] = useState(0)
  useEffect(() => {
    if (!url) return undefined
    let live = true
    api.get(withSwitch(url)).then(
      (d) => live && setState({ data: d, error: null, at: Date.now() }),
      (e) => live && setState((s) => ({ ...s, error: e })),
    )
    return () => {
      live = false
    }
  }, [url, tick])
  return { ...state, again: () => setTick((n) => n + 1) }
}

// withSwitch is an address as the console's switch stands now.
const withSwitch = (url) => {
  const on = inspecting()
  return on ? `${url}${url.includes('?') ? '&' : '?'}inspect=true` : url
}

// useOfBundles reads the bundles' listing, then one route of every bundle — as
// the open work reads the boards. A bundle's answer is what its route
// answered, or the error of the read that failed; `again` reads the card over.
export function useOfBundles(route) {
  const [state, setState] = useState({ bundles: null, error: null, answers: new Map() })
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let on = true
    setState({ bundles: null, error: null, answers: new Map() })
    const inspect = inspecting()
    api.get(withSwitch('/api/admin/bundles')).then(
      (rows) => {
        if (!on) return
        setState((s) => ({ ...s, bundles: rows }))
        if (!Array.isArray(rows)) return
        for (const b of rows) {
          api.get(route(b.slug, inspect)).then(
            (d) => on && setState((s) => withAnswer(s, b.slug, { data: d })),
            (e) => on && setState((s) => withAnswer(s, b.slug, { error: e })),
          )
        }
      },
      (e) => on && setState((s) => ({ ...s, error: e })),
    )
    return () => {
      on = false
    }
  }, [tick])
  return { ...state, again: () => setTick((n) => n + 1) }
}

const withAnswer = (s, slug, answer) => ({ ...s, answers: new Map(s.answers).set(slug, answer) })

// pathSegments draws a document's path as its segments, as the Journal draws one (DESIGN.md: a path breaks
// between its segments and never inside one): each segment a box of its own (`.today-seg`), the slash between
// them a text node — the place a line may break.
const pathSegments = (p) =>
  String(p || '')
    .split('/')
    .map((seg, i) => (
      <Fragment key={i}>
        {i > 0 && '/'}
        <span className="today-seg">{seg}</span>
      </Fragment>
    ))

// Trend is the line under a number of Home that the trends' route answered with a pair: the arrow and the
// difference (`↑ +3`, `↓ −3`, `→ ±0`), small, in no colour of good or bad. The line is read in words — «12 this
// week, 9 last week, up by 3» — by a text out of sight, never by the arrow alone. `term` is a visible name for a
// line that stands not under its number. A number with no pair — absent with a why, or no answer yet — draws
// nothing: a number that is not measured is never compared.
export function Trend({ pair, term }) {
  if (!pair) return null
  const t = trendOf(pair)
  return (
    <span className="today-trend">
      {term && <span className="today-trend-term">{term} </span>}
      <span aria-hidden="true">{t.arrow} {t.difference}</span>
      <span className="sr-only">{trendWords(pair, count)}</span>
    </span>
  )
}

// Widget is a card's frame: its heading and the way out of it.
function Widget({ id, heading, to, label, children }) {
  return (
    <section className="panel" aria-labelledby={id}>
      <header className="panel-head">
        <h2 id={id}>{heading}</h2>
        <Link to={to} className="text-action">
          {label}
          {icon('arrow')}
        </Link>
      </header>
      <div className="panel-body">{children}</div>
    </section>
  )
}

// Unread names the bundles whose read failed, one line each, under a card that reads one route of every bundle.
function Unread({ failed, what }) {
  return (
    <ul className="today-unread">
      {failed.map((b) => (
        <li key={b.slug}>
          <Link to={`/browse/${enc(b.slug)}`} className="mono">
            {b.slug}
          </Link>
          : {what} — {b.error.status ? `capsa answered ${b.error.status}.` : 'capsa did not answer.'} {b.error.detail}
        </li>
      ))}
    </ul>
  )
}

// NewDocumentsCard is the week's new documents from the route's answer: the count, the count by bundle and the newest
// five — the title, the bundle, the path and the day, each a way to the concept. `data` null and no error is the read on
// its way; no url — a session without the admin scope — is never asked, and the card says whose read it is. Under the
// count stands the trend of the new documents (`trends`, the numbers of the trends' answer) where the route paired them.
export function NewDocumentsCard({ data, error, again, admin, trends }) {
  const { days, concepts, rows, byBundle } = newOf(data)
  return (
    <Widget id="today-new" heading="New documents" to="/browse" label="Catalogue">
      {!admin && <p className="muted">{ADMIN_NEW}</p>}
      {admin && error && <Failure error={error} onRetry={again} />}
      {admin && !error && !data && <p className="muted">Reading…</p>}
      {admin && data && concepts === 0 && <p className="muted">{QUIET_NEW}</p>}
      {admin && data && concepts > 0 && (
        <>
          <p className="today-counts">
            <span className="num">{count(concepts)}</span> first written in the last {days} days
            <Trend pair={pairOf(trends, 'new_documents')} />
          </p>
          <p className="today-by-bundle">
            {byBundle.map((b) => (
              <span key={b.bundle}>
                <Link to={`/browse/${enc(b.bundle)}`}>{b.bundle}</Link> <span className="num">{count(b.concepts)}</span>
              </span>
            ))}
          </p>
          <ol className="today-rows today-documents">
            {rows.map((row) => (
              <li key={`${row.bundle}/${row.path}`}>
                <span className="today-what">
                  <Link to={`/browse/${enc(row.bundle)}/${String(row.path).split('/').map(enc).join('/')}`}>
                    {row.title || row.path}
                  </Link>
                  <small className="today-what-path">
                    <span className="today-slug">{row.bundle}</span> · {pathSegments(row.path)}
                  </small>
                </span>
                <span className="today-day"><When at={row.created_at} /></span>
              </li>
            ))}
          </ol>
        </>
      )}
    </Widget>
  )
}

// NewDocuments reads the week's new documents — the route of the whole installation, an administrator's alone.
// `trends` is the numbers of the trends' answer, read once by the page.
export function NewDocuments({ admin, trends }) {
  const q = useGet(admin ? recentUrl(inspecting()) : null)
  return <NewDocumentsCard data={q.data} error={q.error} again={q.again} admin={admin} trends={trends} />
}

// ExpiredLeasesCard is the card of the leases that ran out and were not released, from every bundle's board: the count,
// the rows — the title, the bundle, held by whom since when and when the lease ran out — and, where a lane holds more
// than the card reads, the line that says the count is of the cards answered — with rows or without them: a board read
// in part never says that no lease ran out. A bundle whose board was not read is named in one line; the others stand.
export function ExpiredLeasesCard({ q }) {
  const { listed, list, answered, failed, pending } = ofBundles(q)
  const quiet = listed && !pending && failed.length === 0
  const { rows, count: total, partial } = ranOut(answered.map(({ slug, data }) => ({ slug, board: data })))
  return (
    <Widget id="today-leases" heading="Leases that ran out" to="/board" label="Task board">
      {q.error && <Failure error={q.error} onRetry={q.again} />}
      {!q.error && !listed && <p className="muted">Reading…</p>}
      {listed && list.length === 0 && <p className="muted">No bundle holds a task yet.</p>}
      {rows.length > 0 && (
        <>
          <p className="today-counts">
            <span className="num">{count(total)}</span> ran out and not released
          </p>
          <ol className="today-work">
            {rows.map(({ slug, card }) => (
              <li key={`${slug}/${card.path}`}>
                <Link to={`/board/${enc(slug)}`} className="today-task">
                  <span className="today-task-name">
                    <span className="today-task-title">{card.title || card.path}</span>
                    <span className="today-task-path">
                      <span className="today-slug">{slug}</span> · {card.path}
                    </span>
                  </span>
                  <span className="today-state">
                    {card.lease && (
                      <span>
                        held by {card.lease.holder} since <When at={card.lease.claimed_at} />
                      </span>
                    )}
                    <span>
                      ran out <When at={card.lease?.expires_at} />
                    </span>
                  </span>
                </Link>
              </li>
            ))}
          </ol>
        </>
      )}
      {partial && <p className="muted today-caption">{PARTIAL_LEASES}</p>}
      {failed.length > 0 && <Unread failed={failed} what="its board was not read" />}
      {pending && <p className="muted">Reading the boards…</p>}
      {quiet && rows.length === 0 && !partial && <p className="muted">{QUIET_LEASES}</p>}
      {failed.length > 0 && (
        <button type="button" className="btn btn-quiet" onClick={q.again}>
          {icon('refresh')}Try again
        </button>
      )}
    </Widget>
  )
}

// ExpiredLeases reads every bundle's board, as the open work does.
export function ExpiredLeases() {
  const q = useOfBundles(boardUrl)
  return <ExpiredLeasesCard q={q} />
}

// StaleCard is the stale concepts by bundle, from every bundle's hygiene: the bundles with any named, the worst first,
// each a way to its hygiene; the count is their sum.
export function StaleCard({ q }) {
  const { listed, answered, failed, pending } = ofBundles(q)
  const rows = staleOf(answered.map(({ slug, data }) => ({ slug, hygiene: data })))
  const total = rows.reduce((n, row) => n + row.stale, 0)
  return (
    <Widget id="today-stale" heading="Stale concepts" to="/review" label="Review">
      {q.error && <Failure error={q.error} onRetry={q.again} />}
      {!q.error && !listed && <p className="muted">Reading…</p>}
      {rows.length > 0 && (
        <>
          <p className="today-counts">
            <span className="num">{count(total)}</span> stale in <span className="num">{count(rows.length)}</span> {rows.length === 1 ? 'base' : 'bases'}
          </p>
          <ol className="today-work">
            {rows.map(({ slug, stale }) => (
              <li key={slug}>
                <Link to={`/hygiene/${enc(slug)}`} className="today-task">
                  <span className="today-task-name">
                    <span className="today-task-title">{slug}</span>
                  </span>
                  <span className="today-state">
                    <span className="today-held">{count(stale)} stale</span>
                  </span>
                </Link>
              </li>
            ))}
          </ol>
        </>
      )}
      {failed.length > 0 && <Unread failed={failed} what="its hygiene was not read" />}
      {pending && <p className="muted">Reading the hygiene…</p>}
      {listed && !pending && failed.length === 0 && rows.length === 0 && <p className="muted">{QUIET_STALE}</p>}
      {failed.length > 0 && (
        <button type="button" className="btn btn-quiet" onClick={q.again}>
          {icon('refresh')}Try again
        </button>
      )}
    </Widget>
  )
}

// Stale reads every bundle's hygiene.
export function Stale() {
  const q = useOfBundles(hygieneUrl)
  return <StaleCard q={q} />
}
