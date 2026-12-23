import { describe, expect, it } from 'vitest'
import type { GameServer } from './api'
import { allowedKinds, deliveryLabel, minutes, penaltyStatus } from './penalties'

const server = (moderate: boolean) => ({ permissions: { moderate } }) as GameServer

describe('penalties', () => {
  it('offers only what the role and server grant allow', () => {
    expect(allowedKinds('moderator', server(true))).toEqual(['warn', 'kick', 'tempmute', 'mute', 'flag'])
    expect(allowedKinds('admin', server(true))).toContain('ban')
    expect(allowedKinds('admin', server(false))).toEqual([])
    expect(allowedKinds('viewer', server(true))).toEqual([])
    expect(allowedKinds('owner')).toHaveLength(7)
  })
  it('separates lifted, expired and active penalties', () => {
    expect(penaltyStatus({ kind: 'ban', active: false, lifted_at: 1, expires_at: 0 })).toBe('Lifted')
    expect(penaltyStatus({ kind: 'warn', active: false, lifted_at: 1, expires_at: 0 })).toBe('Withdrawn')
    expect(penaltyStatus({ kind: 'tempban', active: false, lifted_at: 0, expires_at: 1 })).toBe('Expired')
    expect(penaltyStatus({ kind: 'tempban', active: true, lifted_at: 0, expires_at: 9 })).toBe('Active')
    expect(penaltyStatus({ kind: 'tempmute', active: false, lifted_at: 0, expires_at: 1 })).toBe('Expired')
    expect(penaltyStatus({ kind: 'kick', active: false, lifted_at: 0, expires_at: 0 })).toBe('Recorded')
  })
  it('never describes an unsent or unknown action as done', () => {
    expect(deliveryLabel('shadow')).toContain('Not sent')
    expect(deliveryLabel('uncertain')).toBe('Outcome unknown')
  })
  it('converts durations', () => {
    expect(minutes(30, 'days')).toBe(43200)
    expect(minutes(1.5, 'hours')).toBe(90)
  })
})
