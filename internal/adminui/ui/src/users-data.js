// The forms of the Users screen as pure functions over what an administrator
// types — tried by `npm test`. The bounds are the server's: the six routes are
// the command line's calls over HTTP (docs/roles.md, «The installation»), so
// the form says a problem before the request is sent, and a refusal the server
// still answers is shown as it comes.
import { GROUPS, LEVELS } from './access.js'

// ROLES is the installation's two; the first is what a new user is made.
export const ROLES = ['admin', 'user']

// A login is 1 to 64 bytes of letters, digits, «.», «_», «@» and «-»; the
// server stores it lowercase and without its ends.
const LOGIN_OK = /^[a-z0-9._@-]{1,64}$/

export const cleanLogin = (login) => String(login ?? '').trim().toLowerCase()

export function loginProblem(login) {
  const name = cleanLogin(login)
  if (name === '') return 'Give the login.'
  if (!LOGIN_OK.test(name)) return 'A login is 1 to 64 of letters, digits, «.», «_», «@» and «-», and nothing else.'
  return null
}

// A password is 8 to 1024 bytes — the server counts bytes, and so does the form.
export const PASSWORD_MIN = 8
export const PASSWORD_MAX = 1024

export const bytesOf = (text) => new TextEncoder().encode(text).length

export function passwordProblem(password, again) {
  const n = bytesOf(password)
  if (n < PASSWORD_MIN || n > PASSWORD_MAX) return `A password is ${PASSWORD_MIN} to ${PASSWORD_MAX} bytes.`
  if (password !== again) return 'The two passwords differ: type the password again.'
  return null
}

// grantsProblem is what stops a list of grants: an administrator holds every
// base and is given none, a user is given at least one, each a base the
// installation lists (`slugs`) at a level of the three.
export function grantsProblem(role, grants, slugs) {
  if (role === 'admin') return null
  const list = grants || []
  if (list.length === 0) return 'A user is given at least one base: an administrator holds every base, a user is given theirs.'
  for (const grant of list) {
    if (!slugs.includes(grant.slug)) return `No base is named ${grant.slug}: it is not among the installation's.`
    if (!LEVELS.includes(grant.level)) return `The level on ${grant.slug} is read, write or owner.`
    const groups = groupsProblem(grant)
    if (groups) return groups
  }
  return null
}

// The tool groups of a grant (docs/roles.md, «The tools of a grant»). everyGroups:
// whether a grant's groups stand for every group of the installation — none
// named, or every one; `memory` is never refused to a grant that holds the
// base, so a list of the other four is every group too.
export const everyGroups = (groups) =>
  !Array.isArray(groups) || groups.length === 0 || GROUPS.every((group) => group === 'memory' || groups.includes(group))

// namedGroups is what a grant names beyond every group, in the order of the
// catalog and with `memory` always; null where it names every group.
export function namedGroups(groups) {
  if (everyGroups(groups)) return null
  return GROUPS.filter((group) => group === 'memory' || groups.includes(group))
}

// groupsProblem: a named list is the installation's groups.
export function groupsProblem(grant) {
  if (grant.groups === undefined || grant.groups === null) return null
  if (!Array.isArray(grant.groups)) return `The tool groups on ${grant.slug} are a list of the installation's.`
  const unknown = grant.groups.filter((group) => !GROUPS.includes(group))
  return unknown.length > 0 ? `No tool group is named ${unknown[0]}: the installation's are ${GROUPS.join(', ')}.` : null
}

// grantString is a grant as the routes take it, and as the command line and the
// audit row print it: `slug:level` where it names every group, and
// `slug:level:groups` — apart by commas, in the order of the catalog — where it
// names some.
export function grantString(grant) {
  const named = namedGroups(grant.groups)
  return named === null ? `${grant.slug}:${grant.level}` : `${grant.slug}:${grant.level}:${named.join(',')}`
}

// goneGrants is the grants a user holds on bases the installation lists no
// more: a list saved again takes them off, and the line under the form says so.
export const goneGrants = (grants, slugs) => (grants || []).filter((grant) => !slugs.includes(grant.slug))

// grantsBody is the list the routes take: each grant as grantString writes it,
// none for an administrator.
export const grantsBody = (role, grants) => (role === 'admin' ? [] : (grants || []).map(grantString))

// newUserProblem is the first thing the New user form cannot send, or null.
export function newUserProblem(form, slugs) {
  const login = loginProblem(form.login)
  if (login) return login
  const password = passwordProblem(form.password, form.again)
  if (password) return password
  if (!ROLES.includes(form.role)) return 'A role is administrator or user.'
  return grantsProblem(form.role, form.grants, slugs)
}

// isLastAdmin: whether no other user is an administrator. A disabled one
// counts here as the server may not: its own refusal is then shown as it comes.
export const isLastAdmin = (user, users) => user.role === 'admin' && !(users || []).some((other) => other.login !== user.login && other.role === 'admin')

// roleProblem is a change of role the form does not send: the last
// administrator is never made a user, and a user is given at least one base.
export function roleProblem(user, role, users) {
  if (!ROLES.includes(role) || role === user.role) return 'Choose the other role.'
  if (isLastAdmin(user, users)) return `${user.login} is the last administrator: make another one before this one is a user.`
  if (role === 'user' && !((user.bases || []).length > 0)) return `Give ${user.login} a base first: a user is given at least one.`
  return null
}

// sessionsEnded is the count in words — 0 says that no session was open.
export function sessionsEnded(n) {
  const count = Number(n) || 0
  if (count === 0) return 'no session was open'
  return `${count} ${count === 1 ? 'session' : 'sessions'} ended`
}

// sentence is the server's detail in the console's voice: without the
// package's prefix, a capital first, a full stop. A server's message is shown
// as it answers and never rewritten otherwise.
export function sentence(detail) {
  const words = String(detail ?? '').replace(/^capsa:\s*/, '').trim()
  if (words === '') return 'capsa did not say why.'
  const first = words.charAt(0).toUpperCase() + words.slice(1)
  return /[.!?]$/.test(first) ? first : `${first}.`
}
