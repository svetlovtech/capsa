// The Board's reading of its answer: the lanes as the page draws them, a lease in the words a
// person reads it and the transitions a card's state allows. Pure functions over the API's
// answer — nothing is read here — so `npm test` runs them. The server names the lane of every
// card and the health of its lease; nothing here decides them.

// LANES is what the page calls a lane, how its figure reads and the status a card dropped on
// it asks for (none on Waiting: nothing before it is done).
export const LANES = {
  ready: { label: 'Ready', figure: 'ready', drop: 'open' },
  waiting: { label: 'Waiting', figure: 'waiting' },
  in_progress: { label: 'In progress', figure: 'in progress', drop: 'in_progress' },
  attention: { label: 'Needs a look', figure: 'need a look', drop: 'failed' },
  closed: { label: 'Closed', figure: 'closed', drop: 'done' },
}

// COLUMNS is the lanes drawn one beside another; Waiting is a folded group at the foot of
// Ready. RAIL is how many closed cards the rail lists. RAILS is the rail's spans.
export const COLUMNS = ['ready', 'in_progress', 'attention', 'closed']
export const RAIL = 6
export const RAILS = [
  { span: 'today', label: 'Today', days: 1 },
  { span: 'week', label: '7 days', days: 7 },
  { span: 'all', label: 'All', days: 0 },
]

// A card is known by its bundle and its path: two bundles hold the same path.
export const keyOf = (card) => `${card.bundle ?? ''}\n${card.path ?? ''}`

// merge is every bundle's board in the same lanes: a count is the sum, a card carries its
// bundle, and the closed lane is the newest first.
export function merge(answers) {
  const lanes = Object.keys(LANES).map((lane) => ({ lane, count: 0, cards: [], more: false }))
  const closed = { done: 0, cancelled: 0, today: 0 }
  let total = 0
  for (const { slug, board } of answers) {
    total += board?.total ?? 0
    for (const src of board?.lanes ?? []) {
      const dst = lanes.find((l) => l.lane === src.lane)
      if (!dst) continue
      dst.count += src.count ?? 0
      dst.more = dst.more || Boolean(src.more)
      for (const card of src.cards ?? []) dst.cards.push({ ...card, bundle: slug, next: src.lane === 'ready' && board.next === card.path })
      for (const k of Object.keys(closed)) closed[k] += src.closed?.[k] ?? 0
    }
  }
  const rail = lanes.find((l) => l.lane === 'closed')
  if (answers.length > 0) rail.closed = closed
  rail.cards.sort((a, b) => moment(b.closed_at) - moment(a.closed_at))
  return { lanes, total }
}

const moment = (at) => Date.parse(at ?? '') || 0

// count is a figure on the page: the English thousands, a dash for what is not a number.
export const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')

export const laneOf = (board, lane) => (board?.lanes ?? []).find((l) => l.lane === lane) ?? { lane, count: 0, cards: [], more: false }

export const countOf = (board, lane) => laneOf(board, lane).count

// figures is the head's line, in its order: how many are in progress, ready, need a look and
// closed today.
export function figuresOf(board) {
  return [
    { lane: 'in_progress', count: countOf(board, 'in_progress') },
    { lane: 'ready', count: countOf(board, 'ready') },
    { lane: 'attention', count: countOf(board, 'attention') },
    { lane: 'closed', count: laneOf(board, 'closed').closed?.today ?? 0 },
  ]
}

// shownLane is the lane the narrow screen lists: the one chosen, or until then the first
// column with a card — Ready when none has one.
export function shownLane(board, chosen) {
  if (chosen && COLUMNS.includes(chosen)) return chosen
  return COLUMNS.find((name) => laneOf(board, name).cards.length > 0) ?? 'ready'
}

// placeOf is where a card is on the board: its lane, its place among the cards shown and
// the card as the board has it now.
export function placeOf(board, key) {
  for (const lane of board?.lanes ?? []) {
    const place = (lane.cards ?? []).findIndex((c) => keyOf(c) === key)
    if (place >= 0) return { lane, place, count: lane.count, card: lane.cards[place] }
  }
  return null
}

// neighbourOf is what a reorder by the keyboard names: the card the moved one goes before —
// one of its own bundle, since a rank is a bundle's and a card of another bundle stands for
// no place in it —, null for the end of its bundle's cards in the lane, or undefined when it
// stands there already. up: the card above; down: the one after the next; home: the first of
// its bundle; end: none.
export function neighbourOf(lane, place, card, way) {
  const cards = lane?.cards ?? []
  const mine = (i) => i >= 0 && i < cards.length && cards[i].bundle === card.bundle
  if (way === 'up') return mine(place - 1) ? cards[place - 1] : undefined
  if (way === 'down') {
    if (!mine(place + 1)) return undefined
    for (let i = place + 2; i < cards.length; i++) if (mine(i)) return cards[i]
    return null
  }
  if (way === 'home') {
    for (let i = 0; i < place; i++) if (mine(i)) return cards[i]
    return undefined
  }
  return cards.some((c, i) => i > place && c.bundle === card.bundle) ? null : undefined
}

// reads is the order of the bundles' reads: a function of a slug and its request. A read
// started is its bundle's newest until another is; when it ends it answers { value, error,
// shown } — its own answer with shown true while it is the newest, and with shown false the
// answer of the read that superseded it. So a poll's read that ends after a write's reread
// shows nothing, and what waits on it is answered by the newer read. It never rejects.
export function reads() {
  const newest = new Map()
  const settled = new Map()
  let serial = 0
  return (slug, request) => {
    const mine = ++serial
    newest.set(slug, mine)
    const end = (value, error) => {
      if (newest.get(slug) === mine) return { value, error, shown: true }
      return settled.get(slug).then((answer) => ({ ...answer, shown: false }))
    }
    const read = Promise.resolve(request).then(
      (value) => end(value, null),
      (error) => end(null, error),
    )
    settled.set(slug, read)
    return read
  }
}

// pathsOf is the paths of every card a read shows.
export function pathsOf(board) {
  const out = new Set()
  for (const lane of board?.lanes ?? []) for (const c of lane.cards ?? []) out.add(c.path)
  return out
}

// span is a duration in words: seconds under 45, then the larger unit rounded («min» takes no
// plural). ago is the same, past.
export function span(ms) {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 45) return `${s} s`
  if (s < 3600) return `${Math.round(s / 60)} min`
  if (s < 86400) return `${Math.round(s / 3600)} h`
  return `${Math.round(s / 86400)} d`
}
export const ago = (ms) => `${span(ms)} ago`

// stamp is a moment on the server's clock, in UTC: the time alone on the page's day, the date
// before it on another.
export function stamp(at, now = Date.now()) {
  const d = new Date(at)
  if (Number.isNaN(d.getTime())) return ''
  const iso = d.toISOString()
  const today = new Date(now).toISOString().slice(0, 10)
  return `${iso.slice(0, 10) === today ? '' : `${iso.slice(0, 10)} `}${iso.slice(11, 19)} UTC`
}

// leaseWords is a lease as a person reads it: who holds it, how long it is held, how long is
// left, and the health of the lease in a word — the server's word, or what the clock says
// when the answer carries none.
export function leaseWords(card, now = Date.now()) {
  const l = card?.lease
  if (!l) return null
  const claimed = Date.parse(l.claimed_at ?? '')
  const until = Date.parse(l.expires_at ?? '')
  const words = { holder: l.holder ?? '', session: l.session ?? '', health: card.health ?? '', times: [] }
  if (!Number.isFinite(claimed) || !Number.isFinite(until)) return words
  if (!words.health) words.health = until <= now ? 'ran_out' : 'live'
  words.times.push({ text: `held ${span(now - claimed)}`, at: l.claimed_at, stamp: `claimed ${stamp(l.claimed_at, now)}` })
  if (words.health === 'ran_out') words.times.push({ text: `lease ran out ${ago(now - until)}`, at: l.expires_at, stamp: `ran out ${stamp(l.expires_at, now)}`, tone: 'danger' })
  // warned is the server's word — the janitor announced this lease as about to run out — and the page's clock
  // decides nothing here: the same lease is worded so whatever the clock says.
  else if (l.warned) words.times.push({ text: `${span(until - now)} left, running out — announced`, at: l.expires_at, stamp: `until ${stamp(l.expires_at, now)}`, tone: 'warning' })
  else if (words.health === 'running_out') words.times.push({ text: `${span(until - now)} left, running out`, at: l.expires_at, stamp: `until ${stamp(l.expires_at, now)}`, tone: 'warning' })
  else words.times.push({ text: `${span(until - now)} left`, at: l.expires_at, stamp: `until ${stamp(l.expires_at, now)}` })
  return words
}

// REASON is the attention lane's word for why a card stands there, in the words of the page.
export const REASON = {
  failed: 'Failed',
  lease_ran_out: 'Lease ran out',
  blocked_by_a_closed_task: 'Blocked by a task that failed or was cancelled',
}

// initial is the roundel's letter: the first of the holder's name after its last separator.
// short is a session's first characters; nothing of one the answer does not know.
export function initialOf(name) {
  const last = String(name ?? '').split(/[:/]/).filter(Boolean).pop() ?? ''
  return (last[0] ?? '?').toUpperCase()
}
export const short = (id) => (id && id !== 'unknown' ? String(id).slice(0, 8) : '')

// holderOnce is the holder a refusal names after the server's word: nothing when that word
// already names them.
export const holderOnce = (detail, holder) => (holder && String(detail ?? '').includes(holder) ? '' : (holder ?? ''))

// cutMiddle is a path on one line: the start and the end kept, the middle an ellipsis. The
// whole one is in the title.
export function cutMiddle(path, max = 34) {
  const s = String(path ?? '')
  if (s.length <= max) return s
  const head = Math.ceil((max - 1) * 0.55)
  return `${s.slice(0, head)}…${s.slice(-(max - 1 - head))}`
}

// ACTION is a transition the card's menu offers: the route it sends, the status it asks for
// and the question it asks first. Edit is the editor's dialog and sends nothing from here.
export const ACTION = {
  claim: { label: 'Claim', to: 'in_progress', route: 'claim' },
  complete: { label: 'Complete', to: 'done', route: 'move' },
  fail: { label: 'Fail…', to: 'failed', route: 'move', asks: 'fail' },
  release: { label: 'Release', to: 'open', route: 'move' },
  handoff: { label: 'Release with a handoff…', to: 'open', route: 'release', asks: 'handoff' },
  cancel: { label: 'Cancel…', to: 'cancelled', route: 'move', asks: 'cancel' },
  reopen: { label: 'Reopen', to: 'open', route: 'move' },
  edit: { label: 'Edit…', asks: 'edit' },
}

// actionsOf is what a card's state allows, in the menu's order. A ready card is claimed; one
// in progress is completed, failed or released by its holder; one whose lease ran out is
// claimed again; a failed one is reopened; a task that waits is edited or cancelled.
export function actionsOf(card) {
  if (card.status === 'open') return [...(card.lane === 'ready' ? ['claim'] : []), 'edit', 'cancel']
  if (card.status === 'in_progress') return card.health === 'ran_out' ? ['claim', 'cancel'] : ['complete', 'fail', 'release', 'handoff', 'cancel', 'edit']
  return ['reopen']
}

// requestOf is what an action sends: the route under the bundle's tasks and its body. text is
// the reason of a failure or the handoff of a release.
export function requestOf(action, card, text = '') {
  const body = { path: card.path }
  switch (action) {
    case 'fail':
      return ['move', { ...body, to: 'failed', reason: text }]
    case 'cancel':
      return ['move', { ...body, to: 'cancelled' }]
    case 'handoff':
      return ['release', { ...body, handoff: text }]
    case 'complete':
      return ['move', { ...body, to: 'done' }]
    case 'release':
    case 'reopen':
      return ['move', { ...body, to: 'open' }]
    default:
      return ['claim', body]
  }
}

// dropAction is the transition a drop on a lane means for that card; null where none goes.
export function dropAction(card, lane) {
  const want = LANES[lane]?.drop
  if (!want) return null
  return actionsOf(card).find((a) => ACTION[a].to === want && ACTION[a].route) ?? null
}

// arrowOf is the transition the left and the right arrows make from a card; null where none
// goes that way. A lease that ran out is claimed again, to the right.
export function arrowOf(card, key) {
  if (card.lane === 'attention' && card.health === 'ran_out') return key === 'ArrowRight' ? 'claim' : null
  const ways = key === 'ArrowLeft' ? { in_progress: 'release', attention: 'reopen', closed: 'reopen' } : { ready: 'claim', in_progress: 'complete' }
  return ways[card.lane] ?? null
}

// inRail says whether a closed card is listed in the rail's span: closed on the page's day,
// in its week, or any day.
export function inRail(card, spanName, now = Date.now()) {
  const days = RAILS.find((r) => r.span === spanName)?.days ?? 0
  if (days === 0) return true
  const at = moment(card.closed_at)
  return at > 0 && now - at < days * 86400000
}
