<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, APIError, type StaffBoard } from './api'
import { adminURL } from './adminRoutes'
import { cleanName } from './events'
import Icon from './Icon.vue'
import PlayerName from './PlayerName.vue'
defineProps<{ reports: boolean }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const board = ref<StaffBoard>(), error = ref('')
let alive = true, loading = false
async function load() {
  if (loading) return
  loading = true
  try { const result = await api<StaffBoard>('/staff-board'); if (alive) { board.value = result; error.value = '' } }
  catch (e) { if (alive) { error.value = 'This list is unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) } }
  finally { loading = false }
}
const since = (at: number) => new Date(at).toLocaleString()
const timer = setInterval(() => { if (!document.hidden) void load() }, 10000)
onMounted(load)
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <section class="panel board"><div class="panel-heading"><h2>Online now</h2><a v-if="reports" class="button text-button" :href="adminURL({ page: 'reports' })">Player reports <Icon name="arrow" :size="14" /></a></div>
    <p v-if="error" class="error-text">{{ error }}</p>
    <div v-if="board" class="columns">
      <div><h3>Staff and trusted players</h3><ul v-if="board.staff.length"><li v-for="p in board.staff" :key="p.server_id + p.player_id"><PlayerName :id="p.player_id" :name="p.name" /><small class="muted">{{ p.rank_name }} · {{ p.server_name }}{{ p.hidden ? ' · hidden in game' : '' }}</small></li></ul><p v-else class="muted">Nobody is connected.</p></div>
      <div><h3>Flagged players</h3><ul v-if="board.flagged.length"><li v-for="p in board.flagged" :key="p.server_id + p.player_id"><PlayerName :id="p.player_id" :name="p.name" /><small class="muted">{{ p.reason }} · {{ p.server_name }} · flagged {{ since(p.since) }}</small></li></ul><p v-else class="muted">Nobody is connected.</p></div>
      <div><h3>Open reports<span v-if="board.open_reports"> ({{ board.open_reports }})</span></h3><ul v-if="board.reports.length"><li v-for="r in board.reports" :key="r.id"><PlayerName :id="r.target_id" :name="r.target_name" /><small class="muted">{{ r.reason }} · by {{ cleanName(r.reporter_name) }} · {{ r.server_name }}</small></li></ul><p v-else class="muted">No open reports.</p></div>
    </div></section>
</template>
<style scoped>
.board{margin-top:20px}.columns{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,240px),1fr));gap:24px}h3{font-size:13px;margin:0 0 8px}ul{list-style:none;padding:0;margin:0}li{border-top:1px solid var(--border);padding:10px 0;overflow-wrap:anywhere}li small{display:block;margin-top:4px;font-size:12px}
</style>
