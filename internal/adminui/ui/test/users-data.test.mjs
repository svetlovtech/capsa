// The forms of the Users screen — run by `npm test` (node --test, no
// dependency). Every login and every slug below is invented for the test.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  cleanLogin,
  everyGroups,
  goneGrants,
  grantString,
  grantsBody,
  grantsProblem,
  groupsProblem,
  isLastAdmin,
  loginProblem,
  namedGroups,
  newUserProblem,
  passwordProblem,
  roleProblem,
  sessionsEnded,
  sentence,
} from '../src/users-data.js'

// A passphrase long enough for the server's bound, made at run: no credential
// is written in this file.
const phrase = ['north', 'window', 'open', 'slowly'].join('-')
const slugs = ['notes', 'ops']

const form = (patch = {}) => ({ login: 'mia', password: phrase, again: phrase, role: 'user', grants: [{ slug: 'notes', level: 'write' }], ...patch })

test('a login is the server’s grammar, said before the request', () => {
  assert.equal(cleanLogin('  Mia.Example '), 'mia.example')
  assert.equal(loginProblem('mia.example'), null)
  assert.equal(loginProblem(''), 'Give the login.')
  assert.match(loginProblem('mia oops'), /^A login is 1 to 64/)
  assert.match(loginProblem('a'.repeat(65)), /^A login is 1 to 64/)
})

test('a password is 8 to 1024 bytes, typed twice alike', () => {
  assert.equal(passwordProblem(phrase, phrase), null)
  assert.match(passwordProblem('short', 'short'), /^A password is 8 to 1024 bytes\.$/)
  assert.match(passwordProblem('a'.repeat(1025), 'a'.repeat(1025)), /^A password is 8 to 1024 bytes\.$/)
  // Four characters, eight bytes: the bound is bytes.
  assert.equal(passwordProblem('±±±±', '±±±±'), null)
  assert.match(passwordProblem(phrase, `${phrase}-other`), /^The two passwords differ/)
})

test('a user is given at least one base, an administrator none', () => {
  assert.equal(grantsProblem('admin', [], slugs), null)
  assert.match(grantsProblem('user', [], slugs), /^A user is given at least one base/)
  assert.equal(grantsProblem('user', [{ slug: 'notes', level: 'read' }], slugs), null)
  assert.match(grantsProblem('user', [{ slug: 'gone', level: 'read' }], slugs), /^No base is named gone/)
  assert.match(grantsProblem('user', [{ slug: 'notes', level: 'boss' }], slugs), /^The level on notes is read, write or owner\.$/)
})

test('the new user form sends what the server takes', () => {
  assert.equal(newUserProblem(form(), slugs), null)
  assert.equal(newUserProblem(form({ role: 'admin', grants: [] }), slugs), null)
  assert.equal(newUserProblem(form({ login: 'bad login' }), slugs), loginProblem('bad login'))
  assert.equal(newUserProblem(form({ again: 'other' }), slugs), passwordProblem(phrase, 'other'))
  assert.equal(newUserProblem(form({ role: 'boss' }), slugs), 'A role is administrator or user.')
  assert.deepEqual(grantsBody('user', [{ slug: 'ops', level: 'owner' }, { slug: 'notes', level: 'read' }]), ['ops:owner', 'notes:read'])
  assert.deepEqual(grantsBody('admin', [{ slug: 'notes', level: 'read' }]), [])
})

test('the last administrator is never made a user, and a user keeps a base', () => {
  const admin = { login: 'ada', role: 'admin', bases: [] }
  const other = { login: 'bo', role: 'admin', bases: [] }
  const member = { login: 'mia', role: 'user', bases: [{ slug: 'notes', level: 'read' }] }
  assert.equal(isLastAdmin(admin, [admin, member]), true)
  assert.equal(isLastAdmin(admin, [admin, other, member]), false)
  assert.equal(isLastAdmin(member, [admin, member]), false)
  assert.match(roleProblem(admin, 'user', [admin, member]), /^ada is the last administrator/)
  assert.match(roleProblem({ ...admin, bases: [] }, 'user', [admin, other]), /^Give ada a base first/)
  assert.equal(roleProblem({ ...admin, bases: member.bases }, 'user', [admin, other]), null)
  assert.equal(roleProblem(member, 'admin', [admin, member]), null)
  assert.equal(roleProblem(member, 'user', [admin, member]), 'Choose the other role.')
})

test('the bases a user holds on a base that is gone are named, not kept quiet', () => {
  const grants = [{ slug: 'notes', level: 'read' }, { slug: 'old', level: 'write' }]
  assert.deepEqual(goneGrants(grants, slugs), [{ slug: 'old', level: 'write' }])
  assert.deepEqual(goneGrants(grants, [...slugs, 'old']), [])
  assert.deepEqual(goneGrants(undefined, slugs), [])
})

test('the count of sessions and the server’s sentence', () => {
  assert.equal(sessionsEnded(0), 'no session was open')
  assert.equal(sessionsEnded(1), '1 session ended')
  assert.equal(sessionsEnded(3), '3 sessions ended')
  assert.equal(sentence('capsa: the login is taken'), 'The login is taken.')
  assert.equal(sentence('Named by a setting.'), 'Named by a setting.')
  assert.equal(sentence(''), 'capsa did not say why.')
})

test('a grant that names no group has every group, and one that names all five too', () => {
  // None, an empty list, the five and the four beside memory: every group —
  // memory is never refused to a grant that holds the base.
  for (const groups of [undefined, null, [], ['memory', 'tasks', 'lint', 'core', 'literal'], ['tasks', 'lint', 'core', 'literal']]) {
    assert.equal(everyGroups(groups), true)
    assert.equal(namedGroups(groups), null)
  }
  assert.equal(everyGroups(['tasks', 'lint']), false)
  // Named: the order is the catalog's, and memory is always among them.
  assert.deepEqual(namedGroups(['lint', 'tasks']), ['memory', 'tasks', 'lint'])
  assert.deepEqual(namedGroups(['core']), ['memory', 'core'])
})

test('a grant is written as the routes take it: slug:level, or slug:level:groups where some are named', () => {
  assert.equal(grantString({ slug: 'ops', level: 'write' }), 'ops:write')
  assert.equal(grantString({ slug: 'ops', level: 'write', groups: [] }), 'ops:write')
  assert.equal(grantString({ slug: 'ops', level: 'write', groups: ['lint', 'tasks'] }), 'ops:write:memory,tasks,lint')
  assert.equal(grantString({ slug: 'notes', level: 'read', groups: ['core'] }), 'notes:read:memory,core')
  assert.deepEqual(grantsBody('user', [{ slug: 'ops', level: 'owner' }, { slug: 'notes', level: 'read', groups: ['tasks'] }]), ['ops:owner', 'notes:read:memory,tasks'])
})

test('a named group outside the five is said before the request; the five are not', () => {
  assert.equal(groupsProblem({ slug: 'ops', level: 'write' }), null)
  assert.equal(groupsProblem({ slug: 'ops', level: 'write', groups: ['tasks'] }), null)
  assert.equal(groupsProblem({ slug: 'ops', level: 'write', groups: ['skills'] }), 'No tool group is named skills: the installation\'s are memory, tasks, lint, core, literal.')
  assert.equal(groupsProblem({ slug: 'ops', level: 'write', groups: 'tasks' }), `The tool groups on ops are a list of the installation's.`)
  // The grants of a form carry the same bound.
  assert.equal(grantsProblem('user', [{ slug: 'ops', level: 'write', groups: ['lint'] }], slugs), null)
  assert.equal(grantsProblem('user', [{ slug: 'ops', level: 'write', groups: ['nope'] }], slugs), 'No tool group is named nope: the installation\'s are memory, tasks, lint, core, literal.')
})
