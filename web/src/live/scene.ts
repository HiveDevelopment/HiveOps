import type { Drawing, V3 } from './drawing'
import type { Limb } from './figure'
import { rows, shifted, type Figures, type Held, type Stance } from './soldier'

export type Colour = [number, number, number]
export interface Palette { back: Colour; near: Colour; far: Colour; allies: Colour; axis: Colour }
export interface Body { limbs?: Limb[]; soldier?: { which: number; stance: Stance; held?: Held }; team: 'allies' | 'axis' | 'none'; strength: number; chosen: boolean }
export interface Streak { from: V3; to: V3; team: string; strength: number; even?: boolean }
export interface View { matrix: Float32Array; eye: V3; reach: number; width: number; height: number; palette: Palette }

const mapVertex = `#version 300 es
layout(location=0) in vec3 point; layout(location=1) in vec3 a; layout(location=2) in vec3 b; layout(location=3) in vec3 c; layout(location=4) in vec3 place;
uniform mat4 view; uniform vec3 origin; uniform float grain; uniform vec3 eye; out float away;
void main(){ vec3 p = origin + point * grain; vec3 w = a * p.x + b * p.y + c * p.z + place; away = distance(w, eye); gl_Position = view * vec4(w, 1.0); }`
const mapFragment = `#version 300 es
precision mediump float; in float away; uniform vec3 near; uniform vec3 far; uniform float strength; uniform float reach; out vec4 colour;
void main(){ float f = clamp(away / reach, 0.0, 1.0); float s = strength * mix(1.0, 0.16, smoothstep(0.0, 1.0, f)); colour = vec4(mix(near, far, sqrt(f)) * s, s); }`
const bodyVertex = `#version 300 es
layout(location=0) in vec4 ring; layout(location=1) in vec3 from; layout(location=2) in vec3 to; layout(location=3) in vec2 thick; layout(location=4) in vec4 tint;
uniform mat4 view; uniform vec3 eye; out vec3 normal; out vec3 look; out vec4 shade;
void main(){
  vec3 line = to - from; vec3 along = line / max(length(line), 0.001);
  vec3 side = normalize(cross(along, abs(along.z) > 0.9 ? vec3(1,0,0) : vec3(0,0,1))); vec3 other = cross(along, side);
  float r = mix(thick.x, thick.y, ring.z); vec3 round = side * ring.x + other * ring.y;
  normal = round + along * ring.w; vec3 w = mix(from, to, ring.z) + normal * r;
  look = eye - w; shade = tint; gl_Position = view * vec4(w, 1.0);
}`
const bodyFragment = `#version 300 es
precision mediump float; in vec3 normal; in vec3 look; in vec4 shade; uniform float strength; out vec4 colour;
void main(){ vec3 n = normalize(normal); float rim = 1.0 - abs(dot(n, normalize(look))); float light = 0.22 + 0.5 * max(0.0, dot(n, normalize(vec3(0.3, 0.4, 0.85)))) + 0.6 * rim * rim; float s = min(1.0, shade.a * strength); colour = vec4(shade.rgb * light * s, s); }`
const skinVertex = `#version 300 es
layout(location=0) in vec3 point; layout(location=1) in vec3 facing; layout(location=2) in vec4 joint;
uniform mat4 view; uniform vec3 eye; uniform vec4 bones[51]; uniform vec4 tint; out vec3 normal; out vec3 look; out vec4 shade;
void main(){
  int a = int(joint.x) * 3, b = int(joint.y) * 3; float f = joint.z / 255.0;
  vec4 x = mix(bones[b], bones[a], f), y = mix(bones[b + 1], bones[a + 1], f), z = mix(bones[b + 2], bones[a + 2], f), p = vec4(point / 256.0, 1.0);
  vec3 w = vec3(dot(x, p), dot(y, p), dot(z, p)); normal = vec3(dot(x.xyz, facing), dot(y.xyz, facing), dot(z.xyz, facing));
  look = eye - w; shade = tint; gl_Position = view * vec4(w, 1.0);
}`
const lineVertex = `#version 300 es
layout(location=0) in vec3 point; layout(location=1) in vec4 tint; uniform mat4 view; out vec4 shade; void main(){ shade = tint; gl_Position = view * vec4(point, 1.0); }`
const lineFragment = `#version 300 es
precision mediump float; in vec4 shade; out vec4 colour; void main(){ colour = vec4(shade.rgb * shade.a, shade.a); }`

/** Draws the map as lines, with the walls hiding what is behind them. */
export class Scene {
  private gl: WebGL2RenderingContext
  private map: WebGLProgram; private body: WebGLProgram; private line: WebGLProgram; private skin: WebGLProgram
  private places = new Map<WebGLProgram, Map<string, WebGLUniformLocation | null>>()
  private shapes: { faces: WebGLVertexArrayObject; lines: WebGLVertexArrayObject; count: [number, number]; at: [number, number]; origin: V3; step: number; times: number }[] = []
  private owned: WebGLBuffer[] = []
  private limbs: WebGLVertexArrayObject; private limbData: WebGLBuffer; private limbCorners: number
  private lines: WebGLVertexArrayObject; private lineData: WebGLBuffer
  private figures?: { data: Figures; mesh: WebGLVertexArrayObject }; private bones = new Float32Array(204)

  constructor(canvas: HTMLCanvasElement) {
    const gl = canvas.getContext('webgl2', { antialias: true, alpha: true, premultipliedAlpha: true, powerPreference: 'high-performance' })
    if (!gl) throw new Error('This browser cannot show the 3D view.')
    this.gl = gl
    this.map = this.program(mapVertex, mapFragment); this.body = this.program(bodyVertex, bodyFragment); this.line = this.program(lineVertex, lineFragment); this.skin = this.program(skinVertex, bodyFragment)
    // One limb: a round tube with a dome at each end.
    const rings: [number, number, number][] = [[0, 0, -1], [0.7, 0, -0.7], [1, 0, 0], [1, 1, 0], [0.7, 1, 0.7], [0, 1, 1]], round = 10, corners: number[] = []
    const corner = (r: [number, number, number], i: number) => corners.push(Math.cos(i / round * Math.PI * 2) * r[0], Math.sin(i / round * Math.PI * 2) * r[0], r[1], r[2])
    for (let r = 0; r + 1 < rings.length; r++) for (let i = 0; i < round; i++) for (const [a, b] of [[0, 0], [0, 1], [1, 0], [1, 0], [0, 1], [1, 1]] as const) corner(rings[r + a]!, i + b)
    this.limbCorners = corners.length / 4
    this.limbs = gl.createVertexArray()!; gl.bindVertexArray(this.limbs)
    this.fill(gl.ARRAY_BUFFER, new Float32Array(corners)); this.attribute(0, 4, gl.FLOAT, 16, 0)
    this.limbData = gl.createBuffer()!; gl.bindBuffer(gl.ARRAY_BUFFER, this.limbData)
    for (const [slot, n, at] of [[1, 3, 0], [2, 3, 12], [3, 2, 24], [4, 4, 32]] as const) this.attribute(slot, n, gl.FLOAT, 48, at, 1)
    this.lines = gl.createVertexArray()!; gl.bindVertexArray(this.lines)
    this.lineData = gl.createBuffer()!; gl.bindBuffer(gl.ARRAY_BUFFER, this.lineData)
    this.attribute(0, 3, gl.FLOAT, 28, 0); this.attribute(1, 4, gl.FLOAT, 28, 12)
    gl.bindVertexArray(null)
  }

  private program(vertex: string, fragment: string) {
    const gl = this.gl, p = gl.createProgram()!
    for (const [kind, text] of [[gl.VERTEX_SHADER, vertex], [gl.FRAGMENT_SHADER, fragment]] as const) {
      const s = gl.createShader(kind)!; gl.shaderSource(s, text); gl.compileShader(s)
      if (!gl.getShaderParameter(s, gl.COMPILE_STATUS) && !gl.isContextLost()) throw new Error(`The 3D view could not start: ${gl.getShaderInfoLog(s)}`)
      gl.attachShader(p, s); gl.deleteShader(s)
    }
    gl.linkProgram(p); this.places.set(p, new Map())
    return p
  }
  private at(p: WebGLProgram, name: string) {
    const known = this.places.get(p)!
    if (!known.has(name)) known.set(name, this.gl.getUniformLocation(p, name))
    return known.get(name)!
  }
  private fill(kind: number, data: ArrayBufferView) { const b = this.gl.createBuffer()!; this.gl.bindBuffer(kind, b); this.gl.bufferData(kind, data, this.gl.STATIC_DRAW); return b }
  private attribute(slot: number, n: number, kind: number, stride: number, at: number, every = 0) { this.gl.enableVertexAttribArray(slot); this.gl.vertexAttribPointer(slot, n, kind, false, stride, at); this.gl.vertexAttribDivisor(slot, every) }

  /** From now on people can be soldiers. */
  dress(data: Figures) {
    const gl = this.gl, mesh = gl.createVertexArray()!; gl.bindVertexArray(mesh)
    this.fill(gl.ARRAY_BUFFER, data.points); this.attribute(0, 3, gl.SHORT, 16, 0)
    gl.enableVertexAttribArray(1); gl.vertexAttribPointer(1, 3, gl.BYTE, true, 16, 8); this.attribute(2, 4, gl.UNSIGNED_BYTE, 16, 12)
    this.fill(gl.ELEMENT_ARRAY_BUFFER, data.places); gl.bindVertexArray(null)
    this.figures = { data, mesh }
  }

  show(d?: Drawing) {
    const gl = this.gl
    for (const s of this.shapes) { gl.deleteVertexArray(s.faces); gl.deleteVertexArray(s.lines) }
    for (const b of this.owned) gl.deleteBuffer(b)
    this.shapes = []; this.owned = []
    if (!d) return
    gl.bindVertexArray(null)
    const points = this.fill(gl.ARRAY_BUFFER, d.points), places = this.fill(gl.ARRAY_BUFFER, d.places)
    const faces = this.fill(gl.ELEMENT_ARRAY_BUFFER, d.faces), lines = this.fill(gl.ELEMENT_ARRAY_BUFFER, d.lines)
    this.owned = [points, places, faces, lines]
    for (const s of d.shapes) {
      const [a, b] = [faces, lines].map(index => {
        const v = gl.createVertexArray()!; gl.bindVertexArray(v)
        gl.bindBuffer(gl.ARRAY_BUFFER, points); this.attribute(0, 3, gl.UNSIGNED_SHORT, 6, s.firstPoint * 6)
        gl.bindBuffer(gl.ARRAY_BUFFER, places); for (let k = 0; k < 4; k++) this.attribute(k + 1, 3, gl.FLOAT, 48, s.firstTime * 48 + k * 12, 1)
        gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, index)
        return v
      }) as [WebGLVertexArrayObject, WebGLVertexArrayObject]
      this.shapes.push({ faces: a, lines: b, count: [s.faces, s.lines], at: [s.firstFace * 4, s.firstLine * 4], origin: s.origin, step: s.step, times: s.times })
    }
    gl.bindVertexArray(null)
  }

  private drawMap(kind: 0 | 1) {
    const gl = this.gl
    for (const s of this.shapes) {
      if (!s.count[kind]) continue
      gl.uniform3fv(this.at(this.map, 'origin'), s.origin); gl.uniform1f(this.at(this.map, 'grain'), s.step)
      gl.bindVertexArray(kind ? s.lines : s.faces)
      gl.drawElementsInstanced(kind ? gl.LINES : gl.TRIANGLES, s.count[kind], gl.UNSIGNED_INT, s.at[kind], s.times)
    }
  }

  draw(v: View, bodies: Body[], streaks: Streak[]) {
    const gl = this.gl, { palette } = v
    gl.viewport(0, 0, v.width, v.height); gl.clearColor(0, 0, 0, 0); gl.depthMask(true); gl.colorMask(true, true, true, true); gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT)
    gl.enable(gl.DEPTH_TEST); gl.disable(gl.CULL_FACE); gl.enable(gl.BLEND); gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    gl.useProgram(this.map); gl.uniformMatrix4fv(this.at(this.map, 'view'), false, v.matrix); gl.uniform3fv(this.at(this.map, 'eye'), v.eye)
    gl.uniform3fv(this.at(this.map, 'near'), palette.near); gl.uniform3fv(this.at(this.map, 'far'), palette.far); gl.uniform1f(this.at(this.map, 'reach'), v.reach)
    // First only how far away the walls are, then the lines in front of them, and
    // faintly the ones behind.
    gl.colorMask(false, false, false, false); gl.depthFunc(gl.LESS); gl.enable(gl.POLYGON_OFFSET_FILL); gl.polygonOffset(1.5, 2)
    this.drawMap(0)
    gl.disable(gl.POLYGON_OFFSET_FILL); gl.colorMask(true, true, true, true); gl.depthMask(false)
    gl.blendFunc(gl.ONE, gl.ONE)
    gl.depthFunc(gl.GREATER); gl.uniform1f(this.at(this.map, 'strength'), 0.05); this.drawMap(1)
    gl.depthFunc(gl.LEQUAL); gl.uniform1f(this.at(this.map, 'strength'), 0.62); this.drawMap(1)
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)
    this.drawBodies(v, bodies); this.drawSoldiers(v, bodies); this.drawStreaks(v, streaks)
    gl.bindVertexArray(null)
  }

  private drawBodies(v: View, bodies: Body[]) {
    const gl = this.gl, count = bodies.reduce((n, b) => n + (b.limbs?.length || 0), 0)
    if (!count) return
    const data = new Float32Array(count * 12); let at = 0
    for (const b of bodies) {
      const c = this.team(v.palette, b.team), lift = b.chosen ? 1.25 : 1, seen = b.chosen ? 4 : 1 // whoever is watched shows through what is in front
      for (const [from, to, thick, thin] of b.limbs || []) { data.set([...from, ...to, thick, thin, c[0] * lift, c[1] * lift, c[2] * lift, b.strength * seen], at); at += 12 }
    }
    gl.useProgram(this.body); gl.uniformMatrix4fv(this.at(this.body, 'view'), false, v.matrix); gl.uniform3fv(this.at(this.body, 'eye'), v.eye)
    gl.bindVertexArray(this.limbs); gl.bindBuffer(gl.ARRAY_BUFFER, this.limbData); gl.bufferData(gl.ARRAY_BUFFER, data, gl.DYNAMIC_DRAW)
    gl.depthFunc(gl.GREATER); gl.uniform1f(this.at(this.body, 'strength'), 0.16); gl.drawArraysInstanced(gl.TRIANGLES, 0, this.limbCorners, count)
    gl.depthMask(true); gl.depthFunc(gl.LEQUAL); gl.uniform1f(this.at(this.body, 'strength'), 1); gl.drawArraysInstanced(gl.TRIANGLES, 0, this.limbCorners, count)
    gl.depthMask(false)
  }
  private drawSoldiers(v: View, bodies: Body[]) {
    const gl = this.gl, f = this.figures; if (!f || !bodies.some(b => b.soldier)) return
    gl.useProgram(this.skin); gl.uniformMatrix4fv(this.at(this.skin, 'view'), false, v.matrix); gl.uniform3fv(this.at(this.skin, 'eye'), v.eye); gl.bindVertexArray(f.mesh)
    // First faintly what walls hide, for everybody, then the rest.
    for (const behind of [true, false]) {
      gl.depthMask(!behind); gl.depthFunc(behind ? gl.GREATER : gl.LEQUAL); gl.uniform1f(this.at(this.skin, 'strength'), behind ? 0.16 : 1)
      for (const b of bodies) {
        const s = b.soldier; if (!s) continue
        const c = this.team(v.palette, b.team), lift = b.chosen ? 1.1 : 1, strength = b.strength * (b.chosen ? 4 : 1), man = f.data.soldiers[s.which]!
        gl.uniform4f(this.at(this.skin, 'tint'), c[0] * lift, c[1] * lift, c[2] * lift, strength)
        gl.uniform4fv(this.at(this.skin, 'bones'), rows(s.stance.joints, this.bones)); gl.drawElements(gl.TRIANGLES, man.count, gl.UNSIGNED_INT, man.first * 4)
        if (!s.held) continue
        gl.uniform4f(this.at(this.skin, 'tint'), 0.6 + c[0] * 0.6, 0.6 + c[1] * 0.6, 0.6 + c[2] * 0.6, strength) // paler, so that it stands out
        for (const gun of s.stance.guns) for (const { part, at } of s.held.parts) {
          gl.uniform4fv(this.at(this.skin, 'bones'), rows([shifted(gun, at)], this.bones), 0, 12); gl.drawElements(gl.TRIANGLES, part.count, gl.UNSIGNED_INT, part.first * 4)
        }
      }
    }
    gl.depthMask(false)
  }
  private drawStreaks(v: View, streaks: Streak[]) {
    if (!streaks.length) return
    const gl = this.gl, data = new Float32Array(streaks.flatMap(s => { const c = this.team(v.palette, s.team); return [...s.from, ...c, s.strength * (s.even ? 1 : 0.25), ...s.to, ...c, s.strength] }))
    gl.useProgram(this.line); gl.uniformMatrix4fv(this.at(this.line, 'view'), false, v.matrix)
    gl.bindVertexArray(this.lines); gl.bindBuffer(gl.ARRAY_BUFFER, this.lineData); gl.bufferData(gl.ARRAY_BUFFER, data, gl.DYNAMIC_DRAW)
    gl.depthFunc(gl.LEQUAL); gl.drawArrays(gl.LINES, 0, streaks.length * 2)
  }
  private team(p: Palette, team: string): Colour { return team === 'allies' ? p.allies : team === 'axis' ? p.axis : team === 'chosen' ? p.near : [0.8, 0.8, 0.8] }

  close() { this.show(); this.gl.getExtension('WEBGL_lose_context')?.loseContext() }
}

/** The colours of the website itself, whatever its owner chose as the accent. */
export function siteLook(accent: string): Palette {
  const hex = /^#[0-9a-f]{6}$/i.test(accent) ? accent : '#ff9f24'
  const parts = [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255), most = Math.max(...parts, 0.01)
  const near = parts.map(v => v / most) as Colour // light themes have a dark accent
  return { back: [0.043, 0.051, 0.059], near, far: near.map(v => v * 0.45) as Colour, allies: [0.36, 0.74, 1], axis: [1, 0.36, 0.42] }
}
export const looks: Record<string, Palette> = {
  white: { back: [0.031, 0.035, 0.043], near: [0.86, 0.9, 0.95], far: [0.42, 0.47, 0.55], allies: [0.36, 0.7, 1], axis: [1, 0.5, 0.3] },
  night: { back: [0.016, 0.035, 0.02], near: [0.55, 1, 0.45], far: [0.12, 0.5, 0.16], allies: [0.93, 1, 0.93], axis: [0.42, 1, 0.3] },
}
export const css = (c: Colour) => `rgb(${c.map(v => Math.round(v * 255)).join(' ')})`
