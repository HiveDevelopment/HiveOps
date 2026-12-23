import { describe, expect, it } from 'vitest'
import type { CommandInfo } from './api'
import { changedCommands, commandState, ruleLines, usage } from './chat'

const kick: CommandInfo = { id: 'kick', name: 'kick', alias: 'k', syntax: '<player> <reason>', description: '', rank: 3, rank_name: 'Moderator', default_rank: 3, fixed_rank: false, disabled: false }

describe('chat commands', () => {
  it('shows exactly what players type', () => {
    expect(usage({ prefix: '.' }, kick)).toBe('.kick <player> <reason>')
    expect(usage({ prefix: '!' }, { name: 'list', syntax: '' })).toBe('!list')
  })
  it('sends only edited commands', () => {
    expect(changedCommands([{ ...kick }], [kick])).toEqual({})
    expect(changedCommands([{ ...kick, name: 'boot ', rank: 4 }], [kick])).toEqual({ kick: { name: 'boot', alias: 'k', rank: 4, disabled: false } })
  })
  it('never describes shadowed or unanswered commands as done', () => {
    expect(commandState('shadow').label).toContain('Not run')
    expect(commandState('uncertain').label).toBe('Outcome unknown')
  })
  it('splits rules into lines', () => { expect(ruleLines(' One \n\n Two')).toEqual(['One', 'Two']) })
})
