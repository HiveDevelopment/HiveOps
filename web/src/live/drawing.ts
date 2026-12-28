// A map as lines. The file is made by `hiveops --map-drawings` from the game
// files of the server's owner; internal/mapshape/shape.go describes it.
export interface Shape { origin: [number, number, number]; step: number; points: number; faces: number; lines: number; times: number; firstPoint: number; firstFace: number; firstLine: number; firstTime: number }
export interface Drawing { min: [number, number, number]; max: [number, number, number]; shapes: Shape[]; places: Float32Array; points: Uint16Array; faces: Uint32Array; lines: Uint32Array }

export function readDrawing(data: ArrayBuffer): Drawing {
  const view = new DataView(data)
  if (data.byteLength < 52 || new TextDecoder().decode(new Uint8Array(data, 0, 8)) !== 'HIVEMAP2') throw new Error('This drawing was made by another version of HiveOps.')
  const float = (at: number) => view.getFloat32(at, true), whole = (at: number) => view.getUint32(at, true)
  const three = (at: number): [number, number, number] => [float(at), float(at + 4), float(at + 8)]
  const [shapes, times, points, faces, lines] = [0, 1, 2, 3, 4].map(i => whole(32 + i * 4)) as [number, number, number, number, number]
  let at = 52
  const result: Drawing = { min: three(8), max: three(20), shapes: [], places: new Float32Array(), points: new Uint16Array(), faces: new Uint32Array(), lines: new Uint32Array() }
  let firstPoint = 0, firstFace = 0, firstLine = 0, firstTime = 0
  for (let i = 0; i < shapes; i++, at += 32) {
    const s: Shape = { origin: three(at), step: float(at + 12), points: whole(at + 16), faces: whole(at + 20), lines: whole(at + 24), times: whole(at + 28), firstPoint, firstFace, firstLine, firstTime }
    firstPoint += s.points; firstFace += s.faces; firstLine += s.lines; firstTime += s.times
    result.shapes.push(s)
  }
  if (!shapes || firstPoint !== points || firstFace !== faces || firstLine !== lines || firstTime !== times) throw new Error('This drawing is damaged.')
  result.places = new Float32Array(data, at, times * 12); at += times * 48
  result.points = new Uint16Array(data, at, points * 3); at += points * 6 + (points % 2) * 2
  result.faces = new Uint32Array(data, at, faces); at += faces * 4
  result.lines = new Uint32Array(data, at, lines)
  return result
}

const cell = 256
/** How far a straight line gets before it meets the map itself. */
export class Walls {
  private cells = new Map<number, number[]>()
  private corners: Float32Array
  constructor(d: Drawing) {
    const s = d.shapes[0]!
    this.corners = new Float32Array(s.faces * 3)
    for (let i = 0; i < s.faces; i++) for (let k = 0; k < 3; k++) this.corners[i * 3 + k] = s.origin[k]! + s.step * d.points[d.faces[i]! * 3 + k]!
    const c = this.corners
    for (let t = 0; t < s.faces / 3; t++) {
      const x = [c[t * 9]!, c[t * 9 + 3]!, c[t * 9 + 6]!], y = [c[t * 9 + 1]!, c[t * 9 + 4]!, c[t * 9 + 7]!]
      const right = Math.floor(Math.max(...x) / cell), top = Math.floor(Math.max(...y) / cell)
      for (let i = Math.floor(Math.min(...x) / cell); i <= right; i++) for (let j = Math.floor(Math.min(...y) / cell); j <= top; j++) {
        const key = this.key(i, j), list = this.cells.get(key)
        if (list) list.push(t); else this.cells.set(key, [t])
      }
    }
  }
  private key(i: number, j: number) { return (i + 4096) * 8192 + j + 4096 }
  reach(from: V3, to: V3, furthest: number): number {
    let best = furthest
    const stepX = to[0] > 0 ? 1 : -1, stepY = to[1] > 0 ? 1 : -1
    let i = Math.floor(from[0] / cell), j = Math.floor(from[1] / cell), along = 0
    while (along < best) {
      for (const t of this.cells.get(this.key(i, j)) || []) { const d = this.meet(t * 9, from, to); if (d > 1 && d < best) best = d }
      const x = to[0] ? ((i + (stepX > 0 ? 1 : 0)) * cell - from[0]) / to[0] : Infinity, y = to[1] ? ((j + (stepY > 0 ? 1 : 0)) * cell - from[1]) / to[1] : Infinity
      if (x === Infinity && y === Infinity) break
      if (x < y) { along = x; i += stepX } else { along = y; j += stepY }
    }
    return best
  }
  private meet(at: number, from: V3, to: V3): number {
    const c = this.corners, a: V3 = [c[at]!, c[at + 1]!, c[at + 2]!]
    const e: V3 = [c[at + 3]! - a[0], c[at + 4]! - a[1], c[at + 5]! - a[2]], f: V3 = [c[at + 6]! - a[0], c[at + 7]! - a[1], c[at + 8]! - a[2]]
    const p = cross(to, f), det = dot(e, p)
    if (Math.abs(det) < 1e-6) return Infinity
    const s = sub(from, a), u = dot(s, p) / det
    if (u < 0 || u > 1) return Infinity
    const q = cross(s, e), v = dot(to, q) / det
    return v < 0 || u + v > 1 ? Infinity : dot(f, q) / det
  }
}

export type V3 = [number, number, number]
export const add = (a: V3, b: V3): V3 => [a[0] + b[0], a[1] + b[1], a[2] + b[2]]
export const sub = (a: V3, b: V3): V3 => [a[0] - b[0], a[1] - b[1], a[2] - b[2]]
export const mul = (a: V3, f: number): V3 => [a[0] * f, a[1] * f, a[2] * f]
export const dot = (a: V3, b: V3) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2]
export const cross = (a: V3, b: V3): V3 => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]]
export const size = (a: V3) => Math.hypot(a[0], a[1], a[2])
export const unit = (a: V3): V3 => mul(a, 1 / (size(a) || 1))
export const mix = (a: V3, b: V3, f: number): V3 => [a[0] + (b[0] - a[0]) * f, a[1] + (b[1] - a[1]) * f, a[2] + (b[2] - a[2]) * f]
/** The direction of game angles in degrees: yaw to the left, pitch downwards. */
export function facing(yaw: number, pitch: number): V3 {
  const a = yaw * Math.PI / 180, b = pitch * Math.PI / 180
  return [Math.cos(a) * Math.cos(b), Math.sin(a) * Math.cos(b), -Math.sin(b)]
}

/** Columns of the matrix that looks from one place at another, z being up. */
export function camera(from: V3, at: V3, fov: number, aspect: number): Float32Array {
  const near = 4, far = 60000, f = 1 / Math.tan(fov * Math.PI / 360)
  const z = unit(sub(from, at)), x = unit(cross(Math.abs(z[2]) > 0.999 ? [0, 1, 0] : [0, 0, 1], z)), y = cross(z, x)
  const a = (far + near) / (near - far), b = 2 * far * near / (near - far), dx = -dot(x, from), dy = -dot(y, from), dz = -dot(z, from)
  return new Float32Array([
    x[0] * f / aspect, y[0] * f, z[0] * a, -z[0], x[1] * f / aspect, y[1] * f, z[1] * a, -z[1],
    x[2] * f / aspect, y[2] * f, z[2] * a, -z[2], dx * f / aspect, dy * f, dz * a + b, -dz,
  ])
}
/** Where a place is in the picture, from 0 to 1, or nothing behind the camera. */
export function onScreen(m: Float32Array, p: V3): { x: number; y: number; depth: number } | undefined {
  const at = (row: number) => m[row]! * p[0] + m[4 + row]! * p[1] + m[8 + row]! * p[2] + m[12 + row]!
  const w = at(3)
  return w > 4 ? { x: (at(0) / w + 1) / 2, y: (1 - at(1) / w) / 2, depth: w } : undefined
}
