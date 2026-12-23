<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, APIError, type Detection, type GameServer, type Paged } from './api'
import { amount, checkName, detectionState, measured, place } from './detections'
import { cleanName } from './events'
import { bansOn, moderates } from './protection'
import { weaponName } from './radar'
import Icon from './Icon.vue'
import PlayerName from './PlayerName.vue'
const props = defineProps<{ role: string; servers: GameServer[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const list = ref<Paged<Detection> & { shadow_mode: boolean }>(), page = ref(1), scope = ref(''), open = ref(''), asking = ref(''), error = ref(''), notice = ref(''), busy = ref(false)
const scopes = computed(() => moderates(props.role, props.servers)), bans = computed(() => new Set(bansOn(props.role, props.servers).map(s => s.id)))
let alive = true, version = 0
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'Cheat detection is unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function load() {
  const current = ++version, params = new URLSearchParams({ page: String(page.value), page_size: '25' })
  if (scope.value) params.set('server_id', scope.value)
  try { const v = await api<Paged<Detection> & { shadow_mode: boolean }>(`/detections?${params}`); if (alive && current === version) { list.value = v; error.value = '' } } catch (e) { if (current === version) fail(e) }
}
async function skip(item: Detection) {
  busy.value = true; notice.value = ''
  try { await api(`/players/${encodeURIComponent(item.player_id)}/exemptions`, { method: 'PUT', body: JSON.stringify({ server_id: item.server_id, all_servers: false, kind: 'cheat', exempt: true }) }); notice.value = `${cleanName(item.name)} is no longer checked on ${item.server_name}. Undo this under Protection, Exceptions.`; asking.value = '' } catch (e) { fail(e) } finally { busy.value = false }
}
function changePage(n: number) { page.value = n; open.value = ''; void load() }
const time = (at: number) => new Date(at).toLocaleString()
const timer = setInterval(() => { if (!document.hidden && !busy.value) void load() }, 10000)
onMounted(load)
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="target" :size="24" /></span><div><h1>Cheat detection</h1><p class="muted">Players whose hits look like the work of a program.</p></div></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <p class="alert warning">A result is a reason to look closer, not proof. Good players and bad connections can cause one.</p>
  <section class="panel"><div class="panel-heading"><div><h2>Results</h2><p class="muted">Each check reports a player once per connection.</p></div><label>Server<select v-model="scope" @change="changePage(1)"><option value="">All servers I moderate</option><option v-for="server in scopes" :key="server.id" :value="server.id">{{ server.name }}</option></select></label></div>
    <ul v-if="list?.items.length"><li v-for="item in list.items" :key="item.id">
      <div class="row"><div class="who"><PlayerName :id="item.player_id" :name="item.name" /><small class="muted">{{ item.server_name || 'Removed server' }} · {{ time(item.created_at) }}</small></div>
        <div class="what"><span>{{ checkName(item.check) }}</span><small class="muted">{{ measured(item.check, item.value, item.location) }} · {{ amount(item.hits, 'hit') }}</small></div>
        <div class="pills"><span class="status-pill" :class="item.verdict === 'ban' ? 'danger' : 'warning'">{{ item.verdict === 'ban' ? 'Very suspicious' : 'Suspicious' }}</span><span class="status-pill" :class="detectionState(item.state).tone">{{ detectionState(item.state).label }}</span></div>
        <button class="text-button" :aria-expanded="open === item.id" @click="open = open === item.id ? '' : item.id">{{ open === item.id ? 'Hide hits' : 'Last hits' }}</button></div>
      <div v-if="open === item.id" class="more"><div class="table-container"><table><thead><tr><th>Weapon</th><th>Hit</th><th>Distance</th><th>Snap</th><th>Offset</th></tr></thead><tbody><tr v-for="(hit, i) in item.evidence" :key="i"><td>{{ weaponName(hit.weapon) }}</td><td>{{ place(hit.location) }}{{ hit.kill ? ' · kill' : '' }}</td><td>{{ Math.round(hit.distance * 0.0254) }} m</td><td>{{ hit.snap.toFixed(2) }}°</td><td>{{ hit.offset.toFixed(2) }}°</td></tr></tbody></table></div>
        <template v-if="item.server_name && bans.has(item.server_id)"><p v-if="asking === item.id">Stop checking {{ cleanName(item.name) }} on {{ item.server_name }}? <button :disabled="busy" @click="skip(item)">Stop checking</button> <button @click="asking = ''">Cancel</button></p><button v-else class="text-button" @click="asking = item.id">Stop checking this player</button></template></div>
    </li></ul>
    <p v-else-if="list" class="muted">Nothing found.</p>
    <nav v-if="list && list.total_pages > 1" class="pages" aria-label="Result pages"><span class="muted">Page {{ page }} of {{ list.total_pages }}</span><button :disabled="page <= 1" @click="changePage(page - 1)">Previous</button><button :disabled="!list.has_next" @click="changePage(page + 1)">Next</button></nav></section>
</template>
<style scoped>
.panel{margin-top:20px;min-width:0}ul{list-style:none;margin:16px 0 0;padding:0}li{border-top:1px solid var(--border);padding:14px 0}.row{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr) minmax(0,1fr) 92px;align-items:center;gap:10px 16px}.pills{display:flex;flex-wrap:wrap;gap:8px}.who,.what{min-width:0;overflow-wrap:anywhere}.row .text-button{justify-self:start;padding-left:0}@media(max-width:700px){.row{grid-template-columns:minmax(0,1fr)}}small{display:block;margin-top:4px;font-size:12px}.more{margin-top:12px}.table-container{max-width:100%}.pages{display:flex;align-items:center;gap:12px;margin-top:18px}
</style>
