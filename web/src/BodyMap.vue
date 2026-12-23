<script setup lang="ts">
import { computed } from 'vue'
import { t } from './lang'
import { bodyParts, type HitStat } from './stats'
const props = defineProps<{ hits: HitStat[]; active?: string }>()
const emit = defineEmits<{ active: [part?: string] }>()
// Drawn as seen from the front, so the player's right is on the left.
const middle: Record<string, string> = {
  helmet: 'M78 40Q78 12 100 12Q122 12 122 40Z', head: 'M80 43H120Q120 72 100 76Q80 72 80 43Z', neck: 'M91 79H109V89H91Z',
  torso_upper: 'M70 92H130L141 101L134 160H66L59 101Z', torso_lower: 'M66 163H134L136 212H64Z',
}
const side: Record<string, string> = {
  arm_upper: 'M56 102L44 110L34 165L52 168L62 157Z', arm_lower: 'M34 168L51 171L45 222L30 220Z', hand: 'M29 223L45 225L43 243Q36 251 28 243Z',
  leg_upper: 'M64 215H98L96 292H72Z', leg_lower: 'M73 295H96L92 368H76Z', foot: 'M75 371H92V384Q80 392 64 386Z',
}
const parts = [...Object.entries(middle).map(([id, d]) => ({ id, d, mirror: false })), ...['right', 'left'].flatMap(s => Object.entries(side).map(([id, d]) => ({ id: `${s}_${id}`, d, mirror: s === 'left' })))]
const counts = computed(() => new Map(props.hits.map(h => [h.location, h.hits])))
const most = computed(() => Math.max(1, ...parts.map(p => counts.value.get(p.id) || 0)))
// One hue, stronger where more hits landed. The table beside it has the numbers.
const shade = (id: string) => { const n = counts.value.get(id) || 0; return n ? `color-mix(in srgb, var(--accent-strong) ${Math.round(18 + 82 * n / most.value)}%, var(--subtle))` : 'var(--subtle)' }
</script>
<template>
  <svg viewBox="20 4 160 394" role="img" :aria-label="t('Where this player hits others. The table lists the same numbers.')">
    <path v-for="p in parts" :key="p.id" :d="p.d" :class="{ on: p.id === active }" :transform="p.mirror ? 'translate(200 0) scale(-1 1)' : undefined" :style="{ fill: shade(p.id) }" @pointerenter="emit('active', p.id)" @pointerleave="emit('active', undefined)"><title>{{ t(bodyParts[p.id]!) }}: {{ (counts.get(p.id) || 0).toLocaleString() }}</title></path>
  </svg>
</template>
<style scoped>
svg{display:block;width:100%;max-width:190px;margin:auto}path{stroke:var(--border);stroke-width:1.2;stroke-linejoin:round;transition:fill .15s}path.on{stroke:var(--text);stroke-width:2}
</style>
