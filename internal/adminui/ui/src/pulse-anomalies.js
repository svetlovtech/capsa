// The days that stand out on Pulse (/pulse): one rule of arithmetic over the
// two listings the pulse already answers — the change feed by day and the
// searches by day — and the shape the block «Days that stand out» draws. No
// route, no statement and no setting: the page asks `GET /api/admin/pulse` once
// more, with a window of ANOMALY_DAYS, and judges what it answered.
//
// THE RULE. A day stands out when its count is at least MIN_COUNT and more than
// TIMES the mean of the same weekday in the WEEKS_BEFORE weeks before it — a
// week against the mean of the four before: the week is the rhythm of a team's
// work — a Monday is like a Monday, not like a Sunday —, and four weeks make a
// mean one busy week cannot carry alone. When the mean is 0 and the count is
// MIN_COUNT or more, the day stands out as «none the four weeks before».
// Nothing else is computed, named or claimed: no score, no probability, no
// rate — a count, a mean and the ratio, to one decimal.
//
// THE WINDOW. Four whole weeks and the week they judge: ANOMALY_DAYS. Only the
// last seven days are judged — a day before them has not four whole weeks
// under it in the window. A window shorter than ANOMALY_DAYS judges nothing: a
// mean of fewer weeks is another rule. A listing the walk cut — the window
// holds more rows than capsa read, and its days before `oldest` are not
// counted — is not judged either: a mean of days not counted whole is no mean.

export const ANOMALY_DAYS = 35
export const WEEKS_BEFORE = 4
const MIN_COUNT = 5
const TIMES = 3
const JUDGED_DAYS = 7

const one = (n) => Number(n.toFixed(1))
const none = []

// judge is the rule over one listing's days, oldest first — `{day, count}` a
// row, a day of the window among them, the empty days too. It answers the days
// that stand out, the newest first, at most seven; `judged` is false when the
// window is too short, and the list is empty then.
export function judge(days) {
  if (days.length < ANOMALY_DAYS) return { judged: false, rows: [] }
  const rows = []
  for (let i = days.length - JUDGED_DAYS; i < days.length; i++) {
    const d = days[i]
    if (d.count < MIN_COUNT) continue
    let sum = 0
    for (let week = 1; week <= WEEKS_BEFORE; week++) sum += days[i - 7 * week].count
    const mean = sum / WEEKS_BEFORE
    if (mean > 0 && d.count <= TIMES * mean) continue
    rows.push({ day: d.day, count: d.count, mean: mean ? one(mean) : 0, growth: mean ? one(d.count / mean) : null })
  }
  return { judged: true, rows: rows.reverse() }
}

// anomalies is the block's answer from the route's: the writes are a day's
// `total`, the misses a day's `empty`; `from` is the window's first day. A
// series whose walk was cut is named under `cut` and answers no day.
export function anomalies(answer) {
  const changes = answer?.changes
  const queries = answer?.queries
  const out = { days: ANOMALY_DAYS, weeks_before: WEEKS_BEFORE, from: null, judged: false, writes: none, misses: none, cut: { writes: false, misses: false } }
  const of = (listing, pick) => {
    const days = listing?.days || []
    if (!days.length) return { judged: false, rows: none, cut: Boolean(listing?.cut) }
    return { ...judge(days.map((d) => ({ day: d.day, count: pick(d) || 0 }))), cut: Boolean(listing?.cut) }
  }
  const writes = of(changes, (d) => d.total)
  const misses = of(queries, (d) => d.empty)
  out.from = changes?.days?.[0]?.day || queries?.days?.[0]?.day || null
  out.judged = writes.judged && misses.judged
  out.cut = { writes: writes.cut, misses: misses.cut }
  if (out.judged && !writes.cut) out.writes = writes.rows
  if (out.judged && !misses.cut) out.misses = misses.rows
  return out
}

const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

// dayWords is a day of the window in words: «Wed 17 Dec», in UTC as the days are.
export function dayWords(day) {
  const at = new Date(`${day}T00:00:00Z`)
  if (Number.isNaN(at.getTime())) return String(day)
  return `${WEEKDAYS[at.getUTCDay()]} ${at.getUTCDate()} ${MONTHS[at.getUTCMonth()]}`
}

// standOutWords is the line of one series: the days that stand out, the newest
// first — a count against its mean and the ratio, or «none the four weeks
// before» where the mean is 0; with none, that no day stands out; a series not
// judged says why.
export function standOutWords(name, rows, cut, what) {
  if (cut) return `${name} — not judged: the window holds more ${what} than capsa read`
  if (!rows.length) return `${name} — no day stands out against the four weeks before`
  return `${name} — ${rows
    .map((r) => (r.mean ? `${dayWords(r.day)}: ${r.count} against a mean of ${r.mean} (${r.growth}×)` : `${dayWords(r.day)}: ${r.count}, none the four weeks before`))
    .join('; ')}`
}
