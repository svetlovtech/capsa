import test from 'node:test'
import assert from 'node:assert/strict'
import { nextDay, rangeParams, rangeWords } from '../src/search-range.js'

// inZone runs a case under a named zone, whatever the host's: TZ is Node's to change in a test.
const had = process.env.TZ
const inZone = (zone, body) => {
  process.env.TZ = zone
  try {
    return body()
  } finally {
    if (had === undefined) delete process.env.TZ
    else process.env.TZ = had
  }
}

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

test('both days empty send no parameter', () => {
  assert.deepEqual(rangeParams('', ''), {})
})

// A day goes as the first instant of the browser's own day, with the zone's
// offset — never as a date the server reads as a midnight of UTC. The zones
// are named beside their cases, one east of the zero meridian and one west.
test('east of the zero meridian (Moscow, +03:00): each leg is its day’s first instant, a «to» day the next day’s', () => {
  inZone('Europe/Moscow', () => {
    // An empty day leaves that side open.
    assert.deepEqual(rangeParams('2026-11-01', ''), { created_after: '2026-11-01T00:00:00+03:00' })
    assert.deepEqual(rangeParams('', '2026-11-30'), { created_before: '2026-12-01T00:00:00+03:00' })
    // The day whole, both bounds inclusive.
    assert.deepEqual(rangeParams('2026-11-01', '2026-11-30'), { created_after: '2026-11-01T00:00:00+03:00', created_before: '2026-12-01T00:00:00+03:00' })
    assert.deepEqual(rangeParams('2026-11-15', '2026-11-15'), { created_after: '2026-11-15T00:00:00+03:00', created_before: '2026-11-16T00:00:00+03:00' })
    assert.deepEqual(rangeParams('2026-01-01', '2026-12-31'), { created_after: '2026-01-01T00:00:00+03:00', created_before: '2027-01-01T00:00:00+03:00' })
  })
})

test('west of the zero meridian (Los Angeles): each leg carries the offset of its own day, across the zone’s change of clock', () => {
  inZone('America/Los_Angeles', () => {
    // The clocks fall back in the night after the 1st of November: that day begins before it.
    assert.deepEqual(rangeParams('2026-11-01', '2026-11-02'), { created_after: '2026-11-01T00:00:00-07:00', created_before: '2026-11-03T00:00:00-08:00' })
    // The clocks spring forward on the 8th of March: the next day begins after it.
    assert.deepEqual(rangeParams('2026-03-07', '2026-03-08'), { created_after: '2026-03-07T00:00:00-08:00', created_before: '2026-03-09T00:00:00-07:00' })
  })
})

test('a midnight the zone skips is its day’s first hour; one it lives twice is the earlier', () => {
  // Santiago skips that day's midnight; Havana lives its first hour twice.
  assert.deepEqual(inZone('America/Santiago', () => rangeParams('2026-09-06', '')), { created_after: '2026-09-06T01:00:00-03:00' })
  assert.deepEqual(inZone('America/Havana', () => rangeParams('2026-11-01', '')), { created_after: '2026-11-01T00:00:00-04:00' })
})

test('at the zero meridian the stamp says Z; a year under 100 stays its own; a value that names no day goes as it stands', () => {
  inZone('UTC', () => {
    assert.deepEqual(rangeParams('2026-11-01', '2026-11-30'), { created_after: '2026-11-01T00:00:00Z', created_before: '2026-12-01T00:00:00Z' })
    assert.deepEqual(rangeParams('0099-12-31', '0099-12-31'), { created_after: '0099-12-31T00:00:00Z', created_before: '0100-01-01T00:00:00Z' })
    assert.deepEqual(rangeParams('20261-11-30', '20261-11-30'), { created_after: '20261-11-30', created_before: '20261-11-30' })
  })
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
