import { useEffect, useState } from 'react'
import { api } from './api.js'

// Switching log or refreshing the same list must not let a late read
// replace the new result. Keep the request identity alongside the answer.
export function useAdminList(url) {
  const [revision, setRevision] = useState(0)
  const [result, setResult] = useState(null)
  useEffect(() => {
    let current = true
    api.get(url).then(
      (data) => current && setResult({ url, revision, data }),
      (error) => current && setResult({ url, revision, error }),
    )
    return () => { current = false }
  }, [url, revision])
  const answer = result?.url === url && result.revision === revision ? result : {}
  return { ...answer, reload: () => setRevision((n) => n + 1) }
}

export function Timestamp({ value }) {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return <time dateTime={value} title={date.toISOString()}>{date.toLocaleString()}</time>
}
