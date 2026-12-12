// The base at a glance, as pure functions over the rows the catalogue read —
// tried by `npm test`. Nothing is read here: the counts by type and by status
// and the folders as an outline are the listing's own.

const rowsOf = (rows) => (Array.isArray(rows) ? rows : [])

// countBy is how many rows stand under each name, the many first and then by
// the name; a row without a name is not counted.
export function countBy(rows, nameOf) {
  const counts = new Map()
  for (const row of rowsOf(rows)) {
    const name = nameOf(row)
    if (!name) continue
    counts.set(name, (counts.get(name) || 0) + 1)
  }
  return [...counts]
    .sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))
    .map(([name, count]) => ({ name, count }))
}

// A concept without a type is one under a dash, as a row of the catalogue says it.
export const byType = (rows) => countBy(rows, (c) => c.type || '—')

// byStatus takes the word of a status from the caller: the word is the reader's
// (statusWord), and a task's is its lifecycle.
export const byStatus = (rows, statusOf) => countBy(rows, (c) => statusOf(c.status, c.type))

// foldersOf is the folders directly under a prefix, a level at a time: a
// line carries the folder's name, its prefix under the base (the prefix
// asked and the name) and how many rows stand under it — a row of a folder
// below is counted in the folder above it. A concept standing in the prefix
// itself makes no folder, and a row outside it is not counted. The lines are
// in the order of their names.
export function foldersOf(rows, prefix = '') {
  const counts = new Map()
  for (const row of rowsOf(rows)) {
    const path = String(row.path ?? '')
    if (prefix && !path.startsWith(prefix)) continue
    const name = path.slice(prefix.length).split('/').slice(0, -1)[0]
    if (!name) continue
    counts.set(name, (counts.get(name) || 0) + 1)
  }
  return [...counts]
    .sort(([a], [b]) => (a < b ? -1 : 1))
    .map(([name, count]) => ({ name, prefix: `${prefix}${name}/`, count }))
}
