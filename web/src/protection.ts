import type { GameServer, PenaltyReasons } from './api'

export const exemptionNames = { link: 'Not linked to banned players', vpn: 'May use a VPN', cheat: 'Not checked for cheating' }
export const ruleNames: Record<string, string> = { name: 'Blocked name', reserved: 'Reserved slot', range: 'Banned address range', evasion: 'Ban evasion', vpn: 'VPN or proxy', language: 'Word filter' }

const states: Record<string, { label: string; tone: string }> = {
  pending: { label: 'Working…', tone: '' },
  recorded: { label: 'Penalty recorded', tone: 'success' },
  confirmed: { label: 'Removed', tone: 'success' },
  sent: { label: 'Kick sent', tone: 'success' },
  not_connected: { label: 'Already gone', tone: '' },
  shadow: { label: 'Nothing done · shadow mode', tone: 'warning' },
  blocked: { label: 'Not sent', tone: 'warning' },
  uncertain: { label: 'Outcome unknown', tone: 'warning' },
  failed: { label: 'Failed', tone: 'danger' },
}
export const eventState = (state: string) => states[state] || { label: state, tone: '' }

// The server enforces the same limits; these only decide what to offer.
export const moderates = (role: string, servers: GameServer[]) => role === 'owner' ? servers : ['admin', 'moderator'].includes(role) ? servers.filter(s => s.permissions?.moderate) : []
export const bansOn = (role: string, servers: GameServer[]) => role === 'moderator' ? [] : moderates(role, servers)

// Presets first, then global rules, then the chosen server's own rules.
export function reasonChoices(v: PenaltyReasons | undefined, server: string): string[] {
  if (!v) return []
  return [...new Set([...v.presets.map(p => p.text), ...v.rules, ...(v.servers[server] || [])])]
}

export function presetLines(text: string): { name: string; text: string }[] {
  return text.split('\n').map(v => v.trim()).filter(Boolean).map(line => {
    const cut = line.indexOf('=')
    return cut < 0 ? { name: line, text: '' } : { name: line.slice(0, cut).trim(), text: line.slice(cut + 1).trim() }
  })
}
