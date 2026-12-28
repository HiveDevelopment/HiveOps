import { describe, expect, it } from 'vitest'
import type { LiveSecond } from '../api'
import { camera, facing, onScreen, readDrawing, Walls, type V3 } from './drawing'
import { bend, eyeHeight, fallen, follow, mood, pose } from './figure'
import { behind, direct, Playback } from './playback'
import { held, lie, move, readFigures, stand, straight, type Figures } from './soldier'

// One wall across the way at x = 100, 200 wide and high, placed once.
function wall(): ArrayBuffer {
  const data = new ArrayBuffer(52 + 32 + 48 + 4 * 6 + 6 * 4 + 2 * 4), v = new DataView(data)
  new Uint8Array(data).set(new TextEncoder().encode('HIVEMAP2'))
  ;[0, -100, 0, 100, 100, 200].forEach((n, i) => v.setFloat32(8 + i * 4, n, true))
  ;[1, 1, 4, 6, 2].forEach((n, i) => v.setUint32(32 + i * 4, n, true))
  ;[100, -100, 0, 1].forEach((n, i) => v.setFloat32(52 + i * 4, n, true))
  ;[4, 6, 2, 1].forEach((n, i) => v.setUint32(68 + i * 4, n, true))
  ;[1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0].forEach((n, i) => v.setFloat32(84 + i * 4, n, true))
  ;[0, 0, 0, 0, 200, 0, 0, 200, 200, 0, 0, 200].forEach((n, i) => v.setUint16(132 + i * 2, n, true))
  ;[0, 1, 2, 0, 2, 3, 0, 1].forEach((n, i) => v.setUint32(156 + i * 4, n, true))
  return data
}
const second = (id: number, time: number, x: number, more: Partial<LiveSecond> = {}): LiveSecond => ({
  id, match: 'a', map: 'mp_rust', game_type: 'war', team_based: true, time: time + 800, allies: 0, axis: 0, left: 60000 - time,
  players: [0, 1].map(slot => ({ slot, name: `P${slot}`, team: slot ? 'axis' : 'allies', kills: 0, deaths: 0, score: 0, weapon: '' })),
  frames: [0, 200, 400, 600, 800].map(t => ({ time: time + t, players: [[0, x + t / 10, 0, 0, 350 + t / 40, 0, 0], [1, 500, 0, 0, 180, 0, 2]] })), kills: [], ...more,
})

describe('map drawings', () => {
  it('reads a drawing and finds its walls', () => {
    const d = readDrawing(wall()), w = new Walls(d)
    expect(d.shapes).toHaveLength(1)
    expect([...d.lines]).toEqual([0, 1])
    expect(w.reach([0, 0, 50], [1, 0, 0], 5000)).toBeCloseTo(100)
    expect(w.reach([0, 0, 50], [-1, 0, 0], 700)).toBe(700)
    expect(w.reach([0, 0, 250], [1, 0, 0], 700)).toBe(700)
    expect(w.reach([50, 0, 50], [0, 0, 1], 700)).toBe(700)
  })
  it('refuses other files and wrong counts', () => {
    expect(() => readDrawing(new ArrayBuffer(100))).toThrow()
    const damaged = wall(); new DataView(damaged).setUint32(40, 9, true)
    expect(() => readDrawing(damaged)).toThrow('damaged')
  })
  it('shows what the camera looks at in the middle', () => {
    const from: V3 = [0, 0, 60], m = camera(from, [100, 0, 60], 60, 1)
    const middle = onScreen(m, [500, 0, 60])!
    expect(middle.x).toBeCloseTo(0.5); expect(middle.y).toBeCloseTo(0.5)
    expect(onScreen(m, [500, 100, 60])!.x).toBeLessThan(0.5) // rising y is to the left
    expect(onScreen(m, [500, 0, 160])!.y).toBeLessThan(0.5)
    expect(onScreen(m, [-500, 0, 60])).toBeUndefined()
  })
})

describe('playing a live match', () => {
  it('stays behind the newest part and moves people between two samples', () => {
    const play = new Playback(); play.add([0, 1, 2, 3, 4, 5].map(i => second(i + 1, i * 1000, i * 100)))
    expect(play.last).toBe(6)
    expect(play.now).toBe(5800 - behind)
    play.now = 100
    const p = play.people()[0]!
    expect(p.x).toBeCloseTo(10); expect(p.yaw).toBeCloseTo(352.5); expect(p.speed).toBeCloseTo(100)
    expect(play.people()[1]!.prone).toBe(true)
  })
  it('turns the short way round', () => {
    const play = new Playback(), s = second(1, 0, 0)
    s.frames = [{ time: 0, players: [[0, 0, 0, 0, 350, 0, 0]] }, { time: 200, players: [[0, 0, 0, 0, 10, 0, 0]] }]
    play.add([s]); play.now = 100
    expect(play.people()[0]!.yaw).toBeCloseTo(360)
  })
  it('does not play a second twice, and goes on after a new match', () => {
    const play = new Playback(), first = [second(1, 50000, 0), second(2, 51000, 0)]
    play.add(first); play.add(first); expect(play.frames).toHaveLength(10)
    play.add([second(3, 0, 0, { match: 'b', map: 'mp_dome' })])
    expect(play.frames).toHaveLength(15)
    expect(play.frames.every((f, i, all) => !i || f.at > all[i - 1]!.at)).toBe(true)
    expect(play.frames[14]!.map).toBe('mp_dome')
  })
  it('knows who fell where, and watches whoever is about to act', () => {
    const play = new Playback()
    play.add([second(1, 0, 0), second(2, 1000, 100, { kills: [{ time: 1500, attacker: 0, victim: 1, weapon: 'm4_mp', headshot: true }] })])
    expect(play.kills[0]).toMatchObject({ by: { name: 'P0' }, whom: { name: 'P1' } })
    expect(play.lastSeen(1, 1500)![1]).toBe(500)
    expect(play.lastSeen(7, 1500)).toBeUndefined()
    play.now = 0
    expect(direct(play, 1, -Infinity)).toBe(0)
    expect(direct(play, 1, 0)).toBe(1)
  })
})

describe('figures', () => {
  const person = { slot: 0, x: 10, y: 20, z: 30, yaw: 90, pitch: 0, crouch: false, prone: false, aiming: false, speed: 0, heading: 0 }
  const numbers = (limbs: ReturnType<typeof pose>) => limbs.flatMap(([a, b, c, d]) => [...a, ...b, c, d])
  it('stand, crouch and lie at the right height', () => {
    const m = mood(), top = () => Math.max(...pose(person, m).map(l => l[1][2])) - 30
    expect(top()).toBeGreaterThan(60); expect(top()).toBeLessThan(75); expect(eyeHeight(m)).toBe(60)
    follow(m, { ...person, crouch: true }, 1); expect(top()).toBeLessThan(56); expect(eyeHeight(m)).toBe(40)
    follow(m, { ...person, prone: true }, 1); expect(top()).toBeLessThan(30); expect(eyeHeight(m)).toBe(11)
  })
  it('never have a limb without a place', () => {
    for (const pitch of [-90, 0, 90]) for (const speed of [0, 200]) { const m = mood(), p = { ...person, pitch, speed }; follow(m, p, 1); expect(numbers(pose(p, m)).every(Number.isFinite)).toBe(true) }
    for (const f of [0, 0.5, 3]) expect(numbers(fallen([0, 1, 2, 3, 90, 0, 0], f)).every(Number.isFinite)).toBe(true)
    expect(bend([0, 0, 0], [500, 0, 0], 10, 10, [0, 0, 1]).every(Number.isFinite)).toBe(true)
  })
  it('look along the angles of the game', () => { const [x, y, z] = facing(90, 90); expect(x).toBeCloseTo(0); expect(y).toBeCloseTo(0); expect(z).toBeCloseTo(-1) })
})

describe('soldiers', () => {
  // The joints of a body at rest, as the game's own have them.
  const joints: V3[] = [[-3, 0, 37], [-3, 0, 48], [-3, 0, 52], [-3, 0, 61], [-2, 0, 64], [-3, 8, 57], [0, 16, 49], [8, 19, 44], [-3, -8, 57], [0, -16, 49], [8, -19, 44], [-3, 5, 37], [-4, 5, 20], [-7, 5, 5], [-3, -5, 37], [-4, -5, 20], [-7, -5, 5]]
  const part = (tag: string) => ({ tag, first: 0, count: 3 }), soldier = { first: 0, count: 0, joints }
  const f = {
    corners: 0, indexes: 0, soldiers: [soldier, soldier], points: new Uint8Array(), places: new Uint32Array(), extras: [part('tag_acog_2'), part('tag_silencer'), part('tag_m203')],
    weapons: { weapon_m4: { parts: ['tag_weapon', 'tag_foregrip', 'tag_sight_on', 'tag_sight_off'].map(part), tags: { tag_acog_2: [-6, 0, 1], tag_silencer: [13, 0, 0], tag_m203: [1, 0, -2] } }, weapon_usp: { parts: [part('tag_weapon')], tags: {} }, weapon_riot_shield_mp: { parts: [part('tag_riot_shield')], tags: {} } },
  } as Figures
  const tags = (id: string) => held(f, id)?.parts.map(p => p.part.tag).join(' ')
  it('hold the weapon with what is on it', () => {
    expect(tags('m4_mp')).toBe('tag_weapon tag_sight_on')
    expect(tags('m4_acog_silencer_mp')).toBe('tag_weapon tag_sight_off tag_acog_2 tag_silencer')
    expect(tags('gl_m4_mp')).toBe('tag_weapon tag_sight_on tag_m203')
    expect(tags('m4_grip_mp')).toContain('tag_foregrip')
    expect(held(f, 'm4_silencer_mp')!.parts[2]!.at).toEqual([13, 0, 0])
    expect(tags('some_new_gun_mp')).toBe('tag_weapon tag_sight_on')
    expect(tags('ak47_mp')).toBeUndefined(); expect(tags('none')).toBeUndefined()
    expect(held(f, 'riotshield_mp')!.hold).toBe('shield'); expect(held(f, 'usp_akimbo_mp')!.both).toBe(true)
  })
  it('keep their form in every pose', () => {
    for (const gun of ['m4_mp', 'usp_mp', 'usp_akimbo_mp', 'riotshield_mp', 'none']) for (const pitch of [-90, 0, 90]) for (const [crouch, prone] of [[0, 0], [1, 0], [0, 1], [0, 0.5]] as const) for (const lean of [0, 1]) for (const heading of [0, 2, 3.14]) {
      const p = { slot: 0, x: 10, y: 20, z: 30, yaw: 90, pitch, crouch: false, prone: false, aiming: false, speed: lean * 200, heading }
      const v = stand(soldier, p, { crouch, prone, aim: 0.5, stride: 2, lean }, held(f, gun))
      expect([...v.joints, ...v.guns].every(straight)).toBe(true); expect([...v.joints.flat(2), ...v.muzzle].every(Number.isFinite)).toBe(true)
      const head = move(v.joints[4]!, joints[4]!)[2] - 30
      if (prone === 1) expect(head).toBeLessThan(25); else if (!prone) { expect(head).toBeGreaterThan(crouch ? 35 : 52); expect(head).toBeLessThan(crouch ? 52 : 68) }
      // The shin hangs on the knee and the foot on the shin.
      for (const at of [11, 14, 5, 8]) for (const k of [0, 1]) { const a = move(v.joints[at + k]!, joints[at + k + 1]!), b = move(v.joints[at + k + 1]!, joints[at + k + 1]!); expect(Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2])).toBeLessThan(0.05) }
    }
    for (const gone of [0, 0.5, 1, 9]) expect(lie(soldier, [0, 1, 2, 3, 90, 0, 0], gone).joints.every(straight)).toBe(true)
    expect(move(lie(soldier, [0, 0, 0, 0, 0, 0, 0], 1).joints[4]!, joints[4]!)[2]).toBeLessThan(15)
  })
  it('refuse a damaged file', () => {
    expect(() => readFigures(new ArrayBuffer(8))).toThrow(); expect(() => readFigures(new ArrayBuffer(64))).toThrow()
    const text = JSON.stringify({ corners: 1, indexes: 0, soldiers: [soldier, soldier], weapons: {}, extras: [] }).padEnd(4000), b = new Uint8Array(12 + 4000 + 16)
    b.set(new TextEncoder().encode('HIVEFIG1')); new DataView(b.buffer).setUint32(8, 4000, true); b.set(new TextEncoder().encode(text), 12)
    expect(readFigures(b.buffer).points).toHaveLength(16); expect(() => readFigures(b.buffer.slice(0, -4))).toThrow()
  })
})
