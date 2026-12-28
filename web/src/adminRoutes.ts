import { isSitePart } from './siteParts'

const profileTabs = ['stats', 'penalties', 'notes', 'chat', 'sessions', 'addresses'] as const
export type ProfileTab = typeof profileTabs[number]
const serverTabs = ['penalties', 'console', 'log'] as const
export type ServerTab = typeof serverTabs[number]
export interface AdminRoute { page: string; serverID?: string; mode?: 'new' | 'edit' | 'detail'; section?: ServerTab; playerID?: string; tab?: ProfileTab; part?: string; search?: string; message?: string }
const pages = new Set(['dashboard', 'activity', 'servers', 'players', 'leaderboard', 'chat', 'team', 'site', 'commands', 'reports', 'alerts', 'messages', 'protection', 'radar', 'cheats', 'script', 'plugins', 'ranks', 'staff', 'audit', 'diagnostics', 'account'])
export function isStaffRoute(hash: string): boolean { return hash === '#/login' || /^#\/admin(?:\/|$)/.test(hash) }
export function parseAdminRoute(hash: string): AdminRoute {
  if (hash === '#/admin' || hash === '#/admin/' || hash === '#/login') return { page: 'dashboard' }
  if (hash === '#/admin/rcon') return { page: 'servers' }
  // Only the two search pages take words, so any other address with a query stays unknown.
  const searched = /^#\/admin\/(players|chat)\?(.*)$/.exec(hash)
  if (searched) {
    const query = new URLSearchParams(searched[2]), search = (query.get('q') || '').slice(0, 128), message = query.get('message') || ''
    return { page: searched[1]!, search, ...(searched[1] === 'chat' && /^[a-zA-Z0-9_-]{1,64}$/.test(message) ? { message } : {}) }
  }
  // The leaderboard reads its own part, order, page and search from the address.
  if (/^#\/admin\/leaderboard(\/[a-zA-Z0-9_-]{1,64}){0,3}(\?.*)?$/.test(hash)) return { page: 'leaderboard' }
  const parts = hash.split('/')
  if (parts[0] !== '#' || parts[1] !== 'admin' || !pages.has(parts[2] || '')) return { page: 'missing' }
  const page = parts[2]!
  if (parts.length === 3) return { page }
  if (page === 'players') {
    const playerID = parts[3] || '', tab = profileTabs.find(t => t === parts[4])
    if (!/^[a-zA-Z0-9_-]{1,64}$/.test(playerID) || parts.length > 6 || (parts.length >= 5 && !tab)) return { page: 'missing' }
    // A plugin may split the statistics into parts.
    if (parts.length === 6) return tab === 'stats' && /^[a-z][a-z0-9-]{0,30}$/.test(parts[5]!) ? { page, playerID, tab, part: parts[5] } : { page: 'missing' }
    return tab ? { page, playerID, tab } : { page, playerID }
  }
  if (page === 'site') return parts.length === 4 && isSitePart(parts[3]!) ? { page, part: parts[3] } : { page: 'missing' }
  if (page === 'radar') return parts.length === 4 && parts[3] === 'match' ? { page, part: 'match' } : { page: 'missing' }
  if (page !== 'servers') return { page: 'missing' }
  if (parts.length === 4 && parts[3] === 'new') return { page, mode: 'new' }
  try {
    const serverID = decodeURIComponent(parts[3] || '')
    if (!/^[a-zA-Z0-9_-]{1,64}$/.test(serverID)) return { page: 'missing' }
    if (parts.length === 4) return { page, serverID, mode: 'detail' }
    if (parts.length === 5 && parts[4] === 'edit') return { page, serverID, mode: 'edit' }
    const section = serverTabs.find(t => t === parts[4])
    if (parts.length === 5 && section) return { page, serverID, mode: 'detail', section }
  } catch { /* Malformed user-supplied URL. */ }
  return { page: 'missing' }
}
export function adminURL(route: AdminRoute): string {
  if (!pages.has(route.page)) return '#/admin/dashboard'
  const base = `#/admin/${route.page}`
  if (route.page === 'players' && route.playerID) return `${base}/${encodeURIComponent(route.playerID)}${route.tab ? `/${route.tab}${route.tab === 'stats' && route.part ? `/${route.part}` : ''}` : ''}`
  if ((route.page === 'players' || route.page === 'chat') && route.search !== undefined) return `${base}?${new URLSearchParams({ q: route.search, ...(route.page === 'chat' && route.message ? { message: route.message } : {}) })}`
  if (route.page === 'site' && route.part) return `${base}/${route.part}`
  if (route.page === 'radar' && route.part) return `${base}/match`
  if (route.page !== 'servers') return base
  if (route.mode === 'new') return `${base}/new`
  if (!route.serverID) return base
  return `${base}/${encodeURIComponent(route.serverID)}${route.mode === 'edit' ? '/edit' : route.section ? `/${route.section}` : ''}`
}
