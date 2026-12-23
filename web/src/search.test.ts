import { describe, expect, it } from 'vitest'
import { dayEnd, dayStart, listLines, withRole } from './search'
describe('search and settings helpers', () => {
  it('covers whole days', () => {
    expect(dayStart('')).toBe(0)
    expect(dayStart('nonsense')).toBe(0)
    expect(new Date(dayStart('2026-03-01')).getHours()).toBe(0)
    expect(new Date(dayEnd('2026-03-01') + 1).getDate()).toBe(2)
  })
  it('stores only changes to a role', () => {
    const changed = withRole({}, 'viewer', 'chat.read', false, true)
    expect(changed).toEqual({ viewer: { 'chat.read': false } })
    expect(withRole(changed, 'viewer', 'chat.read', true, true)).toEqual({})
    expect(changed).toEqual({ viewer: { 'chat.read': false } })
  })
  it('reads lists', () => { expect(listLines(' 10.0.0.0/8,\n::1\n\n')).toEqual(['10.0.0.0/8', '::1']) })
})
