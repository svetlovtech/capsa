// The gallery's pure parts: the line of the graph reads — two at a time, the
// cards' order kept, a read once kept while the page stands —, the worker's
// line of layouts, what a card says of its counts and the order of the cards.
// Nothing here asks anything: the read and the worker are given.
import { levelOn } from './access.js'

export const STILL_STARS = 240 // how many stars a card's read asks for
export const READS_AT_ONCE = 2 // graph reads at a time across the gallery

// newQueue is the line of reads. ask starts a card's read when a place is
// free — at most `atOnce` at a time — in the order of the cards, and answers
// { ok, data } or { ok: false, error }: a failure frees the place. An answer
// is kept by its key: asked again, it is the same answer and no new request.
// drop takes a card that waits out of the line — one out of view, or one
// whose observation ended, is not asked for; a read that began is kept, and
// asked again after a drop the card is a new read. retry asks a failed card
// again, alone.
export function newQueue({ atOnce = READS_AT_ONCE, read } = {}) {
  const held = new Map() // key → { order, promise, settle, failed }
  const waiting = new Map() // key → order
  const going = new Set()
  const first = () => {
    let pick = null
    for (const [key, order] of waiting) if (!pick || order < pick[1]) pick = [key, order]
    return pick
  }
  const pump = () => {
    while (going.size < atOnce) {
      const pick = first()
      if (!pick) return
      const [key] = pick
      waiting.delete(key)
      going.add(key)
      const entry = held.get(key)
      Promise.resolve()
        .then(() => read(key))
        .then(
          (data) => entry.settle({ ok: true, data }),
          (error) => {
            entry.failed = true
            entry.settle({ ok: false, error })
          },
        )
        .then(() => {
          going.delete(key)
          pump()
        })
    }
  }
  return {
    ask(key, order = 0) {
      if (!held.has(key)) {
        let settle
        const promise = new Promise((yes) => {
          settle = yes
        })
        held.set(key, { order, promise, settle, failed: false })
        waiting.set(key, order)
        pump()
      }
      return held.get(key).promise
    },
    drop(key) {
      if (waiting.delete(key)) held.delete(key)
    },
    retry(key) {
      const entry = held.get(key)
      if (entry?.failed) held.delete(key)
      return this.ask(key, entry?.order ?? 0)
    },
    state: () => ({ going: [...going], waiting: [...waiting.keys()].sort((a, b) => waiting.get(a) - waiting.get(b)) }),
  }
}

// newLine is the worker's line: one worker serves the whole gallery and the
// graphs are laid out one at a time, in the order of the cards, each asked for
// its positions at rest alone (`every: 0`). A worker that fails fails every
// card waiting in its line, and the next lay makes a worker anew. stop ends
// the line: nothing waiting is answered and the worker is let go.
export function newLine({ make } = {}) {
  let worker = null
  let head = null
  const waiting = [] // { order, n, pairs, yes, no }
  const fail = (error) => {
    worker?.terminate() // a worker that failed is let go; the next lay makes one anew
    worker = null
    const jobs = head ? [head, ...waiting.splice(0)] : waiting.splice(0)
    head = null
    for (const job of jobs) job.no(error instanceof Error ? error : new Error('the layout did not run'))
  }
  const serve = () => {
    if (head || !waiting.length) return
    head = waiting.shift()
    try {
      if (!worker) {
        worker = make()
        worker.onmessage = (e) => {
          if (!head) return
          const job = head
          head = null
          job.yes(e.data.positions)
          serve()
        }
        worker.onerror = (event) => fail(event?.error || new Error('the worker failed'))
      }
      const pairs = Int32Array.from(head.pairs)
      worker.postMessage({ n: head.n, pairs, every: 0 }, [pairs.buffer])
    } catch (error) {
      fail(error)
    }
  }
  return {
    lay(order, n, pairs) {
      return new Promise((yes, no) => {
        waiting.push({ order, n, pairs, yes, no })
        waiting.sort((a, b) => a.order - b.order)
        serve()
      })
    },
    stop() {
      fail(new Error('the gallery is gone'))
    },
    state: () => ({ busy: Boolean(head), waiting: waiting.length }),
  }
}

// endsOf is a graph's lines as pairs by index: those between two stars drawn,
// as the StarMap draws them.
export function endsOf(nodes, links) {
  const at = new Map(nodes.map((n, i) => [n.path, i]))
  const out = []
  for (const l of links || []) {
    const a = at.get(l.from)
    const b = at.get(l.to)
    if (a !== undefined && b !== undefined && a !== b) out.push([a, b])
  }
  return out
}

// islandsOf marks a star with no line at all, as the 3D view frames without it.
export function islandsOf(n, ends) {
  const islands = new Uint8Array(n).fill(1)
  for (const [a, b] of ends) {
    islands[a] = 0
    islands[b] = 0
  }
  return islands
}

// countsOf is a card's line from the graph read: stars, lines and islands;
// when the read was cut, «the N most linked of M». The lines are those the
// still draws (endsOf): a link a concept made to itself is none. A base with
// no star says so, and names its tasks as the StarMap does.
export function countsOf(g) {
  const nodes = g?.nodes || []
  const stars = nodes.length
  if (!stars) return g?.tasks > 0 ? `No stars yet — its ${g.tasks} ${g.tasks === 1 ? 'task is' : 'tasks are'} on the Board` : 'No stars yet'
  const said = g.truncated ? `the ${stars} most linked of ${g.total} stars` : `${stars} ${stars === 1 ? 'star' : 'stars'}`
  const lines = endsOf(nodes, g.links).length
  const islands = Number(g.islands) || 0
  return `${said} · ${lines} ${lines === 1 ? 'line' : 'lines'} · ${islands} ${islands === 1 ? 'island' : 'islands'}`
}

// lineOf is what a card says under its name: nothing until it is in view,
// that its graph is read and then laid out, «Not read» after a failure, and
// its counts once they are in. The name is the list's, whatever the read did.
export function lineOf(state) {
  if (!state) return ''
  if (state.status === 'reading') return 'Reading the graph…'
  if (state.status === 'layout') return 'Laying out the stars…'
  if (state.status === 'failed') return 'Not read'
  return countsOf(state.data)
}

// whyOf is what a card says under «Not read»: what capsa answered — the
// API's status and its detail, as a row that fails alone says it. A read that
// did not fail says nothing; the layout's failure is not named here, for a
// worker's message is not the API's.
export function whyOf(read) {
  if (read?.status !== 'failed' || !read.error) return ''
  return `capsa answered ${read.error.status || 'nothing'} — ${read.error.detail}`
}

// cardsOf is the gallery's cards in the list's order: the base's title — its
// slug when the title is empty — and whether the session is given the base:
// one it is not given is not asked for.
export function cardsOf(bundles, me) {
  return (bundles || []).map((b) => ({ slug: b.slug, title: b.title || b.slug, given: levelOn(me, b.slug) !== null }))
}

// mayAsk is the grant, read before every read — when a card comes into view
// and when its retry is pressed: the card is found by its slug, for the list
// may have moved under its index, and a base the session is not given is not
// asked for.
export function mayAsk(cards, slug, index) {
  const card = cards[index]
  return Boolean(card && card.slug === slug && card.given)
}
