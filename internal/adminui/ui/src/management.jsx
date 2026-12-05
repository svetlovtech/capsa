export function Timestamp({ value }) {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return <time dateTime={value} title={date.toISOString()}>{date.toLocaleString()}</time>
}
