import type { ChatMessage, GameServer, PenaltyKind, User } from './api'
import { adminURL } from './adminRoutes'
import { defaultPageSize, directoryURL } from './directoryRoutes'
import { cleanName } from './events'
import { roleName } from './labels'
import { t } from './lang'
import { menuFor, serverSections } from './navigation'
import { penaltyLabels } from './penalties'
import { siteParts } from './siteParts'

/** One row. It opens a link, or runs an action that the app carries out. */
export interface Item { key: string; group: string; label: string; detail?: string; icon: string; href?: string; action?: Action }
export type Action = 'theme' | 'sign-in' | 'sign-out'

export interface FoundPlayer { id: string; game: string; name: string; matched?: string; last_observed_at: number; public?: boolean }
export interface Found {
  players: FoundPlayer[]; more_players: boolean
  servers: { id: string; name: string; game: string; place: number }[]
  commands: { name: string; description: string }[]
  penalties?: { id: string; player_id: string; name: string; kind: PenaltyKind; reason: string; server_id: string; server_name: string; created_at: number }[]
  reports?: { id: string; target_name: string; reason: string; server_name: string; created_at: number; open: boolean }[]
  chat?: ChatMessage[]
  accounts?: { id: string; username: string; role: string }[]
  unavailable: string[]
}

export const MIN_SEARCH = 2
export const searchable = (query: string) => [...query.trim()].length >= MIN_SEARCH

/** Ctrl+K or Cmd+K anywhere, or / while not typing somewhere else. */
export function isSearchKey(event: Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey' | 'isComposing' | 'target'>): boolean {
  if (event.isComposing || event.altKey) return false
  if (event.ctrlKey || event.metaKey) return !event.shiftKey && event.key.toLowerCase() === 'k'
  const target = event.target as HTMLElement | null
  return event.key === '/' && !target?.isContentEditable && !['INPUT', 'TEXTAREA', 'SELECT'].includes(target?.tagName || '')
}

const split = (text: string) => text.toLowerCase().split(/[\s&/·:-]+/).filter(Boolean)
/** Every typed word starts a word of the text, so "al" finds Alerts but not Global. */
export function startsWords(text: string, query: string): boolean { const words = split(text); return split(query).every(q => words.some(w => w.startsWith(q))) }
const includesAll = (text: string, query: string) => { const lower = text.toLowerCase(); return query.toLowerCase().split(/\s+/).filter(Boolean).every(q => lower.includes(q)) }

interface Page { key: string; label: string; icon: string; href?: string; action?: Action; words?: string; onlyTyped?: boolean }
function pick(pages: Page[], query: string, group: string): Item[] {
  const named = (p: Page) => startsWords(`${p.label} ${t(p.label)}`, query)
  const list = query ? [...pages.filter(named), ...pages.filter(p => !named(p) && startsWords(`${p.label} ${t(p.label)} ${p.words || ''}`, query))] : pages.filter(p => !p.onlyTyped)
  return list.map(p => ({ key: `${group}:${p.key}`, group, label: t(p.label), icon: p.icon, href: p.href, action: p.action }))
}

export interface Context { user: User | null; servers: GameServer[]; onPublic: boolean; about: boolean; canTheme: boolean }

export function pageItems(c: Context, query: string): Item[] {
  if (!c.user) return pick([
    { key: 'servers', label: 'Servers', icon: 'server', href: '#/servers' }, { key: 'players', label: 'Players', icon: 'users', href: '#/players' }, { key: 'leaderboard', label: 'Leaderboard', icon: 'trophy', href: '#/leaderboard', words: 'stats statistics ranking top kills deaths kd accuracy wins' },
    { key: 'commands', label: 'Commands', icon: 'chat', href: '#/commands' }, ...(c.about ? [{ key: 'about', label: 'About', icon: 'shield', href: '#/about', words: 'rules staff links' }] : []),
  ], query, 'Pages')
  return pick([
    ...menuFor(c.user).flatMap(g => g.entries).map(e => ({ key: e.page, label: e.label, icon: e.icon, words: e.words, href: adminURL({ page: e.page }) })),
    ...(c.user.role === 'owner' && !c.user.must_enroll ? siteParts.map(p => ({ key: `site:${p.label}`, label: p.label, icon: 'settings', words: `website settings ${p.words}`, href: adminURL({ page: 'site', part: p.id }), onlyTyped: true })) : []),
    { key: 'account', label: 'My account', icon: 'settings', href: adminURL({ page: 'account' }), words: 'password two-factor api keys picture profile' },
    ...(c.onPublic ? [] : [{ key: 'community', label: 'Community webfront', icon: 'server', href: '#/servers', words: 'public website' }]),
  ], query, 'Pages')
}

export function actionItems(c: Context, query: string): Item[] {
  const pages: Page[] = []
  if (c.user?.role === 'owner') pages.push({ key: 'add-server', label: 'Add a server', icon: 'server', href: adminURL({ page: 'servers', mode: 'new' }), words: 'new register create', onlyTyped: true })
  if (c.canTheme) pages.push({ key: 'theme', label: 'Toggle theme', icon: 'sun', action: 'theme', words: 'dark light mode', onlyTyped: true })
  pages.push(c.user ? { key: 'sign-out', label: 'Sign out', icon: 'logout', action: 'sign-out', words: 'log out logout', onlyTyped: true } : { key: 'sign-in', label: 'Staff sign in', icon: 'shield', action: 'sign-in', words: 'log in login admin', onlyTyped: true })
  return pick(pages, query, 'Actions')
}

/** Servers this account can view. "alpha console" goes straight to that section. */
export function serverItems(c: Context, query: string): Item[] {
  if (!c.user) return []
  const { permissions, role } = c.user, found: Item[] = []
  const row = (s: GameServer, section?: { id?: string; label: string }): Item => ({ key: `server:${s.id}:${section?.label || ''}`, group: 'Servers', label: section ? `${s.name} · ${section.label}` : s.name, detail: section ? undefined : `${s.address}:${s.port}`, icon: 'server', href: adminURL({ page: 'servers', serverID: s.id, mode: 'detail', section: section?.id as never }) })
  const matching = c.servers.filter(s => includesAll(`${s.name} ${s.address}:${s.port}`, query))
  for (const s of matching.slice(0, 6)) found.push(row(s))
  if (!query) return found
  if (matching.length === 1) return [...found, ...serverSections(matching[0], permissions, role === 'owner').map(x => row(matching[0]!, x))]
  if (matching.length) return found
  const words = query.split(/\s+/)
  for (const s of c.servers) for (const x of serverSections(s, permissions, role === 'owner')) {
    if (found.length < 6 && words.some(w => includesAll(s.name, w)) && includesAll(`${s.name} ${x.label}`, query)) found.push(row(s, x))
  }
  return found
}

const day = (at: number) => new Date(at).toLocaleDateString([], { dateStyle: 'medium' })
const join = (...parts: (string | undefined | false)[]) => parts.filter(Boolean).join(' · ')

/** The full player list for these words, in whichever directory the reader may open. */
export function allPlayers(c: Context, query: string): string {
  return c.user?.permissions.includes('players.read') ? adminURL({ page: 'players', search: query }) : directoryURL('players', 1, defaultPageSize('players'), query)
}

export function foundItems(c: Context, found: Found, query: string): Item[] {
  const items: Item[] = [], size = defaultPageSize('servers'), profiles = !!c.user?.permissions.includes('players.read')
  for (const p of found.players) items.push({ key: `player:${p.id}`, group: 'Players', label: cleanName(p.name) || p.name, detail: join(p.matched && t('Earlier name: {0}', cleanName(p.matched)), t('Recorded {0}', day(p.last_observed_at))), icon: 'users', href: p.public ? directoryURL('players', 1, defaultPageSize('players'), query, p.id) : adminURL({ page: 'players', playerID: p.id }) })
  if (found.more_players) items.push({ key: 'players:all', group: 'Players', label: t('All players matching “{0}”', query), icon: 'search', href: allPlayers(c, query) })
  for (const s of found.servers) if (!c.user || !c.servers.some(own => own.id === s.id)) items.push({ key: `public-server:${s.id}`, group: c.user ? 'Community servers' : 'Servers', label: s.name, detail: s.game.toUpperCase(), icon: 'server', href: `${directoryURL('servers', Math.ceil(s.place / size), size)}&server=${encodeURIComponent(s.id)}` })
  for (const v of found.commands) items.push({ key: `command:${v.name}`, group: 'Commands', label: v.name, detail: v.description, icon: 'chat', href: c.user ? adminURL({ page: 'commands' }) : '#/commands' })
  for (const p of found.penalties || []) items.push({ key: `penalty:${p.id}`, group: 'Penalties', label: join(cleanName(p.name), penaltyLabels[p.kind] || p.kind), detail: join(p.reason, p.server_id ? p.server_name : t('All servers'), day(p.created_at)), icon: 'shield', href: profiles ? adminURL({ page: 'players', playerID: p.player_id, tab: 'penalties' }) : p.server_id ? adminURL({ page: 'servers', serverID: p.server_id, mode: 'detail', section: 'penalties' }) : adminURL({ page: 'servers' }) })
  for (const r of found.reports || []) items.push({ key: `report:${r.id}`, group: 'Player reports', label: cleanName(r.target_name), detail: join(r.reason, r.server_name, day(r.created_at)), icon: 'alert', href: adminURL({ page: 'reports' }) })
  for (const m of found.chat || []) items.push({ key: `chat:${m.id}`, group: 'Chat', label: cleanName(m.message), detail: join(cleanName(m.name), m.server_name, day(m.observed_at)), icon: 'chat', href: adminURL({ page: 'chat', search: query, message: m.id }) })
  for (const a of found.accounts || []) items.push({ key: `account:${a.id}`, group: 'Staff accounts', label: a.username, detail: roleName(a.role), icon: 'shield', href: adminURL({ page: 'staff' }) })
  return items
}

/** Earlier results that still match, shown until the new ones arrive. */
export const stillMatching = (items: Item[], query: string) => items.filter(i => i.key !== 'players:all' && includesAll(`${i.label} ${i.detail || ''}`, query))
