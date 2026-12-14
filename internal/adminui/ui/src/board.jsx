// The Board (/board, /board/<slug>): what is moving, what is next and what needs a person.
// The server names the lane of every card and the health of its lease; the page draws what it
// is told, and no rule of the Board lives here. From 1100px: three columns — Ready, In
// progress, Needs a look — and a narrow Closed rail; Waiting is a folded group at the foot of
// Ready. Under 760px one lane is shown at a time behind a segmented control that carries the
// counts.
//
// /board is every bundle's tasks in the same lanes — a card carries its bundle, the head
// filters by bundle — and /board/<slug> one bundle's. One Board draws both: the same cards,
// the keyboard, the drag and the dialogs.
//
// A move is the transition an agent would make — through the service's own route, under the
// same lease, version and audit row — and a drag is a wish until the answer comes: a refused
// move is said on its card, with why and who holds it. Keyboard first: a card's «⋯» takes the
// arrows (up and down reorder it in its lane, left and right make the transition that goes
// that way), and Enter or the menu key opens its actions; fail and cancel ask once. Nothing is
// animated, so nothing moves under prefers-reduced-motion.
//
// Kept current by the audit, and the poll is the page's: one timer, a page every 5 s while the
// tab is visible, and when the log moves — a task.* row, the edit of a card shown, or a whole
// page of fresh rows — the boards are read again (a row of the audit names no bundle). A
// failed poll is said once for the page, with its Try again. There is no Refresh: a write is
// followed by its own read of the bundle written, which settles the poll past its row. A
// bundle's answer is published as it comes — one that stalls hides no other — and only a
// bundle's newest read is shown: a poll's read that ends after a write's reread is dropped.
// Every string of the API is a text node.
//
// The Board has a second view, the table (board-table.jsx): the same cards as rows, sorted and
// filtered among the rows the page holds, by the address's query (?view=table, with sort, order,
// lane and find). It reads nothing of its own and is kept current by the same poll.
import { Fragment, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { api } from './api.js'
import { isAdmin, NO_BASE, mayUse, notGiven, refused } from './access.js'
import { Link } from './router.jsx'
import { browseTo } from './reader.jsx'
import { Alert, Dialog, Failure, Loading, View } from './ui.jsx'
import {
  ACTION,
  COLUMNS,
  LANES,
  RAIL,
  RAILS,
  REASON,
  actionsOf,
  ago,
  arrowOf,
  count,
  countOf,
  cutMiddle,
  dropAction,
  figuresOf,
  holderOnce,
  inRail,
  initialOf,
  keyOf,
  laneOf,
  leaseWords,
  merge,
  neighbourOf,
  pathsOf,
  reads,
  placeOf,
  requestOf,
  short,
  shownLane,
  stamp,
} from './board-data.js'
import BoardTable, { ViewControl, useQuery } from './board-table.jsx'
import { stuckLanes } from './board-table.js'
import './board.css'

const enc = (s) => encodeURIComponent(s)
const apiBase = (slug) => `/api/admin/bundles/${enc(slug)}`
// PAGE is how many cards a lane of a bundle's own board shows; GROUP_PAGE, of a bundle's on
// /board. The rest is the listing's.
const PAGE = 50
const GROUP_PAGE = 10
// The poll: a page of the audit every 5 s; a whole page of fresh rows means some were
// missed, and the boards are read again.
const POLL_MS = 5000
const POLL_ROWS = 5

// since is how long ago a moment was: the age of the board's last read.
function since(ms) {
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000))
  if (s < 45) return `${s} s ago`
  if (s < 3600) return `${Math.round(s / 60)} min ago`
  return `${Math.round(s / 3600)} h ago`
}

// closed ends the server's word of a refusal with a full stop when it has none, before the
// line says who holds the card.
const closed = (text) => (/[.!?]$/.test(text ?? '') ? '' : '.')

// answerOf is what a read tells the page: the moment of the read and the paths it shows.
const answerOf = (board) => ({ at: Date.now(), shown: pathsOf(board) })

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

// useBoards is what a page of boards keeps about them: the poll of the audit — one timer for
// the page —, each board's count of the reads the poll asked for, the moment of the newest
// read and what each board answered. The poll starts when every board has answered its first
// read, so its baseline is taken after them. A row of the audit names no bundle, so when the
// log moves every board reads again. A failed poll is a status with its reason and a retry —
// never a silent stop; a 403 on the audit is a restricted token, and the poll stays off. Its
// two callbacks are stable: a board keeps them in the dependencies of its reads.
// useBoards reads the boards of `slugs` and keeps them current. The poll is woken by the audit log — the installation's, an administrator's to read: without `admin` it is never asked and the line says the board is not kept current.
function useBoards(slugs, admin) {
  const list = slugs.join('\n')
  const slugsRef = useRef(slugs)
  slugsRef.current = slugs
  const lastSeen = useRef(null) // the newest audit id the poll has read
  const answers = useRef(new Map()) // a slug → what its last read answered, null when it failed
  const [reload, setReload] = useState({}) // a slug → how many reads the poll asked for
  const [updatedAt, setUpdatedAt] = useState(null)
  const [ready, setReady] = useState(false)
  const [pollError, setPollError] = useState(null)
  const [pollOff, setPollOff] = useState(!admin)
  const [pollNow, setPollNow] = useState(0)
  const visible = useVisible()

  // A board that left the page is forgotten, and the baseline is taken again once every
  // board that is here has answered.
  useEffect(() => {
    const names = list === '' ? [] : list.split('\n')
    const keep = new Set(names)
    for (const slug of [...answers.current.keys()]) if (!keep.has(slug)) answers.current.delete(slug)
    lastSeen.current = null
    setReady(names.length > 0 && names.every((s) => answers.current.has(s)))
    setPollOff(!admin)
    // The list alone: names is derived from it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [list, admin])

  // onRead is a board's answer: the moment of its read and the cards it shows — null when
  // the read failed.
  const onRead = useCallback((slug, answer) => {
    answers.current.set(slug, answer)
    if (answer) setUpdatedAt((at) => (at === null ? answer.at : Math.max(at, answer.at)))
    const here = slugsRef.current
    if (here.length > 0 && here.every((s) => answers.current.has(s))) setReady(true)
  }, [])

  // isShown says whether a card of that path is on the page: the edit of a card shown reads
  // the boards again (the editor's row is concept.edit).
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

  // The poll: a page of the audit while the tab is visible. The first page is the baseline;
  // a task.* row after it, the edit of a card shown, or a whole page of fresh rows (some were
  // missed), reads the boards again.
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

  // onWrote settles the poll's baseline past the rows a write of this page wrote — a move, a
  // create, an edit —, so the boards are not read twice for one of them.
  const onWrote = useCallback(async () => {
    if (pollOff) return
    try {
      const page = await api.get(`/api/admin/audit?limit=1`)
      lastSeen.current = page?.audit?.[0]?.id ?? lastSeen.current
    } catch {
      // The next poll reads the boards once more: nothing is lost.
    }
  }, [pollOff])

  // retry is the live line's Try again: the boards are read now, and the poll asks the log
  // now.
  function retry() {
    reread()
    setPollNow((n) => n + 1)
  }

  return { reloadOf: (slug) => reload[slug] ?? 0, updatedAt, pollError, pollOff, onRead, onWrote, retry }
}

// Updated is the page's live line: the age of the newest read, no pulsing dot. It re-renders
// alone.
function Updated({ at, error, off, onRetry }) {
  const [, setTick] = useState(0)
  useEffect(() => {
    const timer = setInterval(() => setTick((n) => n + 1), 1000)
    return () => clearInterval(timer)
  }, [])
  if (off)
    return (
      <p className="board-live">
        Not kept current: the audit log that wakes the poll is an administrator’s to read. A board is read again after a write on it, and when the page is opened.
      </p>
    )
  if (error)
    return (
      <p className="board-live board-live-failed" role="status">
        Not kept current since {since(at)}: capsa answered {error.status || 'nothing'}.{' '}
        <button type="button" className="btn btn-quiet btn-sm" onClick={onRetry}>
          Try again
        </button>
      </p>
    )
  return (
    <p className="board-live" title={`Checked every ${POLL_MS / 1000} s while this tab is shown`}>
      Updated {since(at)}
    </p>
  )
}

// Board is the lanes of every bundle it is given: read a bundle at a time, drawn as one.
// slugs is one bundle on /board/<slug> and every bundle on /board; limit is how many cards a
// lane shows of a bundle; live is the page's live line in the head; missing is said when the
// first read of the board's only bundle fails; reloadOf is the poll's count of the reads it
// asked for; onRead answers the page after every read; onWrote follows a write of this board.
// me is the session (access.js): a card of a bundle the session may not write in — a reader's,
// or a grant whose tool groups leave `tasks` out — is read alone: no menu, no drag, no
// reorder, and the board says why in a line. The server refuses the write at the same rule.
function Board({ slugs, limit, live, missing, reloadOf, onRead, onWrote, me }) {
  const keysId = useId()
  const rootRef = useRef(null)
  const dragging = useRef(null) // the key of the card being dragged
  const pendingFocus = useRef(null) // the card a move leaves focused, once the board has rendered
  // boards is a slug → its board's answer, or the error of its read; null until the first
  // answer. Each bundle's answer is published as it comes: a bundle that stalls hides no
  // other, and it is said to be still read. boardsRef is the same map for a write's reread.
  const [boards, setBoards] = useState(null)
  const boardsRef = useRef(null)
  // asks is a slug → the page its answer was read with, kept beside that answer: the table
  // tells a lane cut to the server's largest page by an answer that says more with fewer cards
  // than the page of its own read (board-table.js: stuckLanes) — never the page as it stands,
  // which grows under a read in flight and would take a slower bundle for a ceiling.
  const [asks, setAsks] = useState({})
  const asksRef = useRef({})
  const epoch = useRef(0) // the list: a read of the list before is dropped
  const start = useRef(reads()) // the bundles' reads in their order: a bundle's newest is shown
  const alive = useRef(true)
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [])
  const [notice, setNotice] = useState(null) // a refused move: the card and why
  const [announce, setAnnounce] = useState('') // what the live region says
  // moving counts the writes in flight on a card, by its key: a move locks its own card and
  // the dialog on it, and each write frees its own.
  const [moving, setMoving] = useState(() => new Map())
  const isMoving = (card) => moving.has(keyOf(card))
  const [dialog, setDialog] = useState(null) // { kind, card }
  const [over, setOver] = useState(null) // what a drag is over: a lane or a card's key
  // shown is the lane the narrow screen lists (under 760px, board.css): chosen in the
  // segmented control, the first column with a card until then, and the one a write leaves
  // the card in. Over 760px every lane is drawn whatever it says.
  const [shown, setShown] = useState(null)
  const [only, setOnly] = useState('') // the bundle the head filters by
  const [waitOpen, setWaitOpen] = useState(false) // the Waiting group, folded until opened
  const [railSpan, setRailSpan] = useState('all') // what the Closed rail lists
  // query is the address after the route — the view, the sort and its order, the lane and the
  // find — and the table is drawn when it names it. The kanban reads none of it.
  const [query, onQuery] = useQuery()
  const table = query.view === 'table'
  const tableApi = useRef(null) // the table's focusRow: a write's way back to a card in it
  const sortId = `${keysId}-sort`
  // page is how many cards a lane shows: the page's own until the table's «Show more» grows it.
  const page = useRef(limit)
  const list = slugs.join('\n')
  const names = list === '' ? [] : list.split('\n')
  const may = (slug) => mayUse(me, slug, 'write', 'tasks')
  const namesRef = useRef(names)
  namesRef.current = names
  const reloads = slugs.map(reloadOf).join(',')

  const readOk = (map, slug) => Boolean(map?.[slug]) && !(map[slug] instanceof Error)
  const merged = (map, slugsHere) => merge(slugsHere.filter((slug) => readOk(map, slug)).map((slug) => ({ slug, board: map[slug] })))
  // viewOf is the board as it is drawn — the bundle filtered for, or every one — from a
  // read's answer.
  const viewOf = (map) => (map ? (only && readOk(map, only) ? merged(map, [only]) : merged(map, names)) : null)

  // readOne reads the board of one bundle and answers it: { value, error, shown }. An answer
  // is published — to the page and to onRead — only while its read is the bundle's newest in
  // the page's list: a read started before a write and ended after the write's reread would
  // put its cards back, and its record would say the board fresh. A read that was superseded
  // answers what the newest one did. It never rejects. The page is a ref: a read takes its
  // value as it starts, and the answer carries it to the page.
  const readOne = useCallback(
    (slug) => {
      const turn = epoch.current
      const asked = page.current
      return start.current(slug, api.get(`${apiBase(slug)}/tasks/board?limit=${asked}`)).then((read) => {
        if (read.shown && alive.current && turn === epoch.current) publish(slug, read.value, read.error, asked)
        return read
      })
    },
    // publish is of this render; it reads no state.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [onRead],
  )

  // publish puts one bundle's answer on the page — the board stays while the others are read —
  // with the page it was read with, and answers the page: the moment of the read and the cards
  // it shows, null when it failed.
  function publish(slug, board, err, asked) {
    const next = { ...(boardsRef.current ?? {}), [slug]: board ?? err }
    boardsRef.current = next
    setBoards(next)
    const nextAsks = { ...asksRef.current, [slug]: asked }
    asksRef.current = nextAsks
    setAsks(nextAsks)
    onRead(slug, board ? answerOf(board) : null)
  }

  // The first read: every bundle, each published as it comes. A failed one is read again by
  // its own line's Try again; a read of the list before is dropped by the epoch.
  useEffect(() => {
    epoch.current += 1
    boardsRef.current = null
    setBoards(null)
    asksRef.current = {}
    setAsks({})
    setNotice(null)
    setDialog(null)
    setOnly('')
    for (const slug of names) readOne(slug)
    // names is derived from list.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [list, limit, readOne])

  // readAll is the poll's read: every bundle again, each published as it comes.
  const readAll = useCallback(() => {
    for (const slug of namesRef.current) readOne(slug)
    // namesRef is a ref.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [readOne])

  // The poll's read: from the second count on. The first read is the effect's above.
  const mounted = useRef(reloads)
  useEffect(() => {
    if (reloads === mounted.current) return
    mounted.current = reloads
    readAll()
  }, [reloads, readAll])

  // showMore is the table's «Show more»: the page of every lane grows by its own size and the
  // boards are read again, each answer as it comes. The kanban's lanes grow with it, and no
  // later read — the poll's or a write's — shrinks them back. A lane cut to the server's largest
  // page is offered no button: the answer came back shorter than its read asked for, and a
  // larger ask would read the same cards again.
  function showMore() {
    page.current *= 2
    readAll()
  }

  // What is drawn: every bundle in the same lanes, and the bundle filtered for.
  const views = useMemo(() => {
    if (!boards) return null
    const every = merged(boards, names)
    return { every, board: only && readOk(boards, only) ? merged(boards, [only]) : every }
    // names is derived from list.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [boards, list, only])
  // stuck is the lanes of the table drawn that the server cut to its largest page
  // (board-table.js: stuckLanes), over the bundles that table draws — the one filtered for, or
  // every one — each answer with the page of its own read.
  const stuck = useMemo(() => {
    if (!boards) return []
    const answers = (only && readOk(boards, only) ? [only] : names).filter((slug) => readOk(boards, slug))
    return stuckLanes(answers.map((slug) => ({ slug, board: boards[slug] })), (slug) => asks[slug])
    // names is derived from list.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [boards, asks, list, only])
  const every = views?.every ?? null
  const board = views?.board ?? null
  const failed = boards ? names.filter((slug) => boards[slug] instanceof Error) : []
  // pending is the bundles whose read has not answered: said while the others stand.
  const pending = boards ? names.filter((slug) => !(slug in boards)) : []
  const shownName = board ? shownLane(board, shown) : 'ready'
  // catalogue is the way to every task of the board: a bundle's own, filtered to the tasks.
  const catalogue = names.length === 1 || only ? `${browseTo(only || names[0])}?type=Task` : '/browse'

  // A moved card is another node once the board is read again (it changed list): the focus
  // follows it after that render, not before. The narrow list follows it too, and the Waiting
  // group opens on it.
  useEffect(() => {
    if (!board || !pendingFocus.current || dialog) return
    if (table) {
      // In the table a card is a row where it is sorted: the focus goes to its menu, or stays
      // on the table when the rows no longer hold it.
      const { key } = pendingFocus.current
      pendingFocus.current = null
      tableApi.current?.focusRow(key)
      return
    }
    const { key } = pendingFocus.current
    const at = placeOf(board, key)
    if (!at) {
      pendingFocus.current = null
      return
    }
    if (at.lane.lane === 'waiting' && !waitOpen) {
      setWaitOpen(true)
      return
    }
    if (shownLane(board, shown) !== at.lane.lane) {
      setShown(at.lane.lane)
      return
    }
    pendingFocus.current = null
    focusCard(key, at.lane.lane)
    // table is read, never written: the view is the address's.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [board, shown, dialog, waitOpen, table])

  function focusCard(key, lane) {
    const root = rootRef.current
    if (!root) return
    const summary = root.querySelector(`.card[data-key="${CSS.escape(key)}"] .card-menu > summary`)
    if (summary) summary.focus()
    else root.querySelector(`.lane[data-lane="${CSS.escape(lane)}"] > .lane-head`)?.focus()
  }

  // goTo is a figure of the head: its lane is the one the narrow screen lists, and the lane
  // is brought into view.
  function goTo(lane) {
    setShown(lane)
    rootRef.current?.querySelector(`.lane[data-lane="${CSS.escape(lane)}"]`)?.scrollIntoView({ block: 'nearest' })
  }

  // send is one write on a card: the request, then the boards read again, then the announce
  // — or the refusal, with the card where it stayed and who holds it.
  async function send(card, route, body, said) {
    const key = keyOf(card)
    // A card of a bundle the session may not write in is never asked: the rule
    // is held where the request is made, as at the menu and the drag.
    const why = refused(me, card.bundle, 'write', 'tasks', 'a task on the board', 'moved by a writer or an owner of the base')
    if (why) {
      setAnnounce(`${card.title} stays. ${why}`)
      return null
    }
    setMoving((m) => new Map(m).set(key, (m.get(key) ?? 0) + 1))
    setNotice(null)
    let refusal = null
    try {
      await api.post(`${apiBase(card.bundle)}/tasks/${route}`, body)
    } catch (err) {
      refusal = err
    }
    // The bundle written is read again, and its answer settles the move; the other bundles
    // are not waited for.
    const r = await readOne(card.bundle)
    setMoving((m) => {
      const next = new Map(m)
      if ((next.get(key) ?? 0) > 1) next.set(key, next.get(key) - 1)
      else next.delete(key)
      return next
    })
    onWrote()
    const after = r.value ? placeOf(viewOf({ ...boardsRef.current, [card.bundle]: r.value }), key) : null
    if (!refusal) setAnnounce(said(after))
    else {
      const where = after ? `it is in ${LANES[after.lane.lane].label}, place ${after.place + 1} of ${count(after.count)}` : 'it is not among the cards shown'
      const holder = holderOnce(refusal.detail, leaseWords(after?.card)?.holder)
      setAnnounce(`${card.title} did not move: ${where}. capsa says: ${refusal.detail}`)
      setNotice({ key: keyOf(card), detail: refusal.detail, where, holder })
    }
    pendingFocus.current = { key: keyOf(card) }
    return refusal
  }

  // act is a transition of the menu; text is the reason of a failure or the handoff of a
  // release.
  const act = (card, action, text) => {
    const [route, body] = requestOf(action, card, text)
    return send(card, route, body, (at) => (at ? `${card.title} is in ${LANES[at.lane.lane].label}, place ${at.place + 1} of ${count(at.count)}` : `${card.title} is not among the cards shown`))
  }

  // reorder moves a card before another of its lane, or — with none named — to the end of its
  // bundle's cards there as it is shown (a rank past the last one's). A rank is a bundle's: a
  // card of another bundle names no place for it, and nothing is sent.
  function reorder(card, before, lane) {
    const other = before?.bundle !== card.bundle
    const rest = lane.cards.filter((c) => c.bundle === card.bundle && keyOf(c) !== keyOf(card))
    if ((before && other) || (!before && rest.length === 0)) {
      setAnnounce(before ? `${card.title} stays: ${before.title || before.path} is in another bundle; a card is ordered among its own.` : `${card.title} stays: it is the last of its bundle in this lane.`)
      return
    }
    const body = before ? { path: card.path, before: before.path } : { path: card.path, rank: (rest[rest.length - 1]?.rank ?? 0) + 1 }
    send(card, 'reorder', body, (at) => (at ? `${card.title} is place ${at.place + 1} of ${count(at.count)} in ${LANES[at.lane.lane].label}` : `${card.title} is not among the cards shown`))
  }

  // step is the keyboard's reorder: the neighbour is of the card's own bundle, and where the
  // card has none to go before it stays.
  const step = (card, lane, place, way) => {
    const before = neighbourOf(lane, place, card, way)
    if (before !== undefined) reorder(card, before, lane)
  }

  function onKey(event, card, lane, place) {
    let handled = true
    switch (event.key) {
      case 'ArrowUp':
        step(card, lane, place, 'up')
        break
      case 'ArrowDown':
        step(card, lane, place, 'down')
        break
      case 'Home':
        step(card, lane, place, 'home')
        break
      case 'End':
        if (lane.more) setAnnounce('The lane has more cards than are shown; the end is not on this page.')
        else step(card, lane, place, 'end')
        break
      case 'ArrowLeft':
      case 'ArrowRight': {
        const action = arrowOf(card, event.key)
        if (action) act(card, action)
        else setAnnounce(`${card.title} stays: no transition goes that way.`)
        break
      }
      default:
        handled = false
    }
    if (handled) event.preventDefault()
  }

  // The pointer: a card is dragged and dropped on a lane (the transition that goes there; in
  // its own lane, to the end) or on a card (before it, in its own lane; in another, the
  // transition alone — a task keeps its rank). A card dragged out of another board is nothing
  // here.
  const dragged = () => {
    const from = boards && dragging.current ? placeOf(board, dragging.current) : null
    return from ? from.card : null
  }
  const canDrop = (lane) => Boolean(dragged() && dropAction(dragged(), lane))
  const stays = (card) => setAnnounce(`${card.title} stays: no transition goes that way.`)
  const drag = {
    start(event, card) {
      dragging.current = keyOf(card)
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
      const key = dragging.current
      dragging.current = null
      setOver(null)
      const from = key ? placeOf(board, key) : null
      const card = from?.card
      if (!card) return
      if (typeof target === 'string') {
        const action = dropAction(card, target)
        if (action) act(card, action)
        else if (target === from.lane.lane) reorder(card, null, from.lane)
        else stays(card)
        return
      }
      if (keyOf(target) === keyOf(card)) return
      const to = placeOf(board, keyOf(target))
      if (!to) return
      if (to.lane.lane === from.lane.lane) reorder(card, to.card, to.lane)
      else {
        const action = dropAction(card, to.lane.lane)
        if (action) act(card, action)
        else stays(card)
      }
    },
  }

  // choose is the menu's choice: the editor, a question asked once, or the transition itself.
  function choose(card, action) {
    const asked = ACTION[action].asks
    if (asked) setDialog({ kind: asked, card })
    else act(card, action)
  }

  // answer closes a question — cancel, fail, a release with its handoff: the dialog stays,
  // locked, while the move is in flight; the answer closes it, and a refusal stays in it with
  // the server's word.
  async function answer(kind, card, text) {
    if (isMoving(card)) return
    const refusal = await act(card, kind, text)
    setNotice(null)
    setDialog((d) => (d?.kind === kind && keyOf(d.card) === keyOf(card) ? (refusal ? { ...d, error: refusal } : null) : d))
  }

  // onCreated reads the board again for the new task and says where it is.
  const onCreated = async (out, title, slug) => {
    const key = keyOf({ bundle: slug, path: out.path })
    setDialog(null)
    const r = await readOne(slug)
    onWrote()
    const at = r.value ? placeOf(viewOf({ ...boardsRef.current, [slug]: r.value }), key) : null
    setAnnounce(`${title} created in ${at ? `${LANES[at.lane.lane].label}, place ${at.place + 1}` : 'the bundle'}`)
    pendingFocus.current = { key }
  }

  // onSaved reads the board again for the edited card and says where it is.
  const onSaved = async (out, title, card) => {
    const key = keyOf(card)
    setDialog(null)
    const r = await readOne(card.bundle)
    onWrote()
    const at = r.value ? placeOf(viewOf({ ...boardsRef.current, [card.bundle]: r.value }), key) : null
    setAnnounce(`${title} saved: ${at ? `${LANES[at.lane.lane].label}, place ${at.place + 1} of ${count(at.count)}` : 'it is not among the cards shown'}`)
    pendingFocus.current = { key }
  }

  if (!boards) return <Loading what="the board" />

  const waiting = laneOf(board, 'waiting')
  const rail = laneOf(board, 'closed')
  const listed = rail.cards.filter((card) => inRail(card, railSpan)).slice(0, RAIL)
  // The bundles the session may write in: New task is offered for them alone,
  // and the form chooses among them. The others are named in one line each.
  const writers = names.filter(may)
  const readonly = [...new Set(names.filter((slug) => !may(slug)).map((slug) => refused(me, slug, 'write', 'tasks', 'a task on the board', 'moved by a writer or an owner of the base')))]
  const emptyText =
    writers.length === 0 ? (
      <>No task here yet. A writer or an owner of the base makes one; agents make theirs through <span className="mono">task_create</span>.</>
    ) : names.length === 1 ? (
      <>
        No task in this bundle yet. New task makes the first; agents make theirs through <span className="mono">task_create</span>.
      </>
    ) : (
      <>
        No bundle holds a task yet. New task, on a bundle&apos;s board —{' '}
        {names.map((slug, i) => (
          <Fragment key={slug}>
            {i > 0 && ', '}
            <Link to={`/board/${enc(slug)}`} className="mono">
              {slug}
            </Link>
          </Fragment>
        ))}
        {' '}
        — makes the first; agents make theirs through <span className="mono">task_create</span>.
      </>
    )

  const cards = (lane, compact = false) =>
    lane.cards.map((card, place) => (
      <Card
        key={keyOf(card)}
        card={card}
        lane={lane}
        place={place}
        compact={compact}
        bundleChip={names.length > 1}
        keysId={keysId}
        writable={may(card.bundle)}
        moving={isMoving(card)}
        over={over === keyOf(card)}
        drag={drag}
        onKey={onKey}
        onChoose={choose}
        notice={notice?.key === keyOf(card) ? notice : null}
      />
    ))

  return (
    <>
      <div className="board-head">
        <ul className="board-figures">
          {figuresOf(board).map((f) => (
            <li key={f.lane}>
              <button type="button" className="board-figure" onClick={() => goTo(f.lane)}>
                <span className="num">{count(f.count)}</span> {f.lane === 'closed' ? 'closed today' : LANES[f.lane].figure}
              </button>
            </li>
          ))}
        </ul>
        <div className="board-side">
          <ViewControl view={query.view} onView={onQuery} />
          {names.length > 1 && (
            <label className="board-filter">
              Bundle{' '}
              <select
                className="board-select"
                value={only}
                onChange={(event) => {
                  setOnly(event.target.value)
                  setShown(null)
                }}
              >
                <option value="">Every bundle</option>
                {names.map((slug) => (
                  <option key={slug} value={slug}>
                    {slug}
                  </option>
                ))}
              </select>
            </label>
          )}
          {live}
          {writers.length > 0 && (
            <button type="button" className="btn btn-primary" onClick={() => setDialog({ kind: 'create', slug: only && may(only) ? only : writers[0] })}>
              New task
            </button>
          )}
        </div>
      </div>
      <p id={keysId} className="board-vh">
        {writers.length === 0
          ? 'The cards are read alone: a title opens the task. Nothing here is moved from this session.'
          : table
            ? 'Enter or a click on a row opens the task. The «⋯» opens the actions of its card; the arrow keys walk the rows and their menus.'
            : 'Enter or the menu key opens the actions of a card. The arrow keys move the card: up and down reorder it in its lane, left and right make the transition that goes that way.'}
      </p>
      {table && (
        <p id={sortId} className="board-vh">
          A click on a head sorts, least first; a second click reverses it; a third stands back in the board&apos;s order.
        </p>
      )}
      {readonly.map((line) => (
        <p className="state" key={line}>
          {line}
        </p>
      ))}
      {notice && (table || !placeOf(board, notice.key)) && (
        <Alert tone="danger">
          <p>
            <strong>A card did not move:</strong> {notice.where}. <span className="mono">{notice.detail}</span>
            {closed(notice.detail)}
            {notice.holder && ` Held by ${notice.holder}.`}
          </p>
        </Alert>
      )}
      {failed.map((slug) =>
        boards[slug].status === 404 || boards[slug].status === 403 ? (
          // A base not given is 404 and a session not answered the board is 403: a line with
          // the way forward, never a failure page (docs/roles.md).
          <p className="state" key={slug}>
            {boards[slug].status === 404 ? notGiven(slug) : (refused(me, slug, 'read', 'tasks', 'the board') ?? boards[slug].detail)}{' '}
            <Link to="/board">The list of boards</Link>.
          </p>
        ) : (
          <Failure key={slug} error={boards[slug]} onRetry={readAll}>
            {names.length === 1 ? (
              missing
            ) : (
              <p>
                The board of <span className="mono">{slug}</span> was not read; the other bundles stand.
              </p>
            )}
          </Failure>
        ),
      )}
      {pending.length > 0 && (
        <p className="state" role="status">
          Still being read: {pending.map((slug, index) => (
            <Fragment key={slug}>
              {index > 0 && ', '}
              <span className="mono">{slug}</span>
            </Fragment>
          ))}
          . The others stand.
        </p>
      )}
      {every && every.total === 0 && failed.length === 0 && pending.length === 0 ? (
        <p className="state">{emptyText}</p>
      ) : table ? (
        <BoardTable
          board={board}
          query={query}
          onQuery={onQuery}
          bundleChip={names.length > 1}
          keysId={keysId}
          sortId={sortId}
          writable={(card) => may(card.bundle)}
          moving={isMoving}
          onChoose={choose}
          onMore={showMore}
          catalogue={catalogue}
          handle={tableApi}
          stuck={stuck}
        />
      ) : (
        <>
          <div className="board-seg" role="group" aria-label="The lane shown">
            {COLUMNS.map((name) => (
              <button key={name} type="button" className="board-seg-item" aria-pressed={shownName === name} onClick={() => setShown(name)}>
                <span className="num">{count(countOf(board, name))}</span> {LANES[name].label}
              </button>
            ))}
          </div>
          <div className="lanes" ref={rootRef}>
            {COLUMNS.filter((name) => name !== 'closed').map((name) => {
              const lane = laneOf(board, name)
              return (
                <section
                  key={name}
                  className={`lane${over === name && canDrop(name) ? ' is-over' : ''}${shownName === name ? ' is-shown' : ''}`}
                  data-lane={name}
                  aria-labelledby={`${keysId}-${name}`}
                  onDragOver={(event) => {
                    event.preventDefault()
                    drag.over(name)
                  }}
                  onDrop={(event) => {
                    event.preventDefault()
                    drag.drop(name)
                  }}
                >
                  <h2 id={`${keysId}-${name}`} className="lane-head" tabIndex={-1}>
                    {LANES[name].label} <span className="num lane-count">{count(lane.count)}</span>
                  </h2>
                  {lane.more && (
                    <p className="lane-more">
                      First {count(lane.cards.length)} of {count(lane.count)}.
                    </p>
                  )}
                  {lane.cards.length === 0 ? <p className="lane-empty">Nothing here.</p> : <ul className="cards">{cards(lane)}</ul>}
                  {name === 'ready' && waiting.cards.length > 0 && (
                    <details className="board-waiting" open={waitOpen} onToggle={(event) => setWaitOpen(event.currentTarget.open)}>
                      <summary>
                        Waiting <span className="num">{count(waiting.count)}</span>
                      </summary>
                      {waiting.more && (
                        <p className="lane-more">
                          First {count(waiting.cards.length)} of {count(waiting.count)}.
                        </p>
                      )}
                      <ul className="cards">{cards(waiting)}</ul>
                    </details>
                  )}
                </section>
              )
            })}
            <section
              className={`lane lane-rail${over === 'closed' && canDrop('closed') ? ' is-over' : ''}${shownName === 'closed' ? ' is-shown' : ''}`}
              data-lane="closed"
              aria-labelledby={`${keysId}-closed`}
              onDragOver={(event) => {
                event.preventDefault()
                drag.over('closed')
              }}
              onDrop={(event) => {
                event.preventDefault()
                drag.drop('closed')
              }}
            >
              <h2 id={`${keysId}-closed`} className="lane-head" tabIndex={-1}>
                {LANES.closed.label} <span className="num lane-count">{count(rail.count)}</span>
              </h2>
              {rail.closed && (
                <p className="rail-counts">
                  <span className="num">{count(rail.closed.done)}</span> done · <span className="num">{count(rail.closed.cancelled)}</span> cancelled
                </p>
              )}
              <div className="rail-span" role="group" aria-label="Closed when">
                {RAILS.map((r) => (
                  <button key={r.span} type="button" className="rail-span-item" aria-pressed={railSpan === r.span} onClick={() => setRailSpan(r.span)}>
                    {r.label}
                  </button>
                ))}
              </div>
              {listed.length === 0 ? (
                <p className="lane-empty">Nothing closed {railSpan === 'today' ? 'today' : railSpan === 'week' ? 'in the seven days' : 'yet'}.</p>
              ) : (
                <ul className="cards">{cards({ ...rail, cards: listed }, true)}</ul>
              )}
              {(rail.more || rail.cards.length > RAIL) && (
                <p className="lane-more">
                  The newest {count(Math.min(listed.length, RAIL))} of {count(rail.count)}.
                </p>
              )}
              <Link className="rail-all" to={catalogue}>
                Every task in the catalogue
              </Link>
            </section>
          </div>
        </>
      )}
      <div className="board-vh" role="status" aria-live="polite">
        {announce}
      </div>
      {dialog?.kind === 'create' && <NewTask slugs={writers} slug={dialog.slug} boards={boards} me={me} onClose={() => setDialog(null)} onCreated={onCreated} />}
      {dialog?.kind === 'edit' && <EditTask card={dialog.card} board={boards[dialog.card.bundle]} me={me} onClose={() => setDialog(null)} onSaved={onSaved} />}
      {dialog?.kind === 'cancel' && (
        <Dialog
          title={`Cancel ${dialog.card.title}?`}
          onClose={() => setDialog(null)}
          locked={isMoving(dialog.card)}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={() => setDialog(null)} autoFocus disabled={isMoving(dialog.card)}>
                Keep it
              </button>
              <button type="button" className="btn btn-danger" onClick={() => answer('cancel', dialog.card)}>
                Cancel the task
              </button>
            </>
          }
        >
          <p>It leaves the work and is listed as cancelled. Reopen, on its menu, brings it back.</p>
          {dialog.error && <Failure error={dialog.error} />}
        </Dialog>
      )}
      {dialog?.kind === 'fail' && (
        <FailTask card={dialog.card} locked={isMoving(dialog.card)} error={dialog.error} onClose={() => setDialog(null)} onFail={(reason) => answer('fail', dialog.card, reason)} />
      )}
      {dialog?.kind === 'handoff' && (
        <Handoff card={dialog.card} locked={isMoving(dialog.card)} error={dialog.error} onClose={() => setDialog(null)} onRelease={(text) => answer('handoff', dialog.card, text)} />
      )}
    </>
  )
}

// BundlePage is /board/<slug>: the bundle's board alone, the page's live line in its head.
function BundlePage({ slug, me }) {
  const admin = isAdmin(me)
  const one = useMemo(() => [slug], [slug])
  const boards = useBoards(one, admin)
  return (
    <View title={`Board · ${slug}`}>
      <p className="lede">
        What is moving, what is next and what needs a person in <span className="mono">{slug}</span>.
      </p>
      <Board
        slugs={one}
        limit={PAGE}
        live={boards.updatedAt !== null && <Updated at={boards.updatedAt} error={boards.pollError} off={boards.pollOff} onRetry={boards.retry} />}
        missing={
          <p>
            The board of a bundle is read from its tasks; a bundle that is not there any more is on the <Link to="/board">list of boards</Link>.
          </p>
        }
        reloadOf={boards.reloadOf}
        onRead={boards.onRead}
        onWrote={boards.onWrote}
        me={me}
      />
    </View>
  )
}

// BoardHead is /board: every bundle's tasks in the same lanes.
function BoardHead({ me }) {
  const admin = isAdmin(me)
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
  const boards = useBoards(useMemo(() => rows.map((b) => b.slug), [rows]), admin)
  if ((!bundles && !error) || (bundles && !Array.isArray(bundles))) {
    return (
      <View title="Board">
        <Loading what="the bundles" />
      </View>
    )
  }
  return (
    <View title="Board">
      <p className="lede">Track work across bundles. Open a task to view its dependencies, owner and next steps.</p>
      {error && <Failure error={error} onRetry={() => setTick((n) => n + 1)} />}
      {bundles && rows.length === 0 && (
        <p className="state">
          {admin ? (
            <>
              No bundle yet. <Link to="/tokens">New bundle</Link> makes the first. A task is created on a bundle&apos;s board.
            </>
          ) : (
            NO_BASE
          )}
        </p>
      )}
      {rows.length > 0 && (
        <Board
          slugs={rows.map((b) => b.slug)}
          limit={GROUP_PAGE}
          live={boards.updatedAt !== null && <Updated at={boards.updatedAt} error={boards.pollError} off={boards.pollOff} onRetry={boards.retry} />}
          missing={<p>The boards are read from the bundles&apos; tasks; the list of bundles is on System.</p>}
          reloadOf={boards.reloadOf}
          onRead={boards.onRead}
          onWrote={boards.onWrote}
          me={me}
        />
      )}
    </View>
  )
}

// Card is one task on the board: the title into the reader, the path on one line, one line
// of state — who holds it and the time as a person reads it, or why it needs a person — what
// it waits for as chips, the newest note of its journal, and the menu of what its state
// allows. compact is a card of the Closed rail: the title, when it closed and the menu.
// writable is whether the session stores in the card's bundle: a card it may not
// write is read alone — not draggable, with no menu and no arrow — and the
// board's line says why.
function Card({ card, lane, place, compact = false, bundleChip = false, keysId, writable, moving, over, drag, onKey, onChoose, notice }) {
  const menu = useRef(null)
  const lease = leaseWords(card)
  const title = card.title || card.path
  const closedAt = Date.parse(card.closed_at ?? '')
  const actions = actionsOf(card)
  const blocked = card.reason === 'blocked_by_a_closed_task'
  // stamps are the absolute moments of the card's times: one line under the card while it is
  // hovered or holds the focus. The times carry the same moments for what reads the page.
  const stamps = compact ? stamp(card.closed_at) : (lease?.times.map((t) => t.stamp).join(' · ') ?? '')

  // choose is an action of the menu: the menu shuts and the action goes.
  function choose(action) {
    close()
    onChoose(card, action)
  }

  // close shuts the menu and leaves the focus on its button: a dialog opened from it returns
  // the focus there.
  function close() {
    const d = menu.current
    if (!d) return
    d.open = false
    d.querySelector('summary')?.focus()
  }

  return (
    <li
      className={`card${over ? ' is-over' : ''}${card.next ? ' is-next' : ''}`}
      data-key={keyOf(card)}
      draggable={writable}
      aria-busy={moving}
      onDragStart={writable ? (event) => drag.start(event, card) : undefined}
      onDragEnd={drag.end}
      onDragOver={
        writable
          ? (event) => {
              event.preventDefault()
              drag.over(keyOf(card))
            }
          : undefined
      }
      onDrop={
        writable
          ? (event) => {
              event.preventDefault()
              event.stopPropagation()
              drag.drop(card)
            }
          : undefined
      }
    >
      <Link to={browseTo(card.bundle, card.path)} className="card-title">
        {card.title}
      </Link>
      <div className="card-meta">
        {!compact && (
          <span className="card-path" title={card.path}>
            {cutMiddle(card.path)}
          </span>
        )}
        {bundleChip && <span className="chip card-bundle">{card.bundle}</span>}
      </div>
      <div className="card-state">
        {lease && (
          <>
            <span className="card-holder">
              <span className="roundel" aria-hidden="true">
                {initialOf(lease.holder)}
              </span>
              {lease.holder}
              {short(lease.session) && <span className="card-session">{short(lease.session)}</span>}
            </span>
            {lease.times.map((t) => (
              <time key={t.stamp} className={`card-time${t.tone ? ` is-${t.tone}` : ''}`} dateTime={t.at}>
                {t.text}
              </time>
            ))}
          </>
        )}
        {card.reason === 'failed' && <span className="chip chip-danger">{REASON.failed}</span>}
        {blocked && card.waits_for?.length === 0 && <span className="chip chip-warn">{REASON.blocked_by_a_closed_task}</span>}
        {lane.lane === 'closed' && Number.isFinite(closedAt) && (
          <time className="card-time" dateTime={card.closed_at}>
            {card.status} {ago(Date.now() - closedAt)}
          </time>
        )}
        {card.next && (
          <span className="chip chip-ok">
            Next<span className="board-vh"> for task_claim</span>
          </span>
        )}
      </div>
      {!compact && card.waits_for?.length > 0 && (
        <div className={`card-chips${blocked ? ' is-warn' : ''}`}>
          {blocked ? 'Blocked by' : 'Waits for'}{' '}
          {card.waits_for.map((d) => (
            <Link key={d.path} className="chip card-chip" to={browseTo(card.bundle, d.path)}>
              {d.title || d.path}
            </Link>
          ))}
        </div>
      )}
      {!compact && card.last_note && (
        <span className="card-note">
          {count(card.notes)} note{card.notes === 1 ? '' : 's'} · “{card.last_note.text}”
        </span>
      )}
      {stamps && (
        <span className="card-stamps" aria-hidden="true">
          {stamps}
        </span>
      )}
      {notice && (
        <p className="card-refusal" role="alert">
          Not moved: <span className="mono">{notice.detail}</span>
          {closed(notice.detail)}
          {notice.holder ? ` Held by ${notice.holder}.` : ''}
        </p>
      )}
      {writable && (
        <details
          ref={menu}
          className="card-menu"
          onFocusOut={(event) => {
            if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false
          }}
          onKeyDown={(event) => {
            if (event.key === 'Escape') {
              event.preventDefault()
              close()
            }
          }}
        >
          <summary
            className="card-menu-btn"
            aria-label={`Actions for ${title}`}
            aria-describedby={keysId}
            onKeyDown={(event) => {
              // Enter and the menu key open the actions and stand on the first of them: the
              // card, the menu, the action.
              if (event.key === 'ContextMenu' || event.key === 'Enter') {
                event.preventDefault()
                event.currentTarget.parentElement.open = true
                event.currentTarget.parentElement.querySelector('button')?.focus()
              } else onKey(event, card, lane, place)
            }}
          >
            <span aria-hidden="true">⋯</span>
          </summary>
          <div className="card-menu-items">
            {actions.map((action) => (
              <button key={action} type="button" className="btn" onClick={() => choose(action)}>
                {ACTION[action].label}
              </button>
            ))}
          </div>
        </details>
      )}
    </li>
  )
}

// knownPaths is what the create form and the editor offer as a dependency: the open and the
// in-progress tasks of a board, or every other card of it.
function knownPaths(board, except = null) {
  const out = []
  for (const lane of board?.lanes ?? []) {
    for (const c of lane.cards ?? []) if (c.path !== except && (lane.lane === 'ready' || lane.lane === 'waiting' || lane.lane === 'in_progress')) out.push(c.path)
  }
  return out
}

// NewTask is the create form: a title, a path (blank: tasks/<slug of the title>), the
// description, the dependencies (the bundle's tasks) and the body. On /board the bundle is
// chosen in the form. The write is task_create's, audited under the session's name.
function NewTask({ slugs, slug, boards, onClose, onCreated, me }) {
  const [bundle, setBundle] = useState(slug)
  const [title, setTitle] = useState('')
  const [path, setPath] = useState('')
  const [description, setDescription] = useState('')
  const [depends, setDepends] = useState('')
  const [body, setBody] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const known = knownPaths(boards[bundle])

  // may: whether the session stores in the bundle chosen — the form offers the
  // writable bundles alone, and the rule is held where the request is made.
  const may = () => mayUse(me, slug, 'write', 'tasks')
  async function submit(event) {
    event.preventDefault()
    if (!may()) return
    setBusy(true)
    setError(null)
    try {
      const out = await api.post(`${apiBase(bundle)}/tasks`, {
        title: title.trim(),
        path: path.trim() || undefined,
        description: description.trim(),
        body,
        depends_on: depends
          .split(',')
          .map((p) => p.trim())
          .filter(Boolean),
      })
      onCreated(out, title.trim(), bundle)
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
        {slugs.length > 1 && (
          <div className="field">
            <label htmlFor="board-new-bundle">Bundle</label>
            <select id="board-new-bundle" className="board-select" value={bundle} onChange={(e) => setBundle(e.target.value)}>
              {slugs.map((s) => (
                <option key={s} value={s}>
                  {s}
                </option>
              ))}
            </select>
          </div>
        )}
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
          <textarea id="board-new-body" className="board-textarea" rows={6} value={body} onChange={(e) => setBody(e.target.value)} />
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

// EditTask is the card's editor: the title, the description, the dependencies and the body —
// read when it opens, saved as they are shown. The save carries the version the form read, so
// a task changed in between is refused and never overwritten; a card another token holds is
// the holder's to write, and the dialog says who. The status is the board's to change, not the
// editor's.
function EditTask({ card, board, me, onClose, onSaved }) {
  const base = apiBase(card.bundle)
  // may: whether the session stores in the card's bundle — the editor opens
  // from the menu of a writable card alone, and the rule is held where the
  // request is made.
  const may = mayUse(me, card.bundle, 'write', 'tasks')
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
    if (!may) return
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
      onSaved(out, title.trim(), card)
    } catch (err) {
      setError(err)
    }
    setBusy(false)
  }

  const known = knownPaths(board, card.path)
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
          <button type="submit" form="board-edit" className="btn btn-primary" disabled={cantSave || !may}>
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
            In {form.status}; the board changes the status, the editor does not. The path stays <span className="mono">{card.path}</span>.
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
            <textarea id="board-edit-body" className="board-textarea" rows={10} value={body} onChange={(e) => setBody(e.target.value)} />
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

// FailTask asks the reason once: it is written into the task's body as the outcome, and the
// lease is released. Its dialog stays, locked, until the move is answered.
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

// Handoff asks the handoff once: the task is released and the text is left in its journal.
function Handoff({ card, locked, error, onClose, onRelease }) {
  const [text, setText] = useState('')
  return (
    <Dialog
      title={`Release ${card.title} with a handoff?`}
      onClose={onClose}
      locked={locked}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus disabled={locked}>
            Keep it
          </button>
          <button type="button" className="btn" onClick={() => onRelease(text.trim())}>
            Release the task
          </button>
        </>
      }
    >
      <p>The task is open again for whoever takes it, and the handoff is left in its journal.</p>
      <div className="field">
        <label htmlFor="board-handoff">Handoff</label>
        <textarea id="board-handoff" className="board-textarea" rows={4} value={text} onChange={(e) => setText(e.target.value)} />
      </div>
      {error && <Failure error={error} />}
    </Dialog>
  )
}

export default function BoardScreen({ route, me }) {
  const parts = route.split('/')
  const slug = parts.length > 2 && parts[2] ? decodeURIComponent(parts[2]) : ''
  return slug ? <BundlePage key={slug} slug={slug} me={me} /> : <BoardHead me={me} />
}
