// The reader's succession (/browse/<slug>/<path>): what the facts of a
// deprecated concept say of its replacement — the way into the successor, the
// chain in one line when it is longer, and the sentence of a walk that
// stopped. Pure functions over the answer of
// /api/admin/bundles/<slug>/succession/<path>, so that the page writes none
// of their words itself and the node tests hold them.
//
// A sentence is parts, in order: a string said as it is, and a concept the
// sentence names by its path — the reader makes a link of it. Nothing of a
// concept the session is not given is ever a part: the answer names none.

// NEAREST is how many concepts between the one read and its successor the
// line names: the nearest first.
export const NEAREST = 3

// successionURL is the route's address for a concept of a base: a segment of
// the path is escaped on its own, so a slash stays a separator.
export function successionURL(slug, path) {
  const segments = path.split('/').map(encodeURIComponent).join('/')
  return `/api/admin/bundles/${encodeURIComponent(slug)}/succession/${segments}`
}

// asksSuccession says whether a concept's facts ask the route at all: a
// deprecated concept does, a current one gains nothing.
export function asksSuccession(view) {
  return view.status === 'deprecated'
}

// chainLine is the chain between the concept read and its successor, when the
// walk made more than one step: via — the concepts between, the nearest
// first, at most NEAREST — and more, how many the line leaves out. One step
// is no chain, and a walk that stopped has none: null.
export function chainLine(answer) {
  const steps = answer.steps || []
  if (!answer.successor || steps.length < 2) return null
  const between = steps.slice(0, -1).map((step) => step.to)
  return { via: between.slice(0, NEAREST), more: Math.max(0, between.length - NEAREST) }
}

// stopLine is the sentence of a walk that stopped, naming which concept and
// why — or null when the walk did not stop (a successor stands, or the
// concept asked is current).
export function stopLine(answer) {
  const steps = answer.steps || []
  const last = steps[steps.length - 1]
  switch (answer.stop) {
    case 'none':
      return [steps.length ? { text: 'The chain ends at a concept that names no successor.' } : { text: 'It names no successor.' }]
    case 'restricted':
      return [{ text: 'The replacement is a concept you are not given.' }]
    case 'missing':
      return [{ text: 'The replacement ' }, { path: last.to }, { text: ' is no longer in the base.' }]
    case 'cycle':
      return [{ text: 'The replacements form a cycle: ' }, ...joined(steps.map((step) => ({ path: step.to })))]
    case 'two_ways':
      return [{ text: 'Two concepts replace it, and neither is named the successor: ' }, ...joined((answer.ways || []).map((way) => ({ path: way.path })))]
    case 'not_current':
      return [{ text: 'The replacement ' }, { path: last.to }, { text: ' is not current knowledge, so no successor is named.' }]
    case 'unbounded':
      // The limit says that the walk could not tell a unique successor — never
      // that the chain is longer than the steps it read.
      return [{ text: 'The walk reached its limit and could not tell a unique successor.' }]
    default:
      return null
  }
}

// joined puts an arrow between the parts, as one line of a chain is written.
function joined(parts) {
  const out = []
  parts.forEach((part, i) => {
    if (i > 0) out.push({ text: ' → ' })
    out.push(part)
  })
  return out
}
