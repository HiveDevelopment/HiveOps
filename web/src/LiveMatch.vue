<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, shallowRef, watch } from 'vue'
import { api, APIError, type LiveMatch, type LivePlayer, type LiveSecond } from './api'
import { cleanName } from './events'
import { formatMap } from './maps'
import { describeWeapon } from './stats'
import { t } from './lang'
import Icon from './Icon.vue'
import { add, camera, facing, mix, mul, onScreen, readDrawing, size, sub, unit, Walls, type Drawing, type V3 } from './live/drawing'
import { direct, Playback, type Kill } from './live/playback'
import { eyeHeight, fallen, follow, mood, pose, type Mood } from './live/figure'
import { held, lie, readFigures, stand, type Figures, type Held } from './live/soldier'
import { css, looks, Scene, siteLook, type Body, type Streak } from './live/scene'
const props = defineProps<{ server: string; name?: string; public?: boolean; profile: (id: string) => string }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const base = computed(() => props.public ? '/public' : '')
type Mode = 'around' | 'follow' | 'eyes' | 'auto'
const stored = (key: string, allowed: string[]) => { const v = localStorage.getItem(`hiveops-live-${key}`) || ''; return allowed.includes(v) ? v : allowed[0]! }
const mode = ref<Mode>('around'), style = ref(stored('look', ['site', 'white', 'night'])), space = ref('normal'), shown = ref(stored('shown', ['yes', 'no']) === 'yes'), chosen = ref(-1)
const state = ref<LiveMatch['state']>('waiting'), detail = ref(''), delay = ref(0), error = ref(''), broken = ref(''), noDrawing = ref(false), loadingMap = ref(false)
const served = ref(''), title = computed(() => props.name || served.value)
const second = shallowRef<LiveSecond>(), left = ref(-1), feed = shallowRef<Kill[]>([]), waiting = ref('')
const box = ref<HTMLElement>(), stage = ref<HTMLElement>(), canvas = ref<HTMLCanvasElement>(), labels = reactive(new Map<number, { name: string; team: string; bot: boolean }>())
const nodes = new Map<number, HTMLElement>(), unpictured = reactive(new Set<string>())
const names: [Mode, string][] = [['around', 'Around'], ['follow', 'Follow'], ['eyes', 'Their eyes'], ['auto', 'Auto']]
const styles = [['site', 'Site colours'], ['white', 'White'], ['night', 'Night vision']] as const
const accent = ref(''), palette = computed(() => looks[style.value] || siteLook(accent.value))
const colours = computed(() => ({ '--allies': css(palette.value.allies), '--axis': css(palette.value.axis), '--line': css(palette.value.near), '--back': css(palette.value.back) }))
const teams = computed(() => {
  const list = (second.value?.players || []).filter(p => p.team !== 'spectator').sort((a, b) => b.score - a.score || b.kills - a.kills)
  return second.value?.team_based === false ? [{ id: 'none', name: t('Players'), players: list }] : [{ id: 'allies', name: t('Team {0}', 1), players: list.filter(p => p.team === 'allies') }, { id: 'axis', name: t('Team {0}', 2), players: list.filter(p => p.team === 'axis') }]
})
const everybody = computed(() => teams.value.flatMap(v => v.players))
const clock = computed(() => { if (left.value < 0) return ''; const s = Math.ceil(left.value / 1000); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}` })
const status = computed(() => {
  if (state.value === 'stale') return t('The match has stopped sending')
  if (state.value !== 'live') return ''
  return delay.value ? t('{0} second delay', delay.value) : t('Live')
})
const playerName = (p?: LivePlayer) => p ? cleanName(p.name) || p.name : ''

let play = new Playback(), scene: Scene | undefined, drawing: Drawing | undefined, walls: Walls | undefined, map = '', asked = ''
let alive = true, frame = 0, before = 0, tick = 0, polling = false, visible = true, observer: IntersectionObserver | undefined
const moods = new Map<number, Mood>()
const still = typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches
const orbit = { yaw: 35, pitch: 32, far: 0, touched: false, centre: [0, 0, 0] as V3 }
let figures: Figures | undefined, dressing = false
const arms = new Map<string, Held | undefined>()
const holds = (id = '') => { if (!arms.has(id)) arms.set(id, figures && held(figures, id)); return arms.get(id) }
let eye: V3 | undefined, look: V3 = [0, 0, 0], since = 0, zoomed = 1

async function poll() {
  if (polling || !alive || document.hidden || !shown.value) return
  polling = true
  const current = props.server
  try {
    const v = await api<LiveMatch>(`${base.value}/servers/${encodeURIComponent(current)}/live${play.last ? `?after=${play.last}` : ''}`)
    if (!alive || current !== props.server) return
    served.value = v.name || ''; state.value = v.state; detail.value = v.detail; delay.value = v.delay; error.value = ''
    play.add(v.seconds)
  } catch (e) {
    if (!alive) return
    error.value = e instanceof Error ? e.message : t('The live match is unavailable.')
    if (e instanceof APIError && e.status === 401) emit('error', e)
  } finally { polling = false }
}
/** Soldiers and weapons, if the owner made them. Without them people are simple shapes. */
async function dress() {
  if (dressing) return
  dressing = true
  try {
    const response = await fetch(`/api${base.value}/live-figures`, { credentials: 'same-origin' })
    if (!response.ok || !alive) return
    const v = readFigures(await response.arrayBuffer())
    if (alive && scene) { scene.dress(v); arms.clear(); figures = v }
  } catch { /* the simple shapes stay */ }
}
async function load(name: string) {
  map = asked = name; drawing = undefined; walls = undefined; scene?.show(); eye = undefined; orbit.far = 0; noDrawing.value = false; loadingMap.value = true
  try {
    const response = await fetch(`/api${base.value}/map-drawings/${encodeURIComponent(name)}`, { credentials: 'same-origin' })
    if (!alive || asked !== name) return
    if (!response.ok) { noDrawing.value = true; return }
    const v = readDrawing(await response.arrayBuffer())
    if (!alive || asked !== name) return
    drawing = v; walls = new Walls(v); scene?.show(v)
  } catch { if (alive && asked === name) noDrawing.value = true } finally { if (asked === name) loadingMap.value = false }
}

function middle(): { centre: V3; far: number } {
  if (drawing) { const a = drawing.min, b = drawing.max; return { centre: [(a[0] + b[0]) / 2, (a[1] + b[1]) / 2, (a[2] + b[2]) / 2 + 60], far: Math.max(900, Math.hypot(b[0] - a[0], b[1] - a[1]) * 0.72) } }
  const people = play.people(); if (!people.length) return { centre: orbit.centre, far: 1500 }
  const sum = people.reduce<V3>((s, p) => add(s, [p.x, p.y, p.z]), [0, 0, 0])
  return { centre: mul(sum, 1 / people.length), far: 1600 }
}

function step(at: number) {
  frame = 0
  if (!alive || !shown.value) return
  frame = requestAnimationFrame(step)
  const dt = Math.min(0.25, (at - (before || at)) / 1000); before = at
  if (document.hidden) return
  play.advance(dt * 1000)
  const info = play.info()
  const now = play.frame()
  if (now && now.map !== map) void load(now.map)
  if (at - tick > 200) {
    tick = at; accent.value = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim(); second.value = info; left.value = play.left()
    feed.value = play.kills.filter(k => k.at <= play.now && k.at > play.now - 7000).slice(-5)
  }
  if (!visible || !scene || !canvas.value || !stage.value) return
  draw(dt, info)
}

function draw(dt: number, info?: LiveSecond) {
  const people = play.people(), guns = new Map((info?.players || []).map(p => [p.slot, p.weapon])), muzzles = new Map<number, V3>(), team = new Map((info?.players || []).map(p => [p.slot, p.team])), bodies: Body[] = [], streaks: Streak[] = []
  const teamOf = (slot: number) => { const v = info?.team_based === false ? 'none' : team.get(slot); return v === 'allies' || v === 'axis' ? v : 'none' }
  if (mode.value === 'auto') { const next = direct(play, chosen.value, since); if (next !== chosen.value) { chosen.value = next; since = play.now } }
  const watched = people.find(p => p.slot === chosen.value), close = mode.value !== 'around'
  for (const p of people) {
    let m = moods.get(p.slot); if (!m) { m = mood(); moods.set(p.slot, m) }
    follow(m, p, dt)
    const side = teamOf(p.slot), gun = holds(guns.get(p.slot)), stance = figures && stand(figures.soldiers[side === 'axis' ? 1 : 0]!, p, m, gun)
    if (stance) muzzles.set(p.slot, stance.muzzle)
    if (!(mode.value === 'eyes' && p === watched)) bodies.push({ ...(stance ? { soldier: { which: side === 'axis' ? 1 : 0, stance, held: gun } } : { limbs: pose(p, m) }), team: side, strength: 1, chosen: p.slot === chosen.value })
  }
  // Everybody stands on a cell of the hive.
  for (const p of people) {
    if (mode.value === 'eyes' && p === watched) continue
    const own = p === watched, r = own ? 30 : 22, corner = (i: number): V3 => [p.x + Math.cos(i * Math.PI / 3) * r, p.y + Math.sin(i * Math.PI / 3) * r, p.z + 2]
    for (let i = 0; i < 6; i++) streaks.push({ from: corner(i), to: corner(i + 1), team: own ? 'chosen' : teamOf(p.slot), strength: own ? 1 : 0.75, even: true })
  }
  for (const k of play.kills) {
    const gone = play.now - k.at
    if (gone < 0 || gone > 5000) continue
    const place = play.lastSeen(k.victim, k.at)
    const side = teamOf(k.victim), which = side === 'axis' ? 1 : 0
    if (place) bodies.push({ ...(figures ? { soldier: { which, stance: lie(figures.soldiers[which]!, place, gone / 600), held: holds(k.whom?.weapon) } } : { limbs: fallen(place, gone / 450) }), team: side, strength: Math.min(1, (5000 - gone) / 1500) * 0.7, chosen: false })
  }
  for (const s of play.shots) {
    const gone = play.now - s.at
    if (gone < 0 || gone > 220) continue
    const by = people.find(p => p.slot === s.slot); if (!by) continue
    const m = moods.get(s.slot)!, from: V3 = muzzles.get(s.slot) || [by.x, by.y, by.z + eyeHeight(m) - 6], way = facing(by.yaw, by.pitch)
    let to: V3
    const hit = s.victim >= 0 ? play.lastSeen(s.victim, s.at) : undefined
    if (hit) to = [hit[1]!, hit[2]!, hit[3]! + 40]; else to = add(from, mul(way, walls ? walls.reach(from, way, 5000) : 2000))
    streaks.push({ from: muzzles.has(s.slot) ? from : add(from, mul(way, 26)), to, team: teamOf(s.slot), strength: 1 - gone / 220 })
  }

  // The camera.
  const home = middle(); let goal: V3, target: V3, fov = 55
  if (!orbit.far) { orbit.far = home.far; orbit.centre = home.centre }
  if (!drawing) orbit.centre = mix(orbit.centre, home.centre, Math.min(1, dt))
  if (close && watched) {
    const m = moods.get(watched.slot)!, head: V3 = [watched.x, watched.y, watched.z + eyeHeight(m)], way = facing(watched.yaw, watched.pitch)
    waiting.value = ''
    if (mode.value === 'eyes') { goal = head; target = add(head, mul(way, 100)); fov = 70 - 25 * m.aim }
    else {
      // From behind and from the right, where the weapon is held.
      const back = unit(add(mul(facing(watched.yaw + 52, watched.pitch * 0.4), -1), [0, 0, 0.24])), top = add(head, [0, 0, 12])
      const room = walls ? walls.reach(top, back, 125 * zoomed + 12) - 12 : 125 * zoomed
      goal = add(top, mul(back, Math.max(25, room))); target = add(add(top, mul(way, 80)), [0, 0, -18])
    }
  } else if (close && eye && chosen.value >= 0) {
    goal = eye; target = look
    waiting.value = playerName(info?.players.find(p => p.slot === chosen.value))
  } else {
    waiting.value = ''
    if (!orbit.touched && !still) orbit.yaw += dt * 3
    goal = add(orbit.centre, mul(facing(orbit.yaw, -orbit.pitch), orbit.far)); target = orbit.centre
  }
  // Glide to a place nearby, but cut to one far away.
  const speed = mode.value === 'eyes' && watched ? 1 : Math.min(1, dt * (close ? 7 : 6))
  if (!eye || size(sub(eye, goal)) > (close ? 700 : 20000)) { eye = goal; look = target } else { eye = mix(eye, goal, speed); look = mix(look, target, mode.value === 'eyes' && watched ? 1 : Math.min(1, dt * 9)) }
  const area = stage.value!.getBoundingClientRect(), dense = Math.min(2, window.devicePixelRatio || 1), width = Math.max(1, Math.round(area.width * dense)), height = Math.max(1, Math.round(area.height * dense))
  if (canvas.value!.width !== width || canvas.value!.height !== height) { canvas.value!.width = width; canvas.value!.height = height }
  const matrix = camera(eye, look, area.width < area.height ? fov * 1.25 : fov, width / height)
  scene!.draw({ matrix, eye, reach: close && watched ? 3200 : orbit.far * 2.4, width, height, palette: palette.value }, bodies, streaks)

  // Names float above people and are ordinary text.
  const here = new Set<number>()
  for (const p of people) {
    if (mode.value === 'eyes' && p === watched) continue
    here.add(p.slot)
    const who = info?.players.find(v => v.slot === p.slot), known = labels.get(p.slot), name = playerName(who) || `#${p.slot}`, side = teamOf(p.slot)
    if (!known || known.name !== name || known.team !== side || known.bot !== !!who?.bot) labels.set(p.slot, { name, team: side, bot: !!who?.bot })
    const node = nodes.get(p.slot); if (!node) continue
    const spot = onScreen(matrix, [p.x, p.y, p.z + eyeHeight(moods.get(p.slot)!) + 22])
    if (!spot || spot.x < -0.1 || spot.x > 1.1 || spot.y < -0.1 || spot.y > 1.1) { node.style.visibility = 'hidden'; continue }
    node.style.visibility = 'visible'; node.style.opacity = String(p.slot === chosen.value ? 1 : close ? Math.max(0.35, 1 - spot.depth / 4000) : 0.9)
    node.style.transform = `translate(${(spot.x * area.width).toFixed(1)}px, ${(spot.y * area.height).toFixed(1)}px) translate(-50%, -100%)`
  }
  for (const slot of [...labels.keys()]) if (!here.has(slot)) { labels.delete(slot); nodes.delete(slot) }
}

function start() {
  if (!shown.value || frame) return
  if (!scene && canvas.value) try { scene = new Scene(canvas.value); if (drawing) scene.show(drawing); if (figures) scene.dress(figures); else void dress() } catch (e) { broken.value = e instanceof Error ? e.message : t('This browser cannot show the 3D view.') }
  before = 0; frame = requestAnimationFrame(step); void poll()
}
function setNode(slot: number, node: unknown) { if (node instanceof HTMLElement) nodes.set(slot, node); else nodes.delete(slot) }
function pick(m: Mode) {
  mode.value = m; since = -Infinity
  if (m !== 'around' && !everybody.value.some(p => p.slot === chosen.value)) chosen.value = play.people()[0]?.slot ?? everybody.value[0]?.slot ?? -1
}
function watchPlayer(slot: number) { chosen.value = slot; if (mode.value === 'around' || mode.value === 'auto') mode.value = 'follow' }
function grab(e: PointerEvent) {
  if (mode.value !== 'around' || e.button) return
  const node = e.currentTarget as HTMLElement; let x = e.clientX, y = e.clientY
  node.setPointerCapture(e.pointerId); orbit.touched = true
  const move = (v: PointerEvent) => { if (v.pointerId !== e.pointerId) return; turnBy((x - v.clientX) * 0.3, (v.clientY - y) * 0.3); x = v.clientX; y = v.clientY }
  const stop = () => { node.removeEventListener('pointermove', move); node.removeEventListener('pointerup', stop); node.removeEventListener('pointercancel', stop) }
  node.addEventListener('pointermove', move); node.addEventListener('pointerup', stop); node.addEventListener('pointercancel', stop)
}
function turnBy(yaw: number, pitch: number) { orbit.touched = true; orbit.yaw += yaw; orbit.pitch = Math.min(88, Math.max(3, orbit.pitch + pitch)) }
function zoom(by: number) { if (mode.value === 'around') orbit.far = Math.min(20000, Math.max(200, orbit.far * by)); else zoomed = Math.min(3, Math.max(0.5, zoomed * by)) }
// The wheel scrolls the page unless the view fills the screen or Ctrl is held.
function wheel(e: WheelEvent) { if (space.value === 'normal' && !e.ctrlKey) return; e.preventDefault(); zoom(e.deltaY > 0 ? 1.12 : 0.89) }
function key(e: KeyboardEvent) {
  const turns: Record<string, [number, number]> = { ArrowLeft: [6, 0], ArrowRight: [-6, 0], ArrowUp: [0, 5], ArrowDown: [0, -5] }
  if (turns[e.key] && mode.value === 'around') turnBy(...turns[e.key]!); else if (e.key === '+' || e.key === '=') zoom(0.87); else if (e.key === '-') zoom(1.15); else return
  e.preventDefault()
}
async function resize(v: string) {
  if (v === 'full') { try { await box.value?.requestFullscreen() } catch { v = 'fill' } } else if (document.fullscreenElement) await document.exitFullscreen().catch(() => undefined)
  space.value = v
}
function left_full() { if (!document.fullscreenElement && space.value === 'full') space.value = 'normal' }
function escape(e: KeyboardEvent) { if (e.key === 'Escape' && space.value === 'fill') space.value = 'normal' }
function lost(e: Event) { e.preventDefault(); scene = undefined; broken.value = t('The 3D view stopped. Reload the page to start it again.') }

watch(style, v => localStorage.setItem('hiveops-live-look', v))
watch(shown, v => { localStorage.setItem('hiveops-live-shown', v ? 'yes' : 'no'); if (v) start(); else { cancelAnimationFrame(frame); frame = 0 } }, { flush: 'post' })
watch(() => props.server, () => { play = new Playback(); moods.clear(); second.value = undefined; feed.value = []; chosen.value = -1; state.value = 'waiting'; detail.value = ''; error.value = ''; map = ''; void poll() })
const timer = setInterval(poll, 2000)
onMounted(() => {
  observer = new IntersectionObserver(v => { visible = v.some(e => e.isIntersecting) }); if (stage.value) observer.observe(stage.value)
  document.addEventListener('fullscreenchange', left_full); window.addEventListener('keydown', escape); start()
})
onUnmounted(() => { alive = false; clearInterval(timer); cancelAnimationFrame(frame); observer?.disconnect(); document.removeEventListener('fullscreenchange', left_full); window.removeEventListener('keydown', escape); scene?.close() })
</script>
<template>
  <section ref="box" class="live" :class="space" :style="colours">
    <header class="bar">
      <div class="title"><h2>{{ second ? formatMap(second.map) : title }}</h2><p><span v-if="status" class="delayed" :class="{ stale: state === 'stale' }"><i></i>{{ status }}</span><span v-if="second">{{ title }}</span></p></div>
      <div class="end"><span v-if="second?.team_based" class="brief"><b class="allies">{{ second.allies.toLocaleString() }}</b> : <b class="axis">{{ second.axis.toLocaleString() }}</b></span><time v-if="clock">{{ clock }}</time><button @click="shown ? (resize('normal'), shown = false) : shown = true">{{ shown ? t('Hide 3D view') : t('Show 3D view') }}</button></div>
    </header>
    <div v-show="shown" class="body">
      <div ref="stage" class="stage">
        <svg class="comb" aria-hidden="true"><defs><pattern id="live-comb" width="56" height="97" patternUnits="userSpaceOnUse"><path d="M28 0v16.2L0 32.3v32.4l28 16.1V97M28 16.2l28 16.1v32.4L28 80.8" /></pattern></defs><rect width="100%" height="100%" fill="url(#live-comb)" /></svg>
        <canvas ref="canvas" tabindex="0" role="application" :aria-label="t('The match on its map. Arrow keys turn it, plus and minus zoom.')" :class="{ turnable: mode === 'around' }" @pointerdown="grab" @wheel="wheel" @keydown="key" @webglcontextlost="lost"></canvas>
        <div class="names" aria-hidden="true"><span v-for="[slot, label] in labels" :key="slot" :ref="node => setNode(slot, node)" :class="[label.team, { chosen: slot === chosen }]">{{ label.name }}<small v-if="label.bot">{{ t('Bot') }}</small></span></div>
        <ol class="feed" :aria-label="t('Latest kills')"><li v-for="k in feed" :key="`${k.at}-${k.victim}`"><b v-if="k.by && k.attacker !== k.victim" :class="k.by.team">{{ playerName(k.by) }}</b><template v-if="k.weapon"><span v-if="unpictured.has(describeWeapon(k.weapon).base)">{{ describeWeapon(k.weapon).name }}</span><img v-else :src="`/api/${public ? 'public/' : ''}weapons/${encodeURIComponent(describeWeapon(k.weapon).base)}`" :alt="describeWeapon(k.weapon).name" @error="unpictured.add(describeWeapon(k.weapon).base)" /></template><span v-if="k.headshot" class="head">{{ t('headshot') }}</span><b :class="k.whom?.team">{{ playerName(k.whom) }}</b></li></ol>
        <p v-if="broken || error || state !== 'live' && !second" class="notice" role="status">{{ broken || error || detail || t('Waiting for the first part of the match.') }}</p>
        <p v-else-if="waiting" class="notice" role="status">{{ t('{0} is waiting to respawn', waiting) }}</p>
        <p v-else-if="loadingMap" class="notice" role="status">{{ t('Loading the map…') }}</p>
        <p v-if="noDrawing" class="hint">{{ public ? t('There is no drawing of this map, so only the players are shown.') : t('There is no drawing of this map. Make them with the command hiveops --map-drawings and the folder of the game.') }}</p>
      </div>
      <aside v-if="second" class="roster"><section v-for="team in teams" :key="team.id" :class="team.id"><header><h3>{{ team.name }}</h3><strong v-if="second.team_based">{{ (team.id === 'axis' ? second.axis : second.allies).toLocaleString() }}</strong></header>
        <p class="columns"><span>{{ t('Player') }}</span><small>{{ t('Kills') }}</small><small>{{ t('Deaths') }}</small></p>
        <ul><li v-for="p in team.players" :key="p.slot"><button :aria-pressed="mode !== 'around' && chosen === p.slot" :aria-label="`${t('Watch')}: ${playerName(p)}`" @click="watchPlayer(p.slot)"><span>{{ playerName(p) }}</span><small v-if="p.bot">{{ t('Bot') }}</small><b>{{ p.kills }}</b><b>{{ p.deaths }}</b></button><a v-if="p.player_id && profile(p.player_id)" :href="profile(p.player_id)" :aria-label="`${t('View profile')}: ${playerName(p)}`" :title="t('View profile')"><Icon name="arrow" :size="14" /></a></li></ul>
        <p v-if="!team.players.length" class="muted">{{ t('Nobody is here right now.') }}</p></section></aside>
      <div class="tools">
        <div class="cameras" role="group" :aria-label="t('Camera')"><button v-for="[id, label] in names" :key="id" :aria-pressed="mode === id" @click="pick(id)">{{ t(label) }}</button></div>
        <label v-if="mode !== 'around'">{{ t('Player') }}<select :value="chosen" @change="watchPlayer(Number(($event.target as HTMLSelectElement).value))"><option v-for="p in everybody" :key="p.slot" :value="p.slot">{{ playerName(p) }}</option></select></label>
        <label class="push">{{ t('Look') }}<select v-model="style"><option v-for="[id, label] in styles" :key="id" :value="id">{{ t(label) }}</option></select></label>
        <label>{{ t('Size') }}<select :value="space" @change="resize(($event.target as HTMLSelectElement).value)"><option value="normal">{{ t('Normal size') }}</option><option value="fill">{{ t('Fill the window') }}</option><option value="full">{{ t('Full screen') }}</option></select></label>
      </div>
    </div>
  </section>
</template>
<style scoped>
.live{min-width:0;container-type:inline-size;display:flex;flex-direction:column;overflow:hidden;border:1px solid var(--border);border-radius:var(--panel-radius);background:var(--surface);color:var(--text)}.live.fill{position:fixed;inset:0;z-index:60}.live.fill,.live:fullscreen{width:100%;height:100%;border:0;border-radius:0}
.bar{display:flex;align-items:center;justify-content:space-between;gap:12px 20px;padding:14px 18px;border-bottom:1px solid var(--border)}.title{min-width:0}.title h2{margin:0;font-size:22px;line-height:1.2;letter-spacing:-.4px}.title p{display:flex;flex-wrap:wrap;gap:2px 12px;margin:4px 0 0;font-size:12px;color:var(--muted)}.delayed{display:inline-flex;align-items:center;gap:7px;color:var(--accent);font-weight:600}.delayed i{width:11px;height:12px;flex:none;background:currentColor;clip-path:polygon(50% 0,100% 25%,100% 75%,50% 100%,0 75%,0 25%)}.delayed.stale{color:var(--warning)}.end{display:flex;align-items:center;gap:16px;flex:none;font-variant-numeric:tabular-nums}.end time{font-size:18px;font-weight:600}.brief{font-size:14px;color:var(--muted)}.brief .allies{color:color-mix(in srgb,var(--allies) 78%,var(--text))}.brief .axis{color:color-mix(in srgb,var(--axis) 78%,var(--text))}.end button{font-size:12px;padding:7px 12px}
.body{display:grid;grid-template-columns:minmax(0,1fr);min-height:0;flex:1}.stage{position:relative;overflow:hidden;height:clamp(360px,56vh,760px);background:radial-gradient(ellipse at 50% 40%,color-mix(in srgb,var(--line) 11%,var(--back)),var(--back) 72%);color:#f4f4f5}.comb{position:absolute;inset:0;width:100%;height:100%;opacity:.07}.comb path{fill:none;stroke:var(--line);stroke-width:1.5}
canvas{position:absolute;inset:0;display:block;width:100%;height:100%}canvas:focus-visible{outline:2px solid var(--accent);outline-offset:-2px}canvas.turnable{cursor:grab;touch-action:pan-y}canvas.turnable:active{cursor:grabbing}.fill canvas.turnable,.live:fullscreen canvas.turnable{touch-action:none}
.names,.names span{position:absolute;left:0;top:0;pointer-events:none}.names span{padding:1px 7px;border-radius:4px;border-bottom:2px solid currentColor;background:#0b0d0fc4;font-size:11px;font-weight:600;white-space:nowrap;visibility:hidden}.names .chosen{border-color:var(--line);font-size:13px}.names .allies,.feed .allies{color:var(--allies)}.names .axis,.feed .axis{color:var(--axis)}
.names small,.roster li small{margin-left:6px;padding:0 4px;border:1px solid currentColor;border-radius:4px;font-size:9px;font-weight:600;opacity:.75}.roster li small{color:var(--muted)}
.feed{position:absolute;left:16px;bottom:16px;display:grid;justify-items:start;gap:5px;margin:0;padding:0;list-style:none;font-size:12px;pointer-events:none}.feed li{display:flex;align-items:center;gap:9px;padding:4px 11px;border-left:3px solid var(--line);border-radius:0 6px 6px 0;background:#0b0d0fd0}.feed img{height:18px;max-width:58px;object-fit:contain}.head{font-size:11px;opacity:.8}
.notice{position:absolute;left:50%;top:46%;transform:translate(-50%,-50%);max-width:80%;margin:0;padding:10px 16px;border:1px solid var(--line);border-radius:8px;background:#0b0d0fe0;text-align:center;font-weight:600}.hint{position:absolute;right:16px;top:14px;max-width:min(60%,420px);margin:0;font-size:12px;text-align:right;opacity:.8}
.roster{order:1;padding:16px 14px;border-top:1px solid var(--border);display:grid;grid-template-columns:minmax(0,1fr);gap:24px;align-content:start;min-width:0}.roster header{display:flex;align-items:baseline;justify-content:space-between;gap:12px;padding:0 10px 8px;border-bottom:2px solid var(--muted)}.roster .allies header{border-color:var(--allies)}.roster .axis header{border-color:var(--axis)}.roster h3{margin:0;font-size:13px}.roster strong{font-size:26px;line-height:1;letter-spacing:-.6px;font-variant-numeric:tabular-nums}.columns{display:flex;margin:8px 0 2px;padding:0 36px 0 10px;font-size:10px;color:var(--muted)}.columns span{flex:1}.columns small{width:42px;text-align:right;font-size:10px}.roster ul{margin:0;padding:0;list-style:none}.roster li{display:flex;align-items:center;gap:2px;padding-right:0}.roster li button{flex:1;min-width:0;justify-content:flex-start;gap:0;padding:7px 10px;border-color:transparent;background:transparent;font-size:13px}.roster li button:hover{background:var(--hover)}.roster li button[aria-pressed=true]{border-color:var(--accent-strong);color:var(--accent)}.roster li b:first-of-type{margin-left:auto}.roster li small{flex:none}.roster li span{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;text-align:left}.roster b{width:42px;flex:none;text-align:right;font-variant-numeric:tabular-nums}.roster li a{flex:none;display:grid;place-items:center;width:24px;height:28px;border-radius:6px;color:var(--muted)}.roster li a:hover{color:var(--accent);background:var(--hover)}.roster li:not(:has(a)){padding-right:26px}
.tools{display:flex;flex-wrap:wrap;align-items:center;gap:10px 16px;padding:10px 14px;border-top:1px solid var(--border);background:var(--subtle)}.cameras{display:flex;flex-wrap:wrap;gap:4px}.cameras button{padding:7px 13px;border-color:transparent;background:transparent;font-size:13px;font-weight:600;color:var(--muted)}.cameras button:hover{color:var(--text);background:var(--hover)}.cameras button[aria-pressed=true]{background:var(--accent-strong);color:var(--accent-text)}.tools label{display:flex;align-items:center;gap:8px;font-size:12px;color:var(--muted)}.tools select{width:auto;max-width:170px;padding:6px 9px;font-size:12px}
@container (min-width:900px){.body{grid-template-columns:minmax(0,1fr) 310px}.roster{grid-column:2;grid-row:1;border-top:0;border-left:1px solid var(--border);overflow-y:auto;max-height:clamp(360px,56vh,760px)}.tools{grid-column:1/-1;grid-row:2}.brief{display:none}.push{margin-left:auto}}
.live.fill .body,.live:fullscreen .body{grid-template-rows:minmax(0,1fr) auto}.live.fill .stage,.live:fullscreen .stage{height:auto;min-height:0}.live.fill .roster,.live:fullscreen .roster{max-height:none}
@container (max-width:899px){.live.fill .roster,.live:fullscreen .roster{display:none}}
@container (max-width:720px){.bar{flex-wrap:wrap;padding:12px 14px}.feed{left:10px;bottom:10px}.feed li:nth-last-child(n+4){display:none}}
</style>
