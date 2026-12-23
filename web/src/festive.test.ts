import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { scaled, seasonOf, seasons, shapes } from './festive'

describe('festive looks', () => {
  it('draws every season the server offers, and no other', () => {
    const source = readFileSync('../internal/site/festive.go', 'utf8')
    const offered = [...source.matchAll(/^\t\{"([a-z]+)", "\d\d-\d\d", "\d\d-\d\d"\}/gm)].map(m => m[1]!)
    expect(offered.length).toBeGreaterThan(1)
    expect(Object.keys(seasons).sort()).toEqual(offered.sort())
  })
  it('has complete drawings', () => {
    for (const [id, season] of Object.entries(seasons)) {
      for (const part of [...season.edge, ...season.hanging.flatMap(h => h.parts), ...season.scene]) { expect(part.d, id).toMatch(/^M[^a-z]*[\d.]/i); expect(part.d, id).not.toMatch(/NaN|undefined/); expect(part.fill || part.line, id).toBeTruthy() }
      for (const drift of season.drift) { expect(shapes[drift.shape], id).toBeTruthy(); expect(drift.dark.length && drift.light.length, id).toBeTruthy() }
    }
  })
  it('moves and scales a path', () => {
    expect(scaled('M-1-2H3V4a2 2 0 1 0 4 0Z', 10, 20, 2)).toBe('M8 16H16V28a4 4 0 1 0 8 0Z')
  })
  it('shows nothing for no choice or an unknown one', () => {
    for (const id of ['', 'auto', 'constructor']) expect(seasonOf(id)).toBeUndefined()
  })
})
