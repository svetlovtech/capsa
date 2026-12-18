// Whether the console reads a concept without counting the read: «Inspect» —
// a look, not a use, for a cleanup of a bundle. On, the reader's GET of a
// concept (Browse), the facts under it — its chunks and its versions — and
// the Search page's query carry `inspect=true`: no opening is counted, no
// show, and the journal and the query log keep no row of the call. Off — the first render's — every read counts, as it always
// did. The choice is the page's memory alone, as the Journal's «Live» and the
// Replay's «Follow» keep theirs: in no storage and in no address, and a
// reload begins with it off. One state for every page: a switch turned on the
// Search page is on for the reader.

let on = false
const listeners = new Set()

// inspecting is whether the reads are inspected now.
export const inspecting = () => on

// subscribeInspect is told of every change of the switch.
export function subscribeInspect(fn) {
  listeners.add(fn)
  return () => {
    listeners.delete(fn)
  }
}

// setInspect turns the switch; the same position again tells nobody.
export function setInspect(value) {
  const next = Boolean(value)
  if (next === on) return
  on = next
  for (const fn of listeners) fn()
}

// withInspect is the address a read is asked of: `inspect=true` while the
// switch is on — after the query the address already has — and the address as
// it is while it is off: never `inspect=false`, which a door answers as an
// absent parameter.
export function withInspect(url, inspected) {
  return inspected ? `${url}${url.includes('?') ? '&' : '?'}inspect=true` : url
}
