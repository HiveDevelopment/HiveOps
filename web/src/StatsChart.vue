<script setup lang="ts">
import { computed, ref } from 'vue'
import { cleanName } from './events'
import { t } from './lang'
import { formatMap } from './maps'
import { gameType, matchPoints, ratio, type MatchStat } from './stats'
const props = defineProps<{ matches: MatchStat[] }>()
const chart = computed(() => matchPoints(props.matches)), at = ref<number>()
const point = computed(() => at.value === undefined ? undefined : chart.value.points[at.value])
const even = computed(() => 188 - 176 / chart.value.top)
const line = computed(() => chart.value.points.map((p, i) => `${i ? 'L' : 'M'}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' '))
const place = (m: MatchStat) => [m.map ? formatMap(cleanName(m.map)) : '', m.game_type ? gameType(m.game_type) : ''].filter(Boolean).join(' · ')
const results = computed<Record<string, string>>(() => ({ win: t('Won'), loss: t('Lost'), draw: t('Draw') }))
const when = (m: MatchStat) => new Date(m.at).toLocaleString([], { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
function hover(event: PointerEvent) {
  const box = (event.currentTarget as Element).getBoundingClientRect(), x = (event.clientX - box.left) / box.width * 1000
  const nearest = chart.value.points.reduce((best, p, i) => Math.abs(p.x - x) < Math.abs(chart.value.points[best]!.x - x) ? i : best, 0)
  at.value = nearest
}
function key(event: KeyboardEvent) {
  const last = chart.value.points.length - 1, now = at.value ?? last
  const next = { ArrowLeft: now - 1, ArrowRight: now + 1, Home: 0, End: last }[event.key]
  if (event.key === 'Escape') { at.value = undefined; return }
  if (next === undefined) return
  event.preventDefault(); at.value = Math.min(last, Math.max(0, next))
}
</script>
<template>
  <div class="chart">
    <div class="scale" aria-hidden="true"><span style="top:6%">{{ chart.top }}</span><span :style="{ top: `${even / 2}%` }">1</span><span style="top:94%">0</span></div>
    <div class="plot" role="group" tabindex="0" :aria-label="t('K/D in recent matches. Use the arrow keys to read each match.')" @pointermove="hover" @pointerdown="hover" @pointerleave="at = undefined" @keydown="key" @focus="at ??= chart.points.length - 1" @blur="at = undefined">
      <svg viewBox="0 0 1000 200" preserveAspectRatio="none" aria-hidden="true"><path class="grid" :d="`M0 12 H1000 M0 188 H1000`" /><path class="grid even" :d="`M0 ${even} H1000`" /><path v-if="chart.points.length > 1" class="line" :d="line" /><path v-if="point" class="guide" :d="`M${point.x} 0 V200`" /></svg>
      <i v-for="(p, i) in chart.points" :key="i" :class="{ on: i === at }" :style="{ left: `${p.x / 10}%`, top: `${p.y / 2}%` }"></i>
      <div v-if="point" class="tip" role="status" :class="{ flip: point.x > 500 }" :style="{ left: `${point.x / 10}%` }"><strong>{{ ratio(point.kd) }} K/D</strong><span>{{ t('{0} kills · {1} deaths', point.match.kills, point.match.deaths) }}<template v-if="point.match.result"> · {{ results[point.match.result] }}</template></span><small><template v-if="place(point.match)">{{ place(point.match) }}<br /></template>{{ when(point.match) }}</small></div>
    </div>
  </div>
</template>
<style scoped>
.chart{display:flex;gap:10px;height:200px}.scale{position:relative;width:18px;color:var(--muted);font-size:11px;text-align:right;font-variant-numeric:tabular-nums}.scale span{position:absolute;right:0;transform:translateY(-50%)}
.plot{position:relative;flex:1;min-width:0;touch-action:pan-y;border-radius:6px}.plot:focus-visible{outline:2px solid var(--accent);outline-offset:3px}svg{display:block;width:100%;height:100%}path{fill:none;vector-effect:non-scaling-stroke}.grid{stroke:var(--border);stroke-width:1}.even{stroke-dasharray:4 4;stroke:var(--muted);opacity:.6}.line{stroke:var(--accent);stroke-width:2;stroke-linejoin:round}.guide{stroke:var(--muted);stroke-width:1}
i{position:absolute;width:8px;height:8px;margin:-4px;border-radius:50%;background:var(--accent);box-shadow:0 0 0 2px var(--surface);pointer-events:none}i.on{width:12px;height:12px;margin:-6px}
.tip{position:absolute;z-index:2;top:8px;margin-left:12px;display:grid;gap:2px;width:max-content;max-width:230px;padding:9px 12px;border:1px solid var(--border);border-radius:8px;background:var(--surface);box-shadow:0 4px 14px #0004;font-size:12px;pointer-events:none}.tip.flip{transform:translateX(-100%);margin-left:-12px}.tip strong{font-size:14px}.tip small{color:var(--muted)}
</style>
