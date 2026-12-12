// The forms of the screen of a base as pure functions over what an owner or
// an administrator types — tried by `npm test`. The bounds are the server's
// (docs/roles.md, «Giving a level» and «A token for an account»): the form
// says a problem before the request is sent, and a refusal the server still
// answers is shown as it comes.
import { holds, isAdmin, LEVELS } from './access.js'

// MANAGE is the level the lines of a base ask for — an owner's hand, and an
// administrator's.
export const mayManage = (me, slug) => holds(me, slug, 'owner')

// ownedBases is the list of the screen `/base`: the bases the session owns,
// among the installation's rows, in the order of the listing.
export const ownedBases = (me, rows) => (Array.isArray(rows) ? rows : []).filter((row) => mayManage(me, row.slug))

// levelsToGive is what the session may give on a base: `owner` is an
// administrator's to give.
export const levelsToGive = (me) => (isAdmin(me) ? LEVELS.slice() : LEVELS.slice(0, 2))

const isOwner = (member) => Boolean(member) && member.level === 'owner'

// grantProblem is what stops a change of level: an owner gives `read` and
// `write` alone, and no owner's grant is theirs to move — their own
// included. `member` is null for a member not in the base yet.
export function grantProblem(me, member, level) {
  if (!LEVELS.includes(level)) return 'A level is read, write or owner.'
  if (level === 'owner' && !isAdmin(me)) return '`owner` is an administrator’s to give: an owner gives read and write.'
  if (isOwner(member) && !isAdmin(me))
    return `${member.login} is an owner of the base: no owner’s grant is yours to move, your own included. An administrator moves it.`
  return null
}

// removeProblem is what stops a take-off: an owner takes no owner off the
// base, themselves included.
export function removeProblem(me, member) {
  if (isOwner(member) && !isAdmin(me))
    return `${member.login} is an owner of the base: an owner takes no owner off it, themselves included. An administrator does.`
  return null
}

// loginProblem is the bound of the login field, the Users form's grammar.
const LOGIN_OK = /^[a-z0-9._@-]{1,64}$/

export const cleanLogin = (login) => String(login ?? '').trim().toLowerCase()

export function loginProblem(login) {
  const name = cleanLogin(login)
  if (name === '') return 'Give the login.'
  if (!LOGIN_OK.test(name)) return 'A login is 1 to 64 of letters, digits, «.», «_», «@» and «-», and nothing else.'
  return null
}

// addProblem is the first thing the Add a member form cannot send, or null.
export function addProblem(me, login, level) {
  return loginProblem(login) ?? grantProblem(me, null, level)
}

// scopeChoices is the scopes a token for a member may carry: `read` always,
// and `read` with `write` where the member stores in the base. An owner of
// the base has none here: a token for an owner is not made by this screen.
export const scopeChoices = (member) => (member?.level === 'write' ? [['read'], ['read', 'write']] : member?.level === 'read' ? [['read']] : [])

const sameSet = (a, b) => Array.isArray(a) && a.length === b.length && b.every((x) => a.includes(x))

// TOKEN_NAME_MAX is the server's bound on a token's name, in bytes.
export const TOKEN_NAME_MAX = 100

// tokenProblem is the first thing the token form cannot send, or null: a
// member at `read` or at `write`, a name, and scopes within the member's
// level.
export function tokenProblem(member, form) {
  if (scopeChoices(member).length === 0) return 'Choose a member at read or at write: a token is made for them alone, never for an owner.'
  const name = String(form.name ?? '').trim()
  if (name === '') return 'Give the token a name.'
  if (new TextEncoder().encode(name).length > TOKEN_NAME_MAX) return `A token's name is at most ${TOKEN_NAME_MAX} bytes.`
  if (!scopeChoices(member).some((choice) => sameSet(choice, form.scopes)))
    return 'The token reads the base, and stores in it only where the member writes.'
  return null
}

// tokenBody is what POST /tokens takes for a member of the base: restricted
// to the base alone, never `admin`. No tool group is named: the server gives
// the owner's on the base.
export const tokenBody = (slug, member, form) => ({ name: String(form.name ?? '').trim(), for: member.login, scopes: form.scopes, bundles: [slug] })

// recordProblem: the title is given — the server makes an empty one the
// slug, and the form says so instead. The slug never changes.
export const recordProblem = (title) => (String(title ?? '').trim() === '' ? 'Give the base a title: left empty it becomes the slug.' : null)

// deletion is what the Delete dialog sends: the slug typed again — an
// owner's hand must, an administrator's may leave the field empty. Another
// value is refused here, as the server refuses it (400, naming `confirm`).
export function deletion(me, slug, typed) {
  const again = String(typed ?? '').trim()
  const base = `/api/admin/bundles/${encodeURIComponent(slug)}`
  if (again === slug) return { url: `${base}?confirm=${encodeURIComponent(slug)}` }
  if (again === '' && isAdmin(me)) return { url: base }
  return {
    problem: isAdmin(me) ? `Type ${slug} to delete the base, or leave the field empty: an administrator may.` : `Type ${slug} again to delete the base.`,
  }
}

// mayTokenFor: whether the screen offers a token for the member — at `read`
// or at `write`, never an owner.
export const mayTokenFor = (member) => scopeChoices(member).length > 0

// membersToToken is the members a token may be made for, in the list's order.
export const membersToToken = (members) => (Array.isArray(members) ? members : []).filter(mayTokenFor)

// groupsInWords: the tool groups of a grant as a row says them — every
// group, or the named ones in the order of the catalog.
export function groupsInWords(groups) {
  if (!Array.isArray(groups) || groups.length === 0) return 'every group'
  return GROUP_ORDER.filter((group) => groups.includes(group)).join(', ') || groups.join(', ')
}
const GROUP_ORDER = ['memory', 'tasks', 'lint', 'core', 'literal']
