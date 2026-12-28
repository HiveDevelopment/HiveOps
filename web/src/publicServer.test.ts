import { describe, expect, it } from 'vitest'
import { busiest, latestMaps, serverParts, type ServerDetails } from './publicServer'

const at = (observed_at: number, map: string, clients: number | null, status = 'online') => ({ observed_at, map, clients, capacity: 18, status })
describe('the page of a server', () => {
  it('has only the parts its owner publishes, the live match first', () => {
    const details = (live: boolean, leaderboard: boolean) => ({ server: { live }, leaderboard }) as ServerDetails
    expect(serverParts(details(true, true), false)).toEqual(['live', 'activity', 'leaderboard'])
    expect(serverParts(details(false, false), false)).toEqual(['activity'])
    expect(serverParts(details(true, true), true)).toEqual(['live', 'activity'])
  })
  it('finds the busiest moment and the latest maps', () => {
    const history = [at(1, 'mp_rust', 3), at(2, 'mp_rust', 9), at(3, '', null, 'unreachable'), at(4, 'mp_rust', 9), at(5, 'mp_afghan', 0), at(6, 'mp_rust', 2)]
    expect(busiest(history)?.observed_at).toBe(2)
    expect(busiest([at(1, 'mp_rust', 0)])).toBeUndefined()
    expect(latestMaps(history, 2)).toEqual([{ map: 'mp_rust', at: 6 }, { map: 'mp_afghan', at: 5 }])
  })
})
