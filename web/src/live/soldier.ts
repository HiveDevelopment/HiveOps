import { add, cross, dot, facing, mix, mul, size, sub, unit, type V3 } from './drawing'
import { bend, type Mood } from './figure'
import type { Person } from './playback'
import { describeWeapon, weaponClass } from '../stats'

// Soldiers and weapons from the game of the server's owner. The file is made by
// `hiveops --map-drawings`; internal/mapshape/people.go describes it. The game's
// own movements are not in it, so the poses are made here.
export interface Part { tag: string; first: number; count: number }
interface Gun { parts: Part[]; tags: Record<string, V3> }
interface Soldier { first: number; count: number; joints: V3[] }
export interface Figures { corners: number; indexes: number; soldiers: Soldier[]; weapons: Record<string, Gun>; extras: Part[]; points: Uint8Array; places: Uint32Array }

export function readFigures(data: ArrayBuffer): Figures {
  if (data.byteLength < 16 || new TextDecoder().decode(new Uint8Array(data, 0, 8)) !== 'HIVEFIG1') throw new Error('These figures were made by another version of HiveOps.')
  const length = new DataView(data).getUint32(8, true), v = JSON.parse(new TextDecoder().decode(new Uint8Array(data, 12, length))) as Figures, at = 12 + length
  if (v.soldiers.length < 2 || v.soldiers.some(s => s.joints.length !== 17) || data.byteLength !== at + v.corners * 16 + v.indexes * 4) throw new Error('These figures are damaged.')
  return { ...v, points: new Uint8Array(data, at, v.corners * 16), places: new Uint32Array(data, at + v.corners * 16, v.indexes) }
}

/** Three rows of four numbers: how something is turned, and where it is. */
export type Place = [V3, V3, V3, V3] // the images of x, y and z, and the middle
const turn = (p: Place, v: V3): V3 => add(add(mul(p[0], v[0]), mul(p[1], v[1])), mul(p[2], v[2]))
export const move = (p: Place, v: V3): V3 => add(turn(p, v), p[3])
const square = (axis: V3, hint: V3): [V3, V3, V3] => { const a = unit(axis), side = unit(cross(hint, a)); return [a, side, cross(a, side)] }
/** Turns one direction, and a second one as well as it can, into two others. */
function turned(axis: V3, hint: V3, toAxis: V3, toHint: V3): [V3, V3, V3] {
  const from = square(axis, hint), to = square(toAxis, toHint)
  const image = (i: 0 | 1 | 2): V3 => add(add(mul(to[0], from[0][i]), mul(to[1], from[1][i])), mul(to[2], from[2][i]))
  return [image(0), image(1), image(2)]
}
/** Puts a joint, which is somewhere else at rest, at a place. */
const put = (r: [V3, V3, V3], rest: V3, at: V3): Place => [...r, sub(at, turn([...r, [0, 0, 0]], rest))]
const within = (outer: Place, inner: Place): Place => [turn(outer, inner[0]), turn(outer, inner[1]), turn(outer, inner[2]), move(outer, inner[3])]

const models: Record<string, string> = {
  ak47: 'weapon_ak47_tactical', ak47classic: 'weapon_ak47_classic', m16: 'weapon_m16', m4: 'weapon_m4', fn2000: 'weapon_fn2000', masada: 'weapon_magpul_masada_dust', famas: 'weapon_famas_f1', fal: 'weapon_fn_fal', scar: 'weapon_scar_h', tavor: 'weapon_tavor',
  mp5k: 'weapon_mp5k', ump45: 'weapon_ump45', kriss: 'weapon_kriss_vector', uzi: 'weapon_mini_uzi', p90: 'weapon_p90', ak74u: 'weapon_ak74u', peacekeeper: 'worldmodel_bo2_peacekeeper',
  rpd: 'weapon_rpd', sa80: 'weapon_sa80_lmg', mg4: 'weapon_mg4', aug: 'weapon_steyr_lmg', m240: 'weapon_m240', cheytac: 'weapon_cheytac', barrett: 'weapon_m82', wa2000: 'weapon_wa2000', m21: 'weapon_m14ebr_tan', m40a3: 'weapon_m40a3', dragunov: 'weapon_dragunov',
  pp2000: 'weapon_pp2000', glock: 'weapon_glock_green', beretta393: 'weapon_beretta_393', tmp: 'weapon_mp9', usp: 'weapon_usp', beretta: 'weapon_beretta', coltanaconda: 'weapon_colt_anaconda', deserteagle: 'weapon_desert_eagle', deserteaglegold: 'weapon_desert_eagle_gold',
  spas12: 'weapon_spas12', aa12: 'weapon_aa12', striker: 'weapon_striker', ranger: 'weapon_sawed_off_double_barrel', m1014: 'weapon_benelli_super_90', model1887: 'weapon_model_1887',
  at4: 'weapon_at4', m79: 'weapon_m79', rpg: 'weapon_rpg7', javelin: 'weapon_javelin', stinger: 'weapon_stinger', riotshield: 'weapon_riot_shield_mp',
  frag_grenade: 'weapon_m67_grenade', semtex: 'weapon_m67_grenade', throwingknife: 'weapon_parabolic_knife', claymore: 'weapon_claymore', c4: 'weapon_c4', flash_grenade: 'weapon_m84_flashbang_grenade', smoke_grenade: 'weapon_us_smoke_grenade', concussion_grenade: 'weapon_m84_flashbang_grenade',
}
const sights: Record<string, string> = { acog: 'tag_acog_2', eotech: 'tag_eotech', reflex: 'tag_red_dot', thermal: 'tag_thermal_scope' }
const others: Record<string, string[]> = { silencer: ['tag_silencer'], heartbeat: ['tag_heartbeat'], shotgun: ['tag_shotgun'], gl: ['tag_m203', 'tag_gp25'] }

export type Hold = 'rifle' | 'pistol' | 'tube' | 'shield' | 'hand'
export interface Held { hold: Hold; both: boolean; fore: V3; parts: { part: Part; at: V3 }[] }
/** What somebody holds. Weapons the game's files do not have look like a rifle. */
export function held(f: Figures, id: string): Held | undefined {
  if (!id || id === 'none') return undefined
  const { base } = describeWeapon(id), kind = weaponClass(base), words = id.toLowerCase().replace(/_mp$/, '').split('_')
  const gun = f.weapons[models[base] || ''] || f.weapons[`weapon_${base}`] || (kind === 'Other' ? f.weapons.weapon_m4 : undefined)
  if (!gun) return undefined
  const hold: Hold = base === 'riotshield' ? 'shield' : kind === 'Equipment' ? 'hand' : kind === 'Pistol' || ['glock', 'beretta393', 'tmp', 'uzi'].includes(base) ? 'pistol' : kind === 'Launcher' && base !== 'm79' ? 'tube' : 'rifle'
  const sight = words.map(w => sights[w]).find(v => v && gun.tags[v])
  const own = gun.parts.filter(p => p.tag !== 'tag_foregrip' || words.includes('grip')).filter(p => sight ? !/^tag_(sight_on|iron_sight|front_sight_on|scope|\w+_scope)$/.test(p.tag) : !/^tag_\w*sight_off$/.test(p.tag))
  const added = [...(sight ? [sight] : []), ...words.flatMap(w => others[w] || [])].filter(v => gun.tags[v])
  return {
    hold, both: words.includes('akimbo'), fore: ['fn2000', 'p90', 'mp5k', 'pp2000', 'kriss', 'famas'].includes(base) ? [-5, 0, -2] : [0, 0, -1],
    parts: [...own.map(part => ({ part, at: [0, 0, 0] as V3 })), ...added.flatMap(tag => f.extras.filter(p => p.tag === tag).map(part => ({ part, at: gun.tags[tag]! })))],
  }
}

const grip: V3 = [-12, 0, -3.5] // where the right hand is, the same on every weapon of the game
export interface Stance { joints: Place[]; guns: Place[]; muzzle: V3 }
interface Aim { hip: V3; torso: V3; face: V3; head: V3; look: V3; ankles: [V3, V3]; knees: [V3, V3]; toes: [V3, V3]; wrists: [V3, V3]; elbows: [V3, V3]; hands: [[V3, V3], [V3, V3]] } // left, then right

const up: V3 = [0, 0, 1]
/** Bends a soldier so that hands and feet get where they should. */
function shape(s: Soldier, a: Aim | ((shoulders: [V3, V3], neck: V3) => Aim), first: Pick<Aim, 'hip' | 'torso' | 'face'>): Place[] {
  const j = s.joints, result: Place[] = [], body = turned(up, [1, 0, 0], first.torso, first.face)
  const pelvis = turned(up, [1, 0, 0], unit(mix(first.torso, up, first.torso[2] > 0.5 ? 0.6 : 0)), first.face)
  result[0] = put(pelvis, j[0]!, first.hip)
  result[1] = put(body, j[1]!, move(result[0], j[1]!)); result[2] = put(body, j[2]!, move(result[1], j[2]!))
  const neck = move(result[2], j[3]!), v = typeof a === 'function' ? a([move(result[2], j[5]!), move(result[2], j[8]!)], neck) : a
  result[3] = put(turned(up, [1, 0, 0], unit(add(first.torso, v.head)), v.look), j[3]!, neck)
  result[4] = put(turned(up, [1, 0, 0], v.head, v.look), j[4]!, move(result[3], j[4]!))
  const limb = (at: number, from: V3, to: V3, towards: V3, axis: V3, hint: V3, end: V3, endHint: V3) => {
    const [a, b, c] = [j[at]!, j[at + 1]!, j[at + 2]!], upper = size(sub(b, a)), lower = size(sub(c, b)), way = sub(to, from), far = size(way), most = upper + lower - 0.2
    const last = far > most ? add(from, mul(way, most / far)) : to, middle = bend(from, last, upper, lower, towards)
    const flat = cross(sub(b, a), sub(c, b)), bent = cross(sub(middle, from), sub(last, middle))
    result[at] = put(turned(sub(b, a), flat, sub(middle, from), bent), a, from)
    result[at + 1] = put(turned(sub(c, b), flat, sub(last, middle), bent), b, middle)
    result[at + 2] = put(turned(axis, hint, end, endHint), c, last)
  }
  for (const i of [0, 1] as const) {
    limb(5 + 3 * i, move(result[2], j[5 + 3 * i]!), v.wrists[i], v.elbows[i], sub(j[7 + 3 * i]!, j[6 + 3 * i]!), up, v.hands[i][0], v.hands[i][1])
    limb(11 + 3 * i, move(result[0], j[11 + 3 * i]!), v.ankles[i], v.knees[i], [1, 0, 0], up, v.toes[i], v.toes[i][2] < -0.7 ? [1, 0, 0] : up)
  }
  return result
}

/** Somebody alive, seen from the direction they look to: x ahead, y left, z up. */
export function stand(s: Soldier, p: Person, m: Mood, h?: Held): Stance {
  const run = m.lean * (1 - m.prone), low = m.crouch * (1 - m.prone), bob = Math.abs(Math.sin(m.stride)) * 1.6 * run
  const both = (a: V3, b: V3) => mix(a, b, m.prone), pitch = Math.max(-75, Math.min(75, p.pitch)) * (1 - 0.4 * m.prone), aim = facing(0, pitch)
  const hold = h?.hold, long = hold === 'rifle' || hold === 'tube', twist = long ? -0.5 : hold === 'pistol' ? -0.15 : 0
  const hip = both([-3 - 3 * low, 0, s.joints[0]![2] - 1.2 - 15.5 * low + bob - 1.5 * run], [-30, 0, 7])
  const torso = unit(both([0.1 + 0.22 * run + 0.22 * low - aim[2] * 0.25, 0, 1], [1, 0, 0.22])), face = both([Math.cos(twist), Math.sin(twist), 0], [0, 0, -1])
  const ready = run * (1 - m.aim) * (long ? 1 : 0.5), way = p.speed > 15 ? p.heading - p.yaw * Math.PI / 180 : 0, heading: V3 = [Math.cos(way), Math.sin(way), 0]
  const back = heading[0] < -0.3 ? -1 : 1, guns: Place[] = []
  let muzzle: V3 = [30, 0, 55]
  const joints = shape(s, (shoulders, neck) => {
    // The weapon first, then the hands go where it is held.
    const direction = unit(add(mul(aim, 1 - 0.35 * ready), mul([0, 0.6, -0.4], ready))), side = unit(cross(up, direction)), over = cross(direction, side)
    const from = (o: V3): Place => [direction, side, over, o], right = shoulders[1]
    const spot = (at: V3, f: number, l: number, u: number): V3 => add(add(add(at, mul(direction, f)), mul(side, l)), mul(over, u))
    if (hold === 'shield') guns.push([[1, 0, 0], [0, 1, 0], up, both([17, 2, 33 - 10 * low], [10, 0, 20])])
    else if (hold === 'pistol') {
      const reach = 17 + 3 * m.aim - 5 * ready, middle = mix(shoulders[0], right, 0.5), at = spot(middle, reach, h!.both ? -6 : -2, 1 + 3 * m.aim - 3 * ready)
      guns.push(from(sub(at, turn(from([0, 0, 0]), grip))))
      if (h!.both) guns.push(from(sub(spot(middle, reach, 6, 1 + 3 * m.aim - 3 * ready), turn(from([0, 0, 0]), grip))))
    } else if (hold === 'hand') guns.push(from(spot(right, 13, 1, -6)))
    else {
      // At the shoulder, or in front of the belly while running.
      const shoulder = spot(right, 21, 2 + 1.5 * m.aim, (hold === 'tube' ? 5 : 1) + 2.5 * m.aim), belly = sub(add(right, [10, 2, -10]), turn(from([0, 0, 0]), grip))
      guns.push(from(mix(shoulder, belly, ready)))
    }
    if (hold === 'rifle' && h!.both) { guns[0]![3] = add(guns[0]![3], mul(side, -3)); guns.push(from(add(guns[0]![3], mul(side, 15)))) }
    const gun = guns[0]!, on = (g: Place, v: V3) => move(g, v), two = guns[1], hand = hold === 'hand' ? [-1, 0, 0] as V3 : grip
    muzzle = on(gun, [14, 0, 1])
    // A wrist is a little behind what the hand holds.
    const rightHand: V3 = hold === 'shield' ? on(gun, [-6, -3, 4]) : on(gun, add(hand, [-3.4, -0.9, 0.6]))
    const leftHand: V3 = hold === 'shield' ? on(gun, [-6, 5, -2]) : two ? on(two, add(grip, [-3.4, 0.9, 0.6])) : hold === 'pistol' ? on(gun, add(grip, [-2.8, 2, -0.6])) : hold === 'hand' ? spot(shoulders[0], 9, 2, -10) : on(gun, add(h?.fore || [0, 0, -1], [-3, 1.2, -1.8]))
    const cupped = long && !two
    const swing = (i: number) => Math.sin(m.stride + (i ? Math.PI : 0)), lift = (i: number) => Math.max(0, Math.cos(m.stride + (i ? Math.PI : 0)))
    const ankle = (i: 0 | 1): V3 => {
      const l = i ? -1 : 1, still: V3 = [l * (3.5 + 8 * low), l * 5.5, 5 + (i ? 1.5 * low : 0)]
      const moving = add(mul(heading, swing(i) * 15 * run), [-1, l * 4, 5 + 8 * lift(i) * run])
      return both(mix(still, moving, run), [-63, l * 8, 4])
    }
    const toe = (i: 0 | 1): V3 => unit(both(unit([back * heading[0] * run + (1 - run), back * heading[1] * run + (i ? -0.3 : 0.15) * (1 - run), -0.5 * run * Math.max(0, -swing(i))]), [-0.5, i ? -0.3 : 0.3, -0.6]))
    const eyes = facing(0, pitch * 0.85), tilt = long ? 0.16 * m.aim : 0
    return {
      hip, torso, face, head: unit(add(cross(eyes, cross(up, eyes)), [0, -tilt, 0])), look: neck && eyes,
      ankles: [ankle(0), ankle(1)], knees: [both([1, 0.15, 0], [0, 1, 0]), both([1, -0.15, 0], [0, -1, 0])], toes: [toe(0), toe(1)],
      wrists: [leftHand, rightHand], elbows: [[-0.1, 0.45, -1], [-0.3, -0.7, -0.8]],
      hands: [cupped ? [unit(add(direction, mul(side, -0.45))), unit(add(side, mul(over, 0.2)))] : [unit(add(direction, mul(side, two ? 0 : -0.25))), over], [direction, over]],
    }
  }, { hip, torso, face })
  const c = Math.cos(p.yaw * Math.PI / 180), n = Math.sin(p.yaw * Math.PI / 180), world: Place = [[c, n, 0], [-n, c, 0], up, [p.x, p.y, p.z]]
  return { joints: joints.map(v => within(world, v)), guns: guns.map(v => within(world, v)), muzzle: move(world, muzzle) }
}

/** Somebody who fell: gone is 0 at the moment itself and 1 when lying still. */
export function lie(s: Soldier, place: readonly number[], gone: number): Stance {
  const f = Math.min(1, Math.max(0, gone)), g = f * f * (3 - 2 * f), to = (a: V3, b: V3) => mix(a, b, g), dir = (a: V3, b: V3) => unit(mix(a, b, g))
  const hip = to([-3, 0, 34], [-8, 0, 5.5]), torso = dir([0.1, 0, 1], [-1, 0.08, 0.03]), face = dir([1, 0, 0.01], [0.1, 0.15, 1])
  const joints = shape(s, {
    hip, torso, face, head: dir([0, 0, 1], [-1, 0.35, 0]), look: dir([1, 0, 0.01], [0.1, 0.8, 0.6]),
    ankles: [to([4, 5, 5], [20, 9, 4]), to([-4, -5, 5], [14, -12, 4])], knees: [dir([1, 0.2, 0], [0.2, 0.8, 0.7]), dir([1, -0.2, 0], [0.2, -0.9, 0.5])], toes: [dir([1, 0, 0], [0.4, 0.7, 0.6]), dir([1, 0, 0], [0.4, -0.8, 0.5])],
    wrists: [to([14, 5, 46], [-34, 23, 2.5]), to([12, -6, 44], [-12, -20, 2.5])], elbows: [dir([0, 0.5, -1], [1, 0.4, 0.3]), dir([0, -0.5, -1], [-1, -0.4, 0.3])],
    hands: [[dir([1, 0, 0], [-0.6, 0.8, 0]), dir([0, 0, 1], [-0.7, -0.5, 0.1])], [dir([1, 0, 0], [0.7, -0.7, 0]), dir([0, 0, 1], [-0.7, -0.6, 0.1])]],
  }, { hip, torso, face })
  const c = Math.cos(place[4]! * Math.PI / 180), n = Math.sin(place[4]! * Math.PI / 180), world: Place = [[c, n, 0], [-n, c, 0], up, [place[1]!, place[2]!, place[3]!]]
  const ahead = dir([1, 0, 0], [0.5, -0.85, 0]), over = dir([0, 0, 1], [0.85, 0.5, 0.05]), side = unit(cross(over, ahead)), gun: Place = [ahead, side, cross(ahead, side), to([22, -4, 48], [14, -26, 1.5])]
  return { joints: joints.map(v => within(world, v)), guns: [within(world, gun)], muzzle: move(world, [0, 0, 0]) }
}

/** The rows of all places, as the graphics card wants them. */
export function rows(list: Place[], target: Float32Array): Float32Array {
  list.forEach((p, i) => { for (let r = 0; r < 3; r++) for (let k = 0; k < 4; k++) target[i * 12 + r * 4 + k] = p[k as 0]![r as 0]! })
  return target
}
export const shifted = (p: Place, at: V3): Place => [p[0], p[1], p[2], move(p, at)]
export const straight = (p: Place) => Math.abs(dot(p[0], cross(p[1], p[2])) - 1) < 1e-3
