// The forms of the screen of a base — run by `npm test` (node --test, no
// dependency). Every login and every slug below is invented for the test.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  addProblem,
  cleanLogin,
  deletion,
  grantProblem,
  groupsInWords,
  levelsToGive,
  loginProblem,
  mayManage,
  mayTokenFor,
  membersToToken,
  ownedBases,
  recordProblem,
  removeProblem,
  scopeChoices,
  tokenBody,
  tokenProblem,
} from '../src/base-data.js'

const admin = { login: 'ada', role: 'admin' }
const owner = { login: 'mia', role: 'user', bases: [{ slug: 'notes', level: 'owner' }, { slug: 'ops', level: 'write' }] }
const reader = { login: 'bo', role: 'user', bases: [{ slug: 'notes', level: 'read' }, { slug: 'ops', level: 'write' }] }
const lev = (login, level) => ({ login, level })

test('the lines of a base are an owner’s and an administrator’s; the list holds the bases the session owns', () => {
  assert.equal(mayManage(admin, 'ops'), true)
  assert.equal(mayManage(owner, 'notes'), true)
  assert.equal(mayManage(owner, 'ops'), false)
  assert.equal(mayManage(owner, 'gone'), false)
  assert.equal(mayManage(reader, 'notes'), false)
  const rows = [{ slug: 'ops' }, { slug: 'notes' }, { slug: 'docs' }]
  assert.deepEqual(ownedBases(owner, rows), [{ slug: 'notes' }])
  assert.deepEqual(ownedBases(admin, rows), rows)
  assert.deepEqual(ownedBases(reader, rows), [])
  assert.deepEqual(ownedBases(owner, undefined), [])
  assert.deepEqual(levelsToGive(admin), ['read', 'write', 'owner'])
  assert.deepEqual(levelsToGive(owner), ['read', 'write'])
})

test('an owner gives read and write alone, and moves no owner’s grant — their own included', () => {
  assert.equal(grantProblem(owner, null, 'write'), null)
  assert.equal(grantProblem(owner, lev('bo', 'read'), 'write'), null)
  assert.match(grantProblem(owner, null, 'owner'), /^`owner` is an administrator’s to give/)
  assert.match(grantProblem(owner, lev('mia', 'owner'), 'write'), /^mia is an owner of the base: no owner’s grant is yours to move, your own included/)
  assert.equal(grantProblem(owner, lev('bo', 'read'), 'boss'), 'A level is read, write or owner.')
  assert.equal(grantProblem(admin, lev('bo', 'write'), 'owner'), null)
  assert.equal(grantProblem(admin, lev('mia', 'owner'), 'read'), null)
})

test('an owner takes no owner off the base; an administrator takes any', () => {
  assert.equal(removeProblem(owner, lev('bo', 'write')), null)
  assert.match(removeProblem(owner, lev('mia', 'owner')), /^mia is an owner of the base: an owner takes no owner off it, themselves included/)
  assert.equal(removeProblem(admin, lev('mia', 'owner')), null)
})

test('the Add a member form says the login and the level before it asks', () => {
  assert.equal(cleanLogin('  Bo.Example '), 'bo.example')
  assert.equal(loginProblem('bo'), null)
  assert.equal(loginProblem(''), 'Give the login.')
  assert.match(loginProblem('no login'), /^A login is 1 to 64/)
  assert.equal(addProblem(owner, 'bo', 'write'), null)
  assert.equal(addProblem(owner, '', 'write'), 'Give the login.')
  assert.match(addProblem(owner, 'bo', 'owner'), /^`owner` is an administrator’s to give/)
  assert.equal(addProblem(admin, 'bo', 'owner'), null)
})

test('a token for a member reads, and stores only where the member writes; never for an owner', () => {
  assert.deepEqual(scopeChoices(lev('bo', 'read')), [['read']])
  assert.deepEqual(scopeChoices(lev('bo', 'write')), [['read'], ['read', 'write']])
  assert.deepEqual(scopeChoices(lev('mia', 'owner')), [])
  assert.deepEqual(scopeChoices(null), [])
  assert.equal(mayTokenFor(lev('bo', 'read')), true)
  assert.equal(mayTokenFor(lev('mia', 'owner')), false)
  assert.deepEqual(membersToToken([lev('mia', 'owner'), lev('bo', 'read'), lev('cy', 'write')]), [lev('bo', 'read'), lev('cy', 'write')])
  assert.deepEqual(membersToToken(undefined), [])
})

test('the token form says its bounds, and its body is restricted to the base', () => {
  const writer = lev('bo', 'write')
  const form = (patch = {}) => ({ name: 'bo-agent', scopes: ['read', 'write'], ...patch })
  assert.equal(tokenProblem(writer, form()), null)
  assert.equal(tokenProblem(writer, form({ name: '   ' })), 'Give the token a name.')
  assert.equal(tokenProblem(writer, form({ name: 'a'.repeat(101) })), "A token's name is at most 100 bytes.")
  assert.equal(tokenProblem(writer, form({ scopes: ['read'] })), null)
  assert.match(tokenProblem(writer, form({ scopes: ['read', 'admin'] })), /^The token reads the base/)
  // A reader's token never stores.
  assert.match(tokenProblem(lev('bo', 'read'), form()), /^The token reads the base/)
  assert.match(tokenProblem(lev('mia', 'owner'), form()), /^Choose a member at read or at write/)
  assert.deepEqual(tokenBody('notes', writer, form({ name: '  bo-agent ' })), { name: 'bo-agent', for: 'bo', scopes: ['read', 'write'], bundles: ['notes'] })
})

test('the record is given a title; the slug typed again is the deletion’s confirm', () => {
  assert.equal(recordProblem('  Notes  '), null)
  assert.match(recordProblem('   '), /^Give the base a title/)
  assert.deepEqual(deletion(owner, 'notes', ' notes '), { url: '/api/admin/bundles/notes?confirm=notes' })
  assert.match(deletion(owner, 'notes', '').problem, /^Type notes again to delete the base\.$/)
  assert.match(deletion(owner, 'notes', 'other').problem, /^Type notes again to delete the base\.$/)
  assert.deepEqual(deletion(admin, 'notes', ''), { url: '/api/admin/bundles/notes' })
  assert.deepEqual(deletion(admin, 'notes', 'notes'), { url: '/api/admin/bundles/notes?confirm=notes' })
  assert.match(deletion(admin, 'notes', 'other').problem, /^Type notes to delete the base, or leave the field empty/)
  // A slug of another alphabet travels encoded.
  assert.deepEqual(deletion(owner, 'a b', 'a b'), { url: '/api/admin/bundles/a%20b?confirm=a%20b' })
})

test('the tool groups of a grant as a row says them', () => {
  assert.equal(groupsInWords(undefined), 'every group')
  assert.equal(groupsInWords([]), 'every group')
  assert.equal(groupsInWords(['lint', 'tasks']), 'tasks, lint')
  assert.equal(groupsInWords(['memory']), 'memory')
})
