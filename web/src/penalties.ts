import type { GameServer, Penalty, PenaltyKind } from './api'

const limited: PenaltyKind[] = ['warn', 'kick', 'tempmute', 'mute', 'flag']
const every: PenaltyKind[] = [...limited, 'tempban', 'ban']
export const temporary = (kind: PenaltyKind) => kind === 'tempban' || kind === 'tempmute'

export const penaltyLabels: Record<PenaltyKind, string> = { warn: 'Warning', kick: 'Kick', tempban: 'Temporary ban', ban: 'Permanent ban', mute: 'Mute', tempmute: 'Temporary mute', flag: 'Flag as suspicious' }

// The server enforces the same limits; this only decides what to offer.
export function allowedKinds(role: string, server?: GameServer): PenaltyKind[] {
  if (role === 'owner') return every
  if (!server?.permissions?.moderate) return []
  if (role === 'admin') return every
  return role === 'moderator' ? limited : []
}

export function penaltyStatus(p: Pick<Penalty, 'kind' | 'active' | 'lifted_at' | 'expires_at'>): string {
  if (p.lifted_at) return p.kind === 'warn' || p.kind === 'flag' ? 'Withdrawn' : 'Lifted'
  if (p.active) return 'Active'
  return temporary(p.kind) ? 'Expired' : 'Recorded'
}

const deliveries: Record<string, string> = {
  none: 'No action yet',
  pending: 'Working…',
  shadow: 'Not sent · shadow mode',
  blocked: 'Not sent',
  not_connected: 'Player not connected',
  sent: 'Sent',
  released: 'Mute removed',
  confirmed: 'Removal confirmed',
  failed: 'Failed',
  uncertain: 'Outcome unknown',
}
export const deliveryLabel = (state: string) => deliveries[state] || state

export function minutes(amount: number, unit: 'minutes' | 'hours' | 'days'): number {
  return Math.round(amount * { minutes: 1, hours: 60, days: 1440 }[unit])
}
