import type { PublicAnnouncement, Streak } from './api'

const kinds: Record<string, { label: string; tone: string }> = {
  lost: { label: 'Not answering', tone: 'danger' },
  restored: { label: 'Answering again', tone: 'success' },
  frozen: { label: 'Possibly frozen', tone: 'warning' },
  moving: { label: 'Active again', tone: 'success' },
}
export const alertKind = (kind: string) => kinds[kind] || { label: kind, tone: '' }
export const topicNames: Record<string, string> = { servers: 'Server alerts', reports: 'Player reports', penalties: 'Penalties' }

// A blank line separates messages, because one message can have several lines.
export const messageBlocks = (text: string) => text.replace(/\r/g, '').split(/\n[ \t]*\n/).map(v => v.trim()).filter(Boolean)
export const joinBlocks = (messages: string[]) => messages.join('\n\n')

// Mistakes keep the length 0, so the server refuses them instead of losing them.
export function streakLines(text: string): Streak[] {
  return text.split('\n').map(v => v.trim()).filter(Boolean).map(line => {
    const found = /^(\d{1,6})\s*=\s*(.+)$/.exec(line)
    return found ? { count: Number(found[1]), text: found[2]! } : { count: 0, text: line }
  })
}
export const joinStreaks = (list: Streak[]) => list.map(v => `${v.count} = ${v.text}`).join('\n')

// datetime-local inputs hold local time without a zone. 0 means no limit.
export function toInput(at: number): string {
  if (!at) return ''
  const v = new Date(at), two = (n: number) => String(n).padStart(2, '0')
  return `${v.getFullYear()}-${two(v.getMonth() + 1)}-${two(v.getDate())}T${two(v.getHours())}:${two(v.getMinutes())}`
}
export function fromInput(text: string): number {
  const at = text ? new Date(text).getTime() : 0
  return Number.isFinite(at) ? at : 0
}

// An edited announcement shows again after it was closed.
const key = (v: PublicAnnouncement) => `${v.id}:${v.updated_at}`
export function closedAnnouncements(stored: string | null): string[] {
  try { const v = JSON.parse(stored || '[]'); return Array.isArray(v) ? v.filter(x => typeof x === 'string') : [] } catch { return [] }
}
export const visibleAnnouncements = (list: PublicAnnouncement[], closed: string[]) => list.filter(v => !closed.includes(key(v)))
export const closeAnnouncement = (v: PublicAnnouncement, closed: string[]) => [...closed.filter(x => x !== key(v)), key(v)].slice(-100)
