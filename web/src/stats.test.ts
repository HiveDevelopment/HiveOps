import { describe, expect, it } from 'vitest'
import { boardQuery, boardURL, describeWeapon, favourites, firstBoard, killstreakLines, matchPoints, parseBoard, podium, sortBy, streakOf, usedWeapons, weaponGroups, winRate, type LeaderboardPage, type LeaderboardRow, type MatchStat, type WeaponStat } from './stats'
const weapon = (id: string, kills = 0, more: Partial<WeaponStat> = {}): WeaponStat => ({ weapon: id, kills, killed_by: 0, headshots: 0, hits: kills, damage: 0, shots: null, accuracy: null, ...more })

describe('statistics', () => {
  it('keeps the leaderboard state in the address', () => {
    const board = { sort: 'kd' as const, ascending: true, page: 3, search: 'a&b', server: 'one' }
    expect(parseBoard(boardURL('#/leaderboard', board))).toEqual(board)
    expect(boardURL('#/leaderboard', firstBoard)).toBe('#/leaderboard')
    expect(parseBoard('#/leaderboard?sort=guid&page=-1&order=x')).toEqual(firstBoard)
    expect(boardQuery(firstBoard, 25)).toBe('sort=kills&order=desc&page=1&page_size=25')
    expect(sortBy(firstBoard, 'kills').ascending).toBe(true)
    expect(sortBy({ ...board, sort: 'kills' }, 'kd')).toEqual({ ...board, sort: 'kd', ascending: false, page: 1 })
  })
  it('names weapons, attachments and what is unknown', () => {
    expect(describeWeapon('ak47_acog_silencer_mp')).toEqual({ base: 'ak47', name: 'AK-47', attachments: ['ACOG Sight', 'Silencer'] })
    expect(describeWeapon('m203_m4_reflex_mp').attachments).toEqual(['Grenade Launcher', 'Red Dot Sight'])
    expect(describeWeapon('masada_shotgun_attach_mp').attachments).toEqual(['Shotgun'])
    expect(describeWeapon('deserteaglegold_mp').name).toBe('Gold Desert Eagle')
    expect(describeWeapon('beretta393_akimbo_mp').name).toBe('M93 Raffica')
    expect(describeWeapon('mod_gun_x_mp').name).toBe('mod gun x')
  })
  it('keeps killstreaks apart from weapons', () => {
    const list = [weapon('ak47_mp', 5), weapon('ak47_acog_mp', 2), weapon('usp_mp', 6), weapon('ac130_40mm_mp', 3), weapon('ac130_25mm_mp', 1), weapon('m4_mp', 0, { killed_by: 9 }), weapon('harrier_FFAR_mp', 2)]
    expect(streakOf('ak47_mp')).toBeUndefined()
    expect(usedWeapons(list).map(w => w.weapon)).toEqual(['ak47_mp', 'ak47_acog_mp', 'usp_mp'])
    expect(favourites(list)).toEqual({ weapon: { name: 'AK-47', kills: 7 }, attachment: { name: 'ACOG Sight', kills: 2 }, used: 2 })
    expect(killstreakLines({ weapons: list, killstreaks: [] }).map(s => [s.name, s.used, s.kills])).toEqual([['AC130', null, 4], ['Harrier Strike', null, 2]])
    expect(killstreakLines({ weapons: list, killstreaks: [{ streak: 'uav', used: 4 }, { streak: 'airdrop_sentry_minigun', used: 1 }, { streak: 'sentry', used: 1 }] }).map(s => [s.name, s.used])).toEqual([['AC130', 0], ['Harrier Strike', 0], ['UAV', 4], ['Sentry Gun', 1]])
  })
  it('groups a weapon whatever is attached to it', () => {
    const [first, second] = weaponGroups([weapon('ak47_mp', 5, { shots: 100, accuracy: 10 }), weapon('ak47_acog_mp', 7, { shots: 300, accuracy: 30 }), weapon('usp_mp', 4)])
    expect(first).toMatchObject({ base: 'ak47', name: 'AK-47', kind: 'Assault rifle', kills: 12, accuracy: 25, share: 75, attachment: 'ACOG Sight' })
    expect(second).toMatchObject({ kind: 'Pistol', accuracy: null })
  })
  it('shows the top three only where first is an honour', () => {
    const row = (kills: number, qualified = true) => ({ kills, best_streak: 0, qualified }) as LeaderboardRow
    const page = { items: [row(9), row(5), row(0), row(0)] } as LeaderboardPage
    expect(podium(page, firstBoard)?.length).toBe(2)
    expect(podium({ ...page, items: [row(3, false)] }, firstBoard)).toEqual([])
    for (const change of [{ ascending: true }, { page: 2 }, { search: 'a' }, { sort: 'deaths' as const }]) expect(podium(page, { ...firstBoard, ...change })).toBeUndefined()
    expect(podium({ ...page, items: [] }, firstBoard)).toBeUndefined()
    expect(winRate({ wins: 0, losses: 0 })).toBeNull()
    expect(winRate({ wins: 3, losses: 1 })).toBe(75)
  })
  it('places matches on the chart without dividing by zero', () => {
    const match = (kills: number, deaths: number): MatchStat => ({ map: '', game_type: '', kills, deaths, best_streak: 0, result: '', at: 1 })
    expect(matchPoints([]).points).toEqual([])
    const { top, points } = matchPoints([match(0, 0), match(5, 0), match(3, 2)])
    expect(top).toBe(5)
    expect(points.map(p => [p.x, p.y])).toEqual([[14, 188], [500, 12], [986, 135.2]])
    expect(matchPoints([match(1, 1)]).points[0]!.x).toBe(500)
  })
})
