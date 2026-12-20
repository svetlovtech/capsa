import { useContext, useEffect, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { handOff } from './misses-data.js'
import { icon } from './icons.jsx'
import { browseTo } from './reader.jsx'
import { Link, NavContext } from './router.jsx'
import { Dialog, Failure, When } from './ui.jsx'
import { centreOf, everyKey, isSeen, markSeen, memory, readAll, unseen, WINDOW_DAYS } from './notifications-data.js'
import './notifications.css'

// The notification centre: a bell in the top bar and the panel it opens
// (DESIGN.md, «The bell»). Three groups, each read from a route that stands —
// the change feed, the journal and the misses — over a window of seven days:
// a task whose lease ran out, an import that answered an error, a question
// the agents keep asking that finds little or nothing. Nothing is
// stored on the server, nothing is asked on a timer: the routes are read once
// when the shell mounts and again when the panel opens. What was seen is the
// browser's memory (notifications-data.js). The panel is the browser's own
// dialog, as every dialog of the console (ui.jsx): the focus stays in it,
// Escape closes it and the focus returns to the bell.

const enc = encodeURIComponent

// GROUPS is the panel's three groups: their name in the centre, their title,
// the screen every row's way leads to and the words of its «more».
const GROUPS = [
  ['leases', 'A lease ran out', '/logs', 'More on the feed'],
  ['imports', 'An import failed', '/journal', 'More in the journal'],
  ['misses', 'Asked and not found', '/search', 'More on the misses page'],
]

// BellButton is the bell: the count of the notifications not yet seen — none,
// and no number is drawn — and a label that names it. `open` is the panel's
// state; the button names the dialog it opens.
export function BellButton({ count, open, trigger, onClick }) {
  const label = count > 0 ? `Notifications: ${count} to see` : 'Notifications: none to see'
  return (
    <button type="button" className="btn btn-quiet bell" aria-label={label} aria-haspopup="dialog" aria-expanded={open} ref={trigger} onClick={onClick}>
      {icon('bell')}
      {count > 0 && <span className="bell-count num">{count}</span>}
    </button>
  )
}

// Row is one line of a group: what happened and when, in the console's one
// formatter; identifiers and the misses' words alone. A miss's way to the
// Search screen is the router's link, and its words are left for that screen
// in the page's memory alone, as the misses page leaves them (misses.jsx).
function Row({ id, row, seen }) {
  return (
    <li className={seen ? 'is-seen' : 'is-new'}>
      <When at={row.at} />
      {id === 'leases' && (
        <>
          {' — the lease ran out on '}
          <Link className="mono" to={browseTo(row.bundle, row.path)}>
            {row.path}
          </Link>
          {row.bundle && (
            <>
              {' in '}
              <Link to={`/board/${enc(row.bundle)}`}>{row.bundle}</Link>
            </>
          )}
          ; the janitor put the task back to open.
        </>
      )}
      {id === 'imports' && (
        <>
          {' — the import of '}
          {row.bundle ? <Link to={`/browse/${enc(row.bundle)}`}>{row.bundle}</Link> : 'a bundle'}
          {` answered ${row.status}. `}
          <Link to="/journal">The journal</Link>
        </>
      )}
      {id === 'misses' && (
        <>
          {` — asked ${row.times} ${row.times === 1 ? 'time' : 'times'}, ${row.hits > 0 ? `found little — ${row.hits} ${row.hits === 1 ? 'hit' : 'hits'}` : 'found nothing'}: `}
          <span
            className="notifications-words"
            onClick={(event) => {
              if (event.defaultPrevented) handOff(row.row)
            }}
          >
            <Link to="/search">{row.words}</Link>
          </span>
          {row.bundle && ` in ${row.bundle}`}
        </>
      )}
    </li>
  )
}

// Group is one of the three: its rows, the error of its route, or the line
// that says the window is empty — and the way to its screen, said «more» when
// the page was cut.
function Group({ id, title, to, moreWords, group, seen, onRetry }) {
  const rows = group?.rows || []
  return (
    <section className="notifications-group" aria-labelledby={`notifications-${id}`}>
      <h3 id={`notifications-${id}`}>
        {title}
        {rows.length > 0 && <span className="num notifications-n">{rows.length}</span>}
      </h3>
      {group?.error ? (
        <p className="state" role="status">
          This group could not be read.{' '}
          <button type="button" className="btn btn-quiet btn-sm" onClick={onRetry}>
            Try again
          </button>
        </p>
      ) : rows.length === 0 ? (
        // A cut page that kept no row says what it covered: the part of the
        // window it read, never the window.
        <p className="state">
          {group?.more
            ? `Nothing in the part of the last ${WINDOW_DAYS} days that was read: the page was cut inside the window.`
            : `Nothing in the last ${WINDOW_DAYS} days.`}
        </p>
      ) : (
        <ul className="notifications-list">
          {rows.map((row) => (
            <Row key={row.key} id={id} row={row} seen={seen(row.key)} />
          ))}
        </ul>
      )}
      {(rows.length > 0 || group?.more) && (
        <p className="notifications-more">
          {group?.more && `${moreWords} · `}
          <Link to={to}>Open the screen</Link>
        </p>
      )}
    </section>
  )
}

// Panel is the bell's dialog: the window it reads, the three groups in their
// order, the empty state naming the window, and «Mark all seen» — which
// marks every row of the centre as seen in the browser's memory and nothing
// on the server. The empty state stands when every group was read whole: a
// group that is cut may hold more behind its page, and keeps its notice.
export function Panel({ centre, counts, error, seen, onClose, onMarkAll, onRetry }) {
  const empty = centre && Object.values(centre).every((group) => group.error === null && group.rows.length === 0 && !group.more)
  return (
    <Dialog
      title="Notifications"
      className="notifications"
      onClose={onClose}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose}>
            Close
          </button>
          <button type="button" className="btn btn-primary" onClick={onMarkAll} disabled={!counts || counts.total === 0}>
            Mark all seen
          </button>
        </>
      }
    >
      <p className="notifications-lede">
        The last {WINDOW_DAYS} days, read when this panel opens and never on a timer. The bell&rsquo;s count is the rows kept here — a page that was cut says «more».
      </p>
      {error && <Failure error={error} onRetry={onRetry} />}
      {/* Three groups with nothing stand as one empty state, naming the window; one with rows, one that is
          cut, or one that could not be read, stands with its own line. */}
      {centre && !empty && GROUPS.map(([id, title, to, moreWords]) => <Group key={id} id={id} title={title} to={to} moreWords={moreWords} group={centre[id]} seen={seen} onRetry={onRetry} />)}
      {empty && (
        <p className="state" role="status">
          Nothing to see in the last {WINDOW_DAYS} days: no lease ran out, no import answered an error and no question of the week went unanswered.
        </p>
      )}
    </Dialog>
  )
}

// Accepted is the panel's own link to the router: a link the console takes —
// an unmodified click the leave guard let through — closes the panel as it
// navigates. A click the browser takes elsewhere, and one the guard refuses,
// never reaches the router and leaves the panel open.
function Accepted({ onGo, children }) {
  const navigate = useContext(NavContext)
  const go = (to) => {
    navigate(to)
    onGo()
  }
  return <NavContext.Provider value={go}>{children}</NavContext.Provider>
}

// Bell is the centre in the top bar, for the session `me`. `reads` counts the
// reads: the first at the mount, one more at every opening, one at a retry.
// `get` is the console's client; a test hands a stand-in answering the routes.
export function Bell({ me, get = api.get }) {
  const [answers, setAnswers] = useState(null)
  const [error, setError] = useState(null)
  const [open, setOpen] = useState(false)
  const [reads, setReads] = useState(0)
  const [marked, setMarked] = useState(0)
  const trigger = useRef(null)

  useEffect(() => {
    let live = true
    setError(null)
    readAll(get).then(
      (a) => {
        if (live) setAnswers(a)
      },
      (e) => {
        if (live) setError(e)
      },
    )
    return () => {
      live = false
    }
  }, [reads])

  const login = me?.login || ''
  const centre = useMemo(() => (answers ? centreOf(answers) : null), [answers])
  const seen = useMemo(() => (key) => isSeen(memory(), login, key), [login, marked])
  const counts = useMemo(() => (centre ? unseen(centre, memory(), login) : null), [centre, login, marked])

  function openPanel() {
    setReads((n) => n + 1)
    setOpen(true)
  }

  function close() {
    setOpen(false)
    requestAnimationFrame(() => trigger.current?.focus())
  }

  function markAll() {
    if (centre) markSeen(memory(), login, everyKey(centre))
    setMarked((n) => n + 1)
  }

  return (
    <>
      <BellButton count={counts?.total || 0} open={open} trigger={trigger} onClick={openPanel} />
      {open && (
        <Accepted onGo={close}>
          <Panel centre={centre} counts={counts} error={error} seen={seen} onClose={close} onMarkAll={markAll} onRetry={() => setReads((n) => n + 1)} />
        </Accepted>
      )}
    </>
  )
}
