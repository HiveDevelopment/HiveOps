<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { api, APIError, type GameServer, type Paged, type Report } from './api'
import { cleanName } from './events'
import Icon from './Icon.vue'
import PlayerName from './PlayerName.vue'
defineProps<{ servers: GameServer[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const data = ref<Paged<Report>>(), scope = ref(''), open = ref(true), page = ref(1), busy = ref(false), error = ref('')
let version = 0
function fail(e: unknown) { error.value = e instanceof Error ? e.message : 'Reports unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function load() {
  const current = ++version, params = new URLSearchParams({ page: String(page.value), page_size: '25' })
  if (scope.value) params.set('server_id', scope.value)
  if (open.value) params.set('open', 'true')
  try { const result = await api<Paged<Report>>(`/reports?${params}`); if (current === version) { data.value = result; error.value = '' } }
  catch (e) { if (current === version) fail(e) }
}
async function clear(item: Report) {
  busy.value = true
  try { await api(`/reports/${encodeURIComponent(item.id)}/clear`, { method: 'POST' }); await load() } catch (e) { fail(e) } finally { busy.value = false }
}
function changePage(value: number) { page.value = value; void load() }
watch([scope, open], () => changePage(1))
const time = (at: number) => new Date(at).toLocaleString()
const timer = setInterval(() => { if (!document.hidden && !busy.value) void load() }, 5000)
onMounted(load)
onUnmounted(() => { version++; clearInterval(timer) })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="alert" :size="24" /></span><div><h1>Player reports</h1><p class="muted">Reports that players sent from game chat.</p></div></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p>
  <section class="panel">
    <div class="filters"><label>Server<select v-model="scope"><option value="">All servers I can view</option><option v-for="server in servers" :key="server.id" :value="server.id">{{ server.name }}</option></select></label><label class="check"><input v-model="open" type="checkbox" /> Show open reports only</label></div>
    <div v-if="data?.items.length" class="table-container"><table v-stack><thead><tr><th>Reported player</th><th>Reason</th><th>Reported by</th><th>Server</th><th>Date</th><th>Status</th></tr></thead><tbody><tr v-for="item in data.items" :key="item.id"><td><PlayerName :id="item.target_id" :name="item.target_name" /></td><td class="reason">{{ item.reason }}</td><td>{{ cleanName(item.reporter_name) }}</td><td>{{ item.server_name || 'Removed server' }}</td><td>{{ time(item.created_at) }}</td><td><span v-if="item.cleared_at" class="muted">Cleared by {{ cleanName(item.cleared_name) }}</span><button v-else-if="item.can_clear" class="text-button" :disabled="busy" @click="clear(item)">Clear</button><span v-else class="status-pill warning">Open</span></td></tr></tbody></table></div>
    <p v-else-if="data" class="muted">{{ open ? 'No open reports.' : 'No reports recorded.' }}</p>
    <nav v-if="data && data.total_pages > 1" class="pages" aria-label="Report pages"><span class="muted">Page {{ page }} of {{ data.total_pages }}</span><button :disabled="page <= 1" @click="changePage(page - 1)">Previous</button><button :disabled="!data.has_next" @click="changePage(page + 1)">Next</button></nav>
  </section>
</template>
<style scoped>.filters{display:flex;flex-wrap:wrap;align-items:end;gap:20px;margin-bottom:20px}.check{display:flex;align-items:center;gap:8px}.check input{width:auto}.reason{white-space:normal;overflow-wrap:anywhere;min-width:180px}.pages{display:flex;align-items:center;gap:12px;margin-top:18px}.table-container{max-width:100%}</style>
