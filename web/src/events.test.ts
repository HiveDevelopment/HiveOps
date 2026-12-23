import { expect, it } from 'vitest'
import { cleanName, eventDescription, eventKind, recordFields, mergeActivity } from './events'
import type { GameEvent } from './api'

function event(kind: string, fields: Record<string, string>): GameEvent { return { id: 'test', kind, position: 0, payload: JSON.stringify({ fields }), ingested_at: 1 } }
it('describes verified event fields and strips game colour codes', () => {
  expect(cleanName('^2Player^7')).toBe('Player')
  expect(cleanName('^:Player^;')).toBe('Player')
  expect(eventDescription(event('PlayerConnected', { name: '^2Player' }))).toBe('Player joined the server')
  expect(eventDescription(event('PlayerKill', { attacker_name: 'A', victim_name: 'B', weapon: 'ak47_mp' }))).toBe('A → B · ak47_mp')
})
it('quotes chat but never a typed command', () => {
  const chat = (message: string) => eventDescription(event('ChatMessage', { name: '^1Bob', message }))
  expect(chat('good ^2game')).toBe('Bob: good game')
  expect(chat('\u0015hello')).toBe('Bob: hello')
  for (const typed of ['!login ABC123', '\u0015!pm alice secret', '@say hi', '/help']) expect(chat(typed)).toBe('Bob used a chat command')
  expect(chat('')).toBe('Bob sent an empty chat message')
  expect(eventKind('ChatMessage')).toBe('Chat')
  expect(eventDescription(event('MatchStarted', { map: 'mp_rust' }))).toBe('A match started on Rust')
})
it('handles unknown records and malformed payloads', () => {
  const malformed = { ...event('Unparsed', {}), payload: 'not JSON' }
  expect(recordFields(malformed)).toEqual({})
  expect(eventDescription(malformed)).toBe('Other line from the game log')
})
it('bounds the live activity view and deduplicates reconnect updates', () => {
  const current = Array.from({ length: 100 }, (_, index) => ({ ...event('Unparsed', {}), id: String(index) }))
  const updated = mergeActivity(current, { ...event('Unparsed', {}), id: 'new' })
  expect(updated).toHaveLength(100)
  expect(updated[0].id).toBe('new')
  expect(mergeActivity(updated, updated[0])).toHaveLength(100)
})
