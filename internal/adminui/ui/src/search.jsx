import { useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { BASE, Link } from './router.jsx'
import { Failure, Alert, Loading, View } from './ui.jsx'
import { browseTo } from './reader.jsx'
import { defaultChoice } from './status-lines.js'
import { rangeParams, rangeWords } from './search-range.js'
import * as walker from './walker.js'

// The search playground: the query an agent sent, run leg by leg — the
// vectors and the words — with every hit's score, its source and the search's
// latency. The tables are never merged and never sorted across: the scores of
// the legs are not comparable, and a hit in two legs keeps its place in each.
// The reranker is a control only while /status names one: an installation
// without one shows nothing of it — no disabled select, no «On». Its three
// choices are Default, On and Off: Default sends no `rerank`, and each leg is
// left to the server's switch, which the option's words say as /status gives
// them. The query log lives in Activity alone; its «Run again» opens
// /search#again-<id>. The query is content: it lives in the page's memory
// alone — never in the URL, never in a storage.
// The created range is two days, «Written from» and «to» (search-range.js):
// each goes as the first instant of its day in the browser's zone, and a «to»
// day as the next day's — the day whole, since the server holds both bounds
// inclusive. A «from» later than its «to» is refused on the screen and never
// asked.

// shown is what the screen showed when it was left: the way back from a hit
// (walker.js) finds its results as they were, and asks for nothing again.
let shown = null

const LEGS = [
  { id: 'vector', label: 'Vector' },
  { id: 'word', label: 'Word' },
]

const LIMITS = [1, 5, 10, 20, 50]

const number = (n, digits = 3) => (typeof n === 'number' ? n.toFixed(digits) : '—')

// noHit is what a leg with no hit says. Within a created range nothing was
// written that matches — a state, not an error — and the range is the first
// thing to widen.
function noHit(id, words) {
  const whole = id === 'word' ? 'A word is matched whole, with no prefix and no stemming — ' : ''
  if (words) return `Nothing was written in this range that matches. ${whole}Widen the range, try the other leg, or other words.`
  return `Nothing matched in this leg. ${whole}Try the other leg, or other words.`
}

function Hit({ hit, place, onMore }) {
  return (
    <li className="hit">
      <div className="hit-margin">
        <span className="hit-place">#{place}</span>
        <span className="hit-score">{number(hit.score)}</span>
        {hit.search_score !== undefined && (
          <span className="hit-sub">
            vector <span className="num">{number(hit.search_score)}</span>
          </span>
        )}
        <span className="chip chip-source">{hit.source === 'vector' ? 'Vector' : 'Word'}</span>
      </div>
      <div className="hit-body">
        {hit.heading && <p className="hit-heading">{hit.heading}</p>}
        <p className="hit-text">{hit.text}</p>
        <p className="hit-meta">
          <span className="hit-path">
            {hit.bundle}/{hit.path}
          </span>
          <span>
            {hit.type} · {hit.status} · {hit.trust_tier} · v{hit.version} · chunk {hit.ord}
          </span>
          <span>
            {hit.embedding_model ? `vector by ${hit.embedding_model}` : 'no vector model recorded'}
            {hit.pending ? ' · pending' : ''}
          </span>
          <Link className="link" to={browseTo(hit.bundle, hit.path) + `#chunk-${hit.ord}`}>
            Open in the reader
          </Link>
          <button type="button" className="btn btn-quiet btn-sm" onClick={() => onMore(hit.text)}>
            {icon('refresh')}More like this chunk
          </button>
        </p>
      </div>
    </li>
  )
}

// Leg is one table: its head names the mode the server answered with, the
// range it ran with, the reranker and the latency, and says when the answer
// is a fallback or is flagged low confidence. onOpen stands on the table: a
// hit's link opens the concept from this list. words is the created range of
// the answer, in the screen's words — kept with the answer, so a later change
// of the days moves it not.
function Leg({ leg, state, onMore, onOpen }) {
  const res = state.result
  return (
    <section className="leg" aria-labelledby={`leg-${leg.id}`}>
      <h2 id={`leg-${leg.id}`}>{leg.label}</h2>
      {state.status === 'failed' && <Failure error={state.error} />}
      {state.status === 'loading' && <Loading what={`the ${leg.label.toLowerCase()} search`} />}
      {!state.status && <p className="state">Not run yet — type the words an agent sent and press Search.</p>}
      {res && (
        <>
          <p className="leg-head">
            <span className="mono">{res.mode}</span>
            {state.words && ` · ${state.words}`}
            {res.reranker && <span> · reranked by {res.reranker}</span>}
            {' · '}
            <span className="num">{res.latency_ms}</span> ms · {res.hits.length} hit{res.hits.length === 1 ? '' : 's'}
          </p>
          {(res.fallback_reason || res.low_confidence) && (
            <p className="leg-note" role="note">
              {icon('info')}
              <span>{[res.fallback_reason && `The words answered instead: ${res.fallback_reason}.`, res.low_confidence && 'Flagged low confidence: read the hits before trusting the order.'].filter(Boolean).join(' ')}</span>
            </p>
          )}
          {res.hits.length === 0 ? (
            <p className="state">{noHit(leg.id, state.words)}</p>
          ) : (
            <ol className="hits" onClick={onOpen}>
              {res.hits.map((hit, i) => (
                <Hit key={`${hit.bundle}/${hit.path}/${hit.ord}`} hit={hit} place={i + 1} onMore={onMore} />
              ))}
            </ol>
          )}
          {res.agent_answer !== undefined && (
            <details className="agent-answer">
              <summary>
                What the agent gets · <span className="num">{res.agent_bytes.toLocaleString()}</span> bytes
              </summary>
              <p className="help">
                The answer as memory_search shapes it — the tool takes the query, the bundle and the limit alone, never a leg. Before the byte budget (32 KiB by default), which shortens the chunk
                texts of a longer answer and leaves out its lowest hits.
              </p>
              <pre className="mono">{res.agent_answer}</pre>
            </details>
          )}
        </>
      )}
    </section>
  )
}

export default function SearchScreen() {
  // The way back from a hit finds the screen as it was (shown above); any
  // other mount is a new one.
  const [back] = useState(() => walker.returning('/search'))
  const last = back ? shown : null
  const [text, setText] = useState(() => (last ? last.text : ''))
  const [legs, setLegs] = useState(() => (last ? last.legs : ['vector']))
  const [rerank, setRerank] = useState(() => (last ? last.rerank : 'default'))
  const [limit, setLimit] = useState(() => (last ? last.limit : 5))
  const [bundle, setBundle] = useState(() => (last ? last.bundle : ''))
  // The created range — a day each side — stays with the screen's last state,
  // as every choice of the screen does; refused is the range that was not
  // asked for, until a day changes.
  const [written, setWritten] = useState(() => (last ? last.written : { from: '', to: '' }))
  // The days as they stand when a search runs. A replay (below) runs from the
  // first render's run, and takes them through the ref: the days set while its
  // row was read are the ones it runs with.
  const days = useRef(written)
  days.current = written
  const [refused, setRefused] = useState(false)
  const [bundles, setBundles] = useState(() => (last ? last.bundles : null))
  const [server, setServer] = useState(() => (last ? last.server : null))
  const [answers, setAnswers] = useState(() => (last ? last.answers : {}))

  useEffect(() => {
    if (last) return
    let live = true
    // /status says which legs the server can run; a restricted admin token
    // may not read it, and the playground then offers both legs.
    api
      .get('/api/admin/status')
      .then((s) => {
        if (!live) return
        setServer(s)
        if (!s.embeddings) setLegs(['word'])
      })
      .catch(() => live && setServer({}))
    api
      .get('/api/admin/bundles')
      .then((list) => live && setBundles(Array.isArray(list) ? list : []))
      .catch(() => live && setBundles([]))
    return () => {
      live = false
    }
  }, [])

  // The list a hit opens the concept from: the hits as the screen lists
  // them. What the screen shows is kept while it has answered.
  useEffect(() => {
    const answered = legs.some((id) => answers[id] && (answers[id].result || answers[id].status === 'failed'))
    shown = answered ? { text, legs, rerank, limit, bundle, written, bundles, server, answers } : null
    walker.drawn({ kind: 'search', slug: bundle, items: walker.searchOrder(answers, legs) })
  })
  const fromHits = walker.openedBy({ kind: 'search', slug: bundle, back: '/search' })

  // A request of the user's own ends a replay in flight (below): its row
  // is not applied over what the user asked since.
  const replay = useRef(0)
  const replayID = useRef(null)
  const [replayError, setReplayError] = useState(null)

  async function run(query, chosen = legs, withRerank = rerank) {
    // The created range is read once, as the days stand now, before anything
    // is asked: a «from» later than its «to» is refused here, whichever way
    // run is reached — the form, a hit's «more like this», a row of the log —
    // and never sent.
    const { from, to } = days.current
    const range = rangeParams(from, to)
    // A request refused is the user's own as well: it ends a replay in flight.
    replay.current += 1
    if (!range) {
      setRefused(true)
      return
    }
    setRefused(false)
    const params = new URLSearchParams({ q: query, limit: String(limit) })
    for (const [name, day] of Object.entries(range)) params.set(name, day)
    // Default sends no rerank: the switch of each leg that answers decides.
    if (withRerank === 'on' || withRerank === 'off') params.set('rerank', withRerank)
    if (bundle) params.set('bundle', bundle)
    // Each leg's answer carries the range it ran with, for its caption.
    const words = rangeWords(from, to)
    setAnswers(Object.fromEntries(chosen.map((id) => [id, { status: 'loading', words }])))
    await Promise.all(
      chosen.map(async (id) => {
        try {
          const result = await api.get(`/api/admin/search?${params}&mode=${id}`)
          setAnswers((a) => ({ ...a, [id]: { status: 'done', result, words } }))
        } catch (err) {
          setAnswers((a) => ({ ...a, [id]: { status: 'failed', error: err, words } }))
        }
      }),
    )
  }

  function submit(event) {
    event.preventDefault()
    const query = text.trim()
    if (query && legs.length) run(query)
  }

  // A day of the range changed: what was refused is answered by the change.
  function day(side) {
    return (e) => {
      setWritten((old) => ({ ...old, [side]: e.target.value }))
      setRefused(false)
    }
  }

  // A row of the log, or a hit's «more like this»: the text comes from what
  // the page already holds, never from the URL.
  function again(query, chosen, withRerank) {
    setText(query)
    if (query.trim()) run(query.trim(), chosen, withRerank)
  }

  // A row of Activity's «What was asked» re-runs by its number:
  // /search#again-<id>. The row is read by its id — the text travels in no
  // URL — and runs in the leg and with the reranker it was logged with, that
  // leg alone shown: the log names the word search `fts`. The reranker
  // control follows the row — On for one the reranker ordered, Off for any
  // other — so it says what ran, and the next search sends the same. The
  // fragment leaves the address. A search of the user's own while the row is
  async function lookup(id) {
    const mine = ++replay.current
    setReplayError(null)
    try {
      const row = await api.get(`/api/admin/queries/${id}`)
      if (mine !== replay.current) return
      const mode = String(row.mode || '').split('+')[0]
      const leg = mode === 'fts' ? 'word' : mode
      const chosen = LEGS.some((l) => l.id === leg) ? [leg] : undefined
      const withRerank = String(row.mode).includes('rerank') ? 'on' : 'off'
      if (chosen) setLegs(chosen)
      setRerank(withRerank)
      again(row.query, chosen, withRerank)
    } catch (err) {
      if (mine === replay.current) setReplayError(err)
    }
  }
  // The effect runs once, with the first render's lookup: the ref keeps the
  // one of the latest, with the limit and the bundle as they are now.
  const latest = useRef(null)
  latest.current = lookup
  useEffect(() => {
    const m = /^#again-(\d+)$/.exec(window.location.hash)
    if (!m) return
    window.history.replaceState(null, '', BASE + '/search')
    replayID.current = m[1]
    latest.current(m[1])
    return () => {
      replay.current += 1
    }
  }, [])

  return (
    <View title="Search">
      <p className="lede">Run the query an agent sent and read each hit: its score, the leg that placed it, the latency.</p>
      <form className="playground" onSubmit={submit}>
        <div className="field">
          <label htmlFor="query">Query</label>
          <input
            id="query"
            value={text}
            onChange={(e) => setText(e.target.value)}
            autoComplete="off"
            placeholder="The words an agent sent"
          />
        </div>
        <fieldset className="fields">
          <legend>Legs — side by side, never merged</legend>
          {LEGS.map((leg) => (
            <label key={leg.id} className="check">
              <input
                type="checkbox"
                checked={legs.includes(leg.id)}
                disabled={leg.id === 'vector' && server && server.embeddings === false}
                onChange={(e) =>
                  setLegs((old) => (e.target.checked ? [...old, leg.id] : old.filter((id) => id !== leg.id)))
                }
              />
              {leg.label}
              {leg.id === 'vector' && server && server.embeddings === false && <span className="help"> — no embeddings provider</span>}
            </label>
          ))}
        </fieldset>
        <Written value={written} refused={refused} onChange={day} />
        <div className="fields-row">
          {server && server.reranker && (
            <label className="rerank" title="Default leaves each leg to the server's switch; On and Off choose for this search alone.">
              Rerank
              <select value={rerank} onChange={(e) => setRerank(e.target.value)}>
                <option value="default">{defaultChoice(server)}</option>
                <option value="on">On — {server.reranker}</option>
                <option value="off">Off</option>
              </select>
            </label>
          )}
          <label>
            Limit
            <select value={limit} onChange={(e) => setLimit(Number(e.target.value))}>
              {LIMITS.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </label>
          <BundlePicker value={bundle} onChange={setBundle} bundles={bundles} />
          <button type="submit" className="btn btn-primary">
            Search
          </button>
        </div>
      </form>
      {refused && (
        <div className="range-refusal">
          <Alert tone="warn">
            <p id="written-refusal">
              <strong>
                “Written from” {written.from} is later than “to” {written.to}.
              </strong>{' '}
              Nothing was sent — swap the two days, or clear one.
            </p>
          </Alert>
        </div>
      )}
      {replayError && <Failure error={replayError} onRetry={() => lookup(replayID.current)} />}
      <div className="legs">
        {LEGS.filter((leg) => legs.includes(leg.id)).map((leg) => (
          <Leg key={leg.id} leg={leg} state={answers[leg.id] || {}} onMore={again} onOpen={fromHits} />
        ))}
      </div>
    </View>
  )
}

// Written is the created range: two days on one line, read as a sentence —
// written from a day to a day. The days are the person's, those of the When
// column; the time is the store's, a concept's first write. An empty one
// leaves its side open, and the «to» day is whole. A refused range marks both
// days and names its line to them.
function Written({ value, refused, onChange }) {
  return (
    <div className="written" role="group" aria-labelledby="written-name">
      <span id="written-name">Written</span>
      <span className="written-side">
        <label id="written-from-name" htmlFor="written-from">
          from
        </label>
        <input
          id="written-from"
          type="date"
          autoComplete="off"
          title="Only the concepts first written from this day on — the time of the first write, as the store keeps it. The days are those of the When column. Empty leaves this side open."
          value={value.from}
          aria-labelledby="written-name written-from-name"
          aria-invalid={refused || undefined}
          aria-describedby={refused ? 'written-refusal' : undefined}
          onChange={onChange('from')}
        />
      </span>
      <span className="written-side">
        <label id="written-to-name" htmlFor="written-to">
          to
        </label>
        <input
          id="written-to"
          type="date"
          autoComplete="off"
          title="Only the concepts first written up to this day, the day whole — the time of the first write, as the store keeps it. The days are those of the When column. Empty leaves this side open."
          value={value.to}
          aria-labelledby="written-name written-to-name"
          aria-invalid={refused || undefined}
          aria-describedby={refused ? 'written-refusal' : undefined}
          onChange={onChange('to')}
        />
      </span>
    </div>
  )
}

function BundlePicker({ value, onChange, bundles }) {
  return (
    <label>
      Bundle
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Every bundle</option>
        {(bundles || []).map((b) => (
          <option key={b.slug} value={b.slug}>
            {b.slug}
          </option>
        ))}
      </select>
    </label>
  )
}
