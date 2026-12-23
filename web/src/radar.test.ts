import { describe, expect, it } from 'vitest'
import type { RadarArea, RadarPlayer } from './api'
import { amount, checkName, detectionState, measured, place } from './detections'
import { heading, project, weaponName, widen } from './radar'

const player = (x: number, y: number, yaw = 0, alive = true) => ({ slot: 1, player_id: '', name: 'A', team: 'axis', x, y, yaw, alive, kills: 0, deaths: 0, score: 0, weapon: '' }) as RadarPlayer
const rust: RadarArea = { west: 1809, east: -225, north: 1773, south: -469, left: 314, right: 856, top: 212, bottom: 812, rotation: 0, center_x: 0, center_y: 0, scale: 0 }

describe('live radar', () => {
  it('puts the corners of a known map on the picture', () => {
    expect(project(1773, 1809, rust)).toEqual({ left: 314, top: 212 })
    const corner = project(-469, -225, rust)
    expect(corner.top).toBeCloseTo(812); expect(Math.abs(corner.left - 856)).toBeLessThan(3)
  })
  it('fits a map without known edges around where players have been', () => {
    let extent = widen(undefined, [player(0, 0), player(9000, 0, 0, false)])
    expect(project(0, 0, null, extent)).toEqual({ left: 512, top: 512 })
    extent = widen(extent, [player(4000, -2000)])
    for (const [x, y] of [[0, 0], [4000, -2000]] as const) { const p = project(x, y, null, extent); expect(Math.min(p.left, p.top)).toBeGreaterThan(0); expect(Math.max(p.left, p.top)).toBeLessThan(1024) }
    expect(project(4000, 0, null, extent).top).toBeLessThan(project(0, 0, null, extent).top)
  })
  it('turns the view with the map', () => {
    expect(heading(player(0, 0, 0), rust)).toBe(0)
    expect(heading(player(0, 0, 90), null, widen(undefined, [player(0, 0)]))).toBe(270)
    expect(heading(player(0, 0, 0), { ...rust, rotation: 90, bottom: 754 })).toBeGreaterThan(85)
  })
  it('names weapons, places and results', () => {
    expect(weaponName('ak47_silencer_mp')).toBe('ak47 silencer')
    expect(place('left_arm_upper')).toBe('upper left arm'); expect(place('torso_upper')).toBe('upper body'); expect(place('left_hand')).toBe('left hand')
    expect(checkName('snap')).toBe('Aim snapping'); expect(detectionState('odd').label).toBe('odd')
    expect(measured('bone', 0.873, 'head')).toBe('87% head'); expect(amount(1, 'hit') + amount(2, 'hit')).toBe('1 hit2 hits')
  })
})
