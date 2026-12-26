// A concept's path drawn as its segments: each a box of its own, under the class the page
// names, so the path breaks after a slash alone and never inside a segment — a segment
// wider than its place is contained there and scrolls inside its box (DESIGN.md: a path
// breaks between its segments). The Journal's rows and the growth rows of Pulse draw one
// this way: the helper is this module's alone, one definition both import.
import { Fragment } from 'react'

export function pathSegments(p, cls) {
  return String(p || '')
    .split('/')
    .map((seg, i) => (
      <Fragment key={i}>
        {i > 0 && '/'}
        <span className={cls}>{seg}</span>
      </Fragment>
    ))
}
