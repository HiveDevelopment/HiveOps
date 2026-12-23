<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, APIError, type AlertList, type GameServer, type ServerDelay, type ServerState } from './api'
import { alertKind } from './messages'
import Icon from './Icon.vue'
defineProps<{ servers: GameServer[]; states: Record<string, ServerState>; monitoring: boolean }>()
const emit = defineEmits<{ error: [error: unknown]; changed: [] }>()
const list = ref<AlertList>(), delays = ref<Record<string, ServerDelay>>({}), error = ref(''), busy = ref(false)
let alive = true, version = 0
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'Alerts unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function load() {
  const current = ++version
  try { const [a, b] = await Promise.all([api<AlertList>('/alerts'), api<Record<string, ServerDelay>>('/server-delays')]); if (alive && current === version) { list.value = a; delays.value = b; error.value = '' } }
  catch (e) { if (current === version) fail(e) }
}
async function dismiss(id: string) {
  busy.value = true
  try { await api('/alerts/dismiss', { method: 'POST', body: JSON.stringify(id ? { id } : { all: true }) }); await load(); emit('changed') } catch (e) { fail(e) } finally { busy.value = false }
}
const time = (at: number) => at ? new Date(at).toLocaleString() : 'Never'
const ms = (n: number) => `${n < 10 ? n.toFixed(1) : Math.round(n)} ms`
const timer = setInterval(() => { if (!document.hidden && !busy.value) void load() }, 5000)
onMounted(load)
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="bell" :size="24" /></span><div><h1>Alerts</h1><p class="muted">Servers that stopped answering, came back, or look frozen.</p></div><button v-if="list?.items.length" class="heading-action" :disabled="busy" @click="dismiss('')">Dismiss all</button></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p>
  <p v-if="!monitoring" class="alert warning">Game monitoring is off, so HiveOps cannot notice a lost server. Turn it on with HIVEOPS_MONITORING and restart HiveOps.</p>
  <section class="panel"><h2>Notifications</h2><p class="muted">Dismissing hides an alert for you only. Finished alerts are deleted after 7 days.</p>
    <ul v-if="list?.items.length"><li v-for="item in list.items" :key="item.id"><span class="status-pill" :class="alertKind(item.kind).tone">{{ alertKind(item.kind).label }}</span><div><strong>{{ item.server_name }}</strong><p>{{ item.detail }}</p><small class="muted">{{ time(item.created_at) }}{{ !item.resolved_at ? ' · still open' : '' }}</small></div><button class="text-button" :disabled="busy" @click="dismiss(item.id)">Dismiss</button></li></ul>
    <p v-else-if="list" class="muted">No alerts.</p><p v-if="list && list.total > list.items.length" class="muted">{{ list.total - list.items.length }} older alerts are not shown.</p></section>
  <section class="panel"><h2>Response times</h2><p class="muted">The status query and RCON are measured from requests HiveOps sends anyway. The log delay is the time until HiveOps reads a line it asked for, and needs the game script.</p>
    <div v-if="servers.length" class="table-container"><table v-stack><thead><tr><th>Server</th><th>Status query</th><th>RCON</th><th>Log</th><th>Last log line received</th></tr></thead><tbody><tr v-for="server in servers" :key="server.id"><td><strong>{{ server.name }}</strong></td><td>{{ states[server.id]?.status === 'online' ? ms(states[server.id]!.latency_ms) : 'No answer' }}</td><td>{{ delays[server.id]?.rcon.measured_at ? ms(delays[server.id]!.rcon.ms) : 'Not measured yet' }}</td><td>{{ delays[server.id]?.log.measured_at ? ms(delays[server.id]!.log.ms) : 'Not measured' }}</td><td>{{ time(delays[server.id]?.last_log_at || 0) }}</td></tr></tbody></table></div><p v-else class="muted">No servers.</p></section>
</template>
<style scoped>
.panel{margin-top:20px;min-width:0}ul{list-style:none;padding:0;margin:16px 0 0}li{display:flex;flex-wrap:wrap;align-items:flex-start;gap:14px;border-top:1px solid var(--border);padding:14px 0}li>div{flex:1;min-width:200px;overflow-wrap:anywhere}li p{margin:4px 0}.table-container{max-width:100%;margin-top:16px}
</style>
