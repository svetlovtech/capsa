import { useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { BASE, Link } from './router.jsx'
import { Failure, Loading, View, When } from './ui.jsx'
import { browseTo } from './reader.jsx'

// The search playground: the query an agent sent, run leg by leg — the
// vectors and the words — with every hit's score, its source and the search's
// latency. The tables are never merged and never sorted across: the scores of
// the legs are not comparable, and a hit in two legs keeps its place in each.
// The query is content: it lives in this component's memory alone — never in
// the URL, never in a storage.

const LEGS = [
  { id: 'vector', label: 'Vector' },
  { id: 'word', label: 'Word' },
]

const LIMITS = [1, 5, 10, 20, 50]

const number = (n, digits = 3) => (typeof n === 'number' ? n.toFixed(digits) : '—')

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
          <Link className="link hit-open" to={browseTo(hit.bundle, hit.path) + `#chunk-${hit.ord}`}>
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
// flagged low confidence.
function Leg({ leg, state, onMore }) {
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
            <ol className="hits">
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

function History({ onRerun }) {
  const [rows, setRows] = useState(null)
  const [error, setError] = useState(null)
  const [tool, setTool] = useState('')
  const [mode, setMode] = useState('')
  // The log is read once; the row's action is whatever the screen answers
  // today, read through a ref so a typed query does not fetch the log again.
  const latest = useRef(onRerun)
  latest.current = onRerun

  useEffect(() => {
    let live = true
    api
      .get('/api/admin/queries?limit=100')
      .then((data) => live && setRows(data.queries || []))
      .catch((err) => live && setError(err))
    return () => {
      live = false
    }
  }, [])

  if (error) return <Failure error={error} />
  if (!rows) return <Loading what="the query log" />
  const tools = [...new Set(rows.map((r) => r.tool))].sort()
  const modes = [...new Set(rows.map((r) => r.mode))].sort()
  const shown = rows.filter((r) => (!tool || r.tool === tool) && (!mode || r.mode === mode))
  return (
    <>
      <div className="filters">
        <label>
          Tool
          <select value={tool} onChange={(e) => setTool(e.target.value)}>
            <option value="">Every tool</option>
            {tools.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </select>
        </label>
        <label>
          Mode
          <select value={mode} onChange={(e) => setMode(e.target.value)}>
            <option value="">Every mode</option>
            {modes.map((m) => (
              <option key={m}>{m}</option>
            ))}
          </select>
        </label>
        <span className="help">
          The newest {rows.length} searches. The log keeps no bundle.
        </span>
      </div>
      {shown.length === 0 ? (
        <p className="state">No search in the log matches.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">When</th>
                <th scope="col">Tool</th>
                <th scope="col">Mode</th>
                <th scope="col" className="num">
                  ms
                </th>
                <th scope="col" className="num">
                  hits
                </th>
                <th scope="col" className="num">
                  top
                </th>
                <th scope="col">Query</th>
                <th scope="col">Again</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((row) => (
                <tr key={row.id}>
                  <td className="nowrap">
                    <When at={row.created_at} />
                  </td>
                  <td className="mono">{row.tool}</td>
                  <td className="mono">{row.mode}</td>
                  <td className="num">{row.latency_ms}</td>
                  <td className="num">{row.results}</td>
                  <td className="num">{number(row.top_score)}</td>
                  <td className="query-cell">{row.query}</td>
                  <td>
                    <button type="button" className="btn btn-quiet btn-sm" onClick={() => latest.current(row.query)} aria-label="Run this query again">
                      {icon('refresh')}Run again
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}

export default function SearchScreen() {
  const [text, setText] = useState('')
  const [legs, setLegs] = useState(['vector'])
  const [rerank, setRerank] = useState('on')
  const [limit, setLimit] = useState(5)
  const [bundle, setBundle] = useState('')
  const [server, setServer] = useState(null)
  const [answers, setAnswers] = useState({})

  useEffect(() => {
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
    return () => {
      live = false
    }
  }, [])

  // A request of the user's own ends a replay in flight (below): its row
  // is not applied over what the user asked since.
  const replay = useRef(0)
  const replayID = useRef(null)
  const [replayError, setReplayError] = useState(null)

  async function run(query, chosen = legs, withRerank = rerank) {
    replay.current += 1
    const params = new URLSearchParams({ q: query, limit: String(limit), rerank: withRerank })
    if (bundle) params.set('bundle', bundle)
    setAnswers(Object.fromEntries(chosen.map((id) => [id, { status: 'loading' }])))
    await Promise.all(
      chosen.map(async (id) => {
        try {
          const result = await api.get(`/api/admin/search?${params}&mode=${id}`)
          setAnswers((a) => ({ ...a, [id]: { status: 'done', result } }))
        } catch (err) {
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

  // A row of the log re-runs by its number: /search#again-<id>. The row is
  // read by its id — the text travels in no URL — and runs in the leg and
  // with the reranker it was logged with, that leg alone shown: the log
  // names the word search `fts`. The fragment leaves the address. A search
  // of the user's own while the row is read ends the replay, and so does an
  // unmount; the read's failure is the screen's to show, beside a way
  // forward — never an answer of a leg the screen may not show.
  async function lookup(id) {
    const mine = ++replay.current
    setReplayError(null)
    try {
      const row = await api.get(`/api/admin/queries/${id}`)
      if (mine !== replay.current) return
      const mode = String(row.mode || '').split('+')[0]
      const leg = mode === 'fts' ? 'word' : mode
      const chosen = LEGS.some((l) => l.id === leg) ? [leg] : undefined
      if (chosen) setLegs(chosen)
      again(row.query, chosen, String(row.mode).includes('rerank') ? 'on' : 'off')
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
        <div className="fields-row">
          <label>
            Rerank
            <select value={rerank} onChange={(e) => setRerank(e.target.value)} disabled={!server || !server.reranker}>
              <option value="on">{server && server.reranker ? `On — ${server.reranker}` : 'On'}</option>
              <option value="off">Off</option>
            </select>
          </label>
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
          <BundlePicker value={bundle} onChange={setBundle} />
          <button type="submit" className="btn btn-primary">
            Search
          </button>
        </div>
      </form>
      {replayError && <Failure error={replayError} onRetry={() => lookup(replayID.current)} />}
      <div className="legs">
        {LEGS.filter((leg) => legs.includes(leg.id)).map((leg) => (
          <Leg key={leg.id} leg={leg} state={answers[leg.id] || {}} onMore={again} />
        ))}
      </div>
      <section className="history" aria-labelledby="history-title">
        <h2 id="history-title">What was asked</h2>
        <History onRerun={again} />
      </section>
    </View>
  )
}

function BundlePicker({ value, onChange }) {
  const [bundles, setBundles] = useState(null)
  useEffect(() => {
    let live = true
    api
      .get('/api/admin/bundles')
      .then((list) => live && setBundles(Array.isArray(list) ? list : []))
      .catch(() => live && setBundles([]))
    return () => {
      live = false
    }
  }, [])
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
