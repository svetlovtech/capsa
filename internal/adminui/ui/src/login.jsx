import { useRef, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Alert, View } from './ui.jsx'

export function Login({ tokenMode, onToken, onSignedIn }) {
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const credential = useRef(null)

  async function submit(event) {
    event.preventDefault()
    if (busy) return
    const form = new FormData(event.currentTarget)
    setBusy(true)
    setError('')
    try {
      if (tokenMode) await onToken(form.get('token').trim())
      else {
        await api.post('/api/admin/login', { login: form.get('login'), password: form.get('password') }, { session: false })
        onSignedIn()
      }
    } catch (err) {
      let message = err.detail
      if (err.status === 401) message = tokenMode ? 'The server did not accept this token.' : 'Check your login and password.'
      if (err.status === 403 && tokenMode) message = 'This workspace requires a token with admin scope.'
      if (err.status === 429) message = err.retryAfter ? `Try again in ${err.retryAfter} seconds.` : 'Too many sign-in attempts. Please try again later.'
      setError(message)
      setBusy(false)
      credential.current?.focus()
      credential.current?.select()
    }
  }

  return <View title="Sign in" focus={false}>
    <p className="lede">{tokenMode ? 'Open this workspace with your admin token.' : 'Enter your credentials for this capsa instance.'}</p>
    <form className="gate-form" onSubmit={submit}>
      {error && <Alert tone="danger">{error}</Alert>}
      {tokenMode ? <div className="field">
        <label htmlFor="token">Admin token</label>
        <input id="token" name="token" type="password" autoComplete="off" spellCheck="false" required autoFocus ref={credential} />
      </div> : <>
        <div className="field"><label htmlFor="login">Login</label>
          <input id="login" name="login" autoComplete="username" autoCapitalize="none" spellCheck="false" required autoFocus /></div>
        <div className="field"><label htmlFor="password">Password</label>
          <input id="password" name="password" type="password" autoComplete="current-password" required ref={credential} /></div>
      </>}
      <button type="submit" className="btn btn-primary" disabled={busy}>{busy ? 'Signing in…' : 'Sign in'}{icon('arrow')}</button>
    </form>
    <details className="gate-help"><summary>{tokenMode ? 'How do I get an admin token?' : 'How do I create a login?'}</summary>
      <p>Run this command on the host.</p>
      <code>{tokenMode ? 'capsa token create --name admin --scopes admin' : 'capsa user add --login NAME'}</code>
    </details>
    {tokenMode && <p className="help">The token is held in memory until you sign out, reload or close this tab.</p>}
  </View>
}
