// Plain words for codes the server stores. An unknown code stays readable.
const words = (code: string) => { const text = code.replace(/[._]+/g, ' ').trim(); return text ? text[0]!.toUpperCase() + text.slice(1) : 'Unknown' }

const rconActions: Record<string, string> = { status: 'Status', say: 'Announcement', announce: 'Announcement', map: 'Change map', console: 'Console command', chat: 'Chat command', kick: 'Kick', warn: 'Warning', mute: 'Mute', unmute: 'Unmute', message: 'Private message', players: 'Player list', script: 'Game script' }
export const rconAction = (action: string) => rconActions[action] || words(action)

const rconStates: Record<string, { label: string; tone: string }> = {
  queued: { label: 'Waiting', tone: '' },
  running: { label: 'Working…', tone: '' },
  response_received: { label: 'Answered', tone: 'success' },
  unknown: { label: 'Outcome unknown', tone: 'warning' },
  not_sent: { label: 'Not sent', tone: 'danger' },
  cancelled: { label: 'Cancelled', tone: '' },
  blocked: { label: 'Blocked', tone: 'warning' },
}
export const rconState = (state: string) => rconStates[state] || { label: words(state), tone: '' }

const audit: Record<string, string> = {
  'auth.login': 'Signed in', 'auth.login.code': 'Signed in with a game code', 'auth.password.change': 'Changed their password', 'auth.password.reset': 'Reset a password',
  'auth.two_factor.on': 'Turned on two-factor login', 'auth.two_factor.off': 'Turned off two-factor login', 'auth.api_key.create': 'Created an API key', 'auth.api_key.delete': 'Removed an API key',
  'staff.create': 'Added a staff account', 'staff.delete': 'Removed a staff account', 'staff.access.update': 'Changed server access', 'staff.player.link': 'Changed the linked player',
  'server.create': 'Added a server', 'server.update': 'Changed a server', 'server.delete': 'Removed a server', 'server.publication.update': 'Changed what the community website shows',
  'rcon.credentials.save': 'Saved RCON credentials', 'rcon.credentials.delete': 'Removed RCON credentials', 'rcon.cancel.requested': 'Asked to cancel an RCON command',
  'moderation.warn': 'Warned a player', 'moderation.kick': 'Kicked a player', 'moderation.tempban': 'Banned a player for a time', 'moderation.ban': 'Banned a player', 'moderation.mute': 'Muted a player', 'moderation.tempmute': 'Muted a player for a time', 'moderation.flag': 'Flagged a player',
  'moderation.unwarn': 'Withdrew a warning', 'moderation.unban': 'Lifted a ban', 'moderation.unmute': 'Lifted a mute', 'moderation.unflag': 'Withdrew a flag', 'moderation.reports.clear': 'Cleared player reports',
  'ranks.set': 'Changed an in-game rank', 'ranks.prune': 'Removed unused in-game ranks', 'players.note.add': 'Added a staff note', 'players.note.remove': 'Removed a staff note', 'player.tag': 'Tagged a player', 'player.untag': 'Removed a tag from a player', 'tag.create': 'Created a tag', 'tag.delete': 'Deleted a tag',
  'protection.settings': 'Changed protection settings', 'protection.range.ban': 'Banned an address range', 'protection.range.lift': 'Lifted an address range ban',
  'protection.link.allow': 'Unlinked a player from banned players', 'protection.link.disallow': 'Removed a banned-player exception', 'protection.vpn.allow': 'Allowed a player to use a VPN', 'protection.vpn.disallow': 'Removed a VPN exception', 'protection.cheat.allow': 'Stopped checking a player for cheats', 'protection.cheat.disallow': 'Started checking a player for cheats again',
  'chat.settings': 'Changed chat command settings', 'chat.restart': 'Restarted HiveOps from chat', 'chat.quit': 'Stopped HiveOps from chat', 'chat.rcon': 'Ran a console command from chat',
  'script.settings': 'Changed game script settings', 'plugin.settings': 'Changed plugin settings', 'plugin.approve': 'Approved a plugin file', 'plugin.remove': 'Removed a plugin', 'messages.settings': 'Changed message settings', 'message.offline': 'Left a message for an offline player',
  'announcement.create': 'Created an announcement', 'announcement.update': 'Changed an announcement', 'announcement.delete': 'Deleted an announcement', 'discord.channel.add': 'Added a Discord channel', 'discord.channel.delete': 'Removed a Discord channel',
  'import.iw4madmin': 'Imported IW4MAdmin data', 'site.settings': 'Changed website settings', 'site.logo': 'Changed the website logo', 'host.settings': 'Changed the settings file', 'host.restart': 'Restarted HiveOps',
}
export function auditLabel(action: string): string {
  if (audit[action]) return audit[action]!
  const [area, state, ...rest] = action.split('.')
  if (area === 'rcon' && state && rest.length) return `RCON ${rconAction(rest.join('.')).toLowerCase()}: ${rconState(state).label.toLowerCase()}`
  if (area === 'chat' && state) return `From chat: ${words([state, ...rest].join(' ')).toLowerCase()}`
  return words(action)
}

// Player IDs are SHA-256 values; account and server IDs never look like one.
export const isPlayerID = (id: string | undefined) => /^[0-9a-f]{64}$/.test(id || '')

const providers: Record<string, string> = { sqlite: 'SQLite', postgres: 'PostgreSQL', postgresql: 'PostgreSQL', mysql: 'MySQL', mariadb: 'MariaDB' }
export const providerName = (name: string | undefined) => name ? providers[name.toLowerCase()] || name : '—'
export const roleName = (role: string) => words(role)
