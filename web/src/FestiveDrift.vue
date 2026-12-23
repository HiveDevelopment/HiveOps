<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { moving, seasonOf, shapes, type Drift } from './festive'
import { theme } from './look'
// Snow, leaves and the like over the whole window, or over the box it is in.
// Faint, thinner towards the bottom, and it never takes a click.
const props = defineProps<{ season: string; boxed?: boolean }>()
interface Piece { drift: Drift; path: Path2D; colour: number; x: number; y: number; size: number; speed: number; phase: number }
const canvas = ref<HTMLCanvasElement>()
let pieces: Piece[] = [], width = 0, height = 0, frame = 0, last = 0, observer: ResizeObserver | undefined
const between = (a: number, b: number) => a + Math.random() * (b - a)
function fill() {
  const share = props.boxed ? .4 : Math.min(1, Math.max(.35, width / 1400))
  pieces = (seasonOf(props.season)?.drift || []).flatMap(drift => Array.from({ length: Math.ceil(drift.count * share) }, () => {
    const size = between(...drift.size)
    // Smaller pieces look further away, so they are slower.
    return { drift, path: new Path2D(shapes[drift.shape]), colour: Math.random(), x: Math.random() * width, y: Math.random() * height, size, speed: drift.speed * (.55 + .7 * size / drift.size[1]), phase: Math.random() * 6.28 }
  }))
}
function measure() {
  const el = canvas.value
  if (!el) return
  const w = el.clientWidth, h = el.clientHeight, ratio = Math.min(window.devicePixelRatio || 1, 1.5)
  for (const p of pieces) { p.x *= w / (width || w); p.y *= h / (height || h) }
  const first = !width
  width = w; height = h; el.width = Math.round(w * ratio); el.height = Math.round(h * ratio)
  el.getContext('2d')?.setTransform(ratio, 0, 0, ratio, 0, 0)
  if (first) fill()
}
function draw(now: number) {
  frame = requestAnimationFrame(draw)
  if (now - last < 30) return // About 30 pictures a second are enough.
  const c = canvas.value?.getContext('2d'), step = Math.min(now - last, 100) / 1000, base = c?.getTransform()
  last = now
  if (!c || !base) return
  c.clearRect(0, 0, width, height)
  for (const p of pieces) {
    const { move, spin } = p.drift, colours = theme.value === 'light' ? p.drift.light : p.drift.dark
    p.phase += step
    const sway = Math.sin(p.phase) * 10 * step, edge = p.size * 2
    if (move === 'fly') { p.x += p.speed * step; p.y += Math.sin(p.phase * 1.7) * 14 * step } else { p.x += sway; p.y += (move === 'rise' ? -1 : 1) * p.speed * step }
    if (p.y > height + edge) { p.y = -edge; p.x = Math.random() * width } else if (p.y < -edge && move === 'rise') { p.y = height + edge; p.x = Math.random() * width }
    if (p.x > width + edge) { p.x = -edge; if (move === 'fly') p.y = Math.random() * height * .6 } else if (p.x < -edge) p.x = width + edge
    c.translate(p.x, p.y)
    if (spin) c.rotate(p.phase * .7)
    const k = p.size / 6
    c.scale(spin ? k * (.45 + .55 * Math.abs(Math.cos(p.phase))) : k, move === 'fly' ? k * (.7 + .3 * Math.sin(p.phase * 9)) : k)
    c.globalAlpha = .62 * (1 - .75 * Math.min(1, Math.max(0, p.y / height)))
    c.fillStyle = colours[Math.floor(p.colour * colours.length)]!
    c.fill(p.path)
    c.setTransform(base)
  }
}
function run() {
  cancelAnimationFrame(frame); frame = 0
  if (moving.value && !document.hidden && canvas.value) { last = performance.now(); frame = requestAnimationFrame(draw) }
}
watch(() => props.season, fill)
watch(moving, run, { flush: 'post' })
onMounted(() => {
  document.addEventListener('visibilitychange', run)
  observer = new ResizeObserver(measure)
  watch(canvas, el => { observer?.disconnect(); width = height = 0; if (el) { observer?.observe(el); measure() } run() }, { immediate: true, flush: 'post' })
})
onUnmounted(() => { cancelAnimationFrame(frame); observer?.disconnect(); document.removeEventListener('visibilitychange', run) })
</script>
<template><canvas v-if="moving && seasonOf(season)" ref="canvas" class="drift" :class="{ boxed }" aria-hidden="true"></canvas></template>
<style scoped>
.drift{position:fixed;inset:0;width:100%;height:100%;z-index:5;pointer-events:none}.boxed{position:absolute;z-index:0}@media print{.drift{display:none}}
</style>
