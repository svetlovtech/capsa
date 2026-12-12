// The forms of the Users screen as pure functions over what an administrator
// types — tried by `npm test`. The bounds are the server's: the six routes are
// the command line's calls over HTTP (docs/roles.md, «The installation»), so
// the form says a problem before the request is sent, and a refusal the server
// still answers is shown as it comes.
import { LEVELS } from './access.js'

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
  }
  return null
}

// goneGrants is the grants a user holds on bases the installation lists no
// more: a list saved again takes them off, and the line under the form says so.
export const goneGrants = (grants, slugs) => (grants || []).filter((grant) => !slugs.includes(grant.slug))

// grantsBody is the list the routes take: `slug:level` for each grant, none
// for an administrator.
export const grantsBody = (role, grants) => (role === 'admin' ? [] : (grants || []).map((grant) => `${grant.slug}:${grant.level}`))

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
