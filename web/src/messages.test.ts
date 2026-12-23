import { describe, expect, it } from 'vitest'
import { alertKind, closeAnnouncement, closedAnnouncements, fromInput, joinBlocks, joinStreaks, messageBlocks, streakLines, toInput, visibleAnnouncements } from './messages'

describe('messages', () => {
  it('keeps the lines of one message together', () => {
    const list = ['One\ntwo', 'Three']
    expect(messageBlocks(`\r\n${joinBlocks(list)}\n  \n\n`)).toEqual(list)
    expect(messageBlocks('  ')).toEqual([])
  })
  it('reads streaks and leaves mistakes for the server to refuse', () => {
    const list = [{ count: 5, text: 'Five = good' }]
    expect(streakLines(joinStreaks(list))).toEqual(list)
    expect(streakLines('five kills')).toEqual([{ count: 0, text: 'five kills' }])
  })
  it('converts local times both ways', () => {
    const at = new Date(2026, 0, 2, 3, 4).getTime()
    expect(toInput(at)).toBe('2026-01-02T03:04')
    expect(fromInput(toInput(at))).toBe(at)
    expect(toInput(0)).toBe('')
    expect(fromInput('')).toBe(0)
  })
  it('hides a closed announcement until it is edited', () => {
    const v = { id: 'a', server_name: '', title: 'Cup', content: 'Friday', updated_at: 1 }
    const closed = closedAnnouncements(JSON.stringify(closeAnnouncement(v, [])))
    expect(visibleAnnouncements([v], closed)).toEqual([])
    expect(visibleAnnouncements([{ ...v, updated_at: 2 }], closed)).toHaveLength(1)
    expect(closedAnnouncements('{broken')).toEqual([])
    expect(closedAnnouncements('{"a":1}')).toEqual([])
  })
  it('names every alert', () => {
    for (const kind of ['lost', 'restored', 'frozen', 'moving']) expect(alertKind(kind).label).not.toBe(kind)
  })
})
