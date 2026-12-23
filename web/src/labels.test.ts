import { expect, it } from 'vitest'
import { auditLabel, isPlayerID, providerName, rconAction, rconState } from './labels'

it('names stored codes in plain words', () => {
  expect(auditLabel('auth.login')).toBe('Signed in')
  expect(auditLabel('rcon.response_received.mute')).toBe('RCON mute: answered')
  expect(auditLabel('rcon.unknown.console')).toBe('RCON console command: outcome unknown')
  expect(rconAction('chat')).toBe('Chat command')
  expect(rconState('not_sent')).toEqual({ label: 'Not sent', tone: 'danger' })
  expect(providerName('sqlite')).toBe('SQLite')
})
it('keeps unknown codes readable', () => {
  expect(auditLabel('chat.map_restart')).toBe('From chat: map restart')
  expect(auditLabel('future.thing')).toBe('Future thing')
  expect(rconState('later_state').label).toBe('Later state')
  expect(auditLabel('')).toBe('Unknown')
})
it('tells player IDs from other IDs', () => {
  expect(isPlayerID('a'.repeat(64))).toBe(true)
  expect(isPlayerID('4XQPPSFFM3OHIXDSSHJ3UOLYDM')).toBe(false)
  expect(isPlayerID(undefined)).toBe(false)
})
