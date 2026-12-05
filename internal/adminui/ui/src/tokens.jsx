import { useRef, useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { Timestamp } from './management.jsx'
import { useRead as useAdminList } from './resource.js'
import { Dialog, Failure, Loading, View } from './ui.jsx'

const scopes = [
  ['read', 'Read knowledge'],
  ['write', 'Write knowledge and episodes'],
  ['skills', 'Write skills'],
  ['admin', 'Use the admin API'],
]

function CreateToken({ bundles, onClose, onCreated }) {
  const [name, setName] = useState('')
  const [grants, setGrants] = useState(['read'])
  const [restricted, setRestricted] = useState(false)
  const [selected, setSelected] = useState([])
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const canCreate = name.trim() && grants.length && (!restricted || selected.length)
  function toggle(setter, item) {
    setter((previous) => previous.includes(item) ? previous.filter((s) => s !== item) : [...previous, item])
  }
  async function create(event) {
    event.preventDefault()
    if (!canCreate || busy) return
    setBusy(true)
    setError(null)
    try {
      const minted = await api.post('/api/admin/tokens', {
        name: name.trim(), scopes: grants, bundles: restricted ? selected : [],
      })
      onCreated(minted)
    } catch (err) {
      setError(err)
      setBusy(false)
    }
  }
  return (
    <Dialog title="Create token" onClose={() => { if (!busy) onClose() }} actions={
      <>
        <button type="button" className="btn btn-quiet" disabled={busy} onClick={onClose}>Cancel</button>
        <button type="submit" form="issue-token" className="btn btn-primary" disabled={busy || !canCreate}>
          {busy ? 'Creating…' : 'Create token'}
        </button>
      </>
    }>
      <form id="issue-token" className="gate-form" onSubmit={create}>
        <div className="field">
          <label htmlFor="token-name">Token name</label>
          <input id="token-name" value={name} maxLength={100} required autoFocus autoComplete="off"
            placeholder="e.g. search-agent" onChange={(event) => setName(event.target.value)} />
        </div>
        <fieldset className="fields">
          <legend>Scopes</legend>
          {scopes.map(([scope, description]) => (
            <label key={scope} className="check">
              <input type="checkbox" value={scope} checked={grants.includes(scope)} onChange={() => toggle(setGrants, scope)} />
              <span><strong className="mono">{scope}</strong> · {description}</span>
            </label>
          ))}
        </fieldset>
        <fieldset className="fields">
          <legend>Bundle access</legend>
          <label className="check">
            <input type="radio" name="bundle-access" checked={!restricted} onChange={() => setRestricted(false)} />
            All bundles
          </label>
          <label className="check">
            <input type="radio" name="bundle-access" checked={restricted} onChange={() => setRestricted(true)} />
            Selected bundles
          </label>
        </fieldset>
        {restricted && (
          <fieldset className="fields">
            <legend>Select at least one bundle</legend>
            {bundles.error && <Failure error={bundles.error} onRetry={bundles.reload} />}
            {!bundles.data && !bundles.error && <Loading what="bundles" />}
            {bundles.data?.length === 0 && <p className="help">Create a bundle in Browse to issue a restricted token.</p>}
            {bundles.data?.map((bundle) => (
              <label key={bundle.id} className="check">
                <input type="checkbox" checked={selected.includes(bundle.slug)} onChange={() => toggle(setSelected, bundle.slug)} />
                {bundle.slug}
              </label>
            ))}
          </fieldset>
        )}
        {error && <Failure error={error} />}
      </form>
    </Dialog>
  )
}

function IssuedToken({ token, onClose }) {
  const input = useRef(null)
  const [message, setMessage] = useState('')
  async function copy() {
    try {
      await navigator.clipboard.writeText(token.token)
      setMessage('Copied to clipboard.')
    } catch {
      input.current?.focus()
      input.current?.select()
      setMessage('Token selected. Use your browser’s Copy command.')
    }
  }
  return (
    <Dialog title={`Token created: ${token.name}`} onClose={onClose} actions={
      <>
        <button type="button" className="btn btn-quiet" onClick={copy}>Copy token</button>
        <button type="button" className="btn btn-primary" onClick={onClose}>I’ve saved it</button>
      </>
    }>
      <div className="field">
        <label htmlFor="issued-secret">Bearer token</label>
        <input id="issued-secret" className="mono" ref={input} value={token.token} readOnly
          autoComplete="off" spellCheck="false" aria-describedby="secret-help" />
        <p id="secret-help" className="help">Save this value now. It is shown only once.</p>
      </div>
      <p role="status">{message}</p>
    </Dialog>
  )
}

function RevokeToken({ token, onClose, onRevoked }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  async function revoke() {
    if (busy) return
    setBusy(true)
    setError(null)
    try {
      await api.delete(`/api/admin/tokens/${encodeURIComponent(token.id)}`)
      onRevoked()
    } catch (err) {
      setError(err)
      setBusy(false)
    }
  }
  return (
    <Dialog title={`Revoke ${token.name}?`} onClose={() => { if (!busy) onClose() }} actions={
      <>
        <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy} autoFocus>Cancel</button>
        <button type="button" className="btn btn-danger" onClick={revoke} disabled={busy}>{busy ? 'Revoking…' : 'Revoke token'}</button>
      </>
    }>
      <p>Agents using this token will lose access immediately.</p>
      {error && <Failure error={error} />}
    </Dialog>
  )
}

function TokenTable({ rows, bundles, onRevoke }) {
  const slugs = new Map(bundles?.map((bundle) => [bundle.id, bundle.slug]))
  return (
    <div className="table-wrap">
      <table className="table">
        <thead><tr>
          <th scope="col">Token</th><th scope="col">Scopes</th><th scope="col">Bundles</th>
          <th scope="col">Created</th><th scope="col">Last used</th><th scope="col">Status</th><th scope="col">Action</th>
        </tr></thead>
        <tbody>{rows.map((token) => (
          <tr key={token.id}>
            <td><strong>{token.name}</strong><br /><code>{token.prefix}</code></td>
            <td className="mono">{token.scopes.join(', ')}</td>
            <td>{token.bundle_ids?.length ? token.bundle_ids.map((id) => slugs.get(id) || id).join(', ') : 'All bundles'}</td>
            <td><Timestamp value={token.created_at} /></td>
            <td>{token.last_used_at ? <Timestamp value={token.last_used_at} /> : 'Never'}</td>
            <td>{token.revoked_at
              ? <><span className="chip">Revoked</span><br /><Timestamp value={token.revoked_at} /></>
              : <span className="chip chip-ok">Active</span>}</td>
            <td>{token.revoked_at ? '—' : <button type="button" className="btn btn-quiet btn-sm"
              onClick={() => onRevoke(token)} aria-label={`Revoke ${token.name}`}>Revoke</button>}</td>
          </tr>
        ))}</tbody>
      </table>
    </div>
  )
}

export default function TokensScreen() {
  const tokens = useAdminList('/api/admin/tokens')
  const bundles = useAdminList('/api/admin/bundles')
  const [dialog, setDialog] = useState(null)
  const [notice, setNotice] = useState('')
  const createButton = useRef(null)
  function close() {
    setDialog(null)
  }
  const rows = tokens.data?.tokens || []
  return (
    <View title="Tokens">
      <p className="lede">Control which operations agents can run and which bundles they can access.</p>
      <div className="btn-row">
        <button type="button" className="btn btn-primary" ref={createButton} onClick={() => { setNotice(''); setDialog({ kind: 'create' }) }}>Create token</button>
        <button type="button" className="btn btn-quiet" onClick={() => { tokens.reload(); bundles.reload() }}>{icon('refresh')}Refresh</button>
      </div>
      {notice && <p role="status">{notice}</p>}
      <h2>Issued tokens</h2>
      {tokens.error && <Failure error={tokens.error} onRetry={tokens.reload} />}
      {!tokens.data && !tokens.error && <Loading what="issued tokens" />}
      {tokens.data && (rows.length ? <TokenTable rows={rows} bundles={bundles.data} onRevoke={(token) => setDialog({ kind: 'revoke', token })} />
        : <p className="state">No tokens yet. Create one to give an agent access.</p>)}
      {dialog?.kind === 'create' && <CreateToken bundles={bundles} onClose={close} onCreated={(token) => {
        setDialog({ kind: 'issued', token })
        tokens.reload()
      }} />}
      {dialog?.kind === 'issued' && <IssuedToken token={dialog.token} onClose={() => { close(); createButton.current?.focus() }} />}
      {dialog?.kind === 'revoke' && <RevokeToken token={dialog.token} onClose={close} onRevoked={() => {
        setNotice(`Revoked ${dialog.token.name}.`)
        close()
        tokens.reload()
        createButton.current?.focus()
      }} />}
    </View>
  )
}
