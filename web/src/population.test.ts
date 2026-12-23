import { describe, expect, it } from 'vitest'
import { nearestPopulationSample, populationSegments } from './population'
describe('population observations', () => {
  it('selects the nearest recorded point with its historical map, including zero and unavailable samples', () => {
    const samples = [
      { observed_at: 1000, status: 'online', clients: 0, capacity: 18, map: 'mp_terminal' },
      { observed_at: 61000, status: 'online', clients: 15, capacity: 18, map: 'mp_boneyard' },
      { observed_at: 121000, status: 'unreachable', clients: null, capacity: null },
    ]
    expect(nearestPopulationSample(samples, 0, 180000, 0)?.clients).toBe(0)
    expect(nearestPopulationSample(samples, 0, 180000, .4)?.map).toBe('mp_boneyard')
    expect(nearestPopulationSample(samples, 0, 180000, 1)?.clients).toBeNull()
    expect(nearestPopulationSample(samples, 200000, 300000, .5)).toBeUndefined()
  })
  it('retains real zero samples and breaks at failed observations and missing intervals', () => {
    const result = populationSegments([
      { observed_at: 1000, status: 'online', clients: 0, capacity: 18 },
      { observed_at: 61000, status: 'online', clients: 4, capacity: 18 },
      { observed_at: 121000, status: 'unreachable', clients: null, capacity: null },
      { observed_at: 181000, status: 'online', clients: 7, capacity: 18 },
      { observed_at: 400000, status: 'online', clients: 2, capacity: 18 },
    ], 0, 500000)
    expect(result.segments.map(s => s.map(p => p.sample.clients))).toEqual([[0, 4], [7], [2]])
    expect(result.maximum).toBe(18)
  })
  it('does not fill empty or out-of-window history', () => {
    expect(populationSegments([], 0, 1000).segments).toEqual([])
    expect(populationSegments([{ observed_at: 2000, status: 'online', clients: 9, capacity: 18 }], 0, 1000).segments).toEqual([])
  })
})
