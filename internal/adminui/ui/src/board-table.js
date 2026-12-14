// The Board's table: the same cards as rows. Pure functions over the board as the page holds it
// — what `merge` answers — so `npm test` runs them: the rows in the board's own order, a lane
// chip, the find, every sort and its reverse, and the address's queries. Nothing is read here,
// and no rule of the table lives in JSX. The server names the lane of every card and the health
// of its lease; nothing here decides them.

import { LANES, RAIL, countOf, laneOf } from './board-data.js'

// ROW_LANES is the lanes in the board's own order, Waiting unfolded: a row a card of every lane,
// Closed the newest the rail holds. ALL is every lane in one list.
export const ROW_LANES = ['ready', 'waiting', 'in_progress', 'attention', 'closed']
export const ALL = 'all'

// FILTERS is the lane chips: every lane, then each in its order.
export const FILTERS = [ALL, ...ROW_LANES]

export const laneLabel = (lane) => (lane === ALL ? 'All' : (LANES[lane]?.label ?? lane))

// HEADS is the table's columns: what a head sorts by and how it reads. A row's last cell holds
// the card's actions and sorts nothing.
export const HEADS = [
  { key: 'task', label: 'Task' },
  { key: 'lane', label: 'Lane' },
  { key: 'waits', label: 'Waits for' },
  { key: 'holder', label: 'Holder' },
  { key: 'updated', label: 'Updated' },
]
export const SORTS = HEADS.map((h) => h.key)

const moment = (at) => Date.parse(at ?? '') || 0

// stampOf is a card's own stamp. The answer names no moment of a task's last write, so it is
// the newest of the moments the card carries: when it closed, when its lease was claimed, when
// its newest note was written. A card that carries none has 0 and stands last under a
// descending sort.
export function stampOf(card) {
  return Math.max(moment(card?.closed_at), moment(card?.lease?.claimed_at), moment(card?.last_note?.at))
}

// waitsOf is what a card waits for — how many dependencies are not done, and their names: the
// titles, or the paths of the untitled. A closed card carries none.
export const waitsOf = (card) => (card?.waits_for ?? []).map((d) => d.title || d.path)

// opensMenu says whether a keydown in a row's menu opens it on its first action: the menu key,
// and Enter on the «⋯» alone. Enter on an action is the button's own — its keydown bubbles to
// the menu, and the menu leaves it to the button.
export const opensMenu = (key, onSummary) => key === 'ContextMenu' || (key === 'Enter' && onSummary)

const text = (a, b) => (a < b ? -1 : a > b ? 1 : 0)

// counted is a chip's figure: a lane's count, and every lane's sum for ALL.
export const counted = (board, lane) => (lane === ALL ? ROW_LANES.reduce((n, name) => n + countOf(board, name), 0) : countOf(board, lane))
const titleOf = (card) => String(card?.title || card?.path || '')

// COMPARATORS compare two rows by a head: least first. They never read the clock.
export const COMPARATORS = {
  task: (a, b) => text(titleOf(a.card), titleOf(b.card)),
  lane: (a, b) => a.laneAt - b.laneAt,
  waits: (a, b) => waitsOf(a.card).length - waitsOf(b.card).length,
  holder: (a, b) => text(a.card?.lease?.holder ?? '', b.card?.lease?.holder ?? ''),
  updated: (a, b) => stampOf(a.card) - stampOf(b.card),
}

// rowsOf is the table's rows: a card of the board's read in the board's own order — the lanes in
// their order, a card by its place in its lane, Closed the newest RAIL — kept by the lane chip
// and by the find, then sorted. The find matches a title or a path as the Map's does. A sort
// ties on the board's order; the board's own order, reversed, is its reverse. A lane and a sort
// the address does not know are read as none.
export function rowsOf(board, { lane = ALL, find = '', sort = '', order = 'asc' } = {}) {
  const out = []
  ROW_LANES.forEach((name, laneAt) => {
    const cards = laneOf(board, name).cards ?? []
    cards.slice(0, name === 'closed' ? RAIL : cards.length).forEach((card, place) => out.push({ card, lane: name, laneAt, place }))
  })
  const s = String(find ?? '').trim().toLowerCase()
  const kept = s
    ? out.filter(({ card }) => titleOf(card).toLowerCase().includes(s) || String(card.path ?? '').toLowerCase().includes(s))
    : out
  const shown = lane !== ALL && FILTERS.includes(lane) ? kept.filter((row) => row.lane === lane) : kept
  if (!SORTS.includes(sort)) return order === 'desc' ? shown.reverse() : shown
  const by = COMPARATORS[sort]
  const sign = order === 'desc' ? -1 : 1
  return shown
    .map((row, seat) => ({ row, seat }))
    .sort((a, b) => sign * by(a.row, b.row) || a.seat - b.seat)
    .map((x) => x.row)
}

// tally is the line under the table: how many rows are shown of how many the lanes count — the
// lane chosen alone, or every lane — and the find, named.
export function tally(board, rows, { lane = ALL, find = '' } = {}) {
  const one = lane !== ALL && FILTERS.includes(lane)
  const of = counted(board, one ? lane : ALL)
  const n = rows.length
  const matching = String(find ?? '').trim() ? `; matching “${String(find).trim()}”` : ''
  return `${n} row${n === 1 ? '' : 's'} shown: ${one ? `${LANES[lane].label} counts` : 'the lanes count'} ${of}${matching}.`
}

// stuckLanes is the lanes whose «Show more» the table withholds: the lane says more, and every
// answer that says more of it came back with fewer cards than its read asked for — the server's
// largest page, which an answer does not name. Below the ceiling the cards are as many as the
// ask, and the button stands. An answer is compared with the page its own read asked for
// (askedOf), never with the page as it stands: the page grows under a read in flight, and a
// slower bundle would be taken for a ceiling. A page unknown, or no answer saying more, is
// never stuck. Closed is not among them: the table lists what its rail holds, and the catalogue
// is the way to the whole lane.
export function stuckLanes(answers, askedOf) {
  const out = []
  for (const lane of ROW_LANES) {
    if (lane === 'closed') continue
    const saying = (answers ?? []).filter(({ board }) => laneOf(board, lane).more)
    if (saying.length > 0 && saying.every(({ slug, board }) => laneOf(board, lane).cards.length < (askedOf?.(slug) ?? 0))) out.push(lane)
  }
  return out
}

// QUERY is what the address keeps after the route: the view, the sort and its order, the lane
// and the find. A value the address does not know reads as the default.
export const VIEWS = ['board', 'table']
export const DEFAULTS = Object.freeze({ view: 'board', sort: '', order: 'asc', lane: ALL, find: '' })

export function queryOf(search) {
  const p = new URLSearchParams(search ?? '')
  const sort = p.get('sort') ?? ''
  const order = p.get('order') ?? 'asc'
  const lane = p.get('lane') ?? ALL
  return {
    view: p.get('view') === 'table' ? 'table' : 'board',
    sort: SORTS.includes(sort) ? sort : '',
    order: order === 'desc' ? 'desc' : 'asc',
    lane: FILTERS.includes(lane) ? lane : ALL,
    find: p.get('find') ?? '',
  }
}

// searchOf is the address's query for a state: a default writes nothing, so the plain route is
// the kanban in the board's own order.
export function searchOf(state) {
  const q = { ...DEFAULTS, ...state }
  const p = new URLSearchParams()
  if (q.view !== DEFAULTS.view) p.set('view', q.view)
  if (SORTS.includes(q.sort)) {
    p.set('sort', q.sort)
    if (q.order === 'desc') p.set('order', 'desc')
  }
  if (q.lane !== ALL && FILTERS.includes(q.lane)) p.set('lane', q.lane)
  if (String(q.find ?? '').trim()) p.set('find', String(q.find).trim())
  return p.toString()
}

// nextSort is the sort after a click on a head: the board's order becomes the head's, least
// first; the head's own click reverses it; a third stands back in the board's order.
export function nextSort(state, key) {
  if (!SORTS.includes(key) || state.sort !== key) return { sort: key, order: 'asc' }
  if (state.order !== 'desc') return { sort: key, order: 'desc' }
  return { sort: '', order: 'asc' }
}

// ariaSort is what a head says of its column: undefined where it sorts nothing.
export const ariaSort = (state, key) => (state.sort === key ? (state.order === 'desc' ? 'descending' : 'ascending') : undefined)
