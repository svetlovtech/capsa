import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from './api.js'
import { manifestOf } from './bundle-manifest.js'
import { icon } from './icons.jsx'
import { Link } from './router.jsx'
import { Alert, Dialog, Failure, Loading, Panes, View, When } from './ui.jsx'
import { SYSTEM_SCREENS, ScreenSwitch } from './switcher.jsx'
import { SECRET_HELP, WEBHOOK_HELP, maySetWebhook, mintWebhook, refusedWebhook, setBody, stateWords, webhookOf } from './tokens-data.js'
import './browse.css'
import './tokens.css'

// Tokens and bundles. A token is an agent's bearer — with the login, never a
// person's way in — minted once and revoked behind one question; a bundle is
// made here and deleted behind one question. This is the owner's desk.
//
// What is asked: /api/admin/tokens and /api/admin/bundles, once a mount and
// on a refresh — two routes, each one request, each a whole list — and
// /api/admin/me once a mount, for the one control that is an administrator's
// alone (a token's webhook). A minted token's plaintext lives in one dialog's
// memory alone: it is dropped when the dialog closes, it cannot be opened
// again, and nothing of it — no token, no session id, no webhook's secret —
// reaches a storage of the browser. A bundle's manifest is shown from the
// listing and never changed: the file is the way.

// The three scopes in the order the form lists them, each with what it
// opens — the words of the store's constants.
const SCOPES = [
  { name: 'read', help: 'memory_search, memory_get, memory_list' },
  { name: 'write', help: 'memory_store, memory_edit, memory_deprecate, and the task tools' },
  { name: 'admin', help: 'the admin API: tokens, bundles, logs' },
]

// The presets above the scopes: the least scope a token needs is one choice,
// and the checkboxes follow it. A checkbox set by hand leaves the choice — the
// preset is read back from the checkboxes, and any other set is «custom».
const PRESETS = [
  { name: 'reads only', scopes: ['read'] },
  { name: 'reads and writes', scopes: ['read', 'write'] },
  { name: 'custom', scopes: null },
]

// The tool groups a token may hold as its own — the service's TokenGroups,
// the screen's constant: no route lists the installation's groups. The API
// answers them at the minting as `tools` and in the listing as `tool_groups`;
// absent, the token has the server's own.
const TOOL_GROUPS = ['memory', 'tasks', 'lint', 'core', 'literal']

// split reads a comma-separated field: trimmed, the empty names dropped.
const split = (text) =>
  text
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)

// ownOrServer names a token's tool groups, or the server's when it has none.
const ownOrServer = (groups) => (groups ?? []).join(', ') || 'the server’s own'

const enc = encodeURIComponent

const count = (n) => (typeof n === 'number' ? n.toLocaleString('en-US') : '—')

// ordered is a token's scopes in the form's order: the API keeps them sorted
// by name, and a row reads as the form it was minted from.
function ordered(scopes) {
  const known = SCOPES.map((s) => s.name)
  return [...(scopes ?? [])].sort((a, b) => (known.includes(a) ? known.indexOf(a) : SCOPES.length) - (known.includes(b) ? known.indexOf(b) : SCOPES.length))
}

// LastUsed is «never» for a token no request carried, and the age of the last
// one some request did — the stamp in its title.
function LastUsed({ at }) {
  return <When at={at} none="never" />
}

// copy puts the text on the clipboard, or says to do it by hand — the field
// is selected either way.
async function copy(text, report) {
  try {
    await navigator.clipboard.writeText(text)
    report('Copied.')
  } catch {
    report('The browser refused the copy: the token is selected — copy it by hand.')
  }
}

// Minted is the one dialog that shows a token's plaintext. It cannot be
// opened again: the plaintext is this dialog's prop, and the screen drops it
// the moment the dialog closes. The field takes the focus, its token selected
// whole — a copy is one keystroke, and Enter on a close button would end the
// only showing of the secret. With a webhook, the dialog shows the webhook's
// signing secret beside the token — the same once.
function Minted({ minted, slugs, onClose }) {
  const [note, setNote] = useState('')
  const [secretNote, setSecretNote] = useState('')
  const field = useRef(null)
  const bundles = minted.bundles ?? []
  const webhook = webhookOf(minted)
  useEffect(() => {
    field.current?.focus()
  }, [])
  return (
    <Dialog
      title={`Token “${minted.name}” minted`}
      onClose={onClose}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose}>
            I stored it — close
          </button>
          <button type="button" className="btn btn-primary" onClick={() => copy(minted.token, setNote)}>
            Copy token
          </button>
          {webhook && minted.webhook_secret && (
            <button type="button" className="btn btn-quiet" onClick={() => copy(minted.webhook_secret, setSecretNote)}>
              Copy secret
            </button>
          )}
        </>
      }
    >
      <Alert tone="warn">Shown once. Store it now: after this dialog closes, capsa cannot display it again.</Alert>
      <div className="field">
        <label htmlFor="tokens-minted">Token</label>
        <input
          ref={field}
          id="tokens-minted"
          className="mono secret"
          type="text"
          readOnly
          value={minted.token}
          autoComplete="off"
          spellCheck={false}
          aria-describedby="tokens-minted-note"
          onFocus={(e) => e.currentTarget.select()}
        />
        <p className="help" id="tokens-minted-note" role="status">
          {note}
        </p>
      </div>
      {webhook && minted.webhook_secret && (
        <div className="field">
          <label htmlFor="tokens-minted-secret">Webhook secret</label>
          <input
            id="tokens-minted-secret"
            className="mono secret"
            type="text"
            readOnly
            value={minted.webhook_secret}
            autoComplete="off"
            spellCheck={false}
            aria-describedby="tokens-minted-secret-help tokens-minted-secret-note"
            onFocus={(e) => e.currentTarget.select()}
          />
          <p className="help" id="tokens-minted-secret-note" role="status">
            {secretNote}
          </p>
          <p className="help" id="tokens-minted-secret-help">
            {SECRET_HELP}
          </p>
        </div>
      )}
      <p className="help">
        Scopes: {ordered(minted.scopes).join(', ') || 'read'}. Bundles: {bundles.length ? bundles.map((id) => slugs[id] ?? id).join(', ') : 'all'}. Tool
        groups: {ownOrServer(minted.tools)}.
        {webhook && <> Webhook: {webhook.host}.</>}
      </p>
    </Dialog>
  )
}

// sameSet is two lists of scopes with the same members.
function sameSet(a, b) {
  return a.length === b.length && b.every((x) => a.includes(x))
}

// MintForm is the old page's form as it was — a name, the three scopes, and
// the bundles the token may touch — with the presets above the scopes and
// the tool groups of the token's own. None checked means read; an empty
// groups field means the server's own, and the POST carries `tools` only
// when the field names any. A name another token has is said beside the
// field — from this route a 409 is that and nothing else — and so is a
// name that is no group's, from the 400; the form keeps what was typed:
// another name is one edit away, and no retry would help. Each alert is its
// field's own: described by it, the field invalid for as long as it holds
// the rejected name, both gone when it is corrected.
function MintForm({ slugs, onMinted, onError }) {
  const [name, setName] = useState('')
  const [checked, setChecked] = useState(['read'])
  const [bundles, setBundles] = useState('')
  const [tools, setTools] = useState('')
  const [webhook, setWebhook] = useState('')
  const [busy, setBusy] = useState(false)
  const [taken, setTaken] = useState(null)
  const [rejected, setRejected] = useState(null)
  const [webhookRejected, setWebhookRejected] = useState(null)
  const preset = PRESETS.find((p) => p.scopes && sameSet(checked, p.scopes))?.name ?? 'custom'
  const nameTaken = taken !== null && name.trim() === taken
  const badGroup = rejected !== null && split(tools).includes(rejected) ? rejected : null
  const badWebhook = webhookRejected !== null && webhook.trim() !== '' ? webhookRejected : null

  async function submit(event) {
    event.preventDefault()
    setBusy(true)
    onError(null)
    setTaken(null)
    setRejected(null)
    setWebhookRejected(null)
    const groups = split(tools)
    try {
      const out = await api.post('/api/admin/tokens', {
        name: name.trim(),
        scopes: SCOPES.filter((s) => checked.includes(s.name)).map((s) => s.name),
        bundles: split(bundles),
        ...(groups.length ? { tools: groups } : {}),
        ...mintWebhook(webhook),
      })
      setName('')
      setBundles('')
      setTools('')
      setWebhook('')
      onMinted(out)
    } catch (err) {
      // The 400 of a group that is no group's names the groups known; a 400
      // of anything else, or a name this screen does not know as wrong, is
      // the screen's error — in the server's words.
      const unknown = groups.find((g) => !TOOL_GROUPS.includes(g))
      const refused = refusedWebhook(err)
      if (err.status === 409) setTaken(name.trim())
      else if (refused) setWebhookRejected(refused)
      else if (err.status === 400 && unknown !== undefined && /invalid tool group/.test(err.detail ?? '')) setRejected(unknown)
      else onError(err, 'The token was not minted.')
    }
    setBusy(false)
  }

  return (
    <form onSubmit={submit}>
      <div className="field">
        <label htmlFor="tokens-name">Name</label>
        <input
          id="tokens-name"
          type="text"
          required
          maxLength={100}
          autoComplete="off"
          value={name}
          aria-invalid={nameTaken || undefined}
          aria-describedby={nameTaken ? 'tokens-name-help tokens-name-taken' : 'tokens-name-help'}
          onChange={(e) => setName(e.target.value)}
        />
        <p className="help" id="tokens-name-help">
          Shown in the audit trail. An agent's name, not a person's.
        </p>
      </div>
      {nameTaken && (
        <div id="tokens-name-taken">
          <Alert tone="warn">
            <p>
              <strong>The name “{taken}” is taken.</strong> Another token has it — choose another name and mint again.
            </p>
          </Alert>
        </div>
      )}
      <fieldset className="fields" aria-describedby="tokens-scopes-help">
        <legend>Scopes</legend>
        {PRESETS.map((p) => (
          <label key={p.name} className="check" title={p.scopes ? p.scopes.join(', ') : 'the scopes as they are checked'}>
            <input type="radio" name="tokens-preset" value={p.name} checked={preset === p.name} onChange={() => p.scopes && setChecked(p.scopes)} />
            {p.name}
          </label>
        ))}
      </fieldset>
      <fieldset className="fields" aria-label="The scopes, one by one" aria-describedby="tokens-scopes-help">
        {SCOPES.map((s) => (
          <label key={s.name} className="check" title={s.help}>
            <input
              type="checkbox"
              checked={checked.includes(s.name)}
              onChange={(e) => setChecked(e.target.checked ? [...checked, s.name] : checked.filter((c) => c !== s.name))}
            />
            {s.name}
          </label>
        ))}
      </fieldset>
      <p className="help" id="tokens-scopes-help">
        None checked means read.
      </p>
      <div className="field">
        <label htmlFor="tokens-bundles">Bundles</label>
        <input
          id="tokens-bundles"
          type="text"
          className="mono"
          autoComplete="off"
          spellCheck={false}
          list="tokens-known-bundles"
          placeholder="kb, repo"
          aria-describedby="tokens-bundles-help"
          value={bundles}
          onChange={(e) => setBundles(e.target.value)}
        />
        <datalist id="tokens-known-bundles">
          {slugs.map((slug) => (
            <option key={slug} value={slug} />
          ))}
        </datalist>
        <p className="help" id="tokens-bundles-help">
          Comma-separated slugs the token may touch; empty means all of them.
        </p>
      </div>
      <div className="field">
        <label htmlFor="tokens-tools">Tool groups</label>
        <input
          id="tokens-tools"
          type="text"
          className="mono"
          autoComplete="off"
          spellCheck={false}
          list="tokens-known-groups"
          placeholder="core"
          aria-invalid={badGroup || undefined}
          aria-describedby={badGroup ? 'tokens-tools-help tokens-tools-bad' : 'tokens-tools-help'}
          value={tools}
          onChange={(e) => setTools(e.target.value)}
        />
        <datalist id="tokens-known-groups">
          {TOOL_GROUPS.map((g) => (
            <option key={g} value={g} />
          ))}
        </datalist>
        <p className="help" id="tokens-tools-help">
          Comma-separated tool groups of the token’s own: {TOOL_GROUPS.join(', ')}. The agent sees the server’s groups that are also
          here; empty means the server’s own.
        </p>
      </div>
      {badGroup && (
        <div id="tokens-tools-bad">
          <Alert tone="warn">
            <p>
              <strong>“{badGroup}” is no tool group.</strong> The groups are {TOOL_GROUPS.join(', ')} — choose among them and mint
              again.
            </p>
          </Alert>
        </div>
      )}
      <div className="field">
        <label htmlFor="tokens-webhook">Webhook</label>
        <input
          id="tokens-webhook"
          type="url"
          className="mono"
          autoComplete="off"
          spellCheck={false}
          placeholder="https://hooks.example.com/incoming"
          aria-invalid={badWebhook ? true : undefined}
          aria-describedby={badWebhook ? 'tokens-webhook-help tokens-webhook-bad' : 'tokens-webhook-help'}
          value={webhook}
          onChange={(e) => setWebhook(e.target.value)}
        />
        <p className="help" id="tokens-webhook-help">
          {WEBHOOK_HELP}
        </p>
      </div>
      {badWebhook && (
        <div id="tokens-webhook-bad">
          <Alert tone="warn">
            <p>
              <strong>The address is refused.</strong> {badWebhook} — correct the field and mint again. The token was not minted.
            </p>
          </Alert>
        </div>
      )}
      <button type="submit" className="btn btn-primary" disabled={busy || name.trim() === ''}>
        Mint token
      </button>
    </form>
  )
}

// DeleteBundle is the one destructive mass operation of the console: it asks
// for the bundle's slug to be typed, and the button stays closed until the
// two agree. What is typed is this dialog's alone — it goes with the dialog,
// so a bundle opened next starts from an empty field.
function DeleteBundle({ bundle, busy, error, onClose, onRemove }) {
  const [typed, setTyped] = useState('')
  const field = useRef(null)
  useEffect(() => {
    field.current?.focus()
  }, [])
  const sure = typed.trim() === bundle.slug
  return (
    <Dialog
      title="Delete bundle?"
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} disabled={busy}>
            Keep it
          </button>
          <button type="button" className="btn btn-danger" onClick={onRemove} disabled={busy || !sure}>
            Delete bundle
          </button>
        </>
      }
    >
      <p>
        Delete “{bundle.slug}”? Its {count(bundle.concepts)} concepts and {count(bundle.chunks)} chunks go with it.
      </p>
      <p className="help">
        The export is the portable copy: <code>capsa export</code> first, <code>capsa import</code> where it is wanted.
      </p>
      <div className="field">
        <label htmlFor="tokens-delete-slug">
          Type the slug to confirm: <span className="mono">{bundle.slug}</span>
        </label>
        <input
          ref={field}
          id="tokens-delete-slug"
          type="text"
          className="mono"
          autoComplete="off"
          spellCheck={false}
          aria-describedby="tokens-delete-slug-note"
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
        />
        <p className="help" id="tokens-delete-slug-note">
          {sure ? 'The slug matches: the button is open.' : 'The button opens when the slug matches.'}
        </p>
      </div>
      {error && (
        <Failure error={error} onRetry={onRemove}>
          {error.status === 404 && <p>The bundle is gone already — another session deleted it. Close this and refresh the table.</p>}
          {error.status === 403 && <p>This sign-in may not delete that bundle. The bundle stays as it is.</p>}
        </Failure>
      )}
    </Dialog>
  )
}

// NewBundle makes an empty bundle; its files come in by `capsa import`.
function NewBundle({ onCreated, onError }) {
  const [slug, setSlug] = useState('')
  const [title, setTitle] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event) {
    event.preventDefault()
    setBusy(true)
    onError(null)
    try {
      await api.post('/api/admin/bundles', { slug: slug.trim(), title: title.trim(), description: '' })
      setSlug('')
      setTitle('')
      onCreated()
    } catch (err) {
      onError(err, 'The bundle was not made.')
    }
    setBusy(false)
  }

  return (
    <form onSubmit={submit}>
      <div className="field">
        <label htmlFor="tokens-slug">Slug</label>
        <input
          id="tokens-slug"
          type="text"
          className="mono"
          required
          autoComplete="off"
          spellCheck={false}
          aria-describedby="tokens-slug-help"
          value={slug}
          onChange={(e) => setSlug(e.target.value)}
        />
        <p className="help" id="tokens-slug-help">
          Lowercase letters, digits and dashes: the bundle's name in every path and token.
        </p>
      </div>
      <div className="field">
        <label htmlFor="tokens-title">Title</label>
        <input id="tokens-title" type="text" value={title} onChange={(e) => setTitle(e.target.value)} />
        <p className="help">Blank means the slug.</p>
      </div>
      <button type="submit" className="btn btn-primary" disabled={busy || slug.trim() === ''}>
        Create bundle
      </button>
    </form>
  )
}

// TokensTable lists the tokens: what each may call and where — the scopes
// as chips, the tool groups of the token's own as a second line of the same
// cell, «the server’s own» when it has none —, the webhook's host and its
// delivery's state when it names one, when it was made and used last, and the
// revoke behind its question. The webhook is set, changed or cleared from its
// button — an administrator's control, as the route rules it.
function TokensTable({ tokens, slugs, canSetWebhook, onRevoke, onWebhook }) {
  if (tokens.length === 0) return <p className="state">No tokens yet. Mint one for an agent on the left.</p>
  return (
    <div className="table-wrap">
      <table className="table">
        <thead>
          <tr>
            <th scope="col">Name</th>
            <th scope="col">Prefix</th>
            <th scope="col">Scopes</th>
            <th scope="col">Bundles</th>
            <th scope="col">Webhook</th>
            <th scope="col">Created</th>
            <th scope="col">Last used</th>
            <th scope="col">Status</th>
            <th scope="col">
              <span className="sr-only">Actions</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {tokens.map((t) => {
            const ids = t.bundle_ids ?? []
            const webhook = webhookOf(t)
            return (
              <tr key={t.id}>
                <td className="nowrap">{t.name}</td>
                <td className="mono">{t.prefix}</td>
                <td>
                  <span className="chips">
                    {ordered(t.scopes).map((s) => (
                      <span key={s} className="chip" title={SCOPES.find((x) => x.name === s)?.help ?? s}>
                        {s}
                      </span>
                    ))}
                  </span>
                  <span className="cell-note">Tool groups: {ownOrServer(t.tool_groups)}</span>
                </td>
                <td>
                  {ids.length === 0 ? (
                    <span className="muted">all</span>
                  ) : (
                    <span className="chips">
                      {ids.map((id) => (
                        <span key={id} className="chip" title={slugs[id] ? undefined : 'not among the bundles listed: deleted, or not this sign-in’s to see'}>
                          {slugs[id] ?? id}
                        </span>
                      ))}
                    </span>
                  )}
                </td>
                <td>
                  {webhook ? (
                    <>
                      <span className="mono">{webhook.host}</span>
                      <span className="cell-note">
                        {stateWords(webhook)}
                        {webhook.failingSince && (
                          <>
                            {' '}
                            <When at={webhook.failingSince} className="muted" />
                          </>
                        )}
                      </span>
                    </>
                  ) : (
                    <span className="muted">—</span>
                  )}
                </td>
                <td className="nowrap">
                  <When at={t.created_at} />
                </td>
                <td className="nowrap">
                  <LastUsed at={t.last_used_at} />
                </td>
                <td className="nowrap">
                  {t.revoked_at ? (
                    <>
                      <span className="chip chip-danger">revoked</span> <When at={t.revoked_at} className="muted" />
                    </>
                  ) : (
                    <span className="chip chip-ok">active</span>
                  )}
                </td>
                <td className="nowrap">
                  {t.revoked_at ? (
                    <span className="muted">—</span>
                  ) : (
                    <>
                      {canSetWebhook && (
                        <button type="button" className="btn btn-quiet btn-sm" onClick={() => onWebhook(t)} aria-label={`Webhook ${t.name}`}>
                          Webhook
                        </button>
                      )}{' '}
                      <button type="button" className="btn btn-quiet btn-sm" onClick={() => onRevoke(t)} aria-label={`Revoke ${t.name}`}>
                        Revoke
                      </button>
                    </>
                  )}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

// WebhookDialog sets, changes or clears one token's webhook — an
// administrator's control. The address stands under the service's rule: a 400
// names it under the field and the dialog keeps what was typed. After a set
// the new secret is shown once, here and nowhere else: the screen drops it
// the moment the dialog closes, as it drops a minted token's value.
function WebhookDialog({ token, shown, busy, error, onClose, onSet, onClear }) {
  const [url, setUrl] = useState('')
  const [note, setNote] = useState('')
  const field = useRef(null)
  const secret = useRef(null)
  const webhook = webhookOf(token)
  const refused = refusedWebhook(error)
  useEffect(() => {
    field.current?.focus()
  }, [])
  useEffect(() => {
    secret.current?.focus()
  }, [shown])
  if (shown) {
    return (
      <Dialog
        title={`The webhook of “${token.name}” is set`}
        onClose={onClose}
        actions={
          <>
            <button type="button" className="btn btn-quiet" onClick={onClose}>
              I stored it — close
            </button>
            <button type="button" className="btn btn-primary" onClick={() => copy(shown.webhook_secret, setNote)}>
              Copy secret
            </button>
          </>
        }
      >
        <Alert tone="warn">Shown once. Store it now: after this dialog closes, capsa cannot display it again.</Alert>
        <div className="field">
          <label htmlFor="tokens-webhook-secret">Webhook secret</label>
          <input
            ref={secret}
            id="tokens-webhook-secret"
            className="mono secret"
            type="text"
            readOnly
            value={shown.webhook_secret}
            autoComplete="off"
            spellCheck={false}
            aria-describedby="tokens-webhook-secret-help tokens-webhook-secret-note"
            onFocus={(e) => e.currentTarget.select()}
          />
          <p className="help" id="tokens-webhook-secret-note" role="status">
            {note}
          </p>
          <p className="help" id="tokens-webhook-secret-help">
            {SECRET_HELP}
          </p>
        </div>
      </Dialog>
    )
  }
  return (
    <Dialog
      title={`The webhook of “${token.name}”`}
      onClose={onClose}
      locked={busy}
      actions={
        <>
          <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus disabled={busy}>
            Close
          </button>
          {webhook && (
            <button type="button" className="btn btn-danger" onClick={onClear} disabled={busy}>
              Clear webhook
            </button>
          )}
          <button type="button" className="btn btn-primary" onClick={() => onSet(url.trim())} disabled={busy || url.trim() === ''}>
            {webhook ? 'Change webhook' : 'Set webhook'}
          </button>
        </>
      }
    >
      <p>
        {webhook ? (
          <>
            The token posts to <span className="mono">{webhook.host}</span> now — {stateWords(webhook)}.
          </>
        ) : (
          'The token posts nowhere now.'
        )}
      </p>
      <div className="field">
        <label htmlFor="tokens-webhook-set">Address</label>
        <input
          ref={field}
          id="tokens-webhook-set"
          type="url"
          className="mono"
          autoComplete="off"
          spellCheck={false}
          placeholder="https://hooks.example.com/incoming"
          aria-invalid={refused ? true : undefined}
          aria-describedby={refused ? 'tokens-webhook-set-help tokens-webhook-set-bad' : 'tokens-webhook-set-help'}
          value={url}
          onChange={(e) => setUrl(e.target.value)}
        />
        <p className="help" id="tokens-webhook-set-help">
          An https address. A change mints a new secret — shown once after it — and the old one stops verifying; the delivery
          starts at the feed’s head. Loopback and private addresses are refused.
        </p>
      </div>
      {refused && (
        <div id="tokens-webhook-set-bad">
          <Alert tone="warn">
            <p>
              <strong>The address is refused.</strong> {refused} — correct the field and set it again. The webhook stands as it was.
            </p>
          </Alert>
        </div>
      )}
      {error && !refused && (
        <Failure error={error}>
          {error.status === 403 && <p>This sign-in may not set a webhook: an administrator’s alone. The webhook stands as it was.</p>}
          {error.status === 404 && <p>The token is not there anymore. Close this and refresh the table.</p>}
        </Failure>
      )}
    </Dialog>
  )
}

// BundlesTable lists the bundles with their counts — the concepts and the
// chunks (indexed of all) — and what each says of itself. A bundle's manifest
// is read from the listing, never asked for: a read-only bundle and a bundle
// whose fields make edges say so in the column of their own, and a bundle
// whose last import said nothing says nothing. The note under the table stands
// only when a row gives it a reason.
function BundlesTable({ bundles, onDelete, onManifest }) {
  if (bundles.length === 0) return <p className="state">No bundle yet. Create one on the left, or import a directory with `capsa import`.</p>
  const says = bundles.some((b) => manifestOf(b).says)
  return (
    <>
      <div className="table-wrap">
        <table className="table">
          <thead>
            <tr>
              <th scope="col">Slug</th>
              <th scope="col">Title</th>
              <th scope="col" className="num">
                Concepts
              </th>
              <th scope="col" className="num">
                Chunks indexed
              </th>
              <th scope="col">Manifest</th>
              <th scope="col">Created</th>
              <th scope="col">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {bundles.map((b) => {
              const { pairs, readOnly } = manifestOf(b)
              return (
                <tr key={b.id}>
                  <td className="nowrap">
                    <Link to={`/browse/${enc(b.slug)}`} className="mono">
                      {b.slug}
                    </Link>
                  </td>
                  <td>{b.title}</td>
                  <td className="num">{count(b.concepts)}</td>
                  <td className="num">
                    {count(b.indexed)} <span className="muted">of {count(b.chunks)}</span>
                  </td>
                  <td className="nowrap">
                    {readOnly && <span className="ink-warning">read-only</span>}
                    {pairs.length > 0 && (
                      <button type="button" className="btn btn-quiet btn-sm manifest-pairs-button" onClick={() => onManifest(b)}>
                        {pairs.length} {pairs.length === 1 ? 'field' : 'fields'} mapped
                      </button>
                    )}
                  </td>
                  <td className="nowrap">
                    <When at={b.created_at} />
                  </td>
                  <td className="nowrap">
                    <button type="button" className="btn btn-quiet btn-sm" onClick={() => onDelete(b)} aria-label={`Delete ${b.slug}`}>
                      Delete
                    </button>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      {says && <ManifestNote />}
    </>
  )
}

// MANIFEST_WAY is the one sentence of the block: the file is the way to change
// a manifest, and it travels with the files.
const MANIFEST_WAY = (
  <>
    A manifest is changed in the bundle’s <code>index.md</code>, and a bundle carries it through <code>capsa export</code> and{' '}
    <code>capsa import</code>. Nothing of it is changed here.
  </>
)

function ManifestNote() {
  return <p className="help">{MANIFEST_WAY}</p>
}

// BundleManifest shows one bundle's manifest read whole: the write policy and
// each mapped field with the kind of the edge it makes. It asks nothing and
// writes nothing; the row's button is its trigger, and the focus returns there.
function BundleManifest({ bundle, onClose }) {
  const { pairs, readOnly } = manifestOf(bundle)
  return (
    <Dialog
      title={`The manifest of ${bundle.slug}`}
      onClose={onClose}
      actions={
        <button type="button" className="btn btn-quiet" onClick={onClose} autoFocus>
          Close
        </button>
      }
    >
      <div className="manifest-body">
        <p>
          Write policy: {readOnly ? <span className="ink-warning">read-only</span> : 'writable'}
        </p>
        {pairs.length > 0 && (
          <div>
            <p>A path in a mapped field makes an edge of that kind:</p>
            <ul className="manifest-pairs">
              {pairs.map(([field, kind]) => (
                <li key={field}>
                  <code>{field}</code> · <code>{kind}</code>
                </li>
              ))}
            </ul>
          </div>
        )}
        <p className="help">{MANIFEST_WAY}</p>
      </div>
    </Dialog>
  )
}

export default function TokensScreen() {
  const [tokens, setTokens] = useState(null)
  const [bundles, setBundles] = useState(null)
  const [error, setError] = useState(null)
  const [tick, setTick] = useState(0)
  const [minted, setMinted] = useState(null)
  const [revoking, setRevoking] = useState(null)
  const [deleting, setDeleting] = useState(null)
  const [showing, setShowing] = useState(null)
  const [actionError, setActionError] = useState(null)
  const [busy, setBusy] = useState(false)
  // webhooking is the token whose webhook is being set; webhookShown is the
  // answer that carries a new secret — the dialog's alone, dropped with it.
  // me says whether the control is shown: an administrator's alone.
  const [webhooking, setWebhooking] = useState(null)
  const [webhookShown, setWebhookShown] = useState(null)
  const [me, setMe] = useState(null)

  // useLists is two reads a refresh; key is what reads again. Who is signed in
  // is read once a mount: the rail's own answer, asked for the one control.
  const key = tick
  useEffect(() => {
    let live = true
    api.get('/api/admin/me').then(
      (m) => live && setMe(m),
      () => {},
    )
    return () => {
      live = false
    }
  }, [])
  useEffect(() => {
    let live = true
    api.get('/api/admin/tokens').then(
      (d) => live && setTokens(d?.tokens ?? []),
      (e) => live && setError(e),
    )
    api.get('/api/admin/bundles').then(
      (d) => live && setBundles(Array.isArray(d) ? d : []),
      (e) => live && setError(e),
    )
    return () => {
      live = false
    }
  }, [key])

  const slugs = {}
  for (const b of bundles ?? []) slugs[b.id] = b.slug
  const slugList = (bundles ?? []).map((b) => b.slug).sort()

  const refresh = useCallback(() => setTick((n) => n + 1), [])

  async function revoke() {
    setBusy(true)
    setActionError(null)
    try {
      await api.del(`/api/admin/tokens/${enc(revoking.id)}`)
      setRevoking(null)
      refresh()
    } catch (err) {
      setActionError(err)
    }
    setBusy(false)
  }

  async function remove() {
    setBusy(true)
    setActionError(null)
    try {
      await api.del(`/api/admin/bundles/${enc(deleting.slug)}`)
      setDeleting(null)
      refresh()
    } catch (err) {
      setActionError(err)
    }
    setBusy(false)
  }

  // setWebhook is the dialog's one request: an address sets or changes the
  // webhook and the answer carries the new secret; an empty field clears it,
  // and the dialog closes.
  async function setWebhook(url) {
    setBusy(true)
    setActionError(null)
    try {
      const out = await api.put(`/api/admin/tokens/${enc(webhooking.id)}/webhook`, setBody(url))
      if (out?.cleared === true) setWebhooking(null)
      else setWebhookShown(out)
      refresh()
    } catch (err) {
      setActionError(err)
    }
    setBusy(false)
  }

  const closeWebhook = () => {
    setWebhooking(null)
    setWebhookShown(null)
  }

  const fail = (err) => setError(err)
  const pending = tokens === null || bundles === null

  return (
    <View title="Tokens">
      <p className="lede">
        Issue or revoke agent tokens and manage bundles. Copy each new token when it appears. You can only see it once.
      </p>
      <ScreenSwitch screens={SYSTEM_SCREENS} />
      <div className="state-actions">
        <button type="button" className="btn btn-quiet" onClick={refresh}>
          {icon('refresh')}Refresh
        </button>
      </div>
      {error && <Failure error={error} onRetry={() => (pending ? refresh() : setError(null))} />}
      {pending && !error && <Loading what="the tokens and the bundles" />}
      {!pending && (
        <Panes
          aside={
            <>
              <h2>Mint a token</h2>
              <p className="help">Scopes say what the token may call; bundles say where.</p>
              <MintForm
                slugs={slugList}
                onMinted={(out) => {
                  setMinted(out)
                  refresh()
                }}
                onError={fail}
              />
              <h2>New bundle</h2>
              <NewBundle onCreated={refresh} onError={fail} />
              <h2>The portable copy</h2>
              <p className="help">
                The files are what travels: <code>capsa export</code> here, <code>capsa import</code> there. Tokens and the logs do not travel.
              </p>
            </>
          }
        >
          <h2>Tokens</h2>
          <TokensTable
            tokens={tokens}
            slugs={slugs}
            canSetWebhook={maySetWebhook(me)}
            onRevoke={(t) => (setActionError(null), setRevoking(t))}
            onWebhook={(t) => (setActionError(null), setWebhookShown(null), setWebhooking(t))}
          />
          <h2>Bundles</h2>
          <BundlesTable bundles={bundles} onDelete={(b) => (setActionError(null), setDeleting(b))} onManifest={setShowing} />
        </Panes>
      )}
      {showing && <BundleManifest bundle={showing} onClose={() => setShowing(null)} />}
      {minted && <Minted minted={minted} slugs={slugs} onClose={() => setMinted(null)} />}
      {webhooking && (
        <WebhookDialog
          key={webhooking.id}
          token={webhooking}
          shown={webhookShown}
          busy={busy}
          error={actionError}
          onClose={closeWebhook}
          onSet={setWebhook}
          onClear={() => setWebhook('')}
        />
      )}
      {revoking && (
        <Dialog
          title="Revoke token?"
          onClose={() => setRevoking(null)}
          locked={busy}
          actions={
            <>
              <button type="button" className="btn btn-quiet" onClick={() => setRevoking(null)} autoFocus disabled={busy}>
                Keep it
              </button>
              <button type="button" className="btn btn-danger" onClick={revoke} disabled={busy}>
                Revoke token
              </button>
            </>
          }
        >
          <p>
            Revoke “{revoking.name}”? The agents using it stop working at once: from now on capsa answers 403 to it. The token’s row stays,
            marked revoked, and its audit rows stay.
          </p>
          {actionError && (
            <Failure error={actionError} onRetry={revoke}>
              {actionError.status === 404 && <p>The token is not there anymore. Close this and refresh the table.</p>}
            </Failure>
          )}
        </Dialog>
      )}
      {deleting && (
        <DeleteBundle key={deleting.id} bundle={deleting} busy={busy} error={actionError} onClose={() => setDeleting(null)} onRemove={remove} />
      )}
    </View>
  )
}
