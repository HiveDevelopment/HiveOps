import { may, type GameServer, type User } from './api'
import type { ServerTab } from './adminRoutes'

export interface Entry { page: string; label: string; icon: string; permission?: string; owner?: boolean; moderator?: boolean; words?: string }
// `words` are other things people may type to find a page. Only the search uses them.
export const groups: { label: string; entries: Entry[] }[] = [
  { label: 'Overview', entries: [{ page: 'dashboard', label: 'Dashboard', icon: 'dashboard', words: 'home overview staff online' }, { page: 'activity', label: 'Live activity', icon: 'activity', permission: 'activity.read', words: 'events feed joins kills' }] },
  { label: 'Game servers', entries: [{ page: 'servers', label: 'Servers', icon: 'server', words: 'rcon console game log' }, { page: 'radar', label: 'Live radar', icon: 'radar', permission: 'radar.read', words: 'map positions' }, { page: 'alerts', label: 'Alerts', icon: 'bell', permission: 'alerts.read', words: 'offline lost frozen notifications' }, { page: 'messages', label: 'Messages', icon: 'chat', owner: true, words: 'announcements welcome timed streaks discord webhook feed' }, { page: 'script', label: 'Game script', icon: 'code', owner: true, words: 'gsc detection teleport' }, { page: 'plugins', label: 'Plugins', icon: 'plugin', owner: true, words: 'extensions text commands' }] },
  { label: 'Players', entries: [{ page: 'players', label: 'Player directory', icon: 'users', permission: 'players.read', words: 'profiles aliases guid names' }, { page: 'leaderboard', label: 'Leaderboard', icon: 'trophy', permission: 'players.read', words: 'stats statistics ranking top kills deaths kd accuracy wins' }, { page: 'chat', label: 'Chat search', icon: 'search', permission: 'chat.read', words: 'messages history' }, { page: 'reports', label: 'Player reports', icon: 'alert', permission: 'reports.read', words: 'complaints' }, { page: 'protection', label: 'Protection', icon: 'shield', moderator: true, words: 'vpn ip address range bans evasion names word filter reserved slots' }, { page: 'cheats', label: 'Cheat detection', icon: 'target', permission: 'detections.read', words: 'aimbot anticheat' }, { page: 'commands', label: 'Chat commands', icon: 'chat', words: 'prefix help rules' }] },
  { label: 'Users & access', entries: [{ page: 'team', label: 'Staff list', icon: 'users', permission: 'staff.read', words: 'admins moderators team' }, { page: 'staff', label: 'Staff accounts', icon: 'shield', owner: true, words: 'users roles server access' }, { page: 'ranks', label: 'In-game ranks', icon: 'users', owner: true, words: 'levels link account' }, { page: 'audit', label: 'Audit log', icon: 'log', permission: 'audit.read', words: 'history changes' }] },
  { label: 'Platform', entries: [{ page: 'site', label: 'Website settings', icon: 'settings', owner: true, words: 'branding logo icon favicon theme colours language permissions roles tags https updates restart' }, { page: 'diagnostics', label: 'Diagnostics', icon: 'activity', words: 'health database uptime version shadow' }] },
]
// The server checks every request again; this only hides what would be refused.
export const allowedEntry = (user: User | null, e: Entry) => !!user && !user.must_enroll && (!e.permission || may(user, e.permission)) && (!e.owner || user.role === 'owner') && (!e.moderator || user.role !== 'viewer')
export const menuFor = (user: User | null) => groups.map(g => ({ ...g, entries: g.entries.filter(e => allowedEntry(user, e)) })).filter(g => g.entries.length)

export interface ServerSection { id?: ServerTab; label: string; show: boolean }
export const serverSections = (server: GameServer | undefined, permissions: string[], owner: boolean): ServerSection[] => ([
  { id: undefined, label: 'Players', show: permissions.includes('players.sessions') },
  { id: 'penalties', label: 'Penalties', show: permissions.includes('penalties.read') },
  { id: 'console', label: 'Console', show: owner || !!server?.permissions?.rcon_read },
  { id: 'log', label: 'Game log', show: true },
] as ServerSection[]).filter(s => s.show)
