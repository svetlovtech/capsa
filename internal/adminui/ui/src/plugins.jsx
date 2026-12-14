import { useEffect, useRef, useState } from 'react'
import { api, sessionChanged } from './api.js'
import { Link } from './router.jsx'
import { SYSTEM_SCREENS, ScreenSwitch } from './switcher.jsx'
import { Failure, Loading, View, When } from './ui.jsx'
import {
  FIXED_LINE,
  KEEPS_LINE,
  NOTHING,
  UNKNOWN_TIME,
  WHILE_OFF,
  defaultWords,
  detailWords,
  givesOf,
  originOf,
  refusedWords,
  rowsOf,
  stateWords,
  turnBody,
} from './plugins-data.js'
import './plugins.css'

// Plugins — the installation's plugins, for an administrator alone
// (docs/plugins.md): what each gives, whether it is on and where that comes
// from, and the hand on it. One route answers the list and one turns a
// plugin; the page keeps no state the service did not answer. A plugin the
// configuration fixed (CAPSA_PLUGINS set) has no switch to turn and one line
// says why. A plugin that is off is a feature gone, and its data stays: the
// paragraph under the list says so. The screen is System's fourth: a user's
// rail has no Administration and the route lands them on their first screen
// (access.js).

// REREAD_AGAIN is the shell's window, and a little more: the session is read
// again at most once in five seconds (app.jsx, `reread`), so a turn that comes
// within five seconds of its last read is asked again when that time has
// passed. Any read after the turn sees it.
const REREAD_AGAIN = 5100

// PluginRow is one plugin: its title, its summary, what it gives, where its
// state comes from, and its switch at the right. A turn is one request: while
// it travels the switch is disabled, the row then takes the answer, and a
// refusal is said on the row — the API's detail and Try again, under the
// switch. The switch is a button of the browser's own: Space and Enter turn
// it, the arrows are captured by nothing, and its name is the plugin's title.
function PluginRow({ plugin, onTurned, onRefused }) {
  const [busy, setBusy] = useState(false)
  // refused: the turn that did not land — its error and the state it asked —
  // said until the next turn.
  const [refused, setRefused] = useState(null)
  const control = useRef(null)
  // again: the switch had the focus when the request left. A disabled control
  // lets the focus go; the switch has it again when the answer is in.
  const again = useRef(false)

  const origin = originOf(plugin)
  const gives = givesOf(plugin)
  const on = plugin.enabled === true

  async function turn(next) {
    if (busy) return
    again.current = document.activeElement === control.current
    setBusy(true)
    setRefused(null)
    try {
      const status = await api.put(`/api/admin/plugins/${encodeURIComponent(plugin.id)}`, turnBody(next))
      onTurned(status)
    } catch (err) {
      setRefused({ error: err, on: next })
      onRefused()
    }
    setBusy(false)
  }

  useEffect(() => {
    if (busy || !again.current) return
    again.current = false
    control.current?.focus()
  }, [busy])

  return (
    <li>
      <div className="plugin-text">
        <h2>{plugin.title}</h2>
        <p>{plugin.summary}</p>
        <p className="plugin-meta">
          Gives{' '}
          {gives.section && (on ? <Link to={gives.section} className="mono">{gives.section}</Link> : <span className="mono">{gives.section}</span>)}
          {gives.section && gives.group && ' and '}
          {gives.group && (
            <>
              the tools of the <code>{gives.group}</code> group
            </>
          )}
          {gives.section || gives.group ? (on ? '' : WHILE_OFF) : NOTHING}
        </p>
        {origin.fixed && <p className="plugin-meta plugin-fixed">{FIXED_LINE}</p>}
        {origin.changed && (
          <p className="plugin-meta">
            Changed <When at={origin.at} none={`at ${UNKNOWN_TIME}`} /> by {origin.by}
          </p>
        )}
        {origin.default && <p className="plugin-meta">{defaultWords(origin)}</p>}
      </div>
      <button
        type="button"
        role="switch"
        className="plugin-switch"
        aria-checked={on}
        aria-label={plugin.title}
        aria-busy={busy || undefined}
        disabled={busy || plugin.fixed === true}
        ref={control}
        onClick={() => turn(!on)}
      >
        {stateWords(plugin)}
      </button>
      {refused && (
        <div className="plugin-refusal">
          <Failure error={{ ...refused.error, detail: detailWords(refused.error.detail) }} onRetry={() => turn(refused.on)}>
            <p>{refusedWords(plugin, refused.on, refused.error)}</p>
          </Failure>
        </div>
      )}
    </li>
  )
}

export default function PluginsScreen() {
  // rows: the statuses as the route answered them, in the registry's order;
  // null until they are read.
  const [rows, setRows] = useState(null)
  const [error, setError] = useState(null)
  const again = useRef(null)

  async function load() {
    setError(null)
    try {
      setRows(rowsOf(await api.get('/api/admin/plugins')))
    } catch (err) {
      setError(err)
    }
  }

  useEffect(() => {
    load()
  }, [])

  useEffect(() => () => clearTimeout(again.current), [])

  // sessionAgain asks the shell to read the session again: the rail is drawn
  // from the plugins /api/admin/me names (access.js), so a plugin's section
  // shows or leaves at a turn.
  function sessionAgain() {
    sessionChanged()
    clearTimeout(again.current)
    again.current = setTimeout(sessionChanged, REREAD_AGAIN)
  }

  // turned: the row takes the answer, and the session is read again.
  function turned(status) {
    setRows((list) => (list || []).map((row) => (row.id === status.id ? status : row)))
    sessionAgain()
  }

  return (
    <View title="Plugins">
      <p className="lede">See which features this installation runs, and turn one off or on again.</p>
      <ScreenSwitch screens={SYSTEM_SCREENS} />
      {error && (
        <Failure error={error} onRetry={load}>
          <p>The plugins were not read.</p>
        </Failure>
      )}
      {!error && !rows && <Loading what="the plugins" />}
      {rows && (
        <>
          {rows.length === 0 && <p className="state">This build has no plugin: one comes with a release.</p>}
          {rows.length > 0 && (
            <ol className="plugins">
              {rows.map((plugin) => (
                <PluginRow key={plugin.id} plugin={plugin} onTurned={turned} onRefused={load} />
              ))}
            </ol>
          )}
          <p className="help">{KEEPS_LINE}</p>
        </>
      )}
    </View>
  )
}
