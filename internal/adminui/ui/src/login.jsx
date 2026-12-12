import { useRef, useState } from 'react'
import { icon } from './icons.jsx'
import { api } from './api.js'
import { Alert, View } from './ui.jsx'

// The gate is the login: a user and a password, exchanged for a session in
// an HttpOnly cookie of this origin. The browser keeps nothing else — no
// token is pasted or stored. A 401 is one answer for an unknown login, a
// wrong password and a disabled user; a 429 says to wait.
function wordsFor(error) {
  if (error.status === 401) return 'The login or the password is wrong.'
  if (error.status === 429) return `Too many failed sign-ins. Try again in a minute${error.retryAfter ? ` — ${error.retryAfter} s` : ''}.`
  return error.detail
}

export function Login({ onSignedIn }) {
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const [show, setShow] = useState(false)
  const password = useRef(null)

  async function submit(event) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    setBusy(true)
    setError(null)
    try {
      await api.post('/api/admin/login', { login: form.get('login'), password: form.get('password') }, { session: false })
      onSignedIn()
    } catch (err) {
      setError(err)
      setBusy(false)
      // Back on the password: the person retypes it, and the alert is read.
      password.current.focus()
      password.current.select()
    }
  }

  return (
    <View title="Sign in" focus={false}>
      <p className="lede">Open your workspace on <strong>{window.location.host}</strong>.</p>
      <form className="gate-form" onSubmit={submit}>
        {error && (
          <Alert tone="danger">
            <p>{wordsFor(error)}</p>
          </Alert>
        )}
        <div className="field">
          <label htmlFor="login">Login</label>
          <input id="login" name="login" autoComplete="username" autoCapitalize="none" spellCheck="false" required autoFocus />
        </div>
        <div className="field">
          <label htmlFor="password">Password</label>
          <div className="password-row">
            <input id="password" name="password" type={show ? 'text' : 'password'} autoComplete="current-password" required ref={password} />
            <button type="button" className="btn btn-quiet" aria-label={show ? 'Hide password' : 'Show password'} onClick={() => setShow(!show)}>
              {icon(show ? 'hidden' : 'eye')}
            </button>
          </div>
        </div>
        <button type="submit" className="btn btn-primary" disabled={busy}>
          {busy ? 'Signing in…' : 'Sign in'}
        </button>
      </form>
      <p className="help">
        Need access? Ask your administrator to add you.
      </p>
      <details className="gate-help">
        <summary>Create your first account</summary>
        <p>Run this on the capsa host, then sign in here.</p>
        <code>capsa user add --login NAME</code>
      </details>
    </View>
  )
}
