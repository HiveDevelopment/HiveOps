import type { GameEvent } from './api'
import { formatMap } from './maps'
export function cleanName(name: string | undefined): string { return typeof name === 'string' ? name.replace(/\^[0-9:;]/g, '') : '' }
export function mergeActivity(current: GameEvent[], incoming: GameEvent): GameEvent[] { return [incoming, ...current.filter(event => event.id !== incoming.id)].slice(0, 100) }
export function recordFields(event: GameEvent): Record<string, string> {
  try { const value = JSON.parse(event.payload); return value.fields && typeof value.fields === 'object' && !Array.isArray(value.fields) ? Object.fromEntries(Object.entries(value.fields).filter((entry): entry is [string, string] => typeof entry[1] === 'string')) : {} } catch { return {} }
}
// Commands can hold sign-in codes and private messages, so only ordinary chat is
// quoted. The first characters are the ones the community page also leaves out.
function chatDescription(f: Record<string, string>): string {
  const name = cleanName(f.name) || f.guid || 'Player', text = cleanName(f.message).replace(/^[\s\p{Cc}]+/u, '')
  if (!text) return `${name} sent an empty chat message`
  return /^[!/@]/.test(text) ? `${name} used a chat command` : `${name}: ${text}`
}
const kinds: Record<string, string> = { PlayerConnected: 'Joined', PlayerDisconnected: 'Left', PlayerTeamChanged: 'Team', PlayerKill: 'Kill', ChatMessage: 'Chat', MatchStarted: 'Match', MatchEnded: 'Match', GameShutdown: 'Server', BotDiagnosticReceived: 'Bot diagnostics', LogStreamReset: 'Log file', PartialRecord: 'Log file', Unparsed: 'Other' }
export const eventKind = (kind: string) => kinds[kind] || kind
export function eventDescription(event: GameEvent): string {
  const f = recordFields(event)
  switch (event.kind) {
    case 'PlayerConnected': return `${cleanName(f.name) || f.guid || 'Player'} joined the server`
    case 'PlayerDisconnected': return `${cleanName(f.name) || f.guid || 'Player'} left the server`
    case 'PlayerTeamChanged': return `${cleanName(f.name) || f.guid || 'Player'} changed team to ${f.team || 'unknown'}`
    case 'PlayerKill': return `${cleanName(f.attacker_name) || f.attacker_guid || 'World'} → ${cleanName(f.victim_name) || f.victim_guid || 'Player'}${f.weapon ? ` · ${f.weapon}` : ''}`
    case 'ChatMessage': return chatDescription(f)
    case 'MatchStarted': return f.map ? `A match started on ${formatMap(f.map)}` : 'A match started'
    case 'MatchEnded': return 'A match ended'
    case 'GameShutdown': return 'Game shutdown recorded'
    case 'BotDiagnosticReceived': return `${f.format || 'BWDIAG'} · ${f.category || 'diagnostic'}`
    case 'LogStreamReset': return 'Log stream changed; a new source generation was started'
    case 'PartialRecord': return 'Trailing fragment retained from a rotated log'
    default: return 'Other line from the game log'
  }
}
