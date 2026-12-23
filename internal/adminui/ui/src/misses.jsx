import { useEffect, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Failure, When } from './ui.jsx'
import { MISS_CAVEAT, attemptLine, canKeep, handOff, joined, missUrl } from './misses-data.js'
import { EvalCases, KeepCaseDialog } from './eval-cases.jsx'
import './misses.css'

// What the agents asked and did not find: the searches of the query log whose
// newest ask in the window found nothing or found weakly. One list with two
// homes — a card on Today (the first five rows of seven days) and the whole of
// it on Search, under the hits, where the card's «Every one» goes. capsa
// decides nothing here: empty is the row's `results` at zero and weak is the
// search's own `low_confidence` on the row — never a threshold of the page's.
// Over the list stand the counts by attempt: every search of the window, each
// ask of its own — how many found nothing and how many weakly, and the
// recoveries — where the list's own counts are of its lines.
// The words are content: they reach Search through the page's memory alone —
// never an address, a link or a history row. What is not drawing — the pages
// joined in one list, a row's ask — is in `misses-data.js`, where a test
// reaches it.

const enc = encodeURIComponent

// outcome is what the newest ask answered, in the row's own terms.
function outcome(row) {
  if (row.results === 0) return 'found nothing'
  return `a weak answer · ${row.results} hit${row.results === 1 ? '' : 's'}`
}

// MissRow is one search: the words — a way to read what the search answered —
// then the base as a way to its catalogue, how often the words were asked,
// what was found and when. On Today the words go to Search (onAsk is absent);
// on Search they run there and then. A line of one standing base offers the
// way to keep a case (onKeep is absent for a session without the admin scope
// and on Today's card): the regression set is the whole list's business.
function MissRow({ row, onAsk, onKeep }) {
  const keep = onKeep && canKeep(row, true)
  return (
    <li className="miss">
      {onAsk ? (
        <button type="button" className="miss-words" onClick={() => onAsk(row)}>
          {row.query}
        </button>
      ) : (
        // The link is the router's: its own click is caught, and the words are
        // left for the screen it opens — a click the browser takes elsewhere
        // (a new tab, the leave guard's refusal) leaves nothing behind.
        <span
          className="miss-words"
          onClick={(event) => {
            if (event.defaultPrevented) handOff(row)
          }}
        >
          <Link to="/search">{row.query}</Link>
        </span>
      )}
      <span className="miss-meta">
        {row.bundle_gone ? (
          // The base was deleted after the search was logged: the row is of
          // that base — not of every base — and there is no catalogue to go to.
          <span className="miss-bundle">a deleted base</span>
        ) : row.bundle ? (
          <Link to={`/browse/${enc(row.bundle)}`} className="miss-bundle">
            {icon('folder')}
            {row.bundle}
          </Link>
        ) : (
          <span className="miss-bundle">every bundle</span>
        )}
        <span>
          asked <span className="num">{row.times.toLocaleString()}</span> time{row.times === 1 ? '' : 's'}
        </span>
        <span className="miss-outcome">{outcome(row)}</span>
        <span>
          last <When at={row.last_at} className="num" />
        </span>
      </span>
      {keep && (
        <button type="button" className="btn btn-quiet btn-sm miss-keep" onClick={() => onKeep(row)}>
          Keep as a regression case
        </button>
      )}
    </li>
  )
}

// MissAttempts is the window counted by ask: one line — the searches of the
// window, how many found nothing and how many weakly with their shares, and the
// recoveries — and, when the counts hold a recovery, the sentence that says what
// a recovery does not prove. Nothing is drawn for a window without a search or
// for an answer that carries no counts. Each figure is a number; every word of
// the API is text.
function MissAttempts({ attempts, days }) {
  const parts = attemptLine(attempts, days)
  if (parts.length === 0) return null
  return (
    <div className="miss-attempts">
      <p>
        {parts.map((part) => (
          <span key={part.words}>
            <span className="num">{part.figure}</span>
            {part.words}
          </span>
        ))}
      </p>
      {attempts.recovered > 0 && <p className="miss-caveat">{MISS_CAVEAT}</p>}
    </div>
  )
}

// MissList is the list in its three states: no search in the window, every
// line answered with something, the rows — and over them the counts by attempt.
// `data` null is the screen's own «Reading…». With no line on the list and an
// ask of the window that found nothing all the same, each such line was asked
// again and found something: the sentence says so, for the list's is not true.
export function MissList({ data, onAsk, onKeep, underCounts }) {
  if (!data) return <p className="muted">Reading the searches…</p>
  const days = data.days
  if (data.searches === 0) return <p className="muted">No search of the agents in the last {days} days yet</p>
  const attempts = <MissAttempts attempts={data.attempts} days={days} />
  if (data.rows.length === 0) {
    const again = data.attempts && data.attempts.empty > 0
    return (
      <>
        {attempts}
        <p className="muted">
          {again
            ? 'Nothing is left unresolved: each search that found nothing was asked again and found something'
            : `Every search of the last ${days} days found something — ${data.searches.toLocaleString()} of them`}
        </p>
      </>
    )
  }
  // The counts are of searches: a line — a wording, a tool, a mode and a
  // base — asked five times is five of them, so the sentence beside the
  // searches of the window says how many of those are on the list. underCounts
  // is a line under those counts, where they stand: Today's card passes the
  // trend of the searches that found nothing, under its number as every line
  // of Home is; a window with no row on the list draws no counts and no line.
  return (
    <>
      {attempts}
      <p className="miss-counts">
        <span className="num">{data.searches.toLocaleString()}</span> searches ·{' '}
        <span className="num">{(data.empty + data.weak).toLocaleString()}</span> with nothing or a weak answer
        {underCounts}
      </p>
      <ol className="misses">
        {data.rows.map((row) => (
          <MissRow key={[row.query, row.tool, row.mode, row.bundle_gone ? '!' : '', row.bundle].join('\u0000')} row={row} onAsk={onAsk} onKeep={onKeep} />
        ))}
      </ol>
    </>
  )
}

// Misses reads the list: the first page when it mounts, the next by the
// cursor the page before it named — the counts stay the window's. A failure is
// its own line and what was read stands; «Try again» reads the page that failed
// over. A change of the window is a new mount: the caller keys it by the days.
// paged: false is Today's card — its five rows and the way to the whole list.
// admin: the session holds the admin scope — Search passes it, Today's card
// does not — and then a line offers the way to keep a case, and under the list
// stands the reviewed set's block. keeping is the row whose dialog is open;
// caseBase and caseTick carry a keep to the block: the base it was kept of and
// one more keep, so the list is read again and shows it.
export default function Misses({ days = 7, limit = 20, heading, id, foot, head, underCounts, onAsk, paged = true, admin = false }) {
  // asked is the page on its way: no cursor is the first, a cursor the next.
  const [asked, setAsked] = useState({ cursor: '' })
  const [pages, setPages] = useState([])
  const [error, setError] = useState(null)
  const [keeping, setKeeping] = useState(null)
  const [caseBase, setCaseBase] = useState('')
  const [caseTick, setCaseTick] = useState(0)
  useEffect(() => {
    let live = true
    setError(null)
    api.get(missUrl(days, limit, asked.cursor)).then(
      (d) => live && setPages((old) => (asked.cursor ? [...old, d] : [d])),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [days, limit, asked])
  // The first page carries the window's counts; the rows are every page's; the
  // continuation is the last page's.
  const data = joined(pages)
  return (
    <section className="panel" aria-labelledby={id}>
      <header className="panel-head">
        <h2 id={id}>{heading}</h2>
        {foot}
      </header>
      <div className="panel-body">
        {head}
        {error && <Failure error={error} onRetry={() => setAsked((a) => ({ ...a }))} />}
        {(data || !error) && <MissList data={data} onAsk={onAsk} underCounts={underCounts} />}
        {paged && data && data.next_cursor && !error && (
          <button type="button" className="btn btn-quiet btn-sm miss-more" onClick={() => setAsked({ cursor: data.next_cursor })}>
            More
          </button>
        )}
        {admin && <EvalCases slug={caseBase} tick={caseTick} />}
      </div>
      {keeping && (
        <KeepCaseDialog
          row={keeping}
          onClose={() => setKeeping(null)}
          onKept={(c) => {
            setKeeping(null)
            setCaseBase(c?.bundle || '')
            setCaseTick((n) => n + 1)
          }}
        />
      )}
    </section>
  )
}
