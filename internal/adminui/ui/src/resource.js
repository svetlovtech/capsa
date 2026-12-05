import { useEffect, useState } from 'react'
import { api } from './api.js'

// Reloads after an explicit refresh. Obsolete requests cannot replace newer results.
export function useRead(url, key = 0) {
  const [result, setResult] = useState(null)
  const [tick, setTick] = useState(0)
  useEffect(() => {
    if (!url) return
    let live = true
    api.get(url).then(
      (data) => live && setResult({ url, key, tick, data, error: null }),
      (error) => live && setResult({ url, key, tick, error, data: null }),
    )
    return () => { live = false }
  }, [url, key, tick])
  const current = url && result?.url === url && result.key === key && result.tick === tick ? result : { data: null, error: null }
  return { ...current, reload: () => setTick((n) => n + 1) }
}
