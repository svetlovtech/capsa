// The list a concept was opened from — the catalogue, the Search's hits, the
// Map's list — kept in the page's memory alone: in no storage and in no
// address. It gives «N of M» and the two ways, Previous and Next. A concept
// opened another way (a link of a body, the palette, a reload) has no list.

let origin = null // { kind, slug, back }: back is the list's route, null when the list stands on the concept's own screen
let at = null // the concept the list is walked from, «bundle\npath»
let pending = null // the list an item of which is being opened
let moving = false
let stepped = false // the browser's Back or Forward is being followed
let leaving = false // Escape returns to the list's screen
let want = null // the button a move leaves the focus on
let revision = 0
let settled = null // the arrival already read: its concept and its place
const orders = new Map() // a list's kind → { slug, items } as it last drew
const listeners = new Set()

const keyOf = ({ bundle, path }) => `${bundle}\n${path}`

function changed() {
  revision += 1
  for (const fn of listeners) fn()
}

function placeOf(key) {
  const order = origin && orders.get(origin.kind)
  if (!order || order.slug !== origin.slug) return null
  const index = order.items.findIndex((item) => keyOf(item) === key)
  if (index < 0) return null
  return {
    kind: origin.kind,
    index,
    count: order.items.length,
    previous: order.items[index - 1] || null,
    next: order.items[index + 1] || null,
  }
}

// drawn is a list's order as it drew: sorted, filtered, answered. The walk
// follows it while the open concept came from that list.
export function drawn(order) {
  orders.set(order.kind, order)
  if (origin && origin.kind === order.kind && origin.slug === order.slug) changed()
}

// opened says an item of this list is opening a concept.
export function opened(list) {
  pending = list
  settled = null
}

// openedBy is the click handler of the element around a list's link: a plain
// click on the link is what opens a concept from the list.
export function openedBy(list) {
  return (event) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    if (!(event.target instanceof Element) || !event.target.closest('a')) return
    opened(list)
  }
}

// arrive reads how a concept came to be open. Reading it twice for one
// concept answers the same place.
export function arrive(item) {
  const key = keyOf(item)
  if (settled && settled.key === key) return settled.place
  if (pending) {
    origin = { kind: pending.kind, slug: pending.slug, back: pending.back || null }
    at = key
    pending = null
  } else if (moving) at = key
  else if (stepped) at = origin && placeOf(key) ? key : null
  else at = null
  moving = false
  const place = at === key ? placeOf(key) : null
  settled = { key, place }
  return place
}

// place is where the concept stands in the list it was opened from, or null.
export function place(item) {
  const key = keyOf(item)
  return at === key ? placeOf(key) : null
}

// step is the concept delta places away in the list (1 the next, -1 the
// previous), or null at an end.
export function step(delta) {
  const here = at && placeOf(at)
  const target = delta > 0 ? here && here.next : here && here.previous
  if (!target) return null
  moving = true
  settled = null
  want = delta > 0 ? 'next' : 'previous'
  return target
}

// takeFocus is the button the last move left for the focus, once.
export function takeFocus() {
  const w = want
  want = null
  return w
}

// leave is where Escape goes: the list's screen, or its row on this one.
export function leave() {
  if (!origin || !at) return null
  if (origin.back) {
    leaving = true
    return { route: origin.back }
  }
  return { row: true }
}

// returning says a screen is mounted as the way back to its list — through
// Escape or the browser's buttons — and its results stand as they were.
export function returning(route) {
  const yes = stepped || (leaving && origin && origin.back === route)
  leaving = false
  return Boolean(yes)
}

export function subscribe(fn) {
  listeners.add(fn)
  return () => {
    listeners.delete(fn)
  }
}

export function current() {
  return revision
}

// searchOrder is the hits as the Search lists them — a leg after a leg, each
// in its rank order — a concept once, at its first place.
export function searchOrder(answers, legs) {
  const items = []
  for (const leg of legs) {
    for (const hit of (answers[leg] && answers[leg].result && answers[leg].result.hits) || []) {
      if (!items.some((item) => item.bundle === hit.bundle && item.path === hit.path)) items.push({ bundle: hit.bundle, path: hit.path })
    }
  }
  return items
}

if (typeof window !== 'undefined') {
  // A concept reached by Back or Forward keeps the list when it is in it.
  // The flag lives one tick: a step that opens no concept leaves nothing.
  window.addEventListener('popstate', () => {
    stepped = true
    settled = null
    setTimeout(() => {
      stepped = false
    }, 0)
  })
}
