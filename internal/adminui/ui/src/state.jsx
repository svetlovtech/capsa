import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Failure, Figure, Reading, View, When } from './ui.jsx'
import { ReleaseFigure } from './release.jsx'
import { SYSTEM_SCREENS, ScreenSwitch } from './switcher.jsx'
import { switches, toolGroups } from './status-lines.js'
import { FIRST_WINDOW, WINDOWS } from './usage-rows.js'
import UseOfModels from './usage.jsx'

// The state of the instance: the strip's figures, the indexing a bundle a
// row, capsa's own memory, the tools' averages and the use of the models. A
// figure that is wrong carries its reason and its way forward — once: one
// cause, one remedy, under the figure the cause belongs to. Every number
// carries its own age.
//
// What is asked: /healthz and /status while the tab is visible, every
// POLL_MS — two counts over the chunks, no walk over the listing;
// /status?rows=1 (the indexing a bundle a row, which walks every chunk),
// /stats and /usage once a mount and on a refresh — the use of the models
// again when its window is changed. No percentile is computed here from a
// sample. /status is the whole installation's: to a token restricted to its
// bundles it is refused whole, and the rows are read on /bundles, which
// answers that token its bundles alone.
//
// The release check's line is the shell's: `release` is what its one reader
// answered (release.jsx), and a refresh reads it again.

const POLL_MS = 5000

const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')

const bytes = (n) => {
  if (typeof n !== 'number') return '—'
  return n >= 1024 * 1024 * 1024 ? `${(n / (1024 * 1024 * 1024)).toFixed(1)} GiB` : `${(n / (1024 * 1024)).toFixed(1)} MiB`
}

// Issue is the line under a wrong figure: the cause, then the remedy — the
// setting to give and, only where the command can do it, the command to run
// after. With no embeddings provider `capsa index` makes no vector, so there
// the setting comes first and the command follows it.
function Issue({ children }) {
  return (
    <p className="issue">
      <strong>Issue:</strong> {children}
    </p>
  )
}

// A configured provider that does not embed — why, a class a line: the cause
// in plain words, then the remedy, which names a setting only where that
// setting can do it, and the command after. The class is the status's own
// (`provider_error`): a provider's message is never shown here, for it can
// echo a key or an address. A class this page does not know reads as `other`.
const PROVIDER_ISSUE = {
  unauthorized: (
    <>
      the embeddings endpoint refused the key. Set <code>CAPSA_EMBEDDINGS_API_KEY</code> to a key it takes, then run <code>capsa index</code>.
    </>
  ),
  unreachable: (
    <>
      nothing answers at the embeddings address. Check <code>CAPSA_EMBEDDINGS_BASE_URL</code> — no server listens there, or its name does not resolve —
      then run <code>capsa index</code>.
    </>
  ),
  timeout: (
    <>
      a request to the embeddings endpoint ran out of its time. Check that <code>CAPSA_EMBEDDINGS_BASE_URL</code> answers, give{' '}
      <code>CAPSA_EMBEDDINGS_TIMEOUT_SECONDS</code> more time or serve a model this host can answer in time, then run <code>capsa index</code>.
    </>
  ),
  refused: (
    <>
      the embeddings endpoint would not take the request — a model it does not serve, or a text it will not take. Check{' '}
      <code>CAPSA_EMBEDDINGS_MODEL</code> and the newest rows in <Link to="/logs">Logs</Link>, then run <code>capsa index</code>.
    </>
  ),
  other: (
    <>
      the embeddings provider failed in a way this page does not name. Check <code>CAPSA_EMBEDDINGS_MODEL</code> against what the endpoint serves and the
      newest rows in <Link to="/logs">Logs</Link>, then run <code>capsa index</code>.
    </>
  ),
}

// A figure of the strip (Figure of ui.jsx) carries its age beside its term.

export default function StateScreen({ release }) {
  // health: { data, at } | null. status: { data, at } | { restricted, at } | null.
  // rows: { data, at } | null. stats: { data, at } | null. usage: { data, at } |
  // { restricted, at } | null — the last three are asked on a refresh alone.
  const [health, setHealth] = useState(null)
  const [status, setStatus] = useState(null)
  const [rows, setRows] = useState(null)
  const [stats, setStats] = useState(null)
  const [usage, setUsage] = useState(null)
  // The use of the models is read over a window of days: the route's `days`.
  const [usageDays, setUsageDays] = useState(FIRST_WINDOW)
  const [error, setError] = useState(null)
  const [rowsError, setRowsError] = useState(null)
  const [statsError, setStatsError] = useState(null)
  const [usageError, setUsageError] = useState(null)
  const usageAsk = useRef(0)
  const [refresh, setRefresh] = useState(0)

  const load = useCallback(async () => {
    const at = Date.now()
    try {
      const [h, s] = await Promise.all([
        api.get('/healthz'),
        api.get('/api/admin/status').then(
          (data) => ({ data, at }),
          (err) => {
            if (err.status !== 403) throw err
            return { restricted: true, at }
          },
        ),
      ])
      setHealth({ data: h, at })
      setStatus(s)
      setError(null)
    } catch (err) {
      setError(err)
    }
  }, [])

  // The rows walk every chunk of the store: a mount and a refresh alone.
  const loadRows = useCallback(async () => {
    const at = Date.now()
    try {
      let data
      try {
        data = (await api.get('/api/admin/status?rows=1')).bundles || []
      } catch (err) {
        if (err.status !== 403) throw err
        data = (await api.get('/api/admin/bundles')).map((b) => ({ slug: b.slug, concepts: b.concepts, chunks: b.chunks, indexed: b.indexed, pending: b.pending_chunks }))
      }
      setRows({ data, at })
      setRowsError(null)
    } catch (err) {
      setRowsError(err)
    }
  }, [])

  const loadStats = useCallback(async () => {
    try {
      setStats({ data: await api.get('/api/admin/stats'), at: Date.now() })
      setStatsError(null)
    } catch (err) {
      setStatsError(err)
    }
  }, [])

  // The use of the models is the whole installation's: to a token restricted
  // to its bundles the route answers 403, and the block says so. An answer
  // that comes after the window was changed again is left alone.
  const loadUsage = useCallback(async (days) => {
    const ask = ++usageAsk.current
    const at = Date.now()
    try {
      const data = await api.get(`/api/admin/usage?days=${days}`)
      if (ask !== usageAsk.current) return
      setUsage({ data, at })
      setUsageError(null)
    } catch (err) {
      if (ask !== usageAsk.current) return
      if (err.status === 403) {
        setUsage({ restricted: true, at })
        setUsageError(null)
        return
      }
      setUsageError(err)
    }
  }, [])

  // The poll runs while the tab is visible and pauses when it is hidden.
  useEffect(() => {
    let timer = null
    const run = () => {
      load()
      timer = setTimeout(run, POLL_MS)
    }
    const visible = () => {
      clearTimeout(timer)
      if (document.visibilityState === 'visible') run()
    }
    visible()
    document.addEventListener('visibilitychange', visible)
    return () => {
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', visible)
    }
  }, [load])

  useEffect(() => {
    loadRows()
    loadStats()
    loadUsage(usageDays)
    // The release was read at the shell's mount: a refresh reads it again.
    if (refresh > 0) release?.read()
  }, [loadRows, loadStats, loadUsage, usageDays, release?.read, refresh])

  if (!health && !status && !error) {
    return (
      <View title="State">
        <Reading what="the state of the instance" />
      </View>
    )
  }

  const s = status?.restricted ? null : status?.data
  const restricted = Boolean(status?.restricted)
  const rowList = rows?.data || []
  const pending = s ? s.chunks_total - s.chunks_indexed : null
  const concepts = rowList.reduce((sum, r) => sum + (r.concepts || 0), 0)
  const share = s && s.chunks_total > 0 ? Math.round((100 * s.chunks_indexed) / s.chunks_total) : null
  const fresh = (o) => (o ? <When at={o.at} /> : 'not yet')
  // The store's database as /status names it: identifiers and versions, never an address.
  const db = s?.database
  const extensionsLine = db ? Object.entries(db.extensions || {}).map(([name, v]) => `${name} ${v}`).join(' · ') : ''
  const ledgerLine = db?.ledger
    ? `${count(db.ledger.applied?.length)} applied${db.ledger.pending?.length ? ` · ${count(db.ledger.pending.length)} a start applies` : ''}`
    : ''

  // The version is said once on the screen: by the figure when the release
  // was read, by the lede alone when it was not — the route refused to a
  // session, or nothing answered — for then no figure stands.
  const versionSaidByFigure = Boolean(release?.data) && release.data.state !== 'health'
  return (
    <View title="State">
      <p className="lede">
        {health?.data?.status === 'ok' ? 'capsa is answering' : 'capsa is not answering'}.
        {!versionSaidByFigure && (
          <>
            {' '}
            Version <span className="num">{health?.data?.version || '—'}</span>.
          </>
        )}{' '}
        Updated{' '}
        {/* The age and its stop stay on one line: «now.» alone under a figure reads as a stray word. */}
        <span className="nowrap">{fresh(s ? status : health)}.</span>
      </p>
      <ScreenSwitch screens={SYSTEM_SCREENS} />
      <div className="state-actions">
        <button type="button" className="btn btn-quiet" onClick={() => setRefresh(refresh + 1)}>
          {icon('refresh')}Refresh
        </button>
      </div>

      {error && (
        <Failure error={error} onRetry={load}>
          <p>The figures below are the last ones capsa answered.</p>
        </Failure>
      )}

      {restricted && (
        <p className="state">
          This session&apos;s token is restricted to its bundles: the state is the whole installation&apos;s and is not answered to it. Its bundles are below.
        </p>
      )}

      {s && (
        <dl className="figures">
          <ReleaseFigure release={release} version={health?.data?.version} />
          <Figure term="Search" value={s.embeddings ? 'vector and word' : 'words only'} words at={status.at}>
            {s.reranker ? (
              <p title="The switches are the server's configuration, set by CAPSA_RERANK_WORDS and CAPSA_RERANK_VECTOR. The console changes neither.">
                Reranker: {s.reranker}
                {s.rerank && ` · ${switches(s.rerank)}`}
              </p>
            ) : (
              <p>No reranker is configured.</p>
            )}
            {toolGroups(s) && (
              <p title="The installation's tool groups, as CAPSA_TOOLS leaves them. A token's own are chosen by `capsa token create --tools`. The console turns no group on or off.">
                {toolGroups(s)}
              </p>
            )}
            {!s.embeddings && (
              <Issue>
                no embeddings provider is set. Set <code>CAPSA_EMBEDDINGS_BASE_URL</code> and <code>CAPSA_EMBEDDINGS_MODEL</code>, then run{' '}
                <code>capsa index</code>.
              </Issue>
            )}
            {s.embeddings && s.provider_error && <Issue>{PROVIDER_ISSUE[s.provider_error] || PROVIDER_ISSUE.other}</Issue>}
          </Figure>
          <Figure term="Chunks with a vector" value={`${count(s.chunks_indexed)} of ${count(s.chunks_total)}${share === null ? '' : ` · ${share}%`}`} at={status.at}>
            {/* With no provider — or a provider that does not embed — the chunks are not a second issue: the cause is Search's, said there once. */}
            {!s.embeddings && (pending > 0 || s.stale_embeddings > 0) && <p>The same cause as Search: nothing makes a vector until a provider is set.</p>}
            {s.embeddings && s.provider_error && (pending > 0 || s.stale_embeddings > 0) && (
              <p>The same cause as Search: no vector is made until the provider embeds again.</p>
            )}
            {s.embeddings && !s.provider_error && s.stale_embeddings > 0 && (
              <Issue>
                {count(s.stale_embeddings)} carry a vector another model made — run <code>capsa index</code> to make them again.
              </Issue>
            )}
            {s.embeddings && !s.provider_error && pending > 0 && (
              <Issue>
                {count(pending)} wait for a vector — the worker makes them, and <code>capsa index</code> makes them now.
              </Issue>
            )}
          </Figure>
          <Figure term="Content" value="as written" words at={status.at}>
            <p>
              Stored as written. The server runs on loopback or behind a proxy with TLS; the data lives in the
              database, protected as its host protects it —{' '}
              <a href="https://github.com/svetlovtech/capsa/blob/main/docs/hardening.md">how the data is protected</a>.
            </p>
          </Figure>
          {s.database && (
            <Figure term="Database" value={s.database.version} at={status.at}>
              <p>{extensionsLine || 'no extension listed'}</p>
              <p>Schema: {ledgerLine}</p>
            </Figure>
          )}
          <Figure term="Bundles" value={count(rowList.length)} at={rows?.at} />
          <Figure term="Concepts" value={count(concepts)} at={rows?.at} />
          <Figure term="Chunks pending" value={count(pending)} at={status.at} />
          <Figure term="Tokens" value={count(stats?.data?.tokens)} at={stats?.at}>
            {statsError && <Issue>capsa answered {statsError.status || 'nothing'} for /stats.</Issue>}
          </Figure>
          <Figure term="Memory" value={`${bytes(s.memory?.heap_in_use_bytes)} heap · ${bytes(s.memory?.resident_bytes)} resident`} at={status.at}>
            <p>capsa&apos;s own process.</p>
          </Figure>
        </dl>
      )}

      <h2>Indexing by bundle</h2>
      {!rows && !rowsError && <Reading what="the indexing by bundle" />}
      {rowsError && <Failure error={rowsError} onRetry={() => setRefresh(refresh + 1)} />}
      {rows && rowList.length === 0 && (
        <p className="state">
          No bundle yet. <Link to="/tokens">New bundle</Link> makes the first.
        </p>
      )}
      {rowList.length > 0 && (
        <p className="help">From the rows, updated {fresh(rows)}: asked on a mount and on a refresh, for the listing walks every chunk.</p>
      )}
      {rowList.length > 0 && (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Bundle</th>
                <th scope="col" className="num">Concepts</th>
                <th scope="col" className="num">Chunks</th>
                <th scope="col" className="num">Indexed</th>
                <th scope="col" className="num">Pending</th>
              </tr>
            </thead>
            <tbody>
              {rowList.map((r) => (
                <tr key={r.slug}>
                  <td>
                    <Link to={`/browse/${r.slug}`}>{r.slug}</Link>
                  </td>
                  <td className="num">{count(r.concepts)}</td>
                  <td className="num">{count(r.chunks)}</td>
                  <td className="num">{count(r.indexed)}</td>
                  <td className="num">{count(r.pending)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <h2>Latency by tool</h2>
      {!stats && !statsError && <Reading what="the tools' averages" />}
      {statsError && <Failure error={statsError} onRetry={() => setRefresh(refresh + 1)} />}
      {stats && stats.data?.queries?.length === 0 && <p className="state">No tool was called yet.</p>}
      {stats && stats.data?.queries?.length > 0 && (
        <>
          <p className="help">
            Averages only ({fresh(stats)}): the query log does not answer p50 / p95 yet, and no percentile is computed here from a sample.
          </p>
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">Tool</th>
                  <th scope="col" className="num">Calls</th>
                  <th scope="col" className="num">Vector calls</th>
                  <th scope="col" className="num">Avg latency, ms</th>
                  <th scope="col" className="num">Avg results</th>
                </tr>
              </thead>
              <tbody>
                {stats.data.queries.map((q) => (
                  <tr key={q.tool}>
                    <td className="mono">{q.tool}</td>
                    <td className="num">{count(q.calls)}</td>
                    <td className="num">{count(q.vector_calls)}</td>
                    <td className="num">{typeof q.avg_latency_ms === 'number' ? q.avg_latency_ms.toFixed(1) : '—'}</td>
                    <td className="num">{typeof q.avg_results === 'number' ? q.avg_results.toFixed(1) : '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}

      {/* What the agents are answered, counted: a sum of encoded bytes a tool, never a text of an answer. The
          section stands on /status answered: a read that failed answers nothing — the failure at the top of the
          page is its own — and «no tool answered» is said of an answer that was read alone. */}
      {status && (
        <>
          <h2>Bytes by tool</h2>
          {restricted && (
            <p className="state">The answers&apos; bytes are the whole installation&apos;s: not answered to a token restricted to its bundles.</p>
          )}
          {s && s.answer_bytes?.length > 0 && (
            <>
              <p className="help">
                The encoded bytes each tool answered over today (UTC) and over the seven days today ends. Every tool that answered in the week has a
                line, the greatest week first.
              </p>
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th scope="col">Tool</th>
                      <th scope="col" className="num">Calls today</th>
                      <th scope="col" className="num">Bytes today</th>
                      <th scope="col" className="num">Calls, 7 days</th>
                      <th scope="col" className="num">Bytes, 7 days</th>
                    </tr>
                  </thead>
                  <tbody>
                    {s.answer_bytes.map((a) => (
                      <tr key={a.tool}>
                        <td className="mono">{a.tool}</td>
                        <td className="num">{count(a.day?.calls)}</td>
                        <td className="num">{count(a.day?.bytes)}</td>
                        <td className="num">{count(a.week?.calls)}</td>
                        <td className="num">{count(a.week?.bytes)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
          {s && !(s.answer_bytes?.length > 0) && <p className="state">No tool answered in the last seven days.</p>}
        </>
      )}

      <div className="usage-head">
        <h2>Use of the models</h2>
        <label>
          Last{' '}
          <select
            value={usageDays}
            onChange={(e) => {
              // Another window: the rows read over the old one never stand under the new one's head.
              setUsage(null)
              setUsageError(null)
              setUsageDays(Number(e.target.value))
            }}
          >
            {WINDOWS.map((d) => (
              <option key={d} value={d}>
                {d} days
              </option>
            ))}
          </select>
        </label>
      </div>
      {usage?.restricted && <p className="state">The use of the models is the whole installation&apos;s: not answered to a token restricted to its bundles.</p>}
      {!usage && !usageError && <Reading what="the use of the models" />}
      {usageError && <Failure error={usageError} onRetry={() => setRefresh(refresh + 1)} />}
      {usage?.data && <UseOfModels view={usage.data} status={s} updated={fresh(usage)} />}
    </View>
  )
}
