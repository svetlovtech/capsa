import { useState } from 'react'
import { api } from './api.js'
import { icon } from './icons.jsx'
import { useRead } from './resource.js'
import { Link } from './router.jsx'
import { Alert, Dialog, Failure, Loading, View } from './ui.jsx'

function BundleDialog({ bundle, onClose, onDone }) {
  const [error, setError] = useState(null)
  const [busy, setBusy] = useState(false)
  const [value, setValue] = useState('')
  const deleting = Boolean(bundle)
  async function submit(event) {
    event.preventDefault()
    if (busy || (deleting && value !== bundle.slug)) return
    const form = new FormData(event.currentTarget)
    setBusy(true)
    setError(null)
    try {
      if (deleting) {
        await api.delete('/api/admin/bundles/' + encodeURIComponent(bundle.slug))
        onDone('Deleted ' + bundle.slug + '.')
      } else {
        const created = await api.post('/api/admin/bundles', { slug: value.trim(), title: form.get('title').trim(), description: form.get('description').trim() })
        onDone('Created ' + created.slug + '.')
      }
    } catch (err) {
      setError(err)
      setBusy(false)
    }
  }
  return <Dialog title={deleting ? 'Delete bundle?' : 'New bundle'} onClose={() => { if (!busy) onClose() }}
    actions={<><button type="button" className="btn" disabled={busy} onClick={onClose}>Cancel</button>
      <button type="submit" form="bundle-edit" className={'btn ' + (deleting ? 'btn-danger' : 'btn-primary')} disabled={busy || (deleting ? value !== bundle.slug : !value.trim())}>
        {deleting ? 'Delete bundle' : 'Create bundle'}</button></>}>
    <form id="bundle-edit" onSubmit={submit}>
      {deleting && <p className="form-note">This permanently removes the bundle and its contents.</p>}
      <div className="field"><label htmlFor="bundle-slug">{deleting ? `Type ${bundle.slug} to confirm` : 'Bundle slug'}</label>
        <input id="bundle-slug" className="mono" required maxLength={100} autoFocus value={value} onChange={(e) => setValue(e.target.value)} /></div>
      {!deleting && <><div className="field"><label htmlFor="bundle-title">Title (optional)</label><input id="bundle-title" name="title" /></div>
        <div className="field"><label htmlFor="bundle-description">Description (optional)</label><input id="bundle-description" name="description" /></div></>}
      {error && <Failure error={error} />}
    </form>
  </Dialog>
}

export default function Bundles({ restricted }) {
  const list = useRead('/api/admin/bundles')
  const [dialog, setDialog] = useState(null)
  const [notice, setNotice] = useState('')
  const [filter, setFilter] = useState('')
  const term = filter.trim().toLowerCase()
  const rows = (list.data || []).filter(b => [b.slug, b.title, b.description].some(v => v?.toLowerCase().includes(term)))
  return <View title="Browse" actions={!restricted && <button className="btn btn-primary" type="button" onClick={() => setDialog('new')}>{icon('plus')}New bundle</button>}>
    <p className="lede">Open a bundle to read concepts, inspect their history or edit a file.</p>
    {notice && <Alert>{notice}</Alert>}
    <div className="filters"><label className="field">Find a bundle<input type="search" placeholder="Name or description" value={filter} onChange={e => setFilter(e.target.value)} /></label></div>
    {list.error && <Failure error={list.error} onRetry={list.reload} />}
    {!list.data && !list.error && <Loading what="bundles" />}
    {list.data && (rows.length ? <div className="table-wrap"><table className="table">
      <thead><tr><th scope="col">Bundle</th><th scope="col">Description</th><th scope="col" className="num">Concepts</th><th scope="col" className="num">Chunks</th>{!restricted && <th scope="col">Manage</th>}</tr></thead>
      <tbody>{rows.map(b => <tr key={b.slug}>
        <td><Link to={'/browse/' + encodeURIComponent(b.slug)} className="bundle-link"><span className="folder-tile">{icon('folder')}</span>{b.slug}</Link></td>
        <td>{[b.title, b.description].filter(Boolean).join(' · ') || '—'}</td><td className="num">{b.concepts}</td><td className="num">{b.chunks}</td>
        {!restricted && <td><button type="button" className="btn btn-quiet btn-sm" aria-label={'Delete ' + b.slug} onClick={() => setDialog(b)}>Delete</button></td>}
      </tr>)}</tbody></table></div> : <p className="state">{term ? 'No bundles match your filter.' : 'No bundles in this workspace yet.'}</p>)}
    {dialog && <BundleDialog bundle={dialog === 'new' ? null : dialog} onClose={() => setDialog(null)} onDone={message => {
      setDialog(null); setNotice(message); setFilter(''); list.reload()
    }} />}
  </View>
}
