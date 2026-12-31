import { useCallback, useEffect, useState } from 'react'
import { api } from './api.js'
import { Link } from './router.jsx'
import { newsOf, releaseURL, versionOf, waitSeconds, shortVersion } from './release.js'
import { Figure, When } from './ui.jsx'

// The release check on the console. The version is always said; a newer
// release is said once, where the eye goes — State's line and the shell's
// foot — and a failure is a quiet clause. No banner, no badge on every page,
// nothing pulses, and the page calls GitHub nowhere.

// useRelease is the one reader of the check. The shell holds it and gives it
// to State, so a check asked there moves the foot too. It reads once a mount
// and again on `read`; `check` asks one now and reads its answer back. The
// check is the installation's: without `admin` — a user's session — the two
// routes are never asked, and the running version alone is read.
export function useRelease(admin = true) {
  // answer: { data, at, error }. data is the route's answer or, when the
  // route said nothing, the running version alone, as `health`, read from
  // /healthz — to a session restricted to its bundles the route is refused
  // whole. error is a read that failed: the clause then names its status.
  const [answer, setAnswer] = useState({ data: null, at: null, error: null })
  // held: { until, at } — when a 429's Retry-After has passed, and the moment
  // of the ask. null when nothing holds the ask.
  const [held, setHeld] = useState(null)
  const [busy, setBusy] = useState(false)
  // asked: the line changed after «Check now».
  const [asked, setAsked] = useState(false)

  const read = useCallback(async () => {
    const at = Date.now()
    // The version, whoever is signed in: /healthz answers every peer.
    const health = async () => ({ current: (await api.get('/healthz')).version, state: 'health' })
    if (!admin) {
      let data = null
      try {
        data = await health()
      } catch {
        // Nothing answered: the foot says no version.
      }
      setAnswer({ data, at, error: null })
      return
    }
    let data = null
    let error = null
    try {
      data = await api.get('/api/admin/update')
    } catch (err) {
      // The version is always said: when the route answers nothing, /healthz names it.
      error = err.status === 403 ? null : err
      try {
        data = await health()
      } catch {
        // Neither answered: the foot says no version, and the clause names the route's status.
      }
    }
    setAnswer({ data, at, error })
  }, [admin])

  useEffect(() => {
    read()
  }, [read])

  useEffect(() => {
    if (!held) return
    const timer = setTimeout(() => setHeld(null), Math.max(0, held.until - Date.now()))
    return () => clearTimeout(timer)
  }, [held])

  // A check asked on a session that may not: nothing is sent, and the line stands.
  const check = useCallback(async () => {
    if (!admin || busy || (held && Date.now() < held.until)) return
    setBusy(true)
    // Whatever comes, the line is a status from the ask on: a live region is
    // read when it changes, not when it appears.
    setAsked(true)
    try {
      const data = await api.post('/api/admin/update/check')
      setAnswer({ data, at: Date.now(), error: null })
      setHeld(null)
    } catch (err) {
      // A 429 holds the ask. Any other answer — a check that failed — is read
      // back: the route then says `failed`.
      if (err.status === 429) setHeld({ until: Date.now() + waitSeconds(err.retryAfter) * 1000, at: Date.now() })
      else await read()
    }
    setBusy(false)
  }, [admin, busy, held, read])

  return { ...answer, held, busy, asked, read, check }
}

// CheckNow asks a check now. Held after a 429 it says «asked a minute ago»
// and does nothing until Retry-After has passed — the moment of the ask is in
// its title. It is never disabled: the focus on it stays.
function CheckNow({ release }) {
  const hold = release.held && Date.now() < release.held.until ? release.held : null
  const off = Boolean(hold || release.busy)
  return (
    <button
      type="button"
      className="btn btn-quiet btn-sm release-check"
      aria-disabled={off || undefined}
      title={hold ? new Date(hold.at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'long' }) : undefined}
      onClick={release.check}
    >
      {release.busy ? 'Checking…' : hold ? 'asked a minute ago' : 'Check now'}
    </button>
  )
}

// checked is the moment of the check as an age, when the answer has one.
function checked(update) {
  return update.checked_at && <> · checked <When at={update.checked_at} /></>
}

// ReleaseFigure is State's line: the running version as the figure — said
// short, as the rail's foot says it (shortVersion), the whole in its title,
// on one line — and under it, by the check's state — the news in the accent
// ink with the release and when it was checked, «the latest», a failure as a
// quiet clause, or nothing. After «Check now» the line is a status, read as
// one sentence.
export function ReleaseFigure({ release, version }) {
  const update = release?.data
  // A read that failed keeps the figure: the version the page already has,
  // the status and the way forward.
  if (release?.error) {
    const running = version || update?.current
    return (
      <Figure term="Release" value={`capsa ${shortVersion(running) || '—'}`} title={running}>
        <p className="release-note">
          The release was not read: capsa answered {release.error.status || 'nothing'}. Refresh reads it again.
        </p>
      </Figure>
    )
  }
  if (!update || update.state === 'health') return null
  const status = release.asked ? 'status' : undefined
  const news = newsOf(update)
  const url = news ? releaseURL(update.url) : null
  let line = null
  if (news) {
    line = (
      <p className="release-news" role={status}>
        <strong>{`${versionOf(update.latest)}\u00a0is out`}</strong>
        {url && (
          <>
            {' — '}
            <a href={url} target="_blank" rel="noopener noreferrer">
              the release
            </a>
          </>
        )}
        {checked(update)}
        <CheckNow release={release} />
      </p>
    )
  } else if (update.state === 'ok') {
    line = (
      <p className="release-note" role={status}>
        the latest
        {checked(update)}
        <CheckNow release={release} />
      </p>
    )
  } else if (update.state === 'failed') {
    line = (
      <p className="release-note" role={status}>
        GitHub was not reached at the last check
        {update.checked_at && (
          <>
            {' · '}
            <When at={update.checked_at} />
          </>
        )}
        <CheckNow release={release} />
      </p>
    )
  } else if (update.state === 'unchecked') {
    line = (
      <p className="release-note" role={status}>
        <CheckNow release={release} />
      </p>
    )
  }
  return (
    <Figure term="Release" value={`capsa ${shortVersion(update.current)}`} title={update.current} at={release.at}>
      {line}
    </Figure>
  )
}

// News is the sentence of a newer release, whole on a line: the way to State.
function News({ update }) {
  return <Link to="/state">{`${versionOf(update.latest)}\u00a0is out`}</Link>
}

// FootRelease is the foot's clause: the running version beside the one who is
// signed in and, when a newer release is out, the news instead — the way to
// State. Nothing else of the release is on every page. Under 760px the foot's
// line is not drawn (styles.css): BarNews says the news there.
export function FootRelease({ release }) {
  const update = release?.data
  if (!update) return null
  return (
    <>
      <span className="who-sep"> · </span>
      {newsOf(update) ? (
        <span className="who-news">
          <News update={update} />
        </span>
      ) : (
        <span className="who-version" title={update.current}>{`capsa\u00a0${shortVersion(update.current)}`}</span>
      )}
    </>
  )
}

// BarNews is the news in the top bar's row, on a narrow screen alone: there
// the foot has no line, and the bar of the rail stays one control in one row.
export function BarNews({ release }) {
  const update = release?.data
  if (!newsOf(update)) return null
  return (
    <p className="bar-news">
      <News update={update} />
    </p>
  )
}
