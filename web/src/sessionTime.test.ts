import { describe, expect, it } from 'vitest'
import { sessionDuration, sessionState } from './sessionTime'
describe('observed session display', () => {
  it('formats measured time without inventing elapsed wall time', () => {
    expect(sessionDuration(0)).toBe('0s')
    expect(sessionDuration(65)).toBe('1m 5s')
    expect(sessionDuration(3661)).toBe('1h 1m 1s')
    expect(sessionDuration(Number.NaN)).toBe('0s')
  })
  it('labels open observations with their uncertainty', () => {
    expect(sessionState('observed')).toBe('In the game')
    expect(sessionState('unconfirmed')).toBe('Unconfirmed')
    expect(sessionState('historical')).toBe('Imported')
    expect(sessionState('unexpected')).toBe('Unconfirmed')
  })
})
