import type { RadarArea, RadarPlayer } from './api'

// The radar is drawn on a square of 1024 units, like the game's own overhead
// pictures: up is the direction of rising x and left that of rising y.
export const radarSize = 1024
export interface Extent { minX: number; maxX: number; minY: number; maxY: number }
export interface Spot { left: number; top: number }

// widen remembers how far players have been, so a map without known edges fits.
export function widen(current: Extent | undefined, players: RadarPlayer[]): Extent | undefined {
  for (const p of players) {
    if (!p.alive) continue
    current = current
      ? { minX: Math.min(current.minX, p.x), maxX: Math.max(current.maxX, p.x), minY: Math.min(current.minY, p.y), maxY: Math.max(current.maxY, p.y) }
      : { minX: p.x, maxX: p.x, minY: p.y, maxY: p.y }
  }
  return current
}

export function project(x: number, y: number, area: RadarArea | null, extent?: Extent): Spot {
  if (!area) {
    if (!extent) return { left: radarSize / 2, top: radarSize / 2 }
    const size = Math.max(extent.maxX - extent.minX, extent.maxY - extent.minY, 1500) * 1.2
    return { left: radarSize / 2 + ((extent.minY + extent.maxY) / 2 - y) / size * radarSize, top: radarSize / 2 + ((extent.minX + extent.maxX) / 2 - x) / size * radarSize }
  }
  const down = (area.bottom - area.top) / (area.north - area.south), across = ((area.right - area.left) / (area.west - area.east) + down) / 2
  const angle = area.rotation * Math.PI / 180, dx = x - area.center_x, dy = y - area.center_y
  const turnedX = Math.cos(angle) * dx + Math.sin(angle) * dy + area.center_x, turnedY = Math.cos(angle) * dy - Math.sin(angle) * dx + area.center_y
  const spot = { left: (area.west - turnedY) * across + area.left, top: (area.north - turnedX) * down + area.top }
  if (!area.scale) return spot
  const center = { left: (area.west - area.center_y) * across + area.left, top: (area.north - area.center_x) * across + area.top }
  return { left: center.left + (spot.left - center.left) * area.scale, top: center.top + (spot.top - center.top) * area.scale }
}

// heading is the direction a player looks, in degrees clockwise from up.
export function heading(p: RadarPlayer, area: RadarArea | null, extent?: Extent): number {
  const from = project(p.x, p.y, area, extent), yaw = p.yaw * Math.PI / 180
  const to = project(p.x + Math.cos(yaw) * 100, p.y + Math.sin(yaw) * 100, area, extent)
  return Math.round(Math.atan2(to.left - from.left, from.top - to.top) * 180 / Math.PI + 360) % 360
}

export const teamNames: Record<string, string> = { allies: 'Team 1', axis: 'Team 2', spectator: 'Watching', none: 'No team' }
export const weaponName = (weapon: string) => weapon.replace(/_mp$/, '').replaceAll('_', ' ')
