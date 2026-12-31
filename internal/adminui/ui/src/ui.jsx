import { useEffect, useLayoutEffect, useRef } from 'react'
import { icon } from './icons.jsx'

// The shared pieces of every screen: the alert, the three states with a way
// forward, the dialog, the two panes and the view with its heading.

// Alert is one line of news, read at once. The tone is a word in the class;
// the colour never carries the meaning alone — the text does.
export function Alert({ tone = 'info', children }) {
  return (
    <div className={`alert alert-${tone}`} role="alert">
      {tone === 'info' ? icon('info') : icon('alert')}
      <div>{children}</div>
    </div>
  )
}

// Reading: a line whose fill runs from end to end, and what is waited for,
// named.
export function Reading({ what }) {
  return (
    <p className="state" role="status">
      <span className="loading-line" aria-hidden="true" />
      Reading {what}…
    </p>
  )
}

// Failure: the API's detail with its status, and the way forward — a retry,
// or what the view puts beside it.
export function Failure({ error, onRetry, children }) {
  return (
    <div className="failure">
      <Alert tone="danger">
        <p>
          <strong>{error.status ? `capsa answered ${error.status}.` : 'capsa did not answer.'}</strong> {error.detail}
        </p>
        {children}
      </Alert>
      {onRetry && (
        <button type="button" className="btn btn-quiet" onClick={onRetry}>
          {icon('refresh')}Try again
        </button>
      )}
    </div>
  )
}

// Dialog asks one question. The browser's own dialog moves focus in, returns
// it to the trigger, and Escape is the cancel; the safe answer is focused.
// `locked` keeps it open while its request is in flight: Escape and the
// backdrop do nothing then, and the dialog says it is busy. Every dialog that
// runs a request passes it — the condition its own button is disabled by, no
// state of its own — and each of its buttons that would close it without an
// answer is disabled by the same condition, where it is declared: the quiet
// way out is held here, so a dialog cannot leave before its answer comes, and
// a refusal told inside it finds its buttons back when the lock is lifted.
// `className` stands beside `dialog` for the one dialog of another shape
// (the palette). The open and the close run as layout effects: the browser
// returns the focus to the trigger only from a dialog still in the tree, and a
// passive effect's cleanup runs after the tree has let it go.
export function Dialog({ title, onClose, children, actions, locked = false, className = '' }) {
  const ref = useRef(null)
  useLayoutEffect(() => {
    const el = ref.current
    el.showModal()
    return () => el.close()
  }, [])
  return (
    <dialog
      ref={ref}
      className={className ? `dialog ${className}` : 'dialog'}
      aria-labelledby="dialog-title"
      aria-busy={locked ? true : undefined}
      onCancel={(event) => {
        event.preventDefault()
        if (!locked) onClose()
      }}
      onClick={(event) => {
        if (!locked && event.target === ref.current) onClose()
      }}
    >
      <div className="dialog-body">
        <h2 id="dialog-title">{title}</h2>
        {children}
      </div>
      <div className="dialog-actions">{actions}</div>
    </dialog>
  )
}

// Panes is the finding-aid layout: the list on the left, the document on the
// right. Every item takes min-width 0, so a wide table never widens the page.
export function Panes({ aside, children }) {
  return (
    <div className="panes">
      <aside className="pane-side">{aside}</aside>
      <div>{children}</div>
    </div>
  )
}

// Units of an age, the largest first, each with its plural; a month is thirty
// days, and «min» takes no plural.
const AGE_UNITS = [
  [30 * 86400000, 'month', 'months'],
  [7 * 86400000, 'week', 'weeks'],
  [86400000, 'day', 'days'],
  [3600000, 'hour', 'hours'],
  [60000, 'min', 'min'],
]

// ago is an age in words: «just now» under a minute, then the larger unit
// rounded («2 min ago», «3 weeks ago»). A time ahead of the clock is «in N
// min» — a lease's end — and under a minute ahead, a clock's skew, is «just
// now» too; an absent or an unparsable time is null, and When says the
// screen's own word.
export function ago(at, now = Date.now()) {
  const t = at == null || at === '' ? NaN : new Date(at).getTime()
  const span = Math.abs(now - t)
  if (!Number.isFinite(span)) return null
  if (span < 60000) return 'just now'
  for (const [size, one, many] of AGE_UNITS) {
    if (span >= size) {
      const n = Math.round(span / size)
      if (now - t < 0) return `in ${n} ${n === 1 ? one : many}`
      return `${n} ${n === 1 ? one : many} ago`
    }
  }
  return 'just now'
}

// The stamp of the title — the day in the browser's words and zone — is one
// formatter for each offset of the browser's zone, kept by the module: a
// render reads the zone's offset at the rendered instant (a cheap call, no
// formatter in it) and takes the formatter of that offset, made at the first
// render under it, where `toLocaleString` made one at every call. A zone
// changed in the browser shows another offset at the next render and gets
// its own formatter; no formatter is made while the offsets repeat. The same
// offset is the same wall time, so one formatter serves every zone of that
// offset — one under another name keeps the first zone's title. A locale
// changed in the browser is read at the next load, as every module constant
// is.
const STAMPS = new Map()

function stamp(d) {
  const offset = d.getTimezoneOffset()
  let formatter = STAMPS.get(offset)
  if (formatter === undefined) {
    formatter = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'long' })
    STAMPS.set(offset, formatter)
  }
  return formatter.format(d)
}

// When is one stamp told one way on every screen: the age in the body, the
// stamp in the title, in the browser's zone. An absent or an unparsable time
// is the screen's own word — `none`, «—» unless the screen says another. The
// age is read as the page renders; no timer redraws it.
export function When({ at, none = '—', className }) {
  const word = ago(at)
  if (word === null) return className ? <span className={className}>{none}</span> : none
  const d = new Date(at)
  return (
    <time className={className ? `when ${className}` : 'when'} dateTime={d.toISOString()} title={stamp(d)}>
      {word}
    </time>
  )
}

// dayKey is a chart's day — the key and the label of a column: a calendar day
// of the server's window (UTC). It is a scale, not a stamp: a stamp is When.
export const dayKey = (date) => {
  const d = date instanceof Date ? date : new Date(date)
  return Number.isNaN(d.getTime()) ? null : d.toISOString().slice(0, 10)
}

// Figure is one figure of a screen's strip (a dl of the `figures` class):
// its value, under it its note or its issue. A value that is a count or an
// identifier is drawn in the mono at the figure's size; one that is a
// sentence (`words`) is drawn as words — the sans at the text's size — so a
// row holds one kind of figure and the words do not read as a number that
// failed. The age is the figure's own —
// the time of the route it was read from — with the stamp in the title: two
// figures can come from two routes, read at two times, and one «updated» for
// the screen would be true of neither. The age is read as the page renders —
// a mount reads, a refresh reads again, no timer redraws.
export function Figure({ term, value, at, words = false, title, children }) {
  return (
    <div className="figure">
      <dt>
        {term}
        {at && <When at={at} className="figure-age" />}
      </dt>
      <dd>
        {words ? (
          <span className="figure-value figure-words">{value}</span>
        ) : (
          <span className="num figure-value" title={title}>
            {value}
          </span>
        )}
        {children}
      </dd>
    </div>
  )
}

// View is one screen: its heading is the page's h1, and a render moves focus
// to it — a route change is announced. focus: false is a view whose first
// control takes the focus itself (the login form).
export function View({ title, children, focus = true }) {
  const heading = useRef(null)
  useEffect(() => {
    if (focus) heading.current.focus()
  }, [])
  return (
    <section className="view" aria-labelledby="view-title">
      <h1 id="view-title" className="view-title" tabIndex={-1} ref={heading}>
        {title}
      </h1>
      {children}
    </section>
  )
}
