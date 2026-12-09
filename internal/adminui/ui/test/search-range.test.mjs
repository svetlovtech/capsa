import test from 'node:test'
import assert from 'node:assert/strict'
import { nextDay, rangeParams, rangeWords } from '../src/search-range.js'

test('the day after a «to» day: the month’s end, the year’s end, a leap day and a year under 100', () => {
  assert.equal(nextDay('2026-11-30'), '2026-12-01')
  assert.equal(nextDay('2026-12-31'), '2027-01-01')
  assert.equal(nextDay('2028-02-28'), '2028-02-29')
  assert.equal(nextDay('2028-02-29'), '2028-03-01')
  assert.equal(nextDay('2100-02-28'), '2100-03-01')
  assert.equal(nextDay('0099-12-31'), '0100-01-01')
  assert.equal(nextDay('0004-02-28'), '0004-02-29')
  // A value that names no day is given back: the server refuses it and names the parameter.
  assert.equal(nextDay('20261-11-30'), '20261-11-30')
})

test('both days empty send no parameter; an empty day leaves its side open', () => {
  assert.deepEqual(rangeParams('', ''), {})
  assert.deepEqual(rangeParams('2026-11-01', ''), { created_after: '2026-11-01' })
  assert.deepEqual(rangeParams('', '2026-11-30'), { created_before: '2026-12-01' })
})

test('a «to» day goes as the day after it — the day whole, both bounds inclusive', () => {
  assert.deepEqual(rangeParams('2026-11-01', '2026-11-30'), { created_after: '2026-11-01', created_before: '2026-12-01' })
  assert.deepEqual(rangeParams('2026-11-15', '2026-11-15'), { created_after: '2026-11-15', created_before: '2026-11-16' })
  assert.deepEqual(rangeParams('2026-01-01', '2026-12-31'), { created_after: '2026-01-01', created_before: '2027-01-01' })
})

test('a «from» later than its «to» is refused: nothing is sent', () => {
  assert.equal(rangeParams('2026-11-30', '2026-11-01'), null)
  assert.equal(rangeParams('2027-01-01', '2026-12-31'), null)
  assert.equal(rangeParams('2026-11-02', '2026-11-01'), null)
})

test('the caption names the range in the screen’s words — the days as they were chosen', () => {
  assert.equal(rangeWords('2026-11-01', '2026-11-30'), 'written 2026-11-01 … 2026-11-30')
  assert.equal(rangeWords('2026-11-15', '2026-11-15'), 'written 2026-11-15')
  assert.equal(rangeWords('2026-11-01', ''), 'written from 2026-11-01')
  assert.equal(rangeWords('', '2026-11-30'), 'written up to 2026-11-30')
  assert.equal(rangeWords('', ''), '')
})
