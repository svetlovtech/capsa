// The Kanban board of the tasks: who holds which task,
// until when, and what is blocked by what. Routes: /board (every bundle's
// board — a bundle that holds a task is a group, in the listing's order) and
// /board/<slug> (a bundle's own board: five columns — open, in progress,
// done, failed, cancelled — a card a task, in the board's order; the first
// ready card of Open is what task_claim next takes, and it is marked).
//
// Board is one bundle's board, mounted once on /board/<slug> and once a
// group on /board: the same cards, the keyboard, the drag and the dialogs —
// no second copy of a card. The keyboard scope and the live region are a
// board's own. A group is the smaller page — 10 cards a column — and «all N»
// in its head is the way to the bundle's own board.
//
// A move is the transition an agent would make — through the service's own
// route, under the same lease, version and audit row — and a drag is a wish
// until the answer comes: a card an agent claimed comes back, with who holds
// it and until when. Keyboard first: a focused card moves between the
// columns and within one with the arrows, and the announce names the column
// and the place; the pointer drags second. Nothing is animated, so nothing
// moves under prefers-reduced-motion. Kept current by the audit, and the poll
// is the page's, never a board's: one timer, a page every 5 s while the tab
// is visible, and when the log moves — a task.* row, the edit of a card
// shown, or a whole page of fresh rows — every board reads itself again (a
// row of the audit names no bundle) — and a bundle without a task is no
// group but is watched: its board is read again too, one card a column, and
// the first task made in it mounts its group while the page is open. A
// failed poll is said once for the page,
// with its Try again; a board's own failed read is said in the board. There
// is no Refresh: a write of a board is followed by its own read, which
// settles the poll past its row. A card is edited in its menu: the title, the
// description, the dependencies and the body, through the route that changes
// the four and nothing else. Under 760px the board is a list by a status
// (`shown`, the select): one column's cards as rows, full width — the lease
// line whole, the row growing with it — and the arrows still take a card to
// the next column, which is the one shown then. No websocket. Every string of
// the API is a text node.
import { Fragment, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { Link } from './router.jsx'
import { browseTo } from './reader.jsx'
import { Alert, Dialog, Failure, Loading, View, When } from './ui.jsx'
import './board.css'

const enc = (s) => encodeURIComponent(s)
const apiBase = (slug) => `/api/admin/bundles/${enc(slug)}`
// PAGE is how many cards a column of a bundle's own board shows; GROUP_PAGE,
// of a group on /board. The rest is the listing's.
const PAGE = 50
const GROUP_PAGE = 10
// The poll: a page of the audit every 5 s; a whole page of fresh rows means
// some were missed, and the boards are read again.
const POLL_MS = 5000
const POLL_ROWS = 5

// COLUMNS is the board's columns as the API answers them, in its order.
const COLUMNS = [
  { status: 'open', label: 'Open' },
  { status: 'in_progress', label: 'In progress' },
  { status: 'done', label: 'Done' },
  { status: 'failed', label: 'Failed' },
  { status: 'cancelled', label: 'Cancelled' },
]
const labelOf = (status) => COLUMNS.find((c) => c.status === status)?.label ?? status

// ARROWS is where the left and the right arrows take a card, by the column
// it is in: only the transitions that exist (a done task is not failed by a
// drag; cancel and fail are the menu's, each with its question).
const ARROWS = {
  open: { 1: 'in_progress' },
  in_progress: { '-1': 'open', 1: 'done' },
  done: { '-1': 'in_progress' },
  failed: { '-1': 'open' },
  cancelled: { '-1': 'open' },
}

const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')

// since is how long ago a moment was: the age of the board's last read.
function since(ms) {
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000))
  if (s < 45) return `${s} s ago`
  if (s < 3600) return `${Math.round(s / 60)} min ago`
  return `${Math.round(s / 3600)} h ago`
}

// placeOf is where a task is on a board: its column's index, its place
// among the cards shown, and the column.
function placeOf(data, path) {
  const cols = data?.columns ?? []
  for (let ci = 0; ci < cols.length; ci++) {
    const place = (cols[ci].cards ?? []).findIndex((c) => c.path === path)
    if (place >= 0) return { ci, place, col: cols[ci] }
  }
  return null
}

// pathsOf is the paths of every card a board's read shows.
function pathsOf(data) {
  const out = new Set()
  for (const col of data?.columns ?? []) for (const c of col.cards ?? []) out.add(c.path)
  return out
}

// answerOf is what a board's read tells the page: the moment of the read,
// the cards it shows and the bundle's size.
const answerOf = (data) => ({ at: Date.now(), shown: pathsOf(data), total: data?.total ?? 0 })

// shownColumn is the column the narrow screen lists: the one chosen, or
// until then the first with a card — Open when none has one.
function shownColumn(board, chosen) {
  const cols = board?.columns ?? []
  if (chosen !== null && cols[chosen]) return chosen
  return Math.max(0, cols.findIndex((col) => col.cards?.length > 0))
}

// summary is a board's line: how many tasks, and how many are closed, how.
function summary(board) {
  const total = board.total ?? 0
  return `${count(total)} task${total === 1 ? '' : 's'}; ${count(board.columns?.[2]?.count ?? 0)} done, ${count(board.columns?.[3]?.count ?? 0)} failed, ${count(board.columns?.[4]?.count ?? 0)} cancelled.`
}

// useVisible says whether the tab is shown: a poll runs only while it is.
function useVisible() {
  const [visible, setVisible] = useState(() => document.visibilityState !== 'hidden')
  useEffect(() => {
    const on = () => setVisible(document.visibilityState !== 'hidden')
    document.addEventListener('visibilitychange', on)
    return () => document.removeEventListener('visibilitychange', on)
  }, [])
  return visible
}

// useBoards is what a page of boards keeps about them: the poll of the audit
// — one timer for the page —, each board's count of the reads the poll asked
// for, the moment of the newest read, and what each board answered (its
// size: a bundle without a task is no group, and is watched — Quiet). The
// poll starts when every board has answered its first read, so its baseline
// is taken after them. A row of the audit names no bundle, so when the log
// moves every board reads again — and every quiet bundle with it. A failed
// poll is a status with its reason and a retry — never a
// silent stop; a 403 on the audit is a restricted token, and the poll stays
// off. Its two callbacks are stable: a board keeps them in the dependencies
// of its reads.
function useBoards(slugs) {
  const list = slugs.join('\n')
  const slugsRef = useRef(slugs)
  slugsRef.current = slugs
  const lastSeen = useRef(null) // the newest audit id the poll has read
  const answers = useRef(new Map()) // a slug → what its last read answered, null when it failed
  const [reload, setReload] = useState({}) // a slug → how many reads the poll asked for
  const [sizes, setSizes] = useState({}) // a slug → its total; null when its read failed; absent while it has not answered
  const [updatedAt, setUpdatedAt] = useState(null)
  const [ready, setReady] = useState(false)
  const [pollError, setPollError] = useState(null)
  const [pollOff, setPollOff] = useState(false)
  const [pollNow, setPollNow] = useState(0)
  const visible = useVisible()

  // A board that left the page is forgotten, and the baseline is taken
  // again once every board that is here has answered.
  useEffect(() => {
    const names = list === '' ? [] : list.split('\n')
    const keep = new Set(names)
    for (const slug of [...answers.current.keys()]) if (!keep.has(slug)) answers.current.delete(slug)
    lastSeen.current = null
    setReady(names.length > 0 && names.every((s) => answers.current.has(s)))
    setPollOff(false)
    // The list alone: names is derived from it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [list])

  // onRead is a board's answer: the moment of its read, the cards it shows
  // and its size — null when the read failed.
  const onRead = useCallback((slug, answer) => {
    answers.current.set(slug, answer)
    setSizes((m) => ({ ...m, [slug]: answer ? answer.total : null }))
    if (answer) setUpdatedAt((at) => (at === null ? answer.at : Math.max(at, answer.at)))
    const here = slugsRef.current
    if (here.length > 0 && here.every((s) => answers.current.has(s))) setReady(true)
  }, [])

  // isShown says whether a card of that path is on the page: the edit of a
  // card shown reads the boards again (the editor's row is concept.edit).
  function isShown(path) {
    for (const answer of answers.current.values()) if (answer?.shown.has(path)) return true
    return false
  }

  // reread asks every board to read itself again.
  const reread = useCallback(() => {
    setReload((m) => {
      const next = {}
      for (const s of slugsRef.current) next[s] = (m[s] ?? 0) + 1
      return next
    })
  }, [])

  // The poll: a page of the audit while the tab is visible. The first page
  // is the baseline; a task.* row after it, the edit of a card shown, or a
  // whole page of fresh rows (some were missed), reads the boards again.
  useEffect(() => {
    if (!visible || pollOff || !ready) return
    let on = true
    let timer
    const tick = async () => {
      try {
        const page = await api.get(`/api/admin/audit?limit=${POLL_ROWS}`)
        if (!on) return
        setPollError(null)
        const rows = Array.isArray(page?.audit) ? page.audit : []
        const head = rows.reduce((m, r) => Math.max(m, r.id ?? 0), 0)
        if (lastSeen.current === null) lastSeen.current = head
        else {
          const fresh = rows.filter((r) => (r.id ?? 0) > lastSeen.current)
          lastSeen.current = head
          const edited = fresh.some((r) => r.action === 'concept.edit' && isShown(r.path))
          if (fresh.length >= POLL_ROWS || edited || fresh.some((r) => String(r.action ?? '').startsWith('task.'))) reread()
        }
      } catch (err) {
        if (!on) return
        if (err.status === 403) setPollOff(true)
        else setPollError(err)
      }
      if (on) timer = setTimeout(tick, POLL_MS)
    }
    timer = setTimeout(tick, 0)
    return () => {
      on = false
      clearTimeout(timer)
    }
    // pollNow: Try again asks the log now, not in 5 s.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visible, pollOff, ready, pollNow, reread])

  // onWrote settles the poll's baseline past the rows a write of this page
  // wrote — a move, a create, an edit —, so the boards are not read twice
  // for one of them.
  const onWrote = useCallback(async () => {
    if (pollOff) return
    try {
      const page = await api.get(`/api/admin/audit?limit=1`)
      lastSeen.current = page?.audit?.[0]?.id ?? lastSeen.current
    } catch {
      // The next poll reads the boards once more: nothing is lost.
    }
  }, [pollOff])

  // retry is the live line's Try again: the boards are read now, and the
  // poll asks the log now.
  function retry() {
    reread()
    setPollNow((n) => n + 1)
  }

  return { reloadOf: (slug) => reload[slug] ?? 0, sizeOf: (slug) => sizes[slug], updatedAt, pollError, pollOff, onRead, onWrote, retry }
}

// Updated is the page's live line: the age of the newest read, no pulsing
// dot. It re-renders alone.
function Updated({ at, error, off, onRetry }) {
  const [, setTick] = useState(0)
  useEffect(() => {
    const timer = setInterval(() => setTick((n) => n + 1), 1000)
    return () => clearInterval(timer)
  }, [])
  if (off) return <p className="board-live">Not kept current: the audit needs an unrestricted token. A board is read again after a move on it, and when the page is opened.</p>
  if (error)
    return (
      <p className="board-live board-live-failed" role="status">
        Not kept current since {since(at)}: capsa answered {error.status || 'nothing'}.{' '}
        <button type="button" className="btn btn-quiet btn-sm" onClick={onRetry}>
          Try again
        </button>
      </p>
    )
  return <p className="board-live">Updated {since(at)} · checked every {POLL_MS / 1000} s while this tab is shown</p>
}

// Board is one bundle's board. lead(board) is what its head says before the
// toolbar — nothing when the board is not read yet; live is the page's live
// line, between the keys' help and the rest; heading is the element of a
// column's title — h2 on a bundle's page, h3 in a group; missing is said
// when the first read fails. reload is the poll's count of the reads it
// asked for; onRead answers the page after every read; onWrote follows a
// write of this board.
function Board({ slug, limit, lead, live, heading = 'h2', missing, reload, onRead, onWrote }) {
  const base = apiBase(slug)
  const keysId = useId()
  const rootRef = useRef(null)
  const dragging = useRef(null) // the path of the card being dragged
  const pendingFocus = useRef(null) // the card a move leaves focused, once the board has rendered
  const [board, setBoard] = useState(null)
  const [error, setError] = useState(null)
  const [notice, setNotice] = useState(null) // a refused move: the card and why
  const [announce, setAnnounce] = useState('') // what the live region says
  const [moving, setMoving] = useState(null) // the path of the card a move takes
  const [dialog, setDialog] = useState(null) // { kind, card }
  const [over, setOver] = useState(null) // what a drag is over: a path or a column
  const [revision, setRevision] = useState(0)
  // shown is the column the narrow screen lists (under 760px, board.css):
  // chosen in the select, the first one with a card until then, and the one
  // a write leaves the card in. Over 760px every column is drawn whatever it
  // says.
  const [shown, setShown] = useState(null)
  const statusId = useId()

  // The first read, and the retry after a failed one: the board starts over.
  useEffect(() => {
    let on = true
    setBoard(null)
    setError(null)
    setNotice(null)
    setDialog(null)
    api.get(`${base}/tasks/board?limit=${limit}`).then(
      (d) => {
        if (!on) return
        setBoard(d)
        onRead(slug, answerOf(d))
      },
      (e) => {
        if (!on) return
        setError(e)
        onRead(slug, null)
      },
    )
    return () => {
      on = false
    }
  }, [base, limit, slug, revision, onRead])

  // read is a later read of the board — after a write, and the poll's: the
  // board stays while it is read. Its answer is returned: a move names where
  // its card landed. A failure is the board's own, said in the board.
  const read = useCallback(async () => {
    const data = await api.get(`${base}/tasks/board?limit=${limit}`)
    setBoard(data)
    setError(null)
    onRead(slug, answerOf(data))
    return data
  }, [base, limit, slug, onRead])

  // The poll's read: from the second count on. The first read is the
  // effect's above, and a board mounted while the poll has already asked —
  // a quiet bundle's group — is not read twice for one ask.
  const mounted = useRef(reload)
  useEffect(() => {
    if (reload === mounted.current) return
    mounted.current = reload
    read().catch(setError)
  }, [reload, read])

  // A moved card is another node once the board is read again (it changed
  // list): the focus follows it after that render, not before. The narrow
  // list follows it too — its column is shown first, and the effect runs
  // again on that render to give it the focus.
  useEffect(() => {
    if (!board || !pendingFocus.current) return
    // A dialog open on the board holds the focus: the card is focused when
    // the dialog has closed — a cancel or a fail keeps its dialog until the
    // move is answered.
    if (dialog) return
    const { path, ci } = pendingFocus.current
    if (ci !== shownColumn(board, shown)) {
      setShown(ci)
      return
    }
    pendingFocus.current = null
    focusCard(path, ci)
  }, [board, shown, dialog])

  function focusCard(path, ci) {
    const root = rootRef.current
    if (!root) return
    const grip = root.querySelector(`.card[data-path="${CSS.escape(path)}"] .card-grip`)
    if (grip) grip.focus()
    else root.querySelector(`.column[data-column="${ci ?? 0}"] .column-title`)?.focus()
  }

  // send is one move: the request, then the board read again, then the
  // announce that names the column and the place — or the refusal, with the
  // card where it stayed and who holds it.
  async function send(url, body, card, done) {
    setMoving(card.path)
    setNotice(null)
    let refusal = null
    try {
      await api.post(url, body)
    } catch (err) {
      refusal = err
    }
    let data = null
    try {
      data = await read()
    } catch (err) {
      setError(err)
    }
    setMoving(null)
    onWrote()
    const at = placeOf(data, card.path)
    if (!refusal) {
      setAnnounce(done(at, card))
    } else {
      const where = at ? `it is in ${labelOf(at.col.status)}, place ${at.place + 1} of ${count(at.col.count)}` : 'it is not among the cards shown'
      setAnnounce(`${card.title} did not move: ${where}. capsa says: ${refusal.detail}`)
      setNotice({ title: card.title, detail: refusal.detail, where, card: at ? at.col.cards[at.place] : null })
    }
    pendingFocus.current = { path: card.path, ci: at?.ci ?? 0 }
    return refusal
  }

  const moved = (at, card) => (at ? `${card.title} is in ${labelOf(at.col.status)}, place ${at.place + 1} of ${count(at.col.count)}` : `${card.title} is not among the cards shown`)
  const placed = (at, card) => (at ? `${card.title} is place ${at.place + 1} of ${count(at.col.count)} in ${labelOf(at.col.status)}` : `${card.title} is not among the cards shown`)
  // moveTo is a move to a status; it answers the request's refusal, or null.
  const moveTo = (card, to, reason) => send(`${base}/tasks/move`, reason ? { path: card.path, to, reason } : { path: card.path, to }, card, moved)

  // reorderTo moves a card before another of its column; with none named, to
  // the end of the column as it is shown (a rank past the last one's).
  function reorderTo(card, before, col) {
    const body = before ? { path: card.path, before } : { path: card.path, rank: (col.cards[col.cards.length - 1]?.rank ?? 0) + 1 }
    send(`${base}/tasks/reorder`, body, card, placed)
  }

  function onKey(event, card, ci, place) {
    const col = board.columns[ci]
    const last = col.cards.length - 1
    let handled = true
    switch (event.key) {
      case 'ArrowUp':
        if (place > 0) reorderTo(card, col.cards[place - 1].path)
        break
      case 'ArrowDown':
        if (place < last) reorderTo(card, col.cards[place + 2]?.path, col)
        break
      case 'Home':
        if (place > 0) reorderTo(card, col.cards[0].path)
        break
      case 'End':
        if (!col.more && place < last) reorderTo(card, null, col)
        else if (col.more) setAnnounce('The column has more cards than are shown; the end is not on this page.')
        break
      case 'ArrowLeft':
      case 'ArrowRight': {
        const to = ARROWS[card.status]?.[event.key === 'ArrowLeft' ? '-1' : '1']
        if (to) moveTo(card, to)
        else setAnnounce(`${card.title} stays: no transition goes that way. Cancel and fail are in its menu.`)
        break
      }
      default:
        handled = false
    }
    if (handled) event.preventDefault()
  }

  // The pointer: a card is dragged and dropped on a column (the transition;
  // in its own column, to the end) or on a card (before it, in its own
  // column; in another, the transition alone — a task keeps its rank). A
  // card dragged out of another board is nothing here: that board's own
  // drop takes it, or nothing does.
  const drag = {
    start(event, card) {
      dragging.current = card.path
      event.dataTransfer.setData('text/plain', card.path)
      event.dataTransfer.effectAllowed = 'move'
      setOver(null)
    },
    end() {
      dragging.current = null
      setOver(null)
    },
    over(key) {
      if (dragging.current && key !== over) setOver(key)
    },
    drop(target) {
      const path = dragging.current
      dragging.current = null
      setOver(null)
      const from = path ? placeOf(board, path) : null
      const card = from?.col.cards[from.place]
      if (!card) return
      if (typeof target === 'string') {
        if (target === card.status) reorderTo(card, null, from.col)
        else moveTo(card, target)
        return
      }
      if (target.path === card.path) return
      const to = placeOf(board, target.path)
      if (!to) return
      if (to.ci === from.ci) reorderTo(card, to.col.cards[to.place].path)
      else moveTo(card, to.col.status)
    },
  }

  // closeAs is the answer of cancel and fail. The dialog stays, locked, while
  // the move is in flight: the answer closes it, and a refusal stays in it
  // with the server's word — said on the board too, as every refusal is.
  // Nothing leaves while the same card is moving: a second click is not a
  // second request.
  const closeAs = async (kind, card, reason) => {
    if (moving === card.path) return
    const refusal = await moveTo(card, kind === 'cancel' ? 'cancelled' : 'failed', reason)
    const done = (d) => (d?.kind === kind && d.card.path === card.path ? (refusal ? { ...d, error: refusal } : null) : d)
    setDialog(done)
  }

  // onCreated reads the board again for the new task and says where it is.
  const onCreated = async (out, title) => {
    setDialog(null)
    let data = null
    try {
      data = await read()
    } catch (err) {
      setError(err)
    }
    onWrote()
    const at = placeOf(data, out.path)
    setAnnounce(`${title} created in ${at ? `${labelOf(at.col.status)}, place ${at.place + 1}` : 'the bundle'}`)
    pendingFocus.current = { path: out.path, ci: at?.ci ?? 0 }
  }

  // onSaved reads the board again for the edited card and says where it is.
  const onSaved = async (out, title) => {
    setDialog(null)
    let data = null
    try {
      data = await read()
    } catch (err) {
      setError(err)
    }
    onWrote()
    const at = placeOf(data, out.path)
    setAnnounce(`${title} saved: ${at ? `${labelOf(at.col.status)}, place ${at.place + 1} of ${count(at.col.count)}` : 'it is not among the cards shown'}`)
    pendingFocus.current = { path: out.path, ci: at?.ci ?? 0 }
  }

  // The menu: reopen is one decision, made; cancel and fail ask once; the
  // editor opens.
  const onMenu = (asked) => (asked.kind === 'reopen' ? moveTo(asked.card, 'open') : setDialog(asked))

  if (!board) {
    return (
      <>
        {lead(null)}
        {error ? (
          <Failure error={error} onRetry={() => setRevision((n) => n + 1)}>
            {missing}
          </Failure>
        ) : (
          <Loading what="the board" />
        )}
      </>
    )
  }
  const H = heading
  const total = board.total ?? 0
  const shownCi = shownColumn(board, shown)
  return (
    <>
      <div className="board-head">
        {lead(board)}
        <div className="board-toolbar">
          {total > 0 && (
            <div className="board-status">
              <label className="board-vh" htmlFor={statusId}>
                The column shown
              </label>
              <select id={statusId} value={shownCi} onChange={(event) => setShown(Number(event.target.value))}>
                {board.columns.map((col, ci) => (
                  <option key={col.status} value={ci}>
                    {labelOf(col.status)} · {count(col.count)}
                  </option>
                ))}
              </select>
            </div>
          )}
          <button type="button" className="btn btn-primary" onClick={() => setDialog({ kind: 'create' })}>
            New task
          </button>
        </div>
      </div>
      <p id={keysId} className="board-vh">
        The arrow keys move the card: up and down reorder it in its column, left and right take it to the next column where a transition exists. Cancel and fail are in each card&apos;s menu.
      </p>
      {live}
      {notice && (
        <Alert tone="danger">
          <p>
            <strong>{notice.title} did not move:</strong> {notice.where}. <span className="mono">{notice.detail}</span>
          </p>
          {notice.card?.lease && (
            <p>
              Held by {notice.card.lease.holder}
              {notice.card.lease.harness !== 'unknown' && `, ${notice.card.lease.harness}`}
              {notice.card.lease.machine !== 'unknown' && `, ${notice.card.lease.machine}`} — the lease runs out <When at={notice.card.lease.expires_at} />. It is the holder&apos;s until the lease runs out; the task is free to claim then.
            </p>
          )}
        </Alert>
      )}
      {error && <Failure error={error} onRetry={() => read().catch(setError)} />}
      {board.next && (
        <p className="help">
          <Link to={browseTo(slug, board.next)} className="mono">
            {board.next}
          </Link>{' '}
          is next for <span className="mono">task_claim</span>.
        </p>
      )}
      {total === 0 ? (
        <p className="state">
          No task in this bundle yet. New task makes the first; agents make theirs through <span className="mono">task_create</span>.
        </p>
      ) : (
        <div className="board-scroll" ref={rootRef}>
          <ol className="columns">
            {board.columns.map((col, ci) => (
              <li
                key={col.status}
                className={`column${over === col.status ? ' is-over' : ''}${ci === shownCi ? ' is-shown' : ''}`}
                data-column={ci}
                onDragOver={(event) => {
                  event.preventDefault()
                  drag.over(col.status)
                }}
                onDrop={(event) => {
                  event.preventDefault()
                  drag.drop(col.status)
                }}
              >
                <H className="column-title" tabIndex={-1}>
                  {labelOf(col.status)} <span className="num column-count">{count(col.count)}</span>
                </H>
                {col.more && (
                  <p className="column-more">
                    First {count(col.cards.length)} of {count(col.count)}.
                  </p>
                )}
                {col.cards.length === 0 ? (
                  <p className="cards-empty">Nothing here.</p>
                ) : (
                  <ul className="cards">
                    {col.cards.map((card, place) => (
                      <Card
                        key={card.path}
                        card={card}
                        col={col}
                        ci={ci}
                        place={place}
                        slug={slug}
                        keysId={keysId}
                        isNext={board.next === card.path}
                        moving={moving === card.path}
                        over={over === card.path}
                        drag={drag}
                        onKey={onKey}
                        onMenu={onMenu}
                      />
                    ))}
                  </ul>
                )}
              </li>
            ))}
          </ol>
        </div>
      )}
      <div className="board-vh" role="status" aria-live="polite">
        {announce}
      </div>
      {dialog?.kind === 'create' && <NewTask slug={slug} base={base} tasks={board} onClose={() => setDialog(null)} onCreated={onCreated} />}
      {dialog?.kind === 'edit' && <EditTask base={base} card={dialog.card} tasks={board} onClose={() => setDialog(null)} onSaved={onSaved} />}
      {dialog?.kind === 'cancel' && (
        <Dialog
          title={`Cancel ${dialog.card.title}?`}
          onClose={() => setDialog(null)}
          locked={moving === dialog.card.path}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={() => setDialog(null)} autoFocus disabled={moving === dialog.card.path}>
                Keep it
              </button>
              <button type="button" className="btn btn-danger" onClick={() => closeAs('cancel', dialog.card)}>
                Cancel the task
              </button>
            </>
          }
        >
          <p>It leaves the work and is listed as cancelled. Reopen, on its menu, brings it back to Open.</p>
          {dialog.error && <Failure error={dialog.error} />}
        </Dialog>
      )}
      {dialog?.kind === 'fail' && (
        <FailTask
          card={dialog.card}
          locked={moving === dialog.card.path}
          error={dialog.error}
          onClose={() => setDialog(null)}
          onFail={(reason) => closeAs('fail', dialog.card, reason)}
        />
      )}
    </>
  )
}

// BundlePage is /board/<slug>: the bundle's board alone — its summary for a
// lede, and the page's live line under its head.
function BundlePage({ slug }) {
  const one = useMemo(() => [slug], [slug])
  const boards = useBoards(one)
  return (
    <View title={`Board · ${slug}`}>
      <Board
        slug={slug}
        limit={PAGE}
        lead={(board) => board && <p className="lede">{summary(board)}</p>}
        live={boards.updatedAt !== null && <Updated at={boards.updatedAt} error={boards.pollError} off={boards.pollOff} onRetry={boards.retry} />}
        missing={
          <p>
            The board of a bundle is read from its tasks; a bundle that is not there any more is on the <Link to="/board">list of boards</Link>.
          </p>
        }
        reload={boards.reloadOf(slug)}
        onRead={boards.onRead}
        onWrote={boards.onWrote}
      />
    </View>
  )
}

// groupLead is a group's head on /board: the slug — a way to the bundle's own
// board — and, once the board is read, its summary line with «all N», the way
// there too.
function groupLead(slug) {
  const to = `/board/${enc(slug)}`
  return (board) => (
    <div className="board-lead">
      <h2 className="board-group-title">
        <Link to={to} className="mono">
          {slug}
        </Link>
      </h2>
      {board && (
        <p className="lede">
          {summary(board)} <Link to={to}>all {count(board.total ?? 0)}</Link>
        </p>
      )}
    </div>
  )
}

// Quiet watches a bundle whose board answered 0: no group, and nothing on
// the page. Each time the poll asks for a read the board is read again — one
// card a column is enough to learn its size — and the answer goes to the page
// as any board's: the moment it is not 0 the bundle's group mounts with its
// Board. A failed read is answered as a failure, so the group mounts and says
// it in its head. The count at the mount is the one the board was last read
// under: nothing is read twice for one ask.
function Quiet({ slug, reload, onRead }) {
  const base = apiBase(slug)
  const seen = useRef(reload)
  useEffect(() => {
    if (reload === seen.current) return
    seen.current = reload
    let on = true
    api.get(`${base}/tasks/board?limit=1`).then(
      (d) => {
        if (on) onRead(slug, answerOf(d))
      },
      (e) => {
        if (on) onRead(slug, null)
      },
    )
    return () => {
      on = false
    }
  }, [base, slug, reload, onRead])
  return null
}

// BoardHead is /board: every bundle's board. Each bundle's board is read
// once at the opening, under one loading line until every board has answered;
// a bundle that holds a task is a group, in the listing's order, and a
// bundle without one is no group but is watched. When no bundle holds one,
// the empty state names the way to a bundle's board.
function BoardHead() {
  const [bundles, setBundles] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let on = true
    setBundles(null)
    setError(null)
    api.get('/api/admin/bundles').then(
      (d) => on && setBundles(d),
      (e) => on && setError(e),
    )
    return () => {
      on = false
    }
  }, [tick])
  const rows = useMemo(() => (Array.isArray(bundles) ? bundles : []), [bundles])
  const boards = useBoards(useMemo(() => rows.map((b) => b.slug), [rows]))
  if ((!bundles && !error) || (bundles && !Array.isArray(bundles))) {
    return (
      <View title="Board">
        <Loading what="the bundles" />
      </View>
    )
  }
  // pending: some bundle's board has not answered its first read.
  const pending = rows.some((b) => boards.sizeOf(b.slug) === undefined)
  // quiet: every bundle answered, and none holds a task.
  const quiet = rows.length > 0 && rows.every((b) => boards.sizeOf(b.slug) === 0)
  return (
    <View title="Board">
      <p className="lede">Who holds which task, until when, and what is blocked by what — every bundle at once.</p>
      <p className="help">A move on the board is the transition an agent would make, audited under your name. Agents take the first ready card of Open, in the board&apos;s order.</p>
      {error && <Failure error={error} onRetry={() => setTick((n) => n + 1)} />}
      {bundles && rows.length === 0 && (
        <p className="state">
          No bundle yet. <Link to="/browse">Browse</Link> makes one; a task is created on its board.
        </p>
      )}
      {quiet && (
        <p className="state">
          No bundle holds a task yet. New task, on a bundle&apos;s board — {rows.map((b, i) => (
            <Fragment key={b.slug}>
              {i > 0 && ', '}
              <Link to={`/board/${enc(b.slug)}`} className="mono">
                {b.slug}
              </Link>
            </Fragment>
          ))}{' '}
          — makes the first; agents make theirs through <span className="mono">task_create</span>.
        </p>
      )}
      {boards.updatedAt !== null && <Updated at={boards.updatedAt} error={boards.pollError} off={boards.pollOff} onRetry={boards.retry} />}
      {pending && <Loading what="the boards" />}
      {rows.map((b) => {
        const size = boards.sizeOf(b.slug)
        if (size === 0) return <Quiet key={b.slug} slug={b.slug} reload={boards.reloadOf(b.slug)} onRead={boards.onRead} />
        // unread: the board has not answered its first read. The group is
        // there — the board is mounted, and reads — and says nothing.
        return (
          <section key={b.slug} className={size === undefined ? 'board-group board-group-unread' : 'board-group'}>
            <Board slug={b.slug} limit={GROUP_PAGE} lead={groupLead(b.slug)} heading="h3" reload={boards.reloadOf(b.slug)} onRead={boards.onRead} onWrote={boards.onWrote} />
          </section>
        )
      })}
    </View>
  )
}

// Card is one task on the board: its place in the margin, the grip that
// takes the arrows, the title into the reader, the path, what it waits for,
// the holder and the lease, the notes' count with the newest one — where the
// worker before stopped, three lines of it — and the menu — the editor,
// cancel, fail, reopen.
function Card({ card, col, ci, place, slug, keysId, isNext, moving, over, drag, onKey, onMenu }) {
  const held = card.lease
  const label = labelOf(col.status)
  return (
    <li
      className={`card${over ? ' is-over' : ''}${isNext ? ' is-next' : ''}`}
      data-path={card.path}
      draggable
      aria-busy={moving}
      onDragStart={(event) => drag.start(event, card)}
      onDragEnd={drag.end}
      onDragOver={(event) => {
        event.preventDefault()
        drag.over(card.path)
      }}
      onDrop={(event) => {
        event.preventDefault()
        event.stopPropagation()
        drag.drop(card)
      }}
    >
      <span className="card-place num" aria-hidden="true">
        {place + 1}
      </span>
      <button
        type="button"
        className="card-grip"
        aria-label={`Move ${card.title}: place ${place + 1} of ${count(col.count)} in ${label}`}
        aria-describedby={keysId}
        onKeyDown={(event) => onKey(event, card, ci, place)}
      >
        <span aria-hidden="true">⠿</span>
      </button>
      <Link to={browseTo(slug, card.path)} className="card-title">
        {card.title}
      </Link>
      <span className="card-path">{card.path}</span>
      {card.waits_for?.length > 0 && <span className="card-line">Waits for {card.waits_for.map((d) => d.title || d.path).join(', ')}</span>}
      {held && (
        <span className="card-line">
          Held by {held.holder}
          {held.harness !== 'unknown' && `, ${held.harness}`}
          {held.machine !== 'unknown' && `, ${held.machine}`}
          {held.session !== 'unknown' && `, session ${held.session}`} · since <When at={held.claimed_at} /> · free <When at={held.expires_at} />
        </span>
      )}
      {card.notes > 0 && (
        <span className="card-line">
          {count(card.notes)} note{card.notes === 1 ? '' : 's'}
          {card.last_note && (
            <>
              {' · newest '}
              <When at={card.last_note.at} />
            </>
          )}
        </span>
      )}
      {card.last_note && <span className="card-note">{card.last_note.text}</span>}
      {isNext && <span className="chip chip-ok card-next">Next for task_claim</span>}
      <details className="card-menu">
        <summary className="btn btn-quiet btn-sm" aria-label={`More for ${card.title}`}>
          More
        </summary>
        <div className="card-menu-items">
          <button type="button" className="btn btn-quiet btn-sm" onClick={() => onMenu({ kind: 'edit', card })}>
            Edit
          </button>
          {(card.status === 'open' || card.status === 'in_progress') && (
            <button type="button" className="btn btn-quiet btn-sm" onClick={() => onMenu({ kind: 'cancel', card })}>
              Cancel
            </button>
          )}
          {card.status === 'in_progress' && (
            <button type="button" className="btn btn-quiet btn-sm" onClick={() => onMenu({ kind: 'fail', card })}>
              Fail
            </button>
          )}
          {card.status !== 'open' && card.status !== 'in_progress' && (
            <button type="button" className="btn btn-quiet btn-sm" onClick={() => onMenu({ kind: 'reopen', card })}>
              Reopen
            </button>
          )}
        </div>
      </details>
    </li>
  )
}

// NewTask is the create form: a title, a path (blank: tasks/<slug of the
// title>), the description, the dependencies (the bundle's tasks) and the
// body. The write is task_create's, audited under the session's name.
function NewTask({ slug, base, tasks, onClose, onCreated }) {
  const [title, setTitle] = useState('')
  const [path, setPath] = useState('')
  const [description, setDescription] = useState('')
  const [depends, setDepends] = useState('')
  const [body, setBody] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const known = []
  for (const col of tasks?.columns ?? []) for (const c of col.cards ?? []) if (c.status === 'open' || c.status === 'in_progress') known.push(c.path)

  async function submit(event) {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const out = await api.post(`${base}/tasks`, {
        title: title.trim(),
        path: path.trim() || undefined,
        description: description.trim(),
        body,
        depends_on: depends
          .split(',')
          .map((p) => p.trim())
          .filter(Boolean),
      })
      onCreated(out, title.trim())
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  return (
    <Dialog
      title="New task"
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus disabled={busy}>
            Cancel
          </button>
          <button type="submit" form="board-new" className="btn btn-primary" disabled={busy || title.trim() === ''}>
            Create
          </button>
        </>
      }
    >
      <form id="board-new" onSubmit={submit}>
        <div className="field">
          <label htmlFor="board-new-title">Title</label>
          <input id="board-new-title" type="text" value={title} onChange={(e) => setTitle(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="board-new-path">Path</label>
          <input id="board-new-path" type="text" className="mono" autoComplete="off" spellCheck="false" placeholder="tasks/<slug of the title>" value={path} onChange={(e) => setPath(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="board-new-depends">Depends on</label>
          <input id="board-new-depends" type="text" className="mono" autoComplete="off" spellCheck="false" list="board-new-known" placeholder="tasks/first, tasks/second" value={depends} onChange={(e) => setDepends(e.target.value)} />
          <datalist id="board-new-known">
            {known.map((p) => (
              <option key={p} value={p} />
            ))}
          </datalist>
        </div>
        <div className="field">
          <label htmlFor="board-new-description">Description</label>
          <input id="board-new-description" type="text" value={description} onChange={(e) => setDescription(e.target.value)} />
        </div>
        <div className="field">
          <label htmlFor="board-new-body">Body</label>
          <textarea id="board-new-body" rows={6} value={body} onChange={(e) => setBody(e.target.value)} />
        </div>
      </form>
      {error && (
        <Failure error={error}>
          <p>{error.status === 409 ? 'A task is at that path already. Another path, or close this and open it from the board.' : 'Nothing was created. Close this and try again.'}</p>
        </Failure>
      )}
    </Dialog>
  )
}

// EditTask is the card's editor: the title, the description, the dependencies
// and the body — read when it opens, saved as they are shown. The save
// carries the version the form read, so a task changed in between is refused
// and never overwritten; a card another token holds is the holder's to write,
// and the dialog says who. The status is the board's to change, not the
// editor's.
function EditTask({ base, card, tasks, onClose, onSaved }) {
  const [form, setForm] = useState(null)
  const [readError, setReadError] = useState(null)
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [depends, setDepends] = useState('')
  const [body, setBody] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)

  useEffect(() => {
    let live = true
    api.get(`${base}/tasks/edit?path=${enc(card.path)}`).then(
      (d) => {
        if (!live) return
        setForm(d)
        setTitle(d.title ?? '')
        setDescription(d.description ?? '')
        setDepends((d.depends_on ?? []).join(', '))
        setBody(d.body ?? '')
      },
      (e) => live && setReadError(e),
    )
    return () => {
      live = false
    }
  }, [base, card.path])

  async function submit(event) {
    event.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const out = await api.post(`${base}/tasks/edit`, {
        path: card.path,
        title: title.trim(),
        description: description.trim(),
        depends_on: depends
          .split(',')
          .map((p) => p.trim())
          .filter(Boolean),
        body,
        expected_version: form.version,
      })
      onSaved(out, title.trim())
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  const known = []
  for (const col of tasks?.columns ?? []) for (const c of col.cards ?? []) if (c.path !== card.path) known.push(c.path)
  const cantSave = busy || !form || title.trim() === ''

  return (
    <Dialog
      title="Edit the task"
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Close
          </button>
          <button type="submit" form="board-edit" className="btn btn-primary" disabled={cantSave}>
            Save
          </button>
        </>
      }
    >
      {readError && <Failure error={readError} />}
      {!form && !readError && <Loading what="the task" />}
      {form && (
        <form id="board-edit" onSubmit={submit}>
          <p className="help">
            In {labelOf(form.status)}; the board changes the status, the editor does not. The path stays <span className="mono">{card.path}</span>.
          </p>
          <div className="field">
            <label htmlFor="board-edit-title">Title</label>
            <input id="board-edit-title" type="text" autoFocus value={title} onChange={(e) => setTitle(e.target.value)} />
          </div>
          <div className="field">
            <label htmlFor="board-edit-depends">Depends on</label>
            <input id="board-edit-depends" type="text" className="mono" autoComplete="off" spellCheck="false" list="board-edit-known" placeholder="tasks/first, tasks/second" value={depends} onChange={(e) => setDepends(e.target.value)} />
            <datalist id="board-edit-known">
              {known.map((p) => (
                <option key={p} value={p} />
              ))}
            </datalist>
          </div>
          <div className="field">
            <label htmlFor="board-edit-description">Description</label>
            <input id="board-edit-description" type="text" value={description} onChange={(e) => setDescription(e.target.value)} />
          </div>
          <div className="field">
            <label htmlFor="board-edit-body">Body</label>
            <textarea id="board-edit-body" rows={10} value={body} onChange={(e) => setBody(e.target.value)} />
          </div>
        </form>
      )}
      {error && (
        <Failure error={error}>
          {error.status === 403 ? (
            <p>A claimed task is its holder&apos;s to write until the lease runs out. Nothing was saved; what you typed is still in this form.</p>
          ) : error.status === 409 ? (
            <p>The task changed after this form read it, or its lease ran out. Nothing was saved; what you typed is still in this form.</p>
          ) : (
            <p>Nothing was saved. Close this and try again.</p>
          )}
        </Failure>
      )}
    </Dialog>
  )
}

// FailTask asks the reason once: it is written into the task's body as the
// outcome, and the lease is released. Like the cancel's, its dialog stays,
// locked, until the move is answered.
function FailTask({ card, locked, error, onClose, onFail }) {
  const [reason, setReason] = useState('')
  return (
    <Dialog
      title={`Fail ${card.title}?`}
      onClose={onClose}
      locked={locked}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus disabled={locked}>
            Keep it open
          </button>
          <button type="button" className="btn btn-danger" onClick={() => onFail(reason.trim())}>
            Fail the task
          </button>
        </>
      }
    >
      <p>The task is listed as failed and its lease is released. The reason is written into its body as the outcome, for whoever reads it.</p>
      <div className="field">
        <label htmlFor="board-fail-reason">Reason</label>
        <input id="board-fail-reason" type="text" value={reason} onChange={(e) => setReason(e.target.value)} />
      </div>
      {error && <Failure error={error} />}
    </Dialog>
  )
}

export default function BoardScreen({ route }) {
  const parts = route.split('/')
  const slug = parts.length > 2 && parts[2] ? decodeURIComponent(parts[2]) : ''
  return slug ? <BundlePage key={slug} slug={slug} /> : <BoardHead />
}
