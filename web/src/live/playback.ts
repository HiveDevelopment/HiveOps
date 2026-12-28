import type { LiveKill, LivePlayer, LiveSecond } from '../api'

// The server hands out whole seconds of the match, and this plays them a little
// behind the newest one, so a slow answer does not stop the picture.
export const behind = 3500
const kept = 20000

export interface Person { slot: number; x: number; y: number; z: number; yaw: number; pitch: number; crouch: boolean; prone: boolean; aiming: boolean; speed: number; heading: number }
export interface Shot { at: number; slot: number; victim: number }
export interface Kill extends LiveKill { at: number; by?: LivePlayer; whom?: LivePlayer }
interface Frame { at: number; map: string; match: string; people: Map<number, readonly number[]> }
interface Info { at: number; second: LiveSecond }

const turn = (from: number, to: number, f: number) => from + ((((to - from) % 360) + 540) % 360 - 180) * f

export class Playback {
  frames: Frame[] = []
  infos: Info[] = []
  kills: Kill[] = []
  shots: Shot[] = []
  last = 0 // the number of the newest second, to ask for what follows
  now = 0
  private offset = 0
  private match = ''
  private newest = -Infinity

  add(seconds: LiveSecond[]) {
    for (const s of seconds) {
      if (s.id <= this.last) { if (s.id < this.last - 100) this.last = 0; else continue }
      // A new match or round starts its clock again, but the picture goes on.
      const first = s.frames[0]!.time
      if (s.match !== this.match || first + this.offset < this.newest - 500 || first + this.offset > this.newest + 15000) {
        this.offset = (this.frames.length ? this.newest + 200 : 0) - first
        this.match = s.match
      }
      this.last = s.id
      for (const f of s.frames) {
        const at = f.time + this.offset
        if (at <= this.newest) continue
        this.newest = at
        this.frames.push({ at, map: s.map, match: s.match, people: new Map(f.players.map(p => [p[0], p])) })
        for (const p of f.players) if (p[6] & 8) this.shots.push({ at, slot: p[0], victim: -1 })
      }
      this.infos.push({ at: first + this.offset, second: s })
      const who = (slot: number) => s.players.find(p => p.slot === slot)
      for (const k of s.kills) {
        const at = k.time + this.offset
        this.kills.push({ ...k, at, by: who(k.attacker), whom: who(k.victim) })
        if (k.attacker >= 0 && k.attacker !== k.victim) this.shots.push({ at, slot: k.attacker, victim: k.victim })
      }
    }
    if (this.now === 0 && this.frames.length) this.now = Math.max(this.frames[0]!.at, this.newest - behind)
  }

  /** Moves on by real milliseconds, a touch faster or slower to stay in place. */
  advance(ms: number) {
    if (!this.frames.length) return
    const goal = this.newest - behind, off = goal - this.now
    if (off > 6000) this.now = goal
    else this.now = Math.min(this.newest, this.now + ms * (off > 700 ? 1.1 : off < -700 ? 0.9 : 1))
    const old = this.now - kept
    while (this.frames.length > 2 && this.frames[0]!.at < old) this.frames.shift()
    while (this.infos.length > 1 && this.infos[1]!.at < old) this.infos.shift()
    while (this.kills.length && this.kills[0]!.at < old) this.kills.shift()
    while (this.shots.length && this.shots[0]!.at < old) this.shots.shift()
  }

  get stalled() { return this.frames.length > 0 && this.now >= this.newest }

  private place(at: number) {
    let low = 0, high = this.frames.length - 1
    while (low < high) { const m = (low + high + 1) >> 1; if (this.frames[m]!.at <= at) low = m; else high = m - 1 }
    return low
  }
  frame(at = this.now) { return this.frames[this.place(at)] }
  info(at = this.now): LiveSecond | undefined {
    let result = this.infos[0]
    for (const v of this.infos) if (v.at <= at) result = v
    return result?.second
  }
  /** The remaining time in milliseconds, or -1 without a limit. */
  left(): number {
    let result = this.infos[0]
    for (const v of this.infos) if (v.at <= this.now) result = v
    return !result || result.second.left < 0 ? -1 : Math.max(0, result.second.left - Math.max(0, this.now - result.at - 1000))
  }

  people(at = this.now): Person[] {
    const i = this.place(at), a = this.frames[i], b = this.frames[i + 1]
    if (!a) return []
    const next = b && b.map === a.map && b.at - a.at < 1500 ? b : undefined
    const f = next ? Math.min(1, Math.max(0, (at - a.at) / (next.at - a.at))) : 0, result: Person[] = []
    for (const [slot, p] of a.people) {
      const q = next?.people.get(slot) || p
      const dx = q[1]! - p[1]!, dy = q[2]! - p[2]!, far = Math.hypot(dx, dy) > 400, g = far ? (f < 0.5 ? 0 : 1) : f
      const flags = (f < 0.5 ? p : q)[6]!
      result.push({
        slot, x: p[1]! + dx * g, y: p[2]! + dy * g, z: p[3]! + (q[3]! - p[3]!) * g, yaw: turn(p[4]!, q[4]!, g), pitch: turn(p[5]!, q[5]!, g),
        crouch: !!(flags & 1), prone: !!(flags & 2), aiming: !!(flags & 4), speed: next && !far ? Math.hypot(dx, dy) / (next.at - a.at) * 1000 : 0, heading: Math.atan2(dy, dx),
      })
    }
    return result
  }
  /** Where somebody was last seen alive before a moment, for the fallen. */
  lastSeen(slot: number, before: number): readonly number[] | undefined {
    for (let i = this.place(before + 250); i >= 0 && this.frames[i]!.at > before - 2000; i--) { const p = this.frames[i]!.people.get(slot); if (p) return p }
    return undefined
  }
}

/** Who is worth watching now: whoever just did something, but not too restless. */
export function direct(play: Playback, current: number, since: number): number {
  const alive = play.frame()?.people
  if (!alive?.size) return current
  const calm = play.now - since
  if (alive.has(current) && calm < 7000) return current
  const score = new Map<number, number>()
  // The kills that are about to happen are known already, which makes a good director.
  for (const k of play.kills) if (k.attacker >= 0 && k.at > play.now - 2000 && k.at < play.now + behind) score.set(k.attacker, (score.get(k.attacker) || 0) + 5)
  for (const s of play.shots) if (s.victim < 0 && s.at > play.now - 2500 && s.at < play.now + behind) score.set(s.slot, (score.get(s.slot) || 0) + 0.4)
  let best = alive.has(current) ? current : -1, most = alive.has(current) ? (score.get(current) || 0) + 1 : -1
  for (const slot of alive.keys()) if ((score.get(slot) || 0) > most) { best = slot; most = score.get(slot) || 0 }
  return best
}
