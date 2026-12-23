import { describe, expect, it } from 'vitest'
import { contrast, readable } from './look'
describe('own colours', () => {
  it('keeps every colour readable in both themes', () => {
    expect(contrast('#ffffff', '#000000')).toBeCloseTo(21)
    for (const colour of ['#000000', '#ffffff', '#0000ff', '#ffff00', '#3b82f6', '#7f7f7f']) for (const mode of ['dark', 'light']) {
      const v = readable(colour, mode)
      expect(contrast(v.accent, mode === 'light' ? '#f4f4f5' : '#15181b')).toBeGreaterThanOrEqual(4.5)
      expect(contrast(v.accent, v.text)).toBeGreaterThanOrEqual(4.5)
    }
    expect(readable('#3b82f6', 'dark').accent).toBe('#3b82f6')
  })
})
