// Memory, Hygiene (/hygiene, /hygiene/<slug>): where the mess of a bundle is.
// - /hygiene: one row a bundle the token may read — the slug, its concepts and
//   the signals that say a mess at a glance (islands, unknown keys, giants,
//   missing targets), the lint's errors and warnings and the episodes waiting.
//   A bundle with nothing to clean reads clean; the row opens its screen.
// - /hygiene/<slug>: the counts as figures, each with its reason under it;
//   the same counts by folder, by type and by writer — a row's counts beside
//   its concepts, so the share is read; the unknown keys most used and the
//   five most wanted missing targets.
// The screen shows where a mess is, never a finding a line: the findings are
// read at the linter's doors (`capsa lint --slug`, `okf_lint`), which the one
// line of the lint names. Every count is a way to where it can be acted on
// where a route exists: the rows to the catalogue, the backlog to Notes, an
// island to the map. Every string of the API is a text node.
import { useEffect, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Failure, Figure, Loading, View, When } from './ui.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import './hygiene.css'

const enc = encodeURIComponent
const apiBase = (slug) => `/api/admin/bundles/${enc(slug)}`
const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')
const ROOT = '.'
// KIBYTES is the lint's GiantBodyBytes (okf/lint.go): the body over which a
// concept is a giant.
const GIANT_KIB = 32

// SIGNALS is the list's columns: the counts that say a mess at a glance.
const SIGNALS = [
  ['islands', 'Islands'],
  ['unknown_keys', 'Unknown keys'],
  ['giants', 'Giants'],
  ['missing_targets', 'Missing targets'],
]
const LINT = [
  ['errors', 'Errors'],
  ['warnings', 'Warnings'],
]

// GROUPS is a by-dimension table's columns: the five signals a row carries,
// under the API's names.
const GROUPS = [
  ['islands', 'Islands'],
  ['unknown_keys', 'Unknown keys'],
  ['giants', 'Giants'],
  ['one_word_titles', 'One-word titles'],
  ['no_description', 'No description'],
]

// useFetch reads one route into state: data, the time of its read, error, and
// a reload (browse.jsx's own, beside the screens of Hygiene).
function useFetch(url) {
  const [data, setData] = useState(null)
  const [at, setAt] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    setData(null)
    setError(null)
    api.get(url).then(
      (d) => {
        if (!live) return
        setData(d)
        setAt(Date.now())
      },
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [url, tick])
  return { data, at, error, reload: () => setTick((n) => n + 1) }
}

// clean says whether a bundle's summary holds nothing to clean: every signal
// of the list is zero, the lint's errors and warnings and the backlog too.
function clean(h) {
  const zero = (n) => !n
  return SIGNALS.every(([key]) => zero(h[key])) && LINT.every(([key]) => zero(h[key])) && zero(h.backlog?.episodes_waiting)
}

// loadRows reads the list: the catalogue's bundles, then each one's summary —
// one request a bundle. A bundle whose summary is not found is left out, as
// the API leaves a bundle out of a read; another failure is the row's own.
async function loadRows() {
  const list = await api.get('/api/admin/bundles')
  const read = await Promise.all(
    (Array.isArray(list) ? list : []).map(async (b) => {
      try {
        return { slug: b.slug, h: await api.get(`${apiBase(b.slug)}/hygiene`) }
      } catch (err) {
        return err.status === 404 ? null : { slug: b.slug, error: err }
      }
    }),
  )
  return read.filter(Boolean)
}

// useRows is the list's read: loadRows, a reload, the time of the read.
function useRows() {
  const [data, setData] = useState(null)
  const [at, setAt] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    let live = true
    setData(null)
    setError(null)
    loadRows().then(
      (d) => {
        if (!live) return
        setData(d)
        setAt(Date.now())
      },
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [tick])
  return { data, at, error, reload: () => setTick((n) => n + 1) }
}

// AFTER is how many columns of the list follow the bundle's slug; BESIDE is
// how many follow its concepts: the cells one row spans to say one thing.
const AFTER = 1 + SIGNALS.length + LINT.length + 1
const BESIDE = SIGNALS.length + LINT.length + 1

// BundleRow is the list's row. A clean bundle's signals are one cell that says
// so; a row whose summary failed says that instead of a count.
function BundleRow({ row }) {
  const to = `/hygiene/${enc(row.slug)}`
  if (row.error)
    return (
      <tr>
        <td className="hyg-key">
          <Link to={to}>{row.slug}</Link>
        </td>
        <td colSpan={AFTER} className="hyg-failed">
          capsa answered {row.error.status || 'nothing'} — {row.error.detail}
        </td>
      </tr>
    )
  const h = row.h
  return (
    <tr>
      <td className="hyg-key">
        <Link to={to}>{row.slug}</Link>
      </td>
      <td className="num">{count(h.concepts)}</td>
      {clean(h) ? (
        <td colSpan={BESIDE}>Nothing to clean</td>
      ) : (
        <>
          {SIGNALS.map(([key]) => (
            <Signal key={key} n={h[key]} />
          ))}
          {LINT.map(([key]) => (
            <Signal key={key} n={h[key]} />
          ))}
          <Signal n={h.backlog?.episodes_waiting} />
        </>
      )}
    </tr>
  )
}

// HygieneBundles is /hygiene: every bundle the token may read, a row each.
function HygieneBundles() {
  const q = useRows()
  return (
    <View title="Hygiene">
      <p className="lede">Where the mess of a bundle is — by folder, by type and by writer — one row a bundle.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      {q.error && <Failure error={q.error} onRetry={q.reload} />}
      {!q.error && !q.data && <Loading what="the bundles' hygiene" />}
      {q.data && q.data.length === 0 && (
        <p className="state">No bundle to read yet. One is made behind a token that may — through memory_put, or the admin API&apos;s POST /bundles.</p>
      )}
      {q.data && q.data.length > 0 && (
        <>
          <Toolbar at={q.at} onRefresh={q.reload} />
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Bundle</th>
                  <th className="num">Concepts</th>
                  {SIGNALS.map(([, name]) => (
                    <th key={name} className="num">
                      {name}
                    </th>
                  ))}
                  {LINT.map(([, name]) => (
                    <th key={name} className="num">
                      {name}
                    </th>
                  ))}
                  <th className="num">Episodes waiting</th>
                </tr>
              </thead>
              <tbody>
                {q.data.map((row) => (
                  <BundleRow key={row.slug} row={row} />
                ))}
              </tbody>
            </table>
          </div>
          <p className="help">
            A row opens the bundle&apos;s screen: the counts by folder, by type and by writer. The findings behind the lint&apos;s counts are read at <code>capsa lint --slug &lt;slug&gt;</code> or <code>okf_lint</code>.
          </p>
        </>
      )}
    </View>
  )
}

// Toolbar is the age of the read and the way to read again.
function Toolbar({ at, onRefresh }) {
  return (
    <div className="hyg-toolbar">
      <p className="state">Read {at ? <When at={at} /> : '—'}</p>
      <button type="button" className="btn btn-quiet" onClick={onRefresh}>
        {icon('refresh')}Refresh
      </button>
    </div>
  )
}

// Signal is a count in a table: the digit, muted when it is zero — the colour
// is not the meaning, the digit is.
function Signal({ n }) {
  return (
    <td className="num">
      <span className={n ? undefined : 'hyg-zero'}>{count(n)}</span>
    </td>
  )
}

// Count is a row's count of one signal beside its share of the row's
// concepts: a folder of 176 concepts with 156 islands reads its 89 %.
function Count({ n, of }) {
  return (
    <td className="num hyg-pair">
      <span className={n ? undefined : 'hyg-zero'}>{count(n)}</span>
      {n > 0 && of > 0 && <span className="hyg-share">{Math.round((100 * n) / of)} %</span>}
    </td>
  )
}

// GroupTable is one of the three tables — by folder, by type, by writer — the
// rows in the API's order: the most concepts first, ten at most. The row's key
// is a way to the catalogue where there is one (to is null for a writer: no
// route names one).
function GroupTable({ title, noun, rows, to }) {
  return (
    <section className="hyg-section">
      <h2>{title}</h2>
      {!rows?.length ? (
        <p className="state">Nothing to clean.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{noun}</th>
                <th className="num">Concepts</th>
                {GROUPS.map(([, name]) => (
                  <th key={name} className="num">
                    {name}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.key}>
                  <td className="hyg-key">{to ? <Link to={to}>{r.key === ROOT ? '(root)' : r.key}</Link> : r.key}</td>
                  <td className="num">{count(r.concepts)}</td>
                  {GROUPS.map(([key]) => (
                    <Count key={key} n={r[key]} of={r.concepts} />
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

// PairTable is a two-column table: a name and how many — the unknown keys
// most used, the most wanted missing targets.
function PairTable({ title, noun, other, rows, mono }) {
  return (
    <section className="hyg-section">
      <h2>{title}</h2>
      {!rows?.length ? (
        <p className="state">Nothing to clean.</p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>{noun}</th>
                <th className="num">{other}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.key || r.target}>
                  <td className={mono ? 'mono hyg-key' : 'hyg-key'}>{r.key || r.target}</td>
                  <td className="num">{count(r.concepts ?? r.references)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

// Summary is a bundle's screen under its heading: the counts as figures with
// their reasons, the lint's one line, the three tables, the keys and the
// targets.
function Summary({ slug, h, at, onRefresh }) {
  const catalogue = `/browse/${enc(slug)}`
  const map = `/map/${enc(slug)}`
  const notes = `/queue/${enc(slug)}`
  const waiting = h.backlog?.episodes_waiting
  const oldest = h.backlog?.oldest_at
  return (
    <>
      <section className="hyg-head" aria-label="The counts of the bundle">
        <h2>The counts</h2>
        <Toolbar at={at} onRefresh={onRefresh} />
        <dl className="figures">
          <Figure term="Islands" value={count(h.islands)} at={at}>
            <p>
              Current concepts with no link in and no link out: found by their own words alone. The <Link to={map}>map</Link> shows them apart; the <Link to={catalogue}>catalogue</Link> has them.
            </p>
          </Figure>
          <Figure term="Unknown keys" value={count(h.unknown_keys)} at={at}>
            <p>Frontmatter keys in no vocabulary, a finding each — a concept with two counts two. capsa keeps them as written and never reads them. The most used are below.</p>
          </Figure>
          <Figure term="Giants" value={count(h.giants)} at={at}>
            <p>Bodies over {GIANT_KIB} KiB — larger than one answer&apos;s budget, so a reader meets them in parts.</p>
          </Figure>
          <Figure term="One-word titles" value={count(h.one_word_titles)} at={at}>
            <p>Titles of one word: not distinctive beside their likes in search and in the console.</p>
          </Figure>
          <Figure term="Missing targets" value={count(h.missing_targets)} at={at}>
            <p>
              What {count(h.dangling_links)} links point at and nobody has written yet{h.missing_targets ? ' — the five most wanted are below' : ''}.
            </p>
          </Figure>
          <Figure term="Episodes waiting" value={count(waiting)} at={at}>
            <p>
              Notes an agent remembered and no one has consolidated yet
              {oldest ? (
                <>
                  {' '}
                  — the oldest <When at={oldest} />
                </>
              ) : (
                ''
              )}
              . <Link to={notes}>Notes of this bundle</Link> triages them.
            </p>
          </Figure>
        </dl>
        <p className="hyg-lint">
          The lint: {count(h.errors)} {h.errors === 1 ? 'error' : 'errors'}, {count(h.warnings)} {h.warnings === 1 ? 'warning' : 'warnings'}, {count(h.infos)} {h.infos === 1 ? 'info' : 'infos'} — read each finding at{' '}
          <code>capsa lint --slug {slug}</code> or <code>okf_lint</code>. This screen says where they are, not each one.
        </p>
      </section>
      <GroupTable title="By folder" noun="Folder" rows={h.by_folder} to={catalogue} />
      <GroupTable title="By type" noun="Type" rows={h.by_type} to={catalogue} />
      <GroupTable title="By writer" noun="Writer" rows={h.by_writer} to={null} />
      <div className="hyg-pairs">
        <PairTable title="Unknown keys most used" noun="Key" other="Concepts" rows={h.keys} />
        <PairTable title="Missing targets most wanted" noun="Target" other="References" rows={h.most_wanted} mono />
      </div>
    </>
  )
}

// HygieneBundle is /hygiene/<slug>: the screen of one bundle. A bundle the
// token may not read is not found, as every read: the API's detail says so.
function HygieneBundle({ slug }) {
  const q = useFetch(`${apiBase(slug)}/hygiene`)
  return (
    <View title={`Hygiene · ${slug}`}>
      <p className="lede">Where the mess of this bundle is — the counts, then by folder, by type and by writer.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="hyg-back">
        <Link to="/hygiene">All bundles</Link>
      </p>
      {q.error && <Failure error={q.error} onRetry={q.reload} />}
      {!q.error && !q.data && <Loading what={`the hygiene of ${slug}`} />}
      {q.data && <Summary slug={slug} h={q.data} at={q.at} onRefresh={q.reload} />}
    </View>
  )
}

// Hygiene is the screen: the bundles, then one bundle's.
export default function Hygiene({ route }) {
  const rest = route.slice('/hygiene'.length).replace(/^\//, '')
  const slug = rest ? rest.split('/')[0] : ''
  if (!slug) return <HygieneBundles />
  return <HygieneBundle key={slug} slug={decodeURIComponent(slug)} />
}
