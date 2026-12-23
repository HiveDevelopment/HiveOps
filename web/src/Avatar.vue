<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { cleanName } from './events'
import { look } from './look'
const props = defineProps<{ player: string; name: string; public?: boolean; known?: boolean; hex?: number }>()
const failed = ref(false)
watch(() => props.player, () => { failed.value = false })
const letters = computed(() => [...(cleanName(props.name).trim() || '?')].slice(0, 2).join('').toUpperCase())
</script>
<template>
  <span :class="{ hex }" :style="hex ? { width: `${hex}px`, height: `${hex * 1.1}px`, fontSize: `${hex * .34}px` } : undefined">
    <img v-if="look.pictures && known !== false && !failed" class="picture" :src="`/api/${public ? 'public/' : ''}players/${encodeURIComponent(player)}/picture`" alt="" width="72" height="72" @error="failed = true" />
    <span v-else class="picture letters" aria-hidden="true">{{ letters }}</span>
  </span>
</template>
<style scoped>
span{display:block;flex:none}.picture{width:72px;height:72px;border-radius:18px;object-fit:cover}.letters{display:flex;align-items:center;justify-content:center;color:var(--accent);border:1px solid var(--accent);background:var(--subtle);font-size:26px;font-weight:600}
.hex{padding:2px;background:var(--hex,var(--accent));clip-path:polygon(50% 0,100% 25%,100% 75%,50% 100%,0 75%,0 25%)}.hex .picture{width:100%;height:100%;border:0;border-radius:0;font-size:inherit;color:var(--hex,var(--accent));clip-path:inherit}
</style>
