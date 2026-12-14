// The words of the Plugins screen as pure functions over what the two routes
// answer — tried by `npm test`. A plugin's status is the registry's entry as
// the service holds it (docs/plugins.md): the page lists the statuses in the
// order they come — the registry's — and a row says its state, where the
// state comes from and what the plugin gives, in the console's own words.
import { sentence } from './users-data.js'

// The words of a row's state, and of the fixed line. The colour never carries
// the meaning alone: the switch reads its state, and a plugin the
// configuration fixed says so in one line.
export const ON = 'On'
export const OFF = 'Off'
export const FIXED_WORD = 'CAPSA_PLUGINS'
export const FIXED_LINE = `Set by ${FIXED_WORD} in the environment.`
export const NOBODY = 'somebody'
export const UNKNOWN_TIME = 'an unknown time'

// stateWords is what a row's switch reads: «On» or «Off». A status that is not
// one reads «Off»: nothing is on that the service did not say was.
export const stateWords = (plugin) => (plugin?.enabled === true ? ON : OFF)

// rowsOf is the page's list from GET /api/admin/plugins' answer: the
// statuses in the order they came, which is the registry's — never sorted by
// a name, a title or a state — and a row without an id left out. An answer
// that is not a list is an empty one.
export function rowsOf(answer) {
  const list = Array.isArray(answer?.plugins) ? answer.plugins : []
  return list.filter((row) => Boolean(row) && typeof row.id === 'string' && row.id !== '')
}

// turnBody is what PUT /api/admin/plugins/{id} takes: whether the plugin is
// on, as a boolean — the one shape the route answers.
export const turnBody = (on) => ({ enabled: Boolean(on) })

// givesOf is what a plugin gives, as the registry names it: the section of the
// console it opens — null where it gives none, which the registry writes «/»
// — and the tool group its tools stand under, null where it has none. A
// plugin off gives what it gives only while it is on, and the line says so
// (WHILE_OFF); one that gives nothing of the console says NOTHING.
export const WHILE_OFF = ' while it is on.'
export const NOTHING = 'nothing of the console.'
export function givesOf(plugin) {
  const section = typeof plugin?.section === 'string' && plugin.section !== '' && plugin.section !== '/' ? plugin.section : null
  const group = plugin?.group ? String(plugin.group) : null
  return { section, group }
}

// originOf says where a plugin's state comes from, as one line under a row:
//
// - `fixed`: CAPSA_PLUGINS names the plugins of the installation. The console
//   cannot change it, whatever a row of its own says, and the line is
//   FIXED_LINE alone.
// - `changed`: the console set it — when (null for a time the answer does not
//   carry, and the page says so in its own way) and by whose hand (the actor
//   as the audit log writes it: a door alone for a session, a door and a
//   token's name for a bearer; NOBODY for one not named).
// - `default`: nobody set it, and it stands as the registry says.
export function originOf(plugin) {
  if (plugin?.fixed === true) return { fixed: true }
  const changed = Boolean(plugin?.changed_at) || Boolean(plugin?.changed_by)
  if (changed) return { changed: true, at: plugin.changed_at || null, by: plugin.changed_by || NOBODY }
  return { default: true, on: plugin?.default === true }
}

// ORIGIN_DEFAULT and the changed line are in the screen's words; the time is
// `When`'s and stands in the line where `at` is.
export const defaultWords = (origin) => (origin.on ? 'On by default' : 'Off by default')

// refusedWords is the line a row says when its turn was refused, beside the
// API's detail as `Failure` shows it: a 409 is the configuration's — the
// environment names the plugins and the console cannot change them — and any
// other status is the turn that did not land. The detail is a sentence.
export function refusedWords(plugin, on, error) {
  const title = plugin?.title || plugin?.id || 'The plugin'
  if (error?.status === 409) return `${title} is set by ${FIXED_WORD}: the environment names the plugins of this installation, and the console cannot change it.`
  return `${title} was not turned ${on ? 'on' : 'off'}.`
}

// detailWords is the API's `detail` in the console's voice, as the Users
// screen shows a refusal: the service's message, a capital first, a full
// stop. The service names the setting in its own words; the page adds none.
export const detailWords = sentence

// keepsLine is the paragraph under the list, true to docs/plugins.md: a
// plugin off is a feature gone, and its data stays.
export const KEEPS_LINE =
  'Turning a plugin off keeps what it stored: nothing is deleted, and its concepts stay in their bases. On again, its tools, its routes and its screen are back over what stood.'
