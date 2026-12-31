import { useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { isAdmin } from './access.js'
import { icon } from './icons.jsx'
import { BASE, Link } from './router.jsx'
import { Failure, Reading, View } from './ui.jsx'
import { browseTo } from './reader.jsx'
import { defaultChoice } from './status-lines.js'
import Misses from './misses.jsx'
import { MISS_DAYS, askOf, onAsk, takeAsk } from './misses-data.js'
import * as walker from './walker.js'
import { InspectSwitch, useInspect } from './inspect.jsx'
import { withInspect } from './inspect.js'
import { piecesOf, readWords } from './search-mark.js'

// The search playground: the query an agent sent, run leg by leg — the
// vectors and the words — with every hit's score, its source and the search's
// latency. The tables are never merged and never sorted across: the scores of
// the legs are not comparable, and a hit in two legs keeps its place in each.
// The reranker is a control only while /status names one: an installation
// without one shows nothing of it — no disabled select, no «On». Its three
// choices are Default, On and Off: Default sends no `rerank`, and each leg is
// left to the server's switch, which the option's words say as /status gives
// them. The query log's rows live in Activity alone; its «Run again» opens
// /search#again-<id>. What the agents asked and did not find — the searches
// that found nothing or weakly — has its one home here, under the hits: a
// row's words run on this screen, and Today's card sends its words here
// through the page's memory. The
// query is content: it lives in the page's memory alone — never in the
// URL, never in a storage.

// shown is what the screen showed when it was left: the way back from a hit
// (walker.js) finds its results as they were, and asks for nothing again.
let shown = null

const LEGS = [
  { id: 'vector', label: 'Vector' },
  { id: 'word', label: 'Word' },
]

const LIMITS = [1, 5, 10, 20, 50]

const number = (n, digits = 3) => (typeof n === 'number' ? n.toFixed(digits) : '—')

// Hit is one hit of a leg: its place, the scores, the chip of its leg — and its snippet with the query's
// terms marked (search-mark.js), the whole passage under «More» where the snippet is a part of it, and the
// document's counters of use beside its path — «never opened» where none stand, and «Counters unavailable»
// where the answer says the read failed (unavailable: the answer's reads_unavailable). Exported for the render
// test.
export function Hit({ hit, place, onMore, query, unavailable }) {
  // The snippet is marked as React children, never as an HTML string: a mark is the term as the snippet holds it.
  const snippet = piecesOf(hit.snippet, query)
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
        <p className="hit-text">{snippet.map((piece, i) => (typeof piece === 'string' ? piece : <mark key={i}>{piece.mark}</mark>))}</p>
        {hit.snippet && hit.snippet !== hit.text && (
          <details className="hit-more">
            <summary>More</summary>
            <p className="hit-text">{hit.text}</p>
          </details>
        )}
        <p className="hit-meta">
          <span className="hit-path">
            {hit.bundle}/{hit.path}
          </span>
          <span className="hit-reads">{readWords(hit.reads, unavailable)}</span>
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
// reranker and the latency, and says when the answer is a fallback or is
// flagged low confidence. onOpen stands on the table: a hit's link opens the
// concept from this list.
function Leg({ leg, state, onMore, onOpen }) {
  const res = state.result
  return (
    <section className="leg" aria-labelledby={`leg-${leg.id}`}>
      <h2 id={`leg-${leg.id}`}>{leg.label}</h2>
      {state.status === 'failed' && <Failure error={state.error} />}
      {state.status === 'loading' && <Reading what={`the ${leg.label.toLowerCase()} search`} />}
      {!state.status && <p className="state">Results will appear here after you search.</p>}
      {res && (
        <>
          <p className="leg-head">
            <span className="mono">{res.mode}</span>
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
            <p className="state">
              Nothing matched in this leg. {leg.id === 'word' ? 'A word is matched whole, with no prefix and no stemming — ' : ''}
              Try the other leg, or other words.
            </p>
          ) : (
            <ol className="hits" onClick={onOpen}>
              {res.hits.map((hit, i) => (
                <Hit
                  key={`${hit.bundle}/${hit.path}/${hit.ord}`}
                  hit={hit}
                  place={i + 1}
                  onMore={onMore}
                  query={state.query}
                  unavailable={res.reads_unavailable}
                />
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

export default function SearchScreen({ me }) {
  const admin = isAdmin(me)
  // The way back from a hit finds the screen as it was (shown above); any
  // other mount is a new one.
  const [back] = useState(() => walker.returning('/search'))
  const last = back ? shown : null
  // The words Today's card left for this screen, if any: they run once, in the
  // legs the search was logged with and in its base.
  const [ask] = useState(() => (last ? null : takeAsk()))
  const [text, setText] = useState(() => (last ? last.text : ask ? ask.text : ''))
  const [legs, setLegs] = useState(() => (last ? last.legs : ask ? ask.legs : ['vector']))
  const [rerank, setRerank] = useState(() => (last ? last.rerank : 'default'))
  const [limit, setLimit] = useState(() => (last ? last.limit : 5))
  const [bundle, setBundle] = useState(() => (last ? last.bundle : ask ? ask.bundle : ''))
  // The window of the block under the hits: seven days or thirty.
  const [missDays, setMissDays] = useState(MISS_DAYS[0])
  const [bundles, setBundles] = useState(() => (last ? last.bundles : null))
  const [server, setServer] = useState(() => (last ? last.server : null))
  const [answers, setAnswers] = useState(() => (last ? last.answers : {}))

  useEffect(() => {
    if (last) return
    let live = true
    // /status says which legs the server can run — the installation's
    // configuration, an administrator's to read. A user is not answered it,
    // and the playground then offers both legs, as to a restricted admin
    // token: a leg without its provider says so at its answer.
    if (admin) {
      api
        .get('/api/admin/status')
        .then((s) => {
          if (!live) return
          setServer(s)
          if (!s.embeddings) setLegs(['word'])
        })
        .catch(() => live && setServer({}))
    } else {
      setServer({})
    }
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
    shown = answered ? { text, legs, rerank, limit, bundle, bundles, server, answers } : null
    walker.drawn({ kind: 'search', slug: bundle, items: walker.searchOrder(answers, legs) })
  })
  const fromHits = walker.openedBy({ kind: 'search', slug: bundle, back: '/search' })

  // A request of the user's own ends a replay in flight (below): its row
  // is not applied over what the user asked since.
  const replay = useRef(0)
  const replayID = useRef(null)
  const [replayError, setReplayError] = useState(null)
  // denied: a row was asked of a session that is not answered the query log.
  const [denied, setDenied] = useState(false)
  // Inspect is the console's one switch (inspect.js): read at the render the search runs in.
  const inspect = useInspect()

  // base is the base the search is of: the picker's for a search of the
  // user's own, and a row's own for a row of the list under the hits — never
  // the picker's state read by this closure, which is a render behind.
  async function run(query, chosen = legs, withRerank = rerank, base = bundle) {
    const request = ++replay.current
    const params = new URLSearchParams({ q: query, limit: String(limit) })
    // Default sends no rerank: the switch of each leg that answers decides.
    if (withRerank === 'on' || withRerank === 'off') params.set('rerank', withRerank)
    if (base) params.set('bundle', base)
    setAnswers(Object.fromEntries(chosen.map((id) => [id, { status: 'loading' }])))
    await Promise.all(
      chosen.map(async (id) => {
        try {
          // Inspect: not logged and counted as no show while the switch is on.
          const result = await api.get(withInspect(`/api/admin/search?${params}&mode=${id}`, inspect))
          if (request !== replay.current) return
          // The query stays with the answer: the hits' snippets are marked by the words that ran, never by the field's.
          setAnswers((a) => ({ ...a, [id]: { status: 'done', result, query } }))
        } catch (err) {
          if (request !== replay.current) return
          setAnswers((a) => ({ ...a, [id]: { status: 'failed', error: err } }))
        }
      }),
    )
  }

  function submit(event) {
    event.preventDefault()
    const query = text.trim()
    if (query && legs.length) run(query)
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
    // The query log is the installation's: a user's session is not answered it.
    if (!admin) {
      setDenied(true)
      return
    }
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
  useEffect(() => {
    if (ask) run(ask.text, ask.legs)
  }, [])

  // An ask handed while this screen stands mounted — from the bell's panel,
  // open over the screen it leads to — runs as the first mount's does: the
  // words, the legs logged and the base go to the fields and the search is
  // asked at once, over a result the screen restores from the way back as over
  // none. The listener stands whatever the screen restored: the ref keeps the
  // latest `run`, with the reranker and the limit as they stand now, and a
  // search in flight is ended by it as by a request of the user's own.
  const latestRun = useRef(null)
  latestRun.current = run
  useEffect(
    () =>
      onAsk((handed) => {
        setText(handed.text)
        setLegs(handed.legs)
        setBundle(handed.bundle)
        // The ask replaces whatever a lookup of the log left: its failure and its retry, or its refusal.
        setReplayError(null)
        setDenied(false)
        latestRun.current(handed.text, handed.legs, undefined, handed.bundle)
      }),
    [],
  )

  // A row of the block under the hits: its words run here, in the legs its
  // search was logged with and in its own base — the picker then shows the
  // row's base. The ask carries the base to `run` itself: the picker's state
  // set here is a render away, and a row of a base other than the picker's
  // would be searched in the picker's.
  function askRow(row) {
    const { text, legs: chosen, bundle: base } = askOf(row)
    setLegs(chosen)
    setBundle(base)
    setText(text)
    run(text, chosen, rerank, base)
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
    <View title="Search memory">
      <p className="lede">
        {server && server.embeddings === false
          ? 'Find notes across your bundles. This server has no embeddings provider, so the search is by words alone.'
          : 'Find notes across your bundles. Compare word and vector results side by side.'}
      </p>
      <form className="playground" onSubmit={submit}>
        <div className="field">
          <label htmlFor="query">Query</label>
          <input
            id="query"
            value={text}
            onChange={(e) => setText(e.target.value)}
            autoComplete="off"
            placeholder="Search for a decision, topic or phrase"
          />
        </div>
        {/* A server without a provider has one method: the choice is not drawn, and the lede says why. */}
        {!(server && server.embeddings === false) && (
        <fieldset className="fields">
          <legend>Search methods</legend>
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
        )}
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
          <InspectSwitch />
          <button type="submit" className="btn btn-primary" disabled={!text.trim() || !legs.length}>
            {icon('search')}Search
          </button>
        </div>
      </form>
      {replayError && <Failure error={replayError} onRetry={() => lookup(replayID.current)} />}
      {denied && <p className="muted">The query log is the whole installation's: a user is not answered it, so a search is not run again from a row of it.</p>}
      <div className="legs">
        {LEGS.filter((leg) => legs.includes(leg.id)).map((leg) => (
          <Leg key={leg.id} leg={leg} state={answers[leg.id] || {}} onMore={again} onOpen={fromHits} />
        ))}
      </div>
      <Misses
        key={missDays}
        days={missDays}
        heading="What they asked and did not find"
        id="search-misses"
        onAsk={askRow}
        admin={admin}
        head={
          <div className="miss-window" role="group" aria-label="The window of the list">
            {MISS_DAYS.map((d) => (
              <button key={d} type="button" aria-pressed={d === missDays} onClick={() => setMissDays(d)}>
                {d} days
              </button>
            ))}
          </div>
        }
      />
    </View>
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
