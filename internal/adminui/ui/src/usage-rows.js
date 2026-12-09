// «Use of the models» on System — State: the table and the figures of its
// notes from the answer of /api/admin/usage?days=N and the lines /status
// gives of the providers. Pure functions of those two answers, so that the
// page writes none of their numbers itself and the node tests hold them.

// A line of the table is a role and a kind: what was asked of a model. The
// order is the block's.
export const USES = [
  { role: 'embeddings', kind: 'document', name: 'Embeddings — stored chunks' },
  { role: 'embeddings', kind: 'query', name: 'Embeddings — queries' },
  { role: 'rerank', kind: 'search', name: 'Reranker' },
]

// A role as a sentence names it, and the setting that names its price, in USD
// per million tokens. The console writes no setting: the way is the
// configuration.
export const ROLE = {
  embeddings: { said: 'the embeddings', setting: 'CAPSA_EMBEDDINGS_USD_PER_MTOK' },
  rerank: { said: 'the reranker', setting: 'CAPSA_RERANK_USD_PER_MTOK' },
}

// The windows the block asks — the route's `days` — and the one it asks first.
export const WINDOWS = [7, 30, 90]
export const FIRST_WINDOW = 30

const ZERO = { calls: 0, errors: 0, texts: 0, tokens: 0, no_usage: 0 }

const whole = new Intl.NumberFormat('en-US')
// A figure of a sum: an absent one is none.
const count = (n) => whole.format(Number.isFinite(n) ? n : 0)

const sumOf = (list, role, kind) => (Array.isArray(list) ? list.find((x) => x.role === role && x.kind === kind) : null) || ZERO

// names is what stands under a row's name: the model and the host of the
// period's rows, a line for each and each once, the newest first.
function names(rows, role, kind) {
  const out = []
  for (const r of Array.isArray(rows) ? rows : []) {
    if (r.role !== role || r.kind !== kind) continue
    const line = [r.model, r.host].filter(Boolean).join(' · ')
    if (line && !out.includes(line)) out.push(line)
  }
  return out
}

// configured says whether /status names a role's provider: a reranker by its
// name, the embeddings by true alone.
const configured = (status, role) => (role === 'rerank' ? Boolean(status?.reranker) : Boolean(status?.embeddings))

// table is the rows of the block: one for each role and kind the period has a
// row of, and one at zero for each whose provider is configured — a line at
// zero says that no call was made in the period.
export function table(view, status) {
  return USES.map((u) => {
    const lines = names(view?.rows, u.role, u.kind)
    return lines.length === 0 && !configured(status, u.role)
      ? null
      : {
          role: u.role,
          kind: u.kind,
          name: u.name,
          lines,
          today: sumOf(view?.today, u.role, u.kind),
          period: sumOf(view?.totals, u.role, u.kind),
        }
  }).filter(Boolean)
}

// roles is the table's roles, once each, in the table's order.
export const roles = (rows) => [...new Set(rows.map((r) => r.role))]

// priced says whether the operator named a role's price.
export const priced = (view, role) => typeof view?.prices?.[role] === 'number'

// unpriced is the roles of the table whose price is not set: their rows carry
// no estimate.
export const unpriced = (view, rows) => roles(rows).filter((role) => !priced(view, role))

// noUsage is the calls of the period whose answer reported no usage: they are
// counted and add no token — no number is guessed for them.
export const noUsage = (view) => (view?.totals || []).reduce((sum, x) => sum + (x.no_usage || 0), 0)

// calls is a sum's calls, its errors beside them and shown when they are not zero.
export const calls = (s) => `${count(s?.calls)}${s?.errors ? ` · ${count(s.errors)} ${s.errors === 1 ? 'error' : 'errors'}` : ''}`

export const texts = (s) => count(s?.texts)

export const tokens = (s) => count(s?.tokens)

// money is a price in USD, at least in cents: «0.02».
export const money = (n) => (Number.isFinite(n) ? n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 6 }) : '—')

// usd is an estimate in USD: the tokens at a price per million are small, so
// under a cent two digits are kept and under a dollar four. Absent is a dash:
// the row's role has no price.
export function usd(n) {
  if (typeof n !== 'number' || !Number.isFinite(n)) return '—'
  if (n === 0) return '$0'
  if (n < 0.01) return `$${Number(n.toPrecision(2)).toLocaleString('en-US', { maximumSignificantDigits: 2 })}`
  return `$${n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: n < 1 ? 4 : 2 })}`
}

// list joins two or three with «and»: the words of one sentence.
export const list = (parts) => (parts.length < 2 ? parts[0] : parts.length === 2 ? `${parts[0]} and ${parts[1]}` : `${parts.slice(0, -1).join(', ')} and ${parts.at(-1)}`)
