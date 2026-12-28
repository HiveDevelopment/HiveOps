import { describe, expect, it } from 'vitest'
import { isPage, tidyAddress } from './address'

describe('addresses', () => {
  it('knows its own pages', () => {
    for (const v of ['/', '/servers', '/players/ab?q=1', '/leaderboard/match/12', '/live/a', '/servers/a/live', '/login', '/admin', '/admin/site/about', '/leaderboard?page=2']) expect(isPage(v)).toBe(true)
    for (const v of ['', '/nope', '/administrator', '/api/public', '/assets/x.js', '/plugin-files/a', '//evil.example', '/banners/a.svg']) expect(isPage(v)).toBe(false)
  })
  it('opens links from before', () => {
    expect(tidyAddress('/', '', '#/leaderboard?page=2')).toBe('/leaderboard?page=2')
    expect(tidyAddress('/players', '?q=a', '#/admin/servers/a')).toBe('/admin/servers/a')
    for (const v of ['#//evil.example', '#/nope', '#/']) expect(tidyAddress('/', '', v)).toBe('/')
  })
  it('drops a slash at the end only', () => {
    expect(tidyAddress('/leaderboard/', '?page=2', '')).toBe('/leaderboard?page=2')
    expect(tidyAddress('/', '?a=1', '#main')).toBe('/?a=1')
    expect(tidyAddress('/players', '', '')).toBe('/players')
  })
})
