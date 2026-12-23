import { describe, expect, it } from 'vitest'
import type { GameServer, User } from './api'
import { actionItems, allPlayers, foundItems, isSearchKey, pageItems, searchable, serverItems, startsWords, stillMatching, type Context, type Found } from './palette'

const server = (id: string, name: string, rcon = false): GameServer => ({ id, name, address: '10.0.0.1', port: 28960, game: 'iw4x', created_at: 1, permissions: { server_id: id, manage: false, rcon_read: rcon, rcon_execute: false, moderate: false } })
const user = (role: string, permissions: string[]): User => ({ id: role, username: role, role, permissions, two_factor: false, must_enroll: false })
const context = (u: User | null, servers: GameServer[] = []): Context => ({ user: u, servers, onPublic: false, about: false, canTheme: true })
const none: Found = { players: [], more_players: false, servers: [], commands: [], unavailable: [] }
const labels = (items: { label: string }[]) => items.map(i => i.label)
const key = (key: string, more = {}) => ({ key, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, isComposing: false, target: null, ...more })

describe('site search', () => {
  it('offers pages by role and permission', () => {
    expect(labels(pageItems(context(null), ''))).toEqual(['Servers', 'Players', 'Leaderboard', 'Commands'])
    expect(labels(pageItems({ ...context(null), about: true }, 'rules'))).toEqual(['About'])
    const viewer = context(user('viewer', ['players.read']))
    expect(labels(pageItems(viewer, 'player'))).toEqual(['Player directory'])
    for (const hidden of ['audit', 'christmas', 'website settings', 'discord', 'vpn', 'staff accounts']) expect(pageItems(viewer, hidden)).toEqual([])
    const owner = context(user('owner', ['audit.read', 'alerts.read']))
    expect(labels(pageItems(owner, 'discord'))).toEqual(['Messages', 'About page'])
    expect(pageItems(owner, 'christmas').map(i => i.href)).toEqual(['#/admin/site/festive'])
    expect(labels(pageItems(owner, 'website settings'))[0]).toBe('Website settings')
    expect(labels(pageItems(owner, ''))).not.toContain('Festive look')
    expect(labels(pageItems(owner, 'al'))[0]).toBe('Alerts')
  })
  it('keeps signing out and adding servers for people who type them', () => {
    const owner = context(user('owner', []))
    expect(actionItems(owner, '')).toEqual([])
    expect(labels(actionItems(owner, 'sign out'))).toEqual(['Sign out'])
    expect(labels(actionItems(owner, 'add server'))).toEqual(['Add a server'])
    expect(actionItems(context(user('admin', [])), 'add server')).toEqual([])
    expect(labels(actionItems(context(null), 'login'))).toEqual(['Staff sign in'])
    expect(actionItems({ ...context(null), canTheme: false }, 'theme')).toEqual([])
  })
  it('opens servers and only the sections an account can read', () => {
    const c = context(user('admin', ['penalties.read']), [server('a', 'Alpha', true), server('b', 'Beta')])
    expect(serverItems(c, 'alpha').map(i => i.href)).toEqual(['#/admin/servers/a', '#/admin/servers/a/penalties', '#/admin/servers/a/console', '#/admin/servers/a/log'])
    expect(labels(serverItems(c, 'alpha console'))).toEqual(['Alpha · Console'])
    expect(serverItems(c, 'beta console')).toEqual([])
    expect(serverItems(c, 'console')).toEqual([])
    expect(serverItems(context(null, c.servers), 'alpha')).toEqual([])
  })
  it('links results to pages the reader can open', () => {
    const found: Found = { ...none, more_players: true, players: [{ id: 'p1', game: 'iw4x', name: '^1Ann', matched: 'Old^7Ann', last_observed_at: 1 }, { id: 'p2', game: 'iw4x', name: 'Ben', last_observed_at: 1, public: true }], servers: [{ id: 'a', name: 'Alpha', game: 'iw4x', place: 1 }, { id: 'c', name: 'Gamma', game: 'iw4x', place: 6 }], penalties: [{ id: 'x', player_id: 'p1', name: 'Ann', kind: 'ban', reason: 'aim', server_id: 'a', server_name: 'Alpha', created_at: 1 }], chat: [{ id: 'm1', server_id: 'a', server_name: 'Alpha', player_id: 'p1', name: 'Ann', message: 'hi an', observed_at: 1 }] }
    const staff = foundItems(context(user('viewer', ['players.read']), [server('a', 'Alpha')]), found, 'an')
    expect(staff.map(i => i.href)).toEqual(['#/admin/players/p1', '#/players/p2?page=1&page_size=25&q=an', '#/admin/players?q=an', '#/servers?page=2&page_size=5&server=c', '#/admin/players/p1/penalties', '#/admin/chat?q=an&message=m1'])
    expect(staff[0]!.label).toBe('Ann'); expect(staff[0]!.detail).toContain('OldAnn')
    expect(foundItems(context(user('viewer', [])), found, 'an').find(i => i.group === 'Penalties')!.href).toBe('#/admin/servers/a/penalties')
    expect(foundItems(context(null), { ...found, penalties: undefined, chat: undefined }, 'an').filter(i => i.group === 'Servers')).toHaveLength(2)
    expect(allPlayers(context(null), 'a&b')).toBe('#/players?page=1&page_size=25&q=a%26b')
    expect(labels(stillMatching(staff, 'ann'))).toEqual(['Ann', 'Ann · Permanent ban', 'hi an'])
  })
  it('recognises its shortcuts without taking over typing', () => {
    expect(isSearchKey(key('k', { ctrlKey: true }))).toBe(true); expect(isSearchKey(key('K', { metaKey: true }))).toBe(true); expect(isSearchKey(key('/'))).toBe(true)
    for (const event of [key('k'), key('k', { ctrlKey: true, shiftKey: true }), key('/', { target: { tagName: 'INPUT' } }), key('/', { target: { tagName: 'DIV', isContentEditable: true } }), key('/', { ctrlKey: true })]) expect(isSearchKey(event as never)).toBe(false)
  })
  it('matches from the start of words and waits for two characters', () => {
    expect(startsWords('Users & access', 'acc us')).toBe(true); expect(startsWords('Global', 'al')).toBe(false)
    expect(searchable(' a ')).toBe(false); expect(searchable('日本')).toBe(true)
  })
})
