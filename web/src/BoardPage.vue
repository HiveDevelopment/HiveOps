<script setup lang="ts">
import { address, addressChanged, openAddress } from './address'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import Leaderboard from './Leaderboard.vue'
import { t } from './lang'
import PluginPage from './PluginPage.vue'
import { ownPage, pagesOf } from './pluginPages'
// The leaderboard of HiveOps, or of a plugin that stands in for it.
const props = defineProps<{ public?: boolean }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const base = props.public ? '/leaderboard' : '/admin/leaderboard'
const part = ref(''), pages = computed(() => pagesOf(props.public)), plugin = computed(() => pages.value?.leaderboard)
function route() {
  const path = address().split('?')[0]!
  if (path === base || path.startsWith(`${base}/`)) part.value = path.slice(base.length + 1)
}
// Without the plugin its parts are only the leaderboard.
watch([pages, part], () => { if (pages.value && !plugin.value && part.value) openAddress(base, true) }, { immediate: false })
onMounted(() => { route(); window.addEventListener(addressChanged, route) })
onUnmounted(() => window.removeEventListener(addressChanged, route))
</script>
<template>
  <p v-if="!pages" class="muted" role="status">{{ t('Loading statistics…') }}</p>
  <PluginPage v-else-if="plugin && part !== ownPage" :key="plugin.files" :plugin="plugin" page="leaderboard" :public="public" :part="part" @error="emit('error', $event)" />
  <template v-else><a v-if="plugin" class="back" :href="base">← {{ plugin.name }}</a><Leaderboard :key="plugin?.id || ''" :public="public" :at="plugin ? `${base}/${ownPage}` : base" @error="emit('error', $event)" /></template>
</template>
<style scoped>.back{display:inline-block;margin-bottom:16px;color:var(--accent);text-decoration:none}.back:hover{text-decoration:underline}</style>
