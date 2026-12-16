// The ask card: what the search on stage was asked, and what it was answered
// with — the documents by title and id, in their order, the ones the agent
// then asked for marked. What capsa sent and what the agent asked for, on one
// card. It is drawn under the stage while a search is on stage (the model's
// searchOnStage) and nowhere else; a query's text is a text node of the page
// and its whole text is in the title attribute. A memo component: its props
// change when the search on stage changes and when a read of a listed document
// lands — never per frame.
import { Fragment, memo } from 'react'
import { captionOf } from './replay-field.js'
import { browseTo } from './reader.jsx'
import { Link } from './router.jsx'
import { When } from './ui.jsx'

// segments draws a concept's path as its segments: each a box of its own, as
// the Journal's rows draw it, so the path breaks after a slash alone.
const segments = (p) =>
  String(p || '')
    .split('/')
    .map((seg, i) => (
      <Fragment key={i}>
        {i > 0 && '/'}
        <span className="replay-ask-seg">{seg}</span>
      </Fragment>
    ))

// AskRows is the search's documents — the first ASKED of them — and how many
// more stand after them. fetched is how many of them the walk has read so far:
// the first fetched of the rows by the event of their read are marked.
const AskRows = memo(function AskRows({ slug, rows, more, fetched }) {
  return (
    <>
      <ol className="replay-ask-list">
        {rows.map((row) => {
          const on = row.order >= 0 && row.order < fetched
          const doc = (
            <>
              <span className="replay-ask-title">{row.title}</span>
              <span className="mono">{segments(row.path)}</span>
            </>
          )
          return (
            <li key={row.rank} className={on ? 'is-fetched' : undefined}>
              <span className="num replay-ask-rank">{row.rank}</span>
              {row.missing || row.gone ? <span className="replay-ask-doc">{doc}</span> : (
                <Link className="replay-ask-doc" to={browseTo(slug, row.path)}>
                  {doc}
                </Link>
              )}
              {(on || row.missing || row.gone) && (
                <span className="replay-ask-marks">
                  {on && <span className="replay-ask-mark">fetched</span>}
                  {row.missing && <span className="replay-ask-mark">not in the graph</span>}
                  {row.gone && <span className="replay-ask-mark">deleted</span>}
                </span>
              )}
            </li>
          )
        })}
      </ol>
      {more > 0 && <p className="replay-ask-more">+<span className="num">{more}</span> more</p>}
    </>
  )
})

// ReplayAsk is the card of one search: the ask — two lines at the most, the
// whole text in its title —, the mode's word and how many were answered (the
// caption's words, so a mode is never said as the log writes it), by whom and
// when, and under them the documents. ask is the model's (askOf).
const ReplayAsk = memo(function ReplayAsk({ slug, model, ask, fetched }) {
  const e = model.events[ask.search]
  const { what, who } = captionOf(model, e, ask.search)
  return (
    <section className="replay-ask" aria-label="The search on stage">
      <p className="replay-ask-head">
        <strong>Asked</strong> <span className="replay-ask-q" title={ask.query}>{ask.query}</span> · <span className="mono">{what}</span>
        {who ? ` · ${who}` : ''} · <When at={e.at} />
      </p>
      <AskRows slug={slug} rows={ask.rows} more={ask.more} fetched={fetched} />
    </section>
  )
})

export default ReplayAsk
