import test from 'node:test'
import assert from 'node:assert/strict'
import { defaultChoice, switches, toolGroups } from '../src/status-lines.js'

test('a reranker line names the two switches as the status gives them', () => {
  // Each clause is unbreakable: a narrow figure wraps between the switches, never inside one.
  assert.equal(switches({ words: true, vector: false }), 'the\u00a0words:\u00a0on · the\u00a0vectors:\u00a0off')
  assert.equal(switches({ words: false, vector: true }), 'the\u00a0words:\u00a0off · the\u00a0vectors:\u00a0on')
})

test("the Search screen's Default is said by the server's switches, never by the page", () => {
  assert.equal(defaultChoice({ rerank: { words: true, vector: false } }), 'Default — on for the words, off for the vectors')
  assert.equal(defaultChoice({ rerank: { words: false, vector: true } }), 'Default — off for the words, on for the vectors')
  assert.equal(defaultChoice({ reranker: 'stub' }), 'Default')
})

test('State draws the tool groups from the status and says nothing of a group that is off', () => {
  assert.equal(toolGroups({ tools: ['memory', 'tasks', 'lint'] }), 'Tool groups: memory · tasks · lint')
  assert.equal(toolGroups({ tools: ['memory'] }), 'Tool groups: memory')
  assert.equal(toolGroups({ tools: ['memory', 'literal'] }), 'Tool groups: memory · literal')
})

test('the core group alone is said by what it is; a status without the list draws nothing', () => {
  assert.equal(toolGroups({ tools: ['core'] }), 'Tool groups: core — the five tools every agent needs')
  assert.equal(toolGroups({}), null)
  assert.equal(toolGroups({ tools: [] }), null)
})
