// The marking of a hit's snippet: the rule as the Search page pins it — a term is a run of letters and digits,
// marked where it stands whole, whatever its case, with no prefix and no stemming.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { MARKS, piecesOf, readWords, termsOf } from '../src/search-mark.js'

const marked = (pieces) => pieces.filter((p) => typeof p !== 'string').map((p) => p.mark)

test('the terms are the query’s runs of letters and digits, lowercased, each once', () => {
  assert.deepEqual(termsOf('Backend runet BACKEND'), ['backend', 'runet'])
  assert.deepEqual(termsOf('memory_list don’t'), ['memory', 'list', 'don', 't'], 'an underscore separates, and an apostrophe is one too')
  assert.deepEqual(termsOf('记忆库 memory'), ['记忆库', 'memory'], 'a run of Han is one term')
  assert.deepEqual(termsOf('--- … ___'), [], 'a query with no letters and digits has no terms')
  assert.deepEqual(termsOf(''), [])
  assert.deepEqual(termsOf(undefined), [])
})

test('a term is marked where it stands whole, whatever its case', () => {
  const pieces = piecesOf('To Restore the base, click Restore now.', 'restore')
  assert.deepEqual(marked(pieces), ['Restore', 'Restore'])
  assert.deepEqual(piecesOf('backend_runet_ip is the identifier', 'backend runet'), [{ mark: 'backend' }, '_', { mark: 'runet' }, '_ip is the identifier'], 'an underscore separates: both terms stand whole in the identifier')
})

test('no prefix and no stemming', () => {
  assert.deepEqual(piecesOf('the statuses of the statusless', 'status'), ['the statuses of the statusless'], '`status` does not mark `statuses`')
  assert.deepEqual(piecesOf('restored', 'restore'), ['restored'])
  assert.deepEqual(piecesOf('记忆库', '记忆库'), [{ mark: '记忆库' }], 'a run of Han, whole, is marked')
  assert.deepEqual(piecesOf('这是记忆库', '记忆库'), ['这是记忆库'], 'a Han term inside a longer run is not whole')
})

test('no term of the query is no mark, and the text stands as it is', () => {
  assert.deepEqual(piecesOf('A vector hit may hold none of the terms.', ''), ['A vector hit may hold none of the terms.'])
  assert.deepEqual(piecesOf('anything', '???'), ['anything'])
  assert.deepEqual(piecesOf('', 'term'), [])
  assert.deepEqual(piecesOf(undefined, 'term'), [])
})

test('at most fifty marks', () => {
  const text = Array.from({ length: 60 }, () => 'word').join(' ')
  const pieces = piecesOf(text, 'word')
  assert.equal(marked(pieces).length, MARKS)
  const rest = pieces.filter((p) => typeof p === 'string').join('')
  assert.equal(rest.split('word').length - 1, 10, 'the rest stand unmarked, in the text as it is')
})

test('the counters in words, «never opened» where no row stands and «Counters unavailable» where the read failed', () => {
  assert.equal(readWords(undefined), 'never opened')
  assert.equal(readWords(null), 'never opened')
  assert.equal(readWords({ opened: 3, shown: 9, use: 3.012 }), 'opened 3 · shown 9 · use 3.012')
  // A read that failed is said apart from a successful read that found no row — whatever a hit carries.
  assert.equal(readWords(undefined, true), 'Counters unavailable')
  assert.equal(readWords({ opened: 3, shown: 9, use: 3.012 }, true), 'Counters unavailable')
})
