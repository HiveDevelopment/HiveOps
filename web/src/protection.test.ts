import { describe, expect, it } from 'vitest'
import type { GameServer } from './api'
import { bansOn, eventState, moderates, presetLines, reasonChoices } from './protection'

const access = { server_id: 'a', manage: false, rcon_read: false, rcon_execute: false, moderate: true }
const servers = [{ id: 'a', permissions: access }, { id: 'b', permissions: { ...access, moderate: false } }] as GameServer[]

describe('protection', () => {
  it('offers each role only what it may do', () => {
    expect(bansOn('owner', servers)).toHaveLength(2)
    expect(bansOn('admin', servers).map(s => s.id)).toEqual(['a'])
    expect(bansOn('moderator', servers)).toEqual([])
    expect(moderates('moderator', servers).map(s => s.id)).toEqual(['a'])
    expect(moderates('viewer', servers)).toEqual([])
  })
  it('lists rules only for the chosen server', () => {
    const v = { presets: [{ name: 'afk', text: 'Away' }], rules: ['Be kind'], servers: { a: ['Rust only'], b: ['Be kind'] } }
    expect(reasonChoices(v, 'a')).toEqual(['Away', 'Be kind', 'Rust only'])
    expect(reasonChoices(v, 'b')).toEqual(['Away', 'Be kind'])
    expect(reasonChoices(undefined, 'a')).toEqual([])
  })
  it('reads preset lines and leaves mistakes for the server to refuse', () => {
    expect(presetLines('afk = Away = gone\n\n ci')).toEqual([{ name: 'afk', text: 'Away = gone' }, { name: 'ci', text: '' }])
  })
  it('never describes shadowed or unanswered kicks as done', () => {
    expect(eventState('shadow').label).toContain('Nothing done')
    expect(eventState('uncertain').label).toBe('Outcome unknown')
  })
})
