import { add, cross, facing, mix, mul, size, sub, unit, type V3 } from './drawing'
import type { Person } from './playback'

// People are drawn from a few round limbs, not from the game's own models. A limb
// goes from one joint to another with a thickness at each end.
export type Limb = [from: V3, to: V3, thick: number, thin: number]
export interface Mood { crouch: number; prone: number; aim: number; stride: number; lean: number }
export const mood = (): Mood => ({ crouch: 0, prone: 0, aim: 0, stride: 0, lean: 0 })

/** The middle joint of an arm or leg that has to reach from one place to another. */
export function bend(from: V3, to: V3, upper: number, lower: number, towards: V3): V3 {
  const line = sub(to, from), d = Math.min(size(line), upper + lower - 0.01), along = unit(line)
  const a = (upper * upper - lower * lower + d * d) / (2 * (d || 1)), out = Math.sqrt(Math.max(0, upper * upper - a * a))
  const side = sub(towards, mul(along, towards[0] * along[0] + towards[1] * along[1] + towards[2] * along[2]))
  return add(add(from, mul(along, a)), mul(unit(side), out))
}

/** Follows what somebody does smoothly; dt is in seconds. */
export function follow(m: Mood, p: Person, dt: number) {
  const ease = (from: number, to: number, speed: number) => from + (to - from) * Math.min(1, dt * speed)
  m.crouch = ease(m.crouch, p.crouch ? 1 : 0, 9); m.prone = ease(m.prone, p.prone ? 1 : 0, 6); m.aim = ease(m.aim, p.aiming ? 1 : 0, 12)
  m.lean = ease(m.lean, Math.min(1, p.speed / 250), 8); m.stride += p.speed * dt / 34
}
export const eyeHeight = (m: Mood) => (60 - 20 * m.crouch) * (1 - m.prone) + 11 * m.prone

export function pose(p: Person, m: Mood): Limb[] {
  const at: V3 = [p.x, p.y, p.z], ahead = facing(p.yaw, 0), left: V3 = [-ahead[1], ahead[0], 0], up: V3 = [0, 0, 1]
  const place = (f: number, l: number, u: number): V3 => add(add(add(at, mul(ahead, f)), mul(left, l)), mul(up, u))
  const aim = facing(p.yaw, p.pitch), run = m.lean * (1 - m.prone)
  // Standing or crouching, then moved towards lying flat.
  const both = (standing: V3, lying: V3) => mix(place(...standing), place(...lying), m.prone)
  const low = 38 - 16 * m.crouch, bob = Math.abs(Math.sin(m.stride)) * 2 * run
  const hip = both([-2 - 4 * m.crouch, 0, low + bob], [-28, 0, 7]), chest = both([2 + 4 * run + 3 * m.crouch, 0, low + 17 + bob], [-6, 0, 10])
  const neck = add(chest, mix(mul(up, 6), mul(ahead, 6), m.prone * 0.7)), head = add(neck, mix([ahead[0], ahead[1], 6], add(mul(ahead, 4), mul(up, 4)), m.prone))
  const limbs: Limb[] = [[hip, mix(hip, chest, 0.5), 6, 6.2], [mix(hip, chest, 0.5), chest, 6.2, 7.4], [chest, neck, 5, 3], [head, add(head, mul(up, 1.6)), 4.6, 4.9]]
  const way: V3 = p.speed > 15 ? [Math.cos(p.heading), Math.sin(p.heading), 0] : ahead
  for (const side of [1, -1]) {
    const swing = Math.sin(m.stride + (side > 0 ? 0 : Math.PI)), lift = Math.max(0, Math.cos(m.stride + (side > 0 ? 0 : Math.PI))) * 9 * run
    const top = add(hip, mul(left, 4 * side))
    const still = place(side * (3 + 8 * m.crouch), side * 6, 3), moving = add(add(at, mul(way, swing * 17 * run)), add(mul(left, side * 4), [0, 0, 3 + lift]))
    const foot = mix(mix(still, moving, run), place(-64, side * 8, 3), m.prone), knee = bend(top, foot, 19, 19, m.prone > 0.5 ? mul(left, side) : ahead)
    limbs.push([top, knee, 4.4, 3.2], [knee, foot, 3.2, 2.2], [foot, add(foot, add(mul(ahead, m.prone > 0.5 ? -4 : 6), [0, 0, -0.8])), 2.4, 1.9])
  }
  // The gun is held at the shoulder, or lower while running.
  const ready = run * (1 - m.aim), direction = unit(add(mul(aim, 1 - 0.35 * ready), mul(add(left, [0, 0, -0.7]), 0.5 * ready)))
  const shoulder = add(add(chest, mul(left, -5)), mul(up, 1 + 3 * m.aim - 4 * ready)), grip = add(shoulder, add(mul(direction, 11), mul(up, -1))), front = add(grip, mul(direction, 13)), end = add(grip, mul(direction, 27))
  const down = unit(cross(cross(direction, up), direction))
  for (const [side, hand] of [[-1, grip], [1, front]] as const) {
    const top = add(chest, add(mul(left, 7.5 * side), mul(up, 1))), elbow = bend(top, hand, 12, 13, add(mul(up, -1), mul(left, side * 0.5)))
    limbs.push([top, elbow, 2.9, 2.4], [elbow, hand, 2.4, 1.7])
  }
  limbs.push([add(grip, mul(direction, -9)), grip, 1.9, 1.4], [grip, front, 1.7, 1.5], [front, end, 0.8, 0.7], [add(grip, mul(direction, 5)), add(add(grip, mul(direction, 6)), mul(down, -7)), 1.1, 0.9])
  return limbs
}

/** Somebody who fell: gone is 0 at the moment itself and 1 when lying still. */
export function fallen(place: readonly number[], gone: number): Limb[] {
  const at: V3 = [place[1]!, place[2]!, place[3]!], ahead = facing(place[4]!, 0), left: V3 = [-ahead[1], ahead[0], 0]
  const f = 1 - (1 - Math.min(1, gone)) ** 2
  const spot = (a: number, l: number, u: number, a2: number, l2: number, u2: number): V3 => { const [x, y, z] = [a + (a2 - a) * f, l + (l2 - l) * f, u + (u2 - u) * f]; return add(add(add(at, mul(ahead, x)), mul(left, y)), [0, 0, z]) }
  const hip = spot(0, 0, 38, -10, 0, 6), chest = spot(2, 0, 55, -30, 3, 7), head = spot(3, 0, 67, -42, 6, 6), result: Limb[] = [[hip, chest, 6, 7.2], [head, add(head, [0, 0, 1]), 4.6, 4.8]]
  for (const side of [1, -1]) {
    const knee = spot(4, side * 5, 20, 8, side * 10, side > 0 ? 12 : 5), foot = spot(0, side * 5, 3, 26, side * 9, 3), elbow = spot(4, side * 12, 44, -30, side * 18, 4), hand = spot(12, side * 6, 46, side > 0 ? -44 : -18, side * 25, 3)
    result.push([hip, knee, 4.4, 3.2], [knee, foot, 3.2, 2.2], [chest, elbow, 3, 2.4], [elbow, hand, 2.4, 1.7])
  }
  return result
}
