// The console by role and level — run by `npm test` (node --test, no
// dependency). Every login and every slug below is invented for the test.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  firstRoute,
  given,
  hasGroup,
  holds,
  isAdmin,
  landsOn,
  levelOn,
  mayUse,
  memberStatus,
  notGiven,
  ownsAny,
  refused,
  roleInWords,
  sectionsFor,
  within,
} from '../src/access.js'

// The rail as the shell declares it: a section's own route, or a section of a
// switcher with the screens beside it.
const sections = [
  { path: '/', label: 'Today' },
  { path: '/search', label: 'Search' },
  { path: '/browse', label: 'Memory', screens: [{ path: '/browse' }, { path: '/map' }, { path: '/hygiene' }] },
  { path: '/board', label: 'Tasks', plugin: 'tasks' },
  { path: '/logs', label: 'Activity', screens: [{ path: '/logs' }, { path: '/pulse' }, { path: '/replay' }, { path: '/journal' }] },
  { path: '/state', label: 'System', screens: [{ path: '/state' }, { path: '/tokens' }, { path: '/users' }, { path: '/plugins' }] },
  { path: '/api', label: 'API' },
]
const groups = [
  { label: 'Workspace', paths: ['/', '/search', '/browse'] },
  { label: 'Operations', paths: ['/board', '/logs'] },
  { label: 'Administration', paths: ['/state', '/api'] },
]

const admin = { login: 'avery', role: 'admin', plugins: ['tasks'] }
const owner = { login: 'blake', role: 'user', bases: [{ slug: 'atlas', level: 'owner' }, { slug: 'boreas', level: 'read' }], plugins: ['tasks'] }
const reader = { login: 'casey', role: 'user', bases: [{ slug: 'atlas', level: 'read' }], plugins: ['tasks'] }

test('an administrator’s rail is every section, in the table’s order', () => {
  assert.deepEqual(
    sectionsFor(admin, sections, groups).map((section) => section.path),
    ['/', '/search', '/browse', '/board', '/logs', '/state', '/api'],
  )
  // The answer names bases for an administrator too: the role decides alone.
  assert.deepEqual(sectionsFor({ ...admin, bases: [{ slug: 'atlas', level: 'read' }] }, sections, groups), sections)
})

test('a user’s rail is the sections in which they work, whatever their level', () => {
  // The level is on a grant, not on the user: an owner's rail is a reader's.
  for (const me of [owner, reader, { login: 'drew', role: 'user', plugins: ['tasks'] }]) {
    assert.deepEqual(
      sectionsFor(me, sections, groups).map((section) => section.path),
      ['/', '/search', '/browse', '/board', '/logs'],
    )
  }
  assert.equal(isAdmin(admin), true)
  assert.equal(isAdmin(owner), false)
  assert.equal(isAdmin(null), false)
})

test('a section of a plugin that is off is in no rail, and its route lands on the first screen', () => {
  const off = { ...admin, plugins: [] }
  const paths = ['/', '/search', '/browse', '/logs', '/state', '/api']
  assert.deepEqual(sectionsFor(off, sections, groups).map((section) => section.path), paths)
  assert.equal(landsOn('/board', off, sections, groups), '/', 'the rule that stands: the first screen shown')
  // A plugin /me does not name at all (an answer without the field) is off alike.
  const { plugins, ...bare } = admin
  assert.deepEqual(sectionsFor(bare, sections, groups).map((section) => section.path), paths)
  // A section of no plugin is never dropped.
  assert.equal(sectionsFor(off, sections, groups).some((section) => section.path === '/browse'), true)
})

test('the first screen is the first of the rail: Today for every role', () => {
  assert.equal(firstRoute(admin, sections, groups), '/')
  assert.equal(firstRoute(owner, sections, groups), '/')
})

test('a route of the Administration is taken to a user’s first screen, and stays an administrator’s', () => {
  const administration = ['/state', '/tokens', '/users', '/plugins', '/api']
  for (const route of administration) {
    assert.equal(landsOn(route, admin, sections, groups), route)
    assert.equal(landsOn(route, owner, sections, groups), '/')
    assert.equal(landsOn(route, reader, sections, groups), '/')
  }
})

test('the Plugins screen is an administrator’s whatever is on: it stays in the rail with no plugin, and a user never lands on it', () => {
  const none = { ...admin, plugins: [] }
  assert.equal(landsOn('/plugins', none, sections, groups), '/plugins')
  assert.equal(within('/plugins', sectionsFor(none, sections, groups)), true)
  // A user's rail holds every screen of the Administration's sections for none of them.
  for (const me of [owner, { ...owner, plugins: [] }]) {
    assert.equal(landsOn('/plugins', me, sections, groups), '/')
    assert.equal(within('/plugins', sectionsFor(me, sections, groups)), false)
  }
})

test('a user keeps every screen of their sections, and a route under one', () => {
  for (const route of ['/', '/search', '/browse', '/browse/atlas/howto/print-run', '/map', '/map/atlas', '/hygiene/atlas', '/board', '/board/atlas', '/logs', '/pulse', '/replay', '/replay/atlas', '/journal']) {
    assert.equal(landsOn(route, owner, sections, groups), route, route)
  }
})

test('an unknown route is the page’s own, for every role', () => {
  for (const me of [admin, owner]) {
    assert.equal(landsOn('/nope', me, sections, groups), '/nope')
    assert.equal(landsOn('/states', me, sections, groups), '/states')
  }
  assert.equal(within('/nope', sections), false)
  assert.equal(within('/map/atlas', sections), true)
})

test('the level on a base is the grant’s, and an administrator’s is owner on every base', () => {
  assert.equal(levelOn(admin, 'atlas'), 'owner')
  assert.equal(levelOn(admin, 'unknown'), 'owner')
  assert.equal(levelOn(owner, 'atlas'), 'owner')
  assert.equal(levelOn(owner, 'boreas'), 'read')
  assert.equal(levelOn(owner, 'ceres'), null)
  assert.equal(levelOn(reader, 'ceres'), null)
  assert.equal(levelOn(null, 'atlas'), null)
})

test('a level stands for every one before it, and a base not given holds none', () => {
  // An owner reads and stores; a writer reads; a reader reads alone.
  const writer = { login: 'erin', role: 'user', bases: [{ slug: 'atlas', level: 'write' }] }
  assert.deepEqual(
    [owner, writer, reader].map((me) => ['read', 'write', 'owner'].map((level) => holds(me, 'atlas', level))),
    [
      [true, true, true],
      [true, true, false],
      [true, false, false],
    ],
  )
  // A base the session is not given holds nothing — it is 404 at the server.
  assert.deepEqual(['read', 'write', 'owner'].map((level) => holds(reader, 'boreas', level)), [false, false, false])
  assert.equal(holds(admin, 'ceres', 'owner'), true)
  assert.equal(holds(null, 'atlas', 'read'), false)
})

test('an owner’s screen stands on a base they own, alone', () => {
  assert.equal(ownsAny(owner, ['atlas']), true)
  assert.equal(ownsAny(owner, ['atlas', 'boreas']), true)
  assert.equal(ownsAny(owner, ['boreas']), false)
  assert.equal(ownsAny(owner, []), false)
  assert.equal(ownsAny(admin, ['ceres']), true)
  assert.equal(ownsAny(reader, ['atlas']), false)
})

test('the role is named in words', () => {
  assert.equal(roleInWords(admin), 'administrator')
  assert.equal(roleInWords(owner), 'member')
})

test('a user’s figures are the sums over their bases alone', () => {
  const bases = [
    { slug: 'atlas', level: 'owner', concepts: 12, chunks: 40, indexed: 30 },
    { slug: 'boreas', level: 'read', concepts: 3, chunks: 10, indexed: 10 },
  ]
  const status = memberStatus(bases)
  assert.equal(status.member, true)
  assert.deepEqual([status.chunks_total, status.chunks_indexed], [50, 40])
  // The rows are the bases as the route answered them, their level with them.
  assert.deepEqual(status.bundles.map((base) => [base.slug, base.level]), [
    ['atlas', 'owner'],
    ['boreas', 'read'],
  ])
  // A count the answer lacks is zero; nothing read yet is null — not an error.
  assert.deepEqual([memberStatus([{ slug: 'ceres' }]).chunks_total, memberStatus([]).chunks_indexed], [0, 0])
  assert.equal(memberStatus(null), null)
  assert.equal(memberStatus(undefined), null)
})

test('a grant that names no group gives every group, and an administrator has every group', () => {
  const narrow = { login: 'fallon', role: 'user', bases: [{ slug: 'atlas', level: 'write', groups: ['tasks', 'lint'] }] }
  // A grant that names none gives every group of the installation.
  assert.equal(hasGroup(owner, 'atlas', 'tasks'), true)
  assert.equal(hasGroup(owner, 'atlas', 'literal'), true)
  // A grant that names some: those alone — and memory, which is never refused.
  assert.deepEqual(
    ['memory', 'tasks', 'lint', 'core', 'literal'].map((group) => hasGroup(narrow, 'atlas', group)),
    [true, true, true, false, false],
  )
  assert.equal(hasGroup({ login: 'gil', role: 'user', bases: [{ slug: 'atlas', level: 'write', groups: ['core'] }] }, 'atlas', 'memory'), true)
  assert.equal(hasGroup(admin, 'ceres', 'tasks'), true)
  // A base the session is not given gives none.
  assert.equal(hasGroup(narrow, 'boreas', 'tasks'), false)
  assert.equal(hasGroup(null, 'atlas', 'memory'), false)
})

test('a screen’s routes are answered where the level and the tool group are both held', () => {
  const narrow = { login: 'fallon', role: 'user', bases: [{ slug: 'atlas', level: 'write', groups: ['lint'] }, { slug: 'boreas', level: 'read' }] }
  // The editor is memory at write; the board is tasks at read; the fixes are lint at write.
  assert.equal(mayUse(narrow, 'atlas', 'write', 'lint'), true)
  assert.equal(mayUse(narrow, 'atlas', 'read', 'tasks'), false)
  // Memory is never refused: the editor is a writer’s whatever groups the grant names.
  assert.equal(mayUse(narrow, 'atlas', 'write', 'memory'), true)
  assert.equal(mayUse(narrow, 'boreas', 'read', 'tasks'), true)
  assert.equal(mayUse(narrow, 'boreas', 'write', 'tasks'), false)
  assert.equal(mayUse(admin, 'ceres', 'owner', 'memory'), true)
})

test('a line says why a screen is refused: the level, the group, or a base not given', () => {
  const narrow = { login: 'fallon', role: 'user', bases: [{ slug: 'atlas', level: 'write', groups: ['lint'] }] }
  // Nothing is said where the session is answered.
  assert.equal(refused(owner, 'atlas', 'write', 'tasks', 'a task on the board', 'moved by a writer or an owner of the base'), null)
  assert.equal(refused(reader, 'atlas', 'read', 'tasks', 'the board'), null)
  assert.equal(refused(admin, 'ceres', 'write', 'memory', 'a concept', 'stored by a writer or an owner of the base'), null)
  // A reader: who does it instead.
  assert.equal(refused(reader, 'atlas', 'write', 'tasks', 'a task on the board', 'moved by a writer or an owner of the base'), 'You are a reader of atlas: a task on the board is moved by a writer or an owner of the base.')
  // A grant whose groups leave the screen's out; memory is never one of them.
  assert.equal(refused(narrow, 'atlas', 'write', 'tasks', 'a task on the board', 'moved by a writer or an owner of the base'), 'Your grant on atlas names no `tasks` group, so a task on the board is not answered to you. An owner of the base or an administrator gives the group.')
  assert.equal(refused(narrow, 'atlas', 'read', 'tasks', 'the board'), 'Your grant on atlas names no `tasks` group, so the board is not answered to you. An owner of the base or an administrator gives the group.')
  assert.equal(refused(narrow, 'atlas', 'write', 'memory', 'the editor'), null)
  // A base the session is not given.
  assert.equal(refused(reader, 'ceres', 'write', 'tasks', 'a task on the board'), notGiven('ceres'))
  assert.equal(notGiven('ceres'), 'ceres is not given to you, or is no more. An owner of the base or an administrator gives it.')
})

test('the bases a session is given, and none named for an administrator', () => {
  assert.deepEqual(given(owner), ['atlas', 'boreas'])
  assert.deepEqual(given({ login: 'drew', role: 'user' }), [])
  assert.equal(given(admin), null)
})
