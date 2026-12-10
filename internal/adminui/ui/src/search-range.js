// The created range of the Search screen: two days, «Written from» and «to».
// Pure functions of the two controls' values, so that the node tests hold
// what the screen sends and what its caption says. A day is what a date input
// gives — YYYY-MM-DD — and it is the person's, a day of the browser's zone,
// as the `When` column reads a stamp: each leg goes as the first instant of
// its day, an RFC 3339 stamp with its offset. The server holds both bounds
// inclusive, so a «to» day goes as the next day's first instant — the day
// whole, its evening never cut off.

const DAY = /^(\d{4})-(\d{2})-(\d{2})$/
const pad = (n, width) => String(n).padStart(width, '0')

// nextDay is the day after a day, across the end of a month and of a year. A
// value that names no day is given back as it stands: the server refuses it
// and names the parameter.
export function nextDay(day) {
  const m = DAY.exec(day)
  if (!m) return day
  // Date.UTC reads a year under 100 as one of the 1900s: four hundred years —
  // a whole leap cycle — are added and taken back, so the calendar stands.
  const shift = Number(m[1]) < 100 ? 400 : 0
  const after = new Date(Date.UTC(Number(m[1]) + shift, Number(m[2]) - 1, Number(m[3])) + 86400000)
  return `${pad(after.getUTCFullYear() - shift, 4)}-${pad(after.getUTCMonth() + 1, 2)}-${pad(after.getUTCDate(), 2)}`
}

// dayStamp is a day's first instant in the browser's zone, as the route takes
// it: RFC 3339 with the zone's offset at that moment, Z at the zero meridian.
// A midnight the zone skips is its day's first hour; one it lives twice is
// the earlier. A value that names no day is given back as it stands: the
// server refuses it and names the parameter.
function dayStamp(day) {
  const m = DAY.exec(day)
  if (!m) return day
  // The year is set apart from the constructor, which reads one under 100 as
  // a year of the 1900s.
  const at = new Date(2000, 0)
  at.setFullYear(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
  const minutes = Math.abs(at.getTimezoneOffset())
  const zone = minutes === 0 ? 'Z' : `${at.getTimezoneOffset() < 0 ? '+' : '-'}${pad((minutes / 60) | 0, 2)}:${pad(minutes % 60, 2)}`
  const local = `${pad(at.getFullYear(), 4)}-${pad(at.getMonth() + 1, 2)}-${pad(at.getDate(), 2)}`
  return `${local}T${pad(at.getHours(), 2)}:${pad(at.getMinutes(), 2)}:${pad(at.getSeconds(), 2)}${zone}`
}

// rangeParams is what the route takes for the two days: a «from» as
// created_after, a «to» as the day after it; an empty day is that side open,
// and both empty send nothing. null when the «from» day is later than the
// «to» — refused on the screen, never asked. Two full dates compare as words.
export function rangeParams(from, to) {
  if (from && to && from > to) return null
  const out = {}
  if (from) out.created_after = dayStamp(from)
  if (to) out.created_before = dayStamp(nextDay(to))
  return out
}

// rangeWords names the range in the screen's words — the two days as they
// were chosen, never the day after the «to» — and says nothing without one.
export function rangeWords(from, to) {
  if (from && to) return from === to ? `written ${from}` : `written ${from} … ${to}`
  if (from) return `written from ${from}`
  if (to) return `written up to ${to}`
  return ''
}
