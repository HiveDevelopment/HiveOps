<script setup lang="ts">
import { ref, watch } from 'vue'
import Icon from './Icon.vue'
const props = defineProps<{ weapon: string; kind: string; public?: boolean }>()
const failed = ref(false)
watch(() => props.weapon, () => { failed.value = false })
</script>
<template>
  <div class="picture"><img v-if="!failed" :src="`/api/${public ? 'public/' : ''}weapons/${encodeURIComponent(weapon)}`" alt="" loading="lazy" @error="failed = true" /><span v-else><Icon :name="kind === 'Equipment' || kind === 'Launcher' ? 'flame' : 'target'" :size="30" /></span></div>
</template>
<style scoped>
.picture{height:112px;display:flex;align-items:center;justify-content:center;background:radial-gradient(circle at 50% 60%,#2b2f34,#15181b 70%)}img{width:78%;height:78%;object-fit:contain}span{display:flex;align-items:center;justify-content:center;width:62px;height:68px;color:#ff9f24;background:#ff9f2424;clip-path:polygon(50% 0,100% 25%,100% 75%,50% 100%,0 75%,0 25%)}
</style>
