<script setup lang="ts">
import { computed, useId } from 'vue'
import { seasonOf } from './festive'
// The still part of a festive look: a garland under the header or a small scene
// above the footer. Only decoration, so nobody can click it or hear it read out.
const props = defineProps<{ season: string; kind: 'garland' | 'scene' }>()
const id = `festive${useId()}`, look = computed(() => seasonOf(props.season))
const parts = computed(() => !look.value ? [] : props.kind === 'scene' ? look.value.scene : [...look.value.edge, ...look.value.hanging.flatMap(h => h.parts)])
</script>
<template>
  <svg v-if="look" class="festive" :class="kind" :viewBox="kind === 'scene' ? '0 0 120 44' : undefined" aria-hidden="true" focusable="false">
    <defs v-if="kind === 'garland'"><pattern :id="id" width="240" height="40" patternUnits="userSpaceOnUse"><path v-for="(p, i) in parts" :key="i" :d="p.d" :fill="p.fill || 'none'" :stroke="p.line" :stroke-width="p.width" stroke-linecap="round" /></pattern></defs>
    <rect v-if="kind === 'garland'" width="100%" height="40" :fill="`url(#${id})`" />
    <template v-else><path v-for="(p, i) in parts" :key="i" :d="p.d" :fill="p.fill || 'none'" :stroke="p.line" :stroke-width="p.width" stroke-linecap="round" /></template>
  </svg>
</template>
<style scoped>
.festive{position:absolute;pointer-events:none}.garland{top:100%;left:0;width:100%;height:40px}.scene{right:24px;bottom:100%;height:42px;width:115px}
@media(max-width:700px){.scene{height:28px;width:77px;right:18px}}@media print{.festive{display:none}}
</style>
