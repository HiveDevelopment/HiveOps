import { describe, expect, it } from 'vitest'
import { formatMap } from './maps'
describe('verified map names', () => {
  it('uses game identifiers instead of guessing from their text', () => {
    expect(formatMap('mp_boneyard')).toBe('Scrapyard')
    expect(formatMap('mp_checkpoint')).toBe('Karachi')
    expect(formatMap('mp_subbase')).toBe('Sub Base')
    expect(formatMap('mp_terminal')).toBe('Terminal')
    expect(formatMap('mp_airport')).toBe('Terminal')
    expect(formatMap('mp_unknown_custom')).toBe('mp_unknown_custom')
    expect(formatMap()).toBe('Map unavailable')
  })
})
