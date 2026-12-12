// Memory, Review (/review, /review/<slug>): what is stale, doubled or broken in a bundle — the
// concepts that carry a finding of one of six rules of the linter, ranked the rare and the grave
// first, as memory_health answers them with review.
// - /review: one row a bundle the session may read the review of — the slug, its candidates and the
//   six counts. The row opens its screen.
// - /review/<slug>: the six reasons as figures, each a filter (the route's query, ?reason=); the
//   candidates, twenty a page and more by the cursor the route answers; every path a way to the
//   concept in the catalogue, with its reasons.
// The answer is identifiers and figures alone: a path, a type, a status, a version, a rule and its
// figures. age_days is the days since the last write — shown as a figure and worded as one, never
// as a verdict: stale does not mean false. Nothing is edited here: the line edits are Hygiene's.
// Every string of the API is a text node.
import { Fragment, useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { levelOn, notGiven, refused } from './access.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Failure, Loading, View, When } from './ui.jsx'
import { advanced, asked, pagesOf, readableOf, slugOf, turned, withoutLint } from './review-data.js'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import './review.css'

const enc = encodeURIComponent
const encPath = (p) => String(p || '').split('/').map(enc).join('/')
const apiBase = (slug) => `/api/admin/bundles/${enc(slug)}`
const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')
// PAGE is how many candidates a page holds. The route cuts the page and answers the cursor of the next.
const PAGE = 20
// ALL asks every reason — the route's own word.
const ALL = 'all'

// REASONS is the review's reasons in the service's order (docs/mcp.md): the rare and the grave first.
// A reason is its key in the answer, its name in words, the rule of the linter whose finding makes a
// candidate, and what it counts.
const REASONS = [
  ['stale', 'Stale', 'OKF-I005', 'Past stale_after: the content is to be checked again. Stale does not mean false.'],
  ['shared_title', 'Shared titles', 'CAPSA-I017', 'Two current concepts share a title, once case and whitespace are normalised.'],
  ['superseded_loop', 'Supersession loops', 'OKF-W024', 'A deprecated concept whose chain of successors closes on itself and reaches no current one.'],
  ['links_to_deprecated', 'Links to the deprecated', 'OKF-I015', "A current concept's link or mapped field points at a deprecated one."],
  ['island', 'Islands', 'CAPSA-I015', 'A current concept with no link in and no link out: found by its own words alone.'],
  ['dangling_link', 'Dangling links', 'OKF-I007', 'A link whose target is not in the bundle: knowledge nobody has written yet.'],
]
const nameOfRule = (rule) => (REASONS.find(([, , id]) => id === rule) || [null, rule])[1]

// reviewUrl is a page's address on the admin API: the reason when one is picked, and the cursor of
// the page — never one of another reason, which the route refuses.
function reviewUrl(slug, reason, cursor) {
  const query = new URLSearchParams({ limit: String(PAGE) })
  if (reason && reason !== ALL) query.set('reason', reason)
  if (cursor) query.set('cursor', cursor)
  return `${apiBase(slug)}/review?${query}`
}

// reasonOf reads the route's query: the reason the address names, when it is one of the review's;
// every other is ALL, so a reason the route would refuse is never asked.
function reasonOf(search) {
  const asked = new URLSearchParams(search).get('reason')
  return REASONS.some(([key]) => key === asked) ? asked : ALL
}

// written is age_days as a figure in words: the days since the last write, and nothing more.
function written(days) {
  if (days === 0) return 'last written today'
  return `last written ${count(days)} ${days === 1 ? 'day' : 'days'} ago`
}

// loadReviews reads the list: the session's bundles, then the first candidate of each one's review —
// one request a bundle, for its counts (Hygiene's list reads a bundle's summary the same way). A
// bundle whose review is not found is left out, as the API leaves a bundle out of a read; another
// failure is the row's own. readable names the bundles whose review the session is answered
// (readableOf, review-data.js): a line a slug, null for every one of the list.
async function loadReviews(readable) {
  const list = await api.get('/api/admin/bundles')
  const rows = await Promise.all(
    asked(list, readable).map(async (b) => {
      try {
        return { slug: b.slug, r: await api.get(reviewUrl(b.slug, ALL, null)) }
      } catch (err) {
        return err.status === 404 ? null : { slug: b.slug, error: err }
      }
    }),
  )
  return rows.filter(Boolean)
}

// useRows is the list's read: loadReviews, the time of the read, a reload.
function useRows(readable) {
  const [data, setData] = useState(null)
  const [at, setAt] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    setData(null)
    setError(null)
    loadReviews(readable).then(
      (d) => {
        if (!live) return
        setData(d)
        setAt(Date.now())
      },
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [readable, tick])
  return { data, at, error, reload: () => setTick((n) => n + 1) }
}

// AFTER is how many columns of the list follow the bundle's slug: the cells one row spans to say one thing.
const AFTER = 2 + REASONS.length

// BundleRow is the list's row: a bundle, its candidates and the six counts. A bundle with no
// candidate says so; a row whose read failed says that instead of a count.
function BundleRow({ row }) {
  const to = `/review/${enc(row.slug)}`
  if (row.error)
    return (
      <tr>
        <td className="hyg-key">
          <Link to={to}>{row.slug}</Link>
        </td>
        <td colSpan={AFTER} className="hyg-failed">
          capsa answered {row.error.status || 'nothing'} — {row.error.detail}
        </td>
      </tr>
    )
  const by = row.r.by_reason || {}
  return (
    <tr>
      <td className="hyg-key">
        <Link to={to}>{row.slug}</Link>
      </td>
      <td className="num" data-label="Candidates">
        {count(row.r.total)}
      </td>
      {row.r.total === 0 ? (
        <td colSpan={REASONS.length}>Nothing to review</td>
      ) : (
        REASONS.map(([key, name]) => (
          <td key={key} className="num" data-label={name}>
            <span className={by[key] ? undefined : 'rev-zero'}>{count(by[key])}</span>
          </td>
        ))
      )}
    </tr>
  )
}

// ReviewBundles is /review: every bundle the session is answered the review of, a row each — for an
// administrator every base, whatever grant /me still carries. A member's grant that names no `lint`
// group is not asked — the route is 403 to it — and is named in a line under the list, with who
// gives the group.
function ReviewBundles({ me }) {
  // readable is a string and never an array: an array is new at every render, and the list would be
  // read again — a lint of every bundle — without end (seen in a browser as a member).
  const readable = readableOf(me)
  const left = withoutLint(me)
  const q = useRows(readable)
  return (
    <View title="Review">
      <p className="lede">What is stale, doubled or broken — the candidates of every bundle by reason, one row a bundle.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      {q.error && <Failure error={q.error} onRetry={q.reload} />}
      {!q.error && !q.data && <Loading what="the bundles' reviews" />}
      {q.data && q.data.length === 0 && left.length === 0 && (
        <p className="state">No bundle to read yet. One is made behind a token that may — through memory_store, or the admin API&apos;s POST /bundles.</p>
      )}
      {q.data && q.data.length > 0 && (
        <>
          <div className="rev-toolbar">
            <p className="state">Read {q.at ? <When at={q.at} /> : '—'}</p>
            <button type="button" className="btn btn-quiet" onClick={q.reload}>
              {icon('refresh')}Refresh
            </button>
          </div>
          <div className="table-wrap hyg-cards">
            <table className="table">
              <thead>
                <tr>
                  <th>Bundle</th>
                  <th className="num">Candidates</th>
                  {REASONS.map(([, name]) => (
                    <th key={name} className="num">
                      {name}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {q.data.map((row) => (
                  <BundleRow key={row.slug} row={row} />
                ))}
              </tbody>
            </table>
          </div>
          <p className="help">
            A row opens the bundle&apos;s review: the reasons as figures, a filter each, and the candidates — a way to every concept. A concept with two reasons is counted under both.
          </p>
        </>
      )}
      {left.length > 0 && (
        <p className="state" role="status">
          {left.map((b, i) => (
            <span key={b.slug}>
              {i > 0 && ' '}
              {refused(me, b.slug, 'read', 'lint', 'the review')}
            </span>
          ))}
        </p>
      )}
    </View>
  )
}

// Reasons is the six reasons as figures: each its count in the bundle and what it counts, a button
// that filters the candidates by it; the one picked is pressed. A zero is muted — the digit is the
// meaning, the colour is not. The counts are the bundle&apos;s, whatever the filter asks.
function Reasons({ by, picked, onPick }) {
  return (
    <ul className="rev-reasons" aria-label="The reasons of the review">
      {REASONS.map(([key, name, , what]) => (
        <li key={key}>
          <button type="button" className="rev-reason" aria-pressed={picked === key} onClick={() => onPick(picked === key ? ALL : key)}>
            <span className={by[key] ? 'rev-reason-value' : 'rev-reason-value rev-zero'}>{count(by[key])}</span>
            <span className="rev-reason-name">{name}</span>
            <span className="rev-reason-what">{what}</span>
          </button>
        </li>
      ))}
    </ul>
  )
}

// Candidate is one concept of the review: its path a way to the concept in the catalogue, its type,
// its status and its version, and a line a reason — the rule, its name and its figures. The days
// since the last write are said as a figure: no reason is called wrong here. The path is drawn a
// segment a box (review.css, `.rev-seg`): it breaks between its segments alone, never inside one.
function Candidate({ slug, c }) {
  return (
    <li className="rev-candidate">
      <Link className="rev-path" to={`/browse/${enc(slug)}/${encPath(c.path)}`}>
        {String(c.path || '').split('/').map((seg, i) => (
          <Fragment key={i}>
            {i > 0 && '/'}
            <span className="rev-seg">{seg}</span>
          </Fragment>
        ))}
      </Link>
      <p className="rev-meta">
        {c.type} · {c.status} · v{c.version}
      </p>
      <ul className="rev-why">
        {(Array.isArray(c.reasons) ? c.reasons : []).map((r, i) => (
          <li key={i}>
            <span className="mono">{r.rule}</span> {nameOfRule(r.rule)}
            {r.figures?.findings > 1 && ` · ${count(r.figures.findings)} findings`}
            {Number.isInteger(r.figures?.age_days) && ` · ${written(r.figures.age_days)}`}
          </li>
        ))}
      </ul>
    </li>
  )
}

// Candidates is the page: the line of how many and under what, the list, and the two ways by the
// cursor. The route answers the cursor of the next page and nothing of the one before: the pages
// read are kept, so Previous asks a cursor that was answered and never a page cut here. While a
// page is read the list says so and the ways stay: a page turned back to is not the end of the
// one before it — `last` is the page answered last.
function Candidates({ slug, data, last, reason, onPick, mine, onTurn, onNext }) {
  const rows = Array.isArray(data?.candidates) ? data.candidates : []
  const name = REASONS.find(([key]) => key === reason)?.[1]
  return (
    <section className="rev-section" aria-label="The candidates" aria-busy={!data}>
      {data && (
        <div className="rev-toolbar">
          <p className="state">
            {count(data.total)} {data.total === 1 ? 'candidate' : 'candidates'}
            {name && (
              <>
                {' '}
                under {name} ·{' '}
                <button type="button" className="btn btn-quiet btn-sm" onClick={() => onPick(ALL)}>
                  Every reason
                </button>
              </>
            )}
            {mine.at > 0 && ` · page ${mine.at + 1}`}
          </p>
        </div>
      )}
      {!data ? (
        <Loading what="the page" />
      ) : rows.length === 0 ? (
        <p className="state">Nothing to review{reason === ALL ? '' : ' under this reason'}.</p>
      ) : (
        <ul className="rev-list">
          {rows.map((c) => (
            <Candidate key={c.path} slug={slug} c={c} />
          ))}
        </ul>
      )}
      {(mine.at > 0 || (data || last)?.next_cursor) && (
        <p className="rev-pager">
          <button type="button" className="btn btn-quiet" disabled={mine.at === 0} onClick={() => onTurn(mine.at - 1)}>
            Previous {PAGE}
          </button>
          <button type="button" className="btn btn-quiet" disabled={!data?.next_cursor} onClick={onNext}>
            Next {PAGE}
          </button>
        </p>
      )}
    </section>
  )
}

// ReviewBundle is /review/<slug>: one page of the bundle&apos;s review, read by the reason the
// address names and the cursor of the page. A bundle the token may not read is not found, as every
// read: the API&apos;s detail says so.
function ReviewBundle({ slug, reason, onPick }) {
  // pages: the cursors of the pages read under one reason, and the place of the one shown. A
  // reason&apos;s change is a new set of pages, made as the screen renders: the pages of the reason
  // before are let go, and a reason opened again starts at its first page.
  const [pages, setPages] = useState(() => pagesOf(null, reason))
  if (pages.reason !== reason) setPages(pagesOf(pages, reason))
  // answer is the page read, with the reason and the cursor it was asked for: a page turned to
  // never draws the rows of the one before under its own number, for a frame.
  const [answer, setAnswer] = useState({ of: null, data: null })
  // last is the page answered last: the reasons&apos; figures and the two ways stand on it while the
  // next page is read, so the controls a keyboard works with never leave the tree.
  const [last, setLast] = useState(null)
  const [at, setAt] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  // used is the control a way of the page was used from — a reason&apos;s figure, Next, Previous,
  // Refresh — and whether it is one of the pager&apos;s.
  const used = useRef(null)
  const cursor = pages.cursors[pages.at] ?? null
  const of = JSON.stringify([reason, cursor])
  useEffect(() => {
    let live = true
    setAnswer({ of, data: null })
    setError(null)
    api.get(reviewUrl(slug, reason, cursor)).then(
      (d) => {
        if (!live) return
        setAnswer({ of, data: d })
        setLast(d)
        setAt(Date.now())
      },
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [slug, of, tick])
  const data = answer.of === of ? answer.data : null
  // The page asked for is drawn: the focus returns to the control that was used when it was lost —
  // a button disabled meanwhile gives the focus up (Next, while the cursor of the next page is
  // unknown). A control gone or disabled on arrival — Next on the last page, Previous on the first —
  // hands the focus to the pager&apos;s other way; any other gives it to the heading.
  useEffect(() => {
    if (!data) return
    const was = used.current
    used.current = null
    if (!was) return
    const now = document.activeElement
    const lost = now === was.el || now === document.body || !now?.isConnected
    if (was.el.isConnected && !was.el.disabled) {
      if (lost && now !== was.el) was.el.focus()
      return
    }
    const other = was.pager && [...document.querySelectorAll('.rev-pager button')].find((b) => !b.disabled)
    if (other) other.focus()
    else document.getElementById('view-title')?.focus()
  }, [data])
  // remember: the button that holds the focus as a way of the page is used.
  const remember = () => {
    const el = document.activeElement
    used.current = el?.tagName === 'BUTTON' ? { el, pager: Boolean(el.closest('.rev-pager')) } : null
  }
  const refresh = () => {
    remember()
    setTick((n) => n + 1)
  }
  // keep: a page turned back to asks a cursor that was answered; next: the one the route just answered.
  const keep = (to) => {
    remember()
    setPages(turned(pages, reason, to))
  }
  const next = () => {
    remember()
    setPages(advanced(pages, reason, data?.next_cursor))
  }
  const pick = (to) => {
    remember()
    onPick(to)
  }
  const known = data || last
  return (
    <View title={`Review · ${slug}`}>
      <p className="lede">What is stale, doubled or broken in this bundle — the concepts a rule of the lifecycle names, each a way to its place in the catalogue.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="rev-back">
        <Link to="/review">All bundles</Link>
      </p>
      {error && <Failure error={error} onRetry={refresh} />}
      {!error && !known && <Loading what={`the review of ${slug}`} />}
      {!error && known && (
        <>
          <section className="rev-head" aria-label="The reasons" aria-busy={!data}>
            <div className="rev-toolbar">
              <h2>The reasons</h2>
              <p className="state">
                Read {at ? <When at={at} /> : '—'} ·{' '}
                <button type="button" className="btn btn-quiet btn-sm" onClick={refresh}>
                  Refresh
                </button>
              </p>
            </div>
            <Reasons by={known.by_reason || {}} picked={reason} onPick={pick} />
          </section>
          <Candidates slug={slug} data={data} last={last} reason={reason} onPick={pick} mine={pages} onTurn={keep} onNext={next} />
          <p className="help">
            A concept is opened in the catalogue, and it is edited there. The line edits and the safe fixes stay on <Link to={`/hygiene/${enc(slug)}`}>this bundle&apos;s Hygiene</Link>; the days since a last write are a figure, never a verdict.
          </p>
        </>
      )}
    </View>
  )
}

// Review is the screen: the bundles, then one bundle&apos;s. The reason is the address&apos;s query —
// a link with it opens the page filtered, as Pulse&apos;s day (router.jsx) — and the screen writes it
// itself. A base the session is not given is never asked: the line says so. A grant that names no
// `lint` group is not asked either: the route is of that group, and the line says who gives it.
export default function Review({ route, me }) {
  const rest = route.slice('/review'.length).replace(/^\//, '')
  // A slug that does not decode — /review/%FF — is no bundle: the list is shown (slugOf).
  const name = slugOf(rest.split('/')[0])
  if (!name) return <ReviewBundles me={me} />
  const why = levelOn(me, name) === null ? notGiven(name) : refused(me, name, 'read', 'lint', 'the review')
  if (why)
    return (
      <View title={`Review · ${name}`}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          {why} <Link to="/review">All bundles</Link>.
        </p>
      </View>
    )
  return <ReviewOf name={name} />
}

// ReviewOf holds the reason of the address for one bundle: read at the mount and on a step of the
// history, written by a figure&apos;s click without a row of the history — the filter is the
// page&apos;s own state, as Pulse&apos;s day is.
function ReviewOf({ name }) {
  const [reason, setReason] = useState(() => reasonOf(window.location.search))
  useEffect(() => {
    const onPop = () => setReason(reasonOf(window.location.search))
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])
  const pick = (next) => {
    const url = new URL(window.location.href)
    if (next === ALL) url.searchParams.delete('reason')
    else url.searchParams.set('reason', next)
    window.history.replaceState(null, '', url)
    setReason(next)
  }
  return <ReviewBundle key={name} slug={name} reason={reason} onPick={pick} />
}
