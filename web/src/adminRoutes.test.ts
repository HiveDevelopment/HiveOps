import { describe, expect, it } from 'vitest'
import { adminURL, isStaffRoute, parseAdminRoute } from './adminRoutes'
describe('admin navigation', () => {
  it('round trips sections and server links without using public routes', () => {
    for (const page of ['dashboard', 'activity', 'servers', 'players', 'leaderboard', 'chat', 'team', 'site', 'commands', 'reports', 'alerts', 'messages', 'protection', 'radar', 'cheats', 'script', 'plugins', 'ranks', 'staff', 'audit', 'diagnostics', 'account']) expect(parseAdminRoute(adminURL({ page }))).toEqual({ page })
    for (const mode of ['detail', 'edit'] as const) expect(parseAdminRoute(adminURL({ page: 'servers', serverID: 'server-123', mode }))).toEqual({ page: 'servers', serverID: 'server-123', mode })
    expect(parseAdminRoute(adminURL({ page: 'players', playerID: 'player-1' }))).toEqual({ page: 'players', playerID: 'player-1' })
    for (const tab of ['stats', 'penalties', 'notes', 'chat', 'sessions', 'addresses'] as const) expect(parseAdminRoute(adminURL({ page: 'players', playerID: 'player-1', tab }))).toEqual({ page: 'players', playerID: 'player-1', tab })
    for (const section of ['penalties', 'console', 'log'] as const) expect(parseAdminRoute(adminURL({ page: 'servers', serverID: 'server-123', mode: 'detail', section }))).toEqual({ page: 'servers', serverID: 'server-123', mode: 'detail', section })
    for (const route of [{ page: 'players', search: 'a&b #1' }, { page: 'chat', search: 'gg', message: 'event-1' }, { page: 'chat', search: '' }]) expect(parseAdminRoute(adminURL(route))).toEqual(route)
    expect(parseAdminRoute('#/admin/chat?q=a&message=%2F')).toEqual({ page: 'chat', search: 'a' })
    expect(parseAdminRoute('#/admin/leaderboard?sort=kd&page=2')).toEqual({ page: 'leaderboard' })
    expect(parseAdminRoute('#/admin/servers/new')).toEqual({ page: 'servers', mode: 'new' })
    expect(isStaffRoute('#/admin/servers/server-123')).toBe(true)
    expect(isStaffRoute('#/servers')).toBe(false)
    expect(isStaffRoute('#/administrator')).toBe(false)
  })
  it('handles old links and rejects malformed or unknown private routes', () => {
    expect(parseAdminRoute('#/admin')).toEqual({ page: 'dashboard' })
    expect(parseAdminRoute('#/admin/rcon')).toEqual({ page: 'servers' })
    for (const hash of ['#/admin/nope', '#/admin/staff/edit', '#/admin/servers/%', '#/admin/servers/a%2Fb', '#/admin/servers/a/edit/nope', '#/admin/servers/a/nope', '#/admin/servers/a/log/nope', '#/admin/players/', '#/admin/players/a%2Fb', '#/admin/players/a/nope', '#/admin/players/a/chat/nope', '#/admin/staff?q=a']) expect(parseAdminRoute(hash)).toEqual({ page: 'missing' })
  })
})

it('opens the 3D view of the live radar', () => {
  expect(parseAdminRoute(adminURL({ page: 'radar', part: 'match' }))).toEqual({ page: 'radar', part: 'match' })
  for (const path of ['x', 'match/a', '']) expect(parseAdminRoute(`#/admin/radar/${path}`)).toEqual({ page: 'missing' })
})

describe('addresses for the pages of plugins', () => {
  it('opens parts of the leaderboard and of the statistics', () => {
    for (const path of ['games?map=mp_rust', 'match/12', 'hiveops', 'one/two/3', 'maps/mp_rust']) expect(parseAdminRoute(`#/admin/leaderboard/${path}`)).toEqual({ page: 'leaderboard' })
    for (const path of ['../x', 'a/b/c/d', 'a%2Fb', '']) expect(parseAdminRoute(`#/admin/leaderboard/${path}`)).toEqual({ page: 'missing' })
    const route = { page: 'players', playerID: 'p1', tab: 'stats' as const, part: 'weapons' }
    expect(parseAdminRoute(adminURL(route))).toEqual(route)
    for (const path of ['weapons', 'stats/A', 'stats/', 'stats/a/b', 'notes/a']) expect(parseAdminRoute(`#/admin/players/p1/${path}`)).toEqual({ page: 'missing' })
  })
})
