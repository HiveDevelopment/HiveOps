<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useId, watch } from 'vue'
import { nearestPopulationSample, populationSegments, type PopulationSample } from './population'
import { formatMap } from './maps'
const props = defineProps<{ samples: PopulationSample[]; now: number }>()
const hours = ref(24), selectedTime = ref<number>(), chart = ref<HTMLElement>(), tooltip = ref<HTMLElement>()
const tooltipID = useId(), width = ref(1), height = ref(140), tooltipWidth = ref(260), tooltipHeight = ref(32)
const start = computed(() => props.now - hours.value * 3600000)
const visible = computed(() => props.samples.filter(s => s.observed_at >= start.value && s.observed_at <= props.now))
const graph = computed(() => populationSegments(props.samples, start.value, props.now))
const hovered = computed(() => selectedTime.value === undefined ? undefined : nearestPopulationSample(props.samples, start.value, props.now, (selectedTime.value - start.value) / (props.now - start.value)))
const point = computed(() => {
  if (!hovered.value) return undefined
  const sample = hovered.value, known = sample.status === 'online' && sample.clients !== null
  return { x: (sample.observed_at - start.value) / (props.now - start.value) * 1000, y: known ? 112 - sample.clients! / graph.value.maximum * 100 : 60, known }
})
const tooltipStyle = computed(() => {
  if (!point.value) return {}
  const x = point.value.x / 1000 * width.value, y = point.value.y / 120 * height.value
  const left = x + 12 + tooltipWidth.value <= width.value - 8 ? x + 12 : x - tooltipWidth.value - 12
  const top = y + 12 + tooltipHeight.value <= height.value - 8 ? y + 12 : y - tooltipHeight.value - 12
  return { left: `${Math.max(8, Math.min(left, width.value - tooltipWidth.value - 8))}px`, top: `${Math.max(8, Math.min(top, height.value - tooltipHeight.value - 8))}px` }
})
function path(points: typeof graph.value.segments[number]) { return points.map((p, i) => `${i ? 'L' : 'M'}${p.x.toFixed(2)},${p.y.toFixed(2)}`).join(' ') }
function hover(event: PointerEvent) {
  const rect = (event.currentTarget as SVGElement).getBoundingClientRect()
  if (!rect.width) return
  selectedTime.value = start.value + Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width)) * (props.now - start.value)
}
function focus() { if (selectedTime.value === undefined) selectedTime.value = visible.value[visible.value.length - 1]?.observed_at }
function select(event: PointerEvent) { hover(event); (event.currentTarget as SVGSVGElement).focus({ preventScroll: true }) }
function leave(event: PointerEvent) { if (event.pointerType !== 'touch') selectedTime.value = undefined }
function keyboard(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End', 'Escape'].includes(event.key)) return
  event.preventDefault()
  if (event.key === 'Escape') { selectedTime.value = undefined; return }
  const index = visible.value.findIndex(s => s === hovered.value)
  const target = event.key === 'Home' ? 0 : event.key === 'End' ? visible.value.length - 1 : Math.max(0, Math.min(visible.value.length - 1, index < 0 ? visible.value.length - 1 : index + (event.key === 'ArrowLeft' ? -1 : 1)))
  selectedTime.value = visible.value[target]?.observed_at
}
function date(at: number) { return new Date(at).toLocaleString() }
function shortDate(at: number) { return new Date(at).toLocaleString([], { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' }) }
watch(hours, () => { selectedTime.value = undefined })
async function measureTooltip() { await nextTick(); if (tooltip.value) { tooltipWidth.value = tooltip.value.offsetWidth; tooltipHeight.value = tooltip.value.offsetHeight } }
watch(hovered, measureTooltip)
let observer: ResizeObserver | undefined
onMounted(() => { observer = new ResizeObserver(entries => { const rect = entries[0]?.contentRect; if (rect) { width.value = rect.width; height.value = rect.height; void measureTooltip() } }); if (chart.value) observer.observe(chart.value) })
onUnmounted(() => observer?.disconnect())
</script>
<template>
  <div class="population-heading"><span>PLAYER HISTORY <small>· connected clients</small></span><div class="range-buttons" aria-label="Population history range"><button v-for="range in [1,6,24]" :key="range" :aria-pressed="hours === range" @click="hours = range">{{ range }}h</button></div><span>{{ graph.maximum }} clients max scale</span></div>
  <div ref="chart" class="population-chart">
    <svg v-if="visible.length" viewBox="0 0 1000 120" preserveAspectRatio="none" role="img" tabindex="0" aria-label="Observed connected-client history. Hover or tap to inspect a sample, or use left and right arrow keys. Gaps indicate unavailable observations." :aria-describedby="hovered ? tooltipID : undefined" @pointermove="hover" @pointerdown="select" @pointerleave="leave" @pointercancel="selectedTime = undefined" @keydown="keyboard" @focus="focus" @blur="selectedTime = undefined">
      <rect class="graph-hit-area" width="1000" height="120" />
      <path d="M0 112 H1000" class="baseline" />
      <g v-for="(segment,index) in graph.segments" :key="index"><path v-if="segment.length > 1" :d="path(segment) + ` L${segment[segment.length-1]!.x},112 L${segment[0]!.x},112 Z`" class="population-area" /><path :d="path(segment)" class="population-line" /><circle v-if="segment.length === 1" :cx="segment[0]!.x" :cy="segment[0]!.y" r="2" /></g>
      <g v-if="point" class="selected-point"><path :d="`M${point.x} 0 V120`" class="hover-guide" /><ellipse v-if="point.known" :cx="point.x" :cy="point.y" :rx="4000 / width" :ry="480 / height" class="hover-marker" /></g>
    </svg>
    <p v-else class="history-empty">{{ samples.length ? 'No observations in this time range.' : 'Collecting history. The graph appears after the first monitor observation.' }}</p>
    <div v-if="hovered" :id="tooltipID" ref="tooltip" class="population-tooltip" role="tooltip" :style="tooltipStyle"><strong>{{ hovered.status === 'online' && hovered.clients !== null ? `${hovered.clients} players` : 'Unavailable' }}</strong> · {{ formatMap(hovered.map) }} · <time :datetime="new Date(hovered.observed_at).toISOString()">{{ shortDate(hovered.observed_at) }}</time></div>
  </div>
  <div class="population-times"><time>{{ date(start) }}</time><span>One observation per minute · gaps are not filled</span><time>{{ date(now) }}</time></div>
</template>
<style scoped>
.population-heading{display:flex;gap:16px;align-items:center;justify-content:space-between;padding:12px 18px;border-top:1px solid var(--border);border-bottom:1px solid var(--border);font-size:10px;letter-spacing:1px;color:var(--muted)}small{letter-spacing:0}.range-buttons{display:flex;gap:4px;margin-left:auto}.range-buttons button{font-size:10px;padding:3px 7px;border-radius:4px}.range-buttons button[aria-pressed=true]{color:var(--accent);border-color:var(--accent)}.population-chart{height:140px;position:relative}.population-chart svg{display:block;height:100%;width:100%;touch-action:pan-y}.graph-hit-area{fill:transparent;pointer-events:all}.population-line{fill:none;stroke:var(--text);stroke-width:1.4;vector-effect:non-scaling-stroke}.population-area{fill:var(--text);opacity:.07}.baseline{stroke:var(--border);stroke-width:1}.population-chart circle{fill:var(--accent)}.selected-point{pointer-events:none}.hover-guide{stroke:var(--muted);stroke-width:1;vector-effect:non-scaling-stroke;opacity:.65}.population-chart .hover-marker{fill:var(--surface);stroke:var(--text);stroke-width:1.5;vector-effect:non-scaling-stroke}.population-tooltip{position:absolute;z-index:2;width:max-content;max-width:calc(100% - 16px);background:var(--surface);color:var(--text);padding:6px 9px;font-size:11px;border:1px solid var(--border);border-radius:4px;pointer-events:none;box-shadow:0 3px 12px #0004;line-height:1.5}.population-times{display:flex;justify-content:space-between;padding:8px 18px;font-size:10px;color:var(--muted);gap:12px}.history-empty{padding:32px 18px;margin:0;color:var(--muted);font-size:12px}@media(max-width:600px){.population-heading{flex-wrap:wrap;gap:8px}.population-times>span{display:none}.population-times{font-size:9px}}
</style>
