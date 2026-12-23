import { describe, it, expect } from 'vitest'
import { directoryParams, directoryURL, nextDirectoryPage } from './directoryRoutes'
describe('public directory navigation', () => {
  it('preserves search and page context through profiles and return links', () => {
    const url = directoryURL('players', 3, 10, 'Name %_! 日本語', 'player-id')
    expect(url.startsWith('#/players/player-id?')).toBe(true)
    expect(directoryParams('players', url.split('?')[1]!)).toEqual({ page: 3, size: 10, search: 'Name %_! 日本語' })
    expect(directoryURL('players', 1, 10, 'new search')).toContain('page=1&')
  })
  it('supports old links with bounded defaults and rejects invalid pagination', () => {
    expect(directoryParams('servers', '')).toEqual({ page: 1, size: 5, search: '' })
    expect(directoryParams('players', 'q=example').size).toBe(25)
    for (const query of ['page=0', 'page=-1', 'page=1.5', 'page=100001', 'page=', 'page=1&page=2', 'page_size=51', 'page=1e3', 'page=01']) expect(() => directoryParams('players', query)).toThrow()
    expect(() => directoryParams('servers', 'page_size=26')).toThrow()
    expect(nextDirectoryPage(99999, true)).toBe(100000)
    expect(nextDirectoryPage(100000, true)).toBeNull()
    expect(nextDirectoryPage(1, false)).toBeNull()
  })
})
