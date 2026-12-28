<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, APIError } from './api'
import { t } from './lang'
import { formatMap } from './maps'
import { pagesOf } from './pluginPages'
import { busiest, latestMaps, serverParts, type ServerDetails, type ServerPart } from './publicServer'
import Leaderboard from './Leaderboard.vue'
import ServerBanner from './ServerBanner.vue'
import ServerCommunity from './ServerCommunity.vue'
const LiveMatch = defineAsyncComponent(() => import('./LiveMatch.vue'))
const props = defineProps<{ id: string; part: string }>()
const emit = defineEmits<{ name: [name: string] }>()
const details = ref<ServerDetails>(), error = ref(''), missing = ref(false), now = ref(Date.now())
const base = computed(() => `/servers/${encodeURIComponent(props.id)}`)
const labels = computed<Record<ServerPart, string>>(() => ({ live: t('Live match'), activity: t('Players and chat'), leaderboard: t('Leaderboard') }))
const parts = computed(() => details.value ? serverParts(details.value, !!pagesOf(true)?.leaderboard) : [])
const current = computed(() => parts.value.find(v => v === props.part) || parts.value[0])
const peak = computed(() => busiest(details.value?.history || [])), maps = computed(() => latestMaps(details.value?.history || [], 6))
const time = (at: number) => new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
let mounted = true, loading = false
async function refresh() {
  if (loading) return
  loading = true
  const id = props.id
  try {
    const v = await api<ServerDetails>(`/public/servers/${encodeURIComponent(id)}`)
    if (mounted && id === props.id) { details.value = v; error.value = ''; missing.value = false; now.value = Date.now(); emit('name', v.server.name) }
  } catch (e) {
    // What was shown stays through a short failure, but not when the owner took it down.
    if (mounted && id === props.id) { missing.value = e instanceof APIError && e.status === 404; if (missing.value) { details.value = undefined; emit('name', '') } error.value = missing.value ? '' : e instanceof Error ? e.message : t('Community data is unavailable.') }
  } finally { loading = false; if (mounted && id !== props.id) void refresh() }
}
watch(() => props.id, () => { details.value = undefined; error.value = ''; missing.value = false; void refresh() })
const timer = setInterval(() => { if (!document.hidden) void refresh() }, 15000)
onMounted(refresh)
onUnmounted(() => { mounted = false; clearInterval(timer) })
</script>
<template>
  <div>
    <a class="community-back" href="/servers">← {{ t('Servers') }}</a>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
    <section v-if="missing" class="panel"><h1>{{ t('This server is not listed') }}</h1><p class="muted">{{ t('It may have been removed, or its owner no longer shows it here.') }}</p></section>
    <p v-else-if="!details && !error" class="muted" role="status">{{ t('Loading servers…') }}</p>
    <template v-if="details">
      <ServerBanner :server="details.server" page />
      <nav class="tabs" :aria-label="details.server.name"><a v-for="v in parts" :key="v" :href="`${base}/${v}`" :aria-current="v === current ? 'page' : undefined">{{ labels[v] }}</a></nav>
      <LiveMatch v-if="current === 'live'" :server="id" public :profile="player => `/players/${player}`" />
      <template v-else-if="current === 'activity'">
        <div class="community"><ServerCommunity :server="details.server" :details="details" :now="now" /></div>
        <section v-if="maps.length || peak" class="panel day"><h2>{{ t('Last 24 hours') }}</h2>
          <p v-if="peak">{{ t('Busiest at {0} with {1} players', time(peak.observed_at), peak.clients!) }}</p>
          <template v-if="maps.length"><h3>{{ t('Latest maps') }}</h3><ol><li v-for="v in maps" :key="v.at"><strong>{{ formatMap(v.map) }}</strong><time :title="new Date(v.at).toLocaleString()">{{ time(v.at) }}</time></li></ol></template></section>
      </template>
      <Leaderboard v-else :key="id" public :server="id" :at="`${base}/leaderboard`" />
    </template>
  </div>
</template>
<style scoped>
.community-back{display:inline-block;margin-bottom:16px}.tabs{margin-top:14px}.community{background:var(--surface);border:1px solid var(--border);border-radius:10px;overflow:hidden}.day{margin-top:20px}.day h2{margin:0}.day h3{margin:18px 0 8px;font-size:13px}.day ol{display:grid;grid-template-columns:repeat(auto-fill,minmax(150px,1fr));gap:10px;margin:0;padding:0;list-style:none}.day li{display:grid;gap:2px;padding:10px 12px;border:1px solid var(--border);border-radius:8px;font-size:13px}.day time{font-size:12px;color:var(--muted)}
</style>
