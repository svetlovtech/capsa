// Memory, Hygiene (/hygiene, /hygiene/<slug>): where the mess of a bundle is.
// - /hygiene: one row a bundle the token may read — the slug, its concepts and
//   the signals that say a mess at a glance (islands, unknown keys, giants,
//   missing targets) and the lint's errors and warnings.
//   A bundle with nothing to clean reads clean; the row opens its screen.
// - /hygiene/<slug>: the counts as figures, each with its reason under it;
//   the same counts by folder, by type and by writer — a row's counts beside
//   its concepts, so the share is read, and a folder's or a type's row a way
//   to the catalogue filtered as the row names it; the unknown keys most used
//   and the five most wanted missing targets; then the lint's findings — the
//   report read once, fifty rows a page on the page, a filter by rule, every
//   row a way to its concept — and the safe fixes in one button, behind the
//   console's confirm.
// A finding's message is the linter's own: it may quote a key, a heading or
// a link target of the concept. Every string of the API is a text node.
import { useEffect, useState } from 'react'
import { api } from './api.js'
import { holds, levelOn, notGiven } from './access.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Alert, Dialog, Failure, Figure, Loading, View, When } from './ui.jsx'
import { MEMORY_SCREENS, ScreenSwitch } from './switcher.jsx'
import HygieneDuplicates from './hygiene-duplicates.jsx'
import './hygiene.css'

const enc = encodeURIComponent
const encPath = (p) => String(p || '').split('/').map(enc).join('/')
const apiBase = (slug) => `/api/admin/bundles/${enc(slug)}`
const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')
const ROOT = '.'
// KIBYTES is the lint's GiantBodyBytes (okf/lint.go): the body over which a
// concept is a giant.
const GIANT_KIB = 32
// FINDINGS_PAGE is how many findings a page holds. The report is read once;
// the pages are cut from it here.
const FINDINGS_PAGE = 50
// FIXED_SHOWN is how many of the paths a run of the safe fixes changed are
// named under the figures: the rest is a count.
const FIXED_SHOWN = 12
// BROKEN_LINK is the rule of a link whose target is not in the bundle — one
// finding a link, where the hygiene counts the targets.
const BROKEN_LINK = 'OKF-I007'
// SEVERITIES ranks a severity: errors first, in the filter and nowhere else.
const SEVERITIES = ['error', 'warning', 'info']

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
// of the list is zero and the lint's errors and warnings too.
function clean(h) {
  const zero = (n) => !n
  return SIGNALS.every(([key]) => zero(h[key])) && LINT.every(([key]) => zero(h[key]))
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
const AFTER = 1 + SIGNALS.length + LINT.length
const BESIDE = SIGNALS.length + LINT.length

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
      <td className="num" data-label="Concepts">
        {count(h.concepts)}
      </td>
      {clean(h) ? (
        <td colSpan={BESIDE}>Nothing to clean</td>
      ) : (
        <>
          {SIGNALS.map(([key, name]) => (
            <Signal key={key} n={h[key]} name={name} />
          ))}
          {LINT.map(([key, name]) => (
            <Signal key={key} n={h[key]} name={name} />
          ))}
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
      <p className="lede">Find bundles with missing links, stale notes or other issues.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      {q.error && <Failure error={q.error} onRetry={q.reload} />}
      {!q.error && !q.data && <Loading what="the bundles' hygiene" />}
      {q.data && q.data.length === 0 && (
        <p className="state">No bundle to read yet. One is made behind a token that may — through memory_store, or the admin API&apos;s POST /bundles.</p>
      )}
      {q.data && q.data.length > 0 && (
        <>
          <Toolbar at={q.at} onRefresh={q.reload} />
          <div className="table-wrap hyg-cards">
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
            A row opens the bundle&apos;s screen: the counts by folder, by type and by writer, then the lint&apos;s findings — a way to each concept, and the safe fixes in one button.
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
// is not the meaning, the digit is. The cell carries its column's name: on a
// phone a row is a card and the name stands over the digit (hygiene.css).
function Signal({ n, name }) {
  return (
    <td className="num" data-label={name}>
      <span className={n ? undefined : 'hyg-zero'}>{count(n)}</span>
    </td>
  )
}

// Count is a row's count of one signal beside its share of the row's
// concepts: a folder of 176 concepts with 156 islands reads its 89 %.
function Count({ n, of, name }) {
  return (
    <td className="num hyg-pair" data-label={name}>
      <span className={n ? undefined : 'hyg-zero'}>{count(n)}</span>
      {n > 0 && of > 0 && <span className="hyg-share">{Math.round((100 * n) / of)} %</span>}
    </td>
  )
}

// GroupTable is one of the three tables — by folder, by type, by writer — the
// rows in the API's order: the most concepts first, ten at most. The row's key
// is a way to the catalogue where the catalogue has the row's filter (link
// gives the route, or null): a folder names the prefix, a type its type. A
// writer has none — no route names one.
function GroupTable({ title, noun, rows, link }) {
  return (
    <section className="hyg-section">
      <h2>{title}</h2>
      {!rows?.length ? (
        <p className="state">Nothing to clean.</p>
      ) : (
        <div className="table-wrap hyg-cards">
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
              {rows.map((r) => {
                const to = link ? link(r.key) : null
                return (
                  <tr key={r.key}>
                    <td className="hyg-key">{to ? <Link to={to}>{r.key === ROOT ? '(root)' : r.key}</Link> : r.key}</td>
                    <td className="num" data-label="Concepts">
                      {count(r.concepts)}
                    </td>
                    {GROUPS.map(([key, name]) => (
                      <Count key={key} n={r[key]} of={r.concepts} name={name} />
                    ))}
                  </tr>
                )
              })}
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
              What {count(h.dangling_links)} links point at and nobody has written yet{h.missing_targets ? ' — the most wanted are below' : ''}.
            </p>
          </Figure>
          <Figure term="Supersession loops" value={count(h.supersession_loops)} at={at}>
            <p>Deprecated concepts whose chain of successors closes on itself and reaches no current concept — each concept of a loop is counted.</p>
          </Figure>
          <Figure term="Links to the deprecated" value={count(h.links_to_deprecated)} at={at}>
            <p>Links and mapped fields of current concepts that point at a deprecated one: an edge that still stands, counted a finding each.</p>
          </Figure>
        </dl>
        <p className="hyg-lint">
          The lint: {count(h.errors)} {h.errors === 1 ? 'error' : 'errors'}, {count(h.warnings)} {h.warnings === 1 ? 'warning' : 'warnings'}, {count(h.infos)} {h.infos === 1 ? 'info' : 'infos'} — the findings are below, a way to each concept; the same report is read at{' '}
          <code>capsa lint --slug {slug}</code> or <code>okf_lint</code>.
        </p>
        {/* The page of duplicates — the pairs of near documents, the heaviest first — is a page of this screen: one
          way in, and no figure beside it (the summary is okf.HygieneSummary's). */}
        <p className="hyg-back">
          <Link to={`/hygiene/${enc(slug)}/duplicates`}>Duplicates</Link>
        </p>
      </section>
      {/* A row opens the catalogue as the row names it: a folder is the prefix
          of its concepts, a type the type's filter. The root has no prefix to
          name — its concepts are the paths without a folder — and opens the
          catalogue whole. */}
      <GroupTable
        title="By folder"
        noun="Folder"
        rows={h.by_folder}
        link={(key) => (key === ROOT ? catalogue : `${catalogue}?${new URLSearchParams({ prefix: `${key}/` })}`)}
      />
      <GroupTable title="By type" noun="Type" rows={h.by_type} link={(key) => `${catalogue}?${new URLSearchParams({ type: key })}`} />
      <GroupTable title="By writer" noun="Writer" rows={h.by_writer} link={null} />
      <div className="hyg-pairs">
        <PairTable title="Unknown keys most used" noun="Key" other="Concepts" rows={h.keys} />
        <PairTable title="Missing targets most wanted" noun="Target" other="References" rows={h.most_wanted} mono />
      </div>
      {h.missing_targets > 0 && (
        <p className="help">
          The list above counts the targets; the findings of rule <span className="mono">{BROKEN_LINK}</span> below name each link whose target is not in the bundle.
        </p>
      )}
    </>
  )
}

// ruleOptions is the filter's list: each rule the report holds, once, with
// its severity and how many of its findings there are — the severities
// grouped, errors first, a group by its most findings. «All» is the select's
// own first option.
function ruleOptions(findings) {
  const byRule = new Map()
  for (const f of findings) {
    const r = byRule.get(f.rule) || { rule: f.rule, severity: f.severity, n: 0 }
    r.n += 1
    byRule.set(f.rule, r)
  }
  const rank = (s) => (SEVERITIES.includes(s) ? SEVERITIES.indexOf(s) : SEVERITIES.length)
  return [...byRule.values()].sort((a, b) => rank(a.severity) - rank(b.severity) || b.n - a.n || a.rule.localeCompare(b.rule))
}

// Findings is the lint's report under the tables: the lint's own counts, the
// button of the safe fixes, a filter by rule and FINDINGS_PAGE rows a page,
// cut on the page from the one read. A row's path opens the concept in the
// catalogue. No other fix is made from here: a finding without one is a way
// to its concept and nothing more. The safe fixes are a write: offered to a
// session that holds `write` on the bundle, never asked of another.
function Findings({ slug, report, onFixed, mayWrite }) {
  const catalogue = `/browse/${enc(slug)}`
  const [rule, setRule] = useState('')
  const [page, setPage] = useState(0)
  const [asking, setAsking] = useState(false)
  const findings = Array.isArray(report.findings) ? report.findings : []
  const options = ruleOptions(findings)
  const shown = rule ? findings.filter((f) => f.rule === rule) : findings
  const pages = Math.max(1, Math.ceil(shown.length / FINDINGS_PAGE))
  // A report read again may hold fewer pages: the page stays the last one.
  const current = Math.min(page, pages - 1)
  const rows = shown.slice(current * FINDINGS_PAGE, (current + 1) * FINDINGS_PAGE)
  const fixable = findings.filter((f) => f.fix).length
  return (
    <section className="hyg-section hyg-findings" aria-labelledby="hyg-findings-title">
      <div className="hyg-toolbar">
        <h2 id="hyg-findings-title">The findings</h2>
        {fixable > 0 && mayWrite && (
          <button type="button" className="btn btn-primary" onClick={() => setAsking(true)}>
            {fixable} {fixable === 1 ? 'finding carries' : 'findings carry'} a fix — apply {fixable === 1 ? 'it' : 'them'}
          </button>
        )}
      </div>
      {fixable > 0 && !mayWrite && (
        <p className="state">
          {fixable} {fixable === 1 ? 'finding carries' : 'findings carry'} a fix. The safe fixes are applied by a member who may write in this bundle, or by an
          administrator.
        </p>
      )}
      {findings.length === 0 ? (
        <p className="state">Nothing to clean.</p>
      ) : (
        <>
          <p className="state">
            {count(findings.length)} findings · {count(report.errors)} errors · {count(report.warnings)} warnings · {count(report.infos)} infos
          </p>
          <div className="filters">
            <label htmlFor="hyg-rule">
              Rule
              <select
                id="hyg-rule"
                value={rule}
                onChange={(e) => {
                  setRule(e.target.value)
                  setPage(0)
                }}
              >
                <option value="">all · {count(findings.length)}</option>
                {options.map((o) => (
                  <option key={o.rule} value={o.rule}>
                    {o.rule} · {o.severity} · {count(o.n)}
                  </option>
                ))}
              </select>
            </label>
          </div>
          <div className="table-wrap hyg-cards">
            <table className="table">
              <thead>
                <tr>
                  <th>Severity</th>
                  <th>Rule</th>
                  <th>Path</th>
                  <th className="num">Line</th>
                  <th>Message</th>
                  <th>Fix</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((f, i) => (
                  <tr key={i}>
                    <td className="hyg-sev" data-label="Severity">
                      {f.severity}
                    </td>
                    <td className="mono hyg-rule" data-label="Rule">
                      {f.rule}
                    </td>
                    <td className="hyg-key" data-label="Path">
                      {f.path ? <Link to={`${catalogue}/${encPath(f.path)}`}>{f.path}</Link> : '(the bundle)'}
                    </td>
                    <td className="num" data-label="Line">
                      {f.line || '—'}
                    </td>
                    <td className="hyg-msg" data-label="Message">
                      {f.message}
                    </td>
                    <td className="hyg-fix" data-label="Fix">
                      {f.fix || '—'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {pages > 1 && (
            <div className="hyg-toolbar">
              <p className="state">
                {current * FINDINGS_PAGE + 1}–{current * FINDINGS_PAGE + rows.length} of {count(shown.length)}
              </p>
              <p className="hyg-pager">
                <button type="button" className="btn btn-quiet" disabled={current === 0} onClick={() => setPage(current - 1)}>
                  Previous {FINDINGS_PAGE}
                </button>
                <button type="button" className="btn btn-quiet" disabled={current >= pages - 1} onClick={() => setPage(current + 1)}>
                  Next {FINDINGS_PAGE}
                </button>
              </p>
            </div>
          )}
        </>
      )}
      {asking && (
        <FixDialog
          slug={slug}
          n={fixable}
          onClose={(failed) => {
            setAsking(false)
            // A run that failed may have written the concepts before the
            // refused one: the screen is read again.
            if (failed) onFixed(null)
          }}
          onFixed={onFixed}
        />
      )}
    </section>
  )
}

// FixDialog is the console's confirm of the safe fixes: what apply does and
// the two ways out, the safe one focused. A failure stays in the dialog with
// the API's detail; a 403 or a 404 wrote nothing.
function FixDialog({ slug, n, onClose, onFixed }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const close = () => onClose(error)
  const apply = async () => {
    setBusy(true)
    setError(null)
    try {
      onFixed(await api.post(`${apiBase(slug)}/lint/fix`, { apply: true }))
    } catch (err) {
      setError(err)
    } finally {
      setBusy(false)
    }
  }
  const one = n === 1
  return (
    <Dialog
      title={`Apply the safe fixes to ${slug}?`}
      onClose={close}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={close} autoFocus disabled={busy}>
            Not now
          </button>
          <button type="button" className="btn btn-primary" onClick={apply} disabled={busy}>
            {busy ? 'Applying…' : `Apply ${count(n)} ${one ? 'fix' : 'fixes'}`}
          </button>
        </>
      }
    >
      <p>
        {count(n)} {one ? 'finding carries' : 'findings carry'} a fix the linter can make. Each fixed concept is stored as a new version, as the editor stores one; the replaced {one ? 'version stays' : 'versions stay'} in the history. This bundle is read again afterwards.
      </p>
      {error && (
        <Failure error={error} onRetry={apply}>
          {error.status === 403 && <p>This sign-in may not write that bundle. Nothing changed.</p>}
          {error.status === 404 && <p>The bundle is gone already — another session deleted it.</p>}
        </Failure>
      )}
    </Dialog>
  )
}

// Fixed is what a run of the safe fixes answers: the concepts it changed, a
// way to each.
function Fixed({ slug, fixed }) {
  const n = fixed.length
  return (
    <Alert tone="info">
      <p>{n === 0 ? 'The safe fixes changed nothing.' : `The safe fixes are applied to ${count(n)} ${n === 1 ? 'concept' : 'concepts'}, each a new version. The hygiene and the findings are read again.`}</p>
      {n > 0 && (
        <p className="hyg-paths">
          {fixed.slice(0, FIXED_SHOWN).map((f, i) => (
            <span key={f.path}>
              {i > 0 && ', '}
              <Link to={`/browse/${enc(slug)}/${encPath(f.path)}`}>{f.path}</Link>
            </span>
          ))}
          {n > FIXED_SHOWN && ` — and ${count(n - FIXED_SHOWN)} more`}
        </p>
      )}
    </Alert>
  )
}

// HygieneBundle is /hygiene/<slug>: the screen of one bundle — its hygiene
// and its lint, read once each and together; a run of the safe fixes reads
// both again. A bundle the token may not read is not found, as every read:
// the API's detail says so — once, the hygiene's: the findings' read is
// told only beside a hygiene that was read.
function HygieneBundle({ slug, mayWrite }) {
  const q = useFetch(`${apiBase(slug)}/hygiene`)
  const lint = useFetch(`${apiBase(slug)}/lint`)
  const [fixed, setFixed] = useState(null)
  const refreshBoth = () => {
    q.reload()
    lint.reload()
  }
  const applied = (answer) => {
    setFixed(answer?.fixes ?? null)
    refreshBoth()
  }
  return (
    <View title={`Hygiene · ${slug}`}>
      <p className="lede">Review issues by folder, type and author, then inspect the lint results.</p>
      <ScreenSwitch screens={MEMORY_SCREENS} />
      <p className="hyg-back">
        <Link to="/hygiene">All bundles</Link>
      </p>
      {fixed && <Fixed slug={slug} fixed={fixed} />}
      {q.error && <Failure error={q.error} onRetry={refreshBoth} />}
      {!q.error && !q.data && <Loading what={`the hygiene of ${slug}`} />}
      {q.data && <Summary slug={slug} h={q.data} at={q.at} onRefresh={refreshBoth} />}
      {q.data && lint.error && <Failure error={lint.error} onRetry={lint.reload} />}
      {q.data && !lint.error && !lint.data && <Loading what="the lint of the bundle" />}
      {q.data && lint.data && <Findings slug={slug} report={lint.data} onFixed={applied} mayWrite={mayWrite} />}
    </View>
  )
}

// Hygiene is the screen: the bundles, then one bundle's.
export default function Hygiene({ route, me }) {
  const rest = route.slice('/hygiene'.length).replace(/^\//, '')
  const slug = rest ? rest.split('/')[0] : ''
  if (!slug) return <HygieneBundles />
  const name = decodeURIComponent(slug)
  // A base the session is not given is never asked: the line says so, with
  // the way back (docs/roles.md).
  if (levelOn(me, name) === null)
    return (
      <View title={`Hygiene · ${name}`}>
        <ScreenSwitch screens={MEMORY_SCREENS} />
        <p className="state" role="status">
          {notGiven(name)} <Link to="/hygiene">All bundles</Link>.
        </p>
      </View>
    )
  // The rest's second segment names a page of this screen: the duplicates of the base, drawn instead of the
  // bundle's summary. The page reads its own class — the `lint` group at read (hygiene-duplicates.jsx).
  if (rest.split('/')[1] === 'duplicates') return <HygieneDuplicates slug={name} me={me} />
  return <HygieneBundle key={slug} slug={name} mayWrite={holds(me, name, 'write')} />
}
