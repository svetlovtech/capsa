import { useSyncExternalStore } from 'react'
import { inspecting, setInspect, subscribeInspect } from './inspect.js'
import './inspect.css'

// useInspect is the switch's state, as a page that counts a read reads it.
export function useInspect() {
  return useSyncExternalStore(subscribeInspect, inspecting, inspecting)
}

// InspectSwitch is the switch of a page that reads a concept or runs a
// search: «Inspect» — while it is on, the reads of this page are counted
// nowhere and leave no row — and the badge that says so while it is on. The
// label is the target, 24px at least by the base rule of styles.css.
export function InspectSwitch() {
  const on = useInspect()
  return (
    <>
      <label className="inspect-switch" title="Inspect: reads are not counted">
        <input type="checkbox" role="switch" checked={on} onChange={(e) => setInspect(e.target.checked)} />
        Inspect
      </label>
      {on && (
        <p className="chip inspect-badge" role="status">
          Inspect: reads are not counted
        </p>
      )}
    </>
  )
}
