import { describe, expect, it } from 'vitest'
import { drawingSize, fit } from './logo'

describe('own logo', () => {
  it('fits pictures without stretching or blowing them up', () => {
    expect(fit(1600, 400, [800, 280])).toEqual([800, 200])
    expect(fit(500, 1000, [800, 280])).toEqual([140, 280])
    expect(fit(60, 20, [800, 280])).toEqual([60, 20])
    expect(fit(60, 20, [800, 280], true)).toEqual([800, 267])
    expect(fit(5000, 1, [800, 280])).toEqual([800, 1])
  })
  it('reads the size of a drawing', () => {
    expect(drawingSize('0 0 24 12', '100%', null)).toEqual([24, 12])
    expect(drawingSize('0,0,24,12', null, null)).toEqual([24, 12])
    expect(drawingSize(null, '120px', '40')).toEqual([120, 40])
    for (const bad of ['', '0 0 0 0', 'a b c d']) expect(drawingSize(bad, null, null)).toEqual([300, 150])
  })
})
