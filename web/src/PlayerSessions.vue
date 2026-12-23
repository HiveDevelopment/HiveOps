<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { api, APIError, type SessionPage, type MatchPresence } from './api'
import { cleanName } from './events'
import PlayerName from './PlayerName.vue'
import { formatMap as mapLabel } from './maps'
import { sessionDuration, sessionState } from './sessionTime'
const props = defineProps<{ serverID?: string; playerID?: string; canModerate?: boolean }>()
const emit = defineEmits<{ error: [error: unknown]; moderate: [player: { id: string; name: string }] }>()
const data = ref<SessionPage>(), error = ref(''), busy = ref(false), page = ref(1), openOnly = ref(false)
const selected = ref(''), matches = ref<MatchPresence[]>([]), matchesLimited = ref(false)
let request: AbortController | undefined, matchRequest: AbortController | undefined, version = 0
function fail(e: unknown) { if (e instanceof Error && e.name === 'AbortError') return; error.value = e instanceof Error ? e.message : 'Connection history unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
// A background refresh keeps the last confirmed rows until its answer arrives.
// Any failure, denial or timeout clears them rather than leaving stale history.
async function load(background = false) {
  const current = ++version; request?.abort(); request = new AbortController(); busy.value = true; if (!background) { error.value = ''; data.value = undefined }
  const params = new URLSearchParams({ page: String(page.value), page_size: '25' })
  if (props.serverID) params.set('server_id', props.serverID)
  if (props.playerID) params.set('player_id', props.playerID)
  if (openOnly.value) params.set('open', 'true')
  try { const result = await api<SessionPage>(`/player-sessions?${params}`, { signal: AbortSignal.any([request.signal, AbortSignal.timeout(10000)]) }); if (current === version) { data.value = result; error.value = ''; const item = result.items.find(item => item.id === selected.value); if (!item) closeMatches(); else if (!item.end_reason) void showMatches(item.id, true) } }
  catch (e) { if (current === version) { data.value = undefined; closeMatches(); fail(e) } }
  finally { if (current === version) busy.value = false }
}
function closeMatches() { matchRequest?.abort(); matchRequest = undefined; selected.value = ''; matches.value = []; matchesLimited.value = false }
async function showMatches(id: string, background = false) {
  if (background) matchRequest?.abort(); else closeMatches()
  selected.value = id; const controller = new AbortController(); matchRequest = controller
  try { const result = await api<{ items: MatchPresence[]; limited: boolean }>(`/player-sessions/${encodeURIComponent(id)}/matches`, { signal: controller.signal }); if (matchRequest === controller) { matches.value = result.items; matchesLimited.value = result.limited } }
  catch (e) { if (matchRequest === controller) { closeMatches(); fail(e) } }
}
watch(() => [props.serverID, props.playerID], () => { page.value = 1; closeMatches(); void load() }, { immediate: true })
watch(openOnly, () => { page.value = 1; closeMatches(); void load() })
function changePage(value: number) { page.value = value; closeMatches(); void load() }
const timer = setInterval(() => { if (!document.hidden && !busy.value) void load(data.value !== undefined) }, 5000)
onUnmounted(() => { version++; request?.abort(); matchRequest?.abort(); clearInterval(timer) })
const time = (at: number) => new Date(at).toLocaleString()
</script>
<template>
  <section class="panel connection-panel">
    <div class="panel-heading"><div><h2>{{ playerID ? 'Sessions and playtime' : 'Players and sessions' }}</h2><p class="muted">Who joined, when, and how long they stayed, read from the game log.</p></div><button :disabled="busy" @click="load()">Refresh</button></div>
    <label class="connection-filter"><input v-model="openOnly" type="checkbox" /> Show open sessions only</label>
    <p v-if="error" class="alert warning" role="alert">{{ error }} Retrying every five seconds.</p>
    <p v-if="busy && !data" class="muted" role="status">Loading connection history…</p>
    <template v-if="data">
      <template v-if="playerID && data.servers.length">
        <h3>Playtime by server</h3>
        <div class="table-container"><table v-stack><thead><tr><th>Server</th><th>Sessions</th><th>Playtime</th></tr></thead><tbody><tr v-for="server in data.servers" :key="server.server_id"><td>{{ server.server_name }}</td><td>{{ server.session_count }}</td><td><template v-if="server.seconds !== null">{{ sessionDuration(server.seconds) }}</template><span v-else :title="server.reason">Unavailable · no single live source</span></td></tr></tbody></table></div>
        <p v-if="data.servers_limited" class="muted">Showing the first 1,000 permitted servers.</p>
      </template>
      <h3 v-if="playerID">Sessions</h3>
      <div class="table-container"><table v-stack><thead><tr><th v-if="!playerID">Player</th><th v-if="!serverID">Server</th><th>Status</th><th>Duration</th><th>Matches</th><th>Current match</th><th>First seen</th><th>Last seen</th><th v-if="canModerate"><span class="sr-only">Actions</span></th></tr></thead><tbody><tr v-for="session in data.items" :key="session.id"><td v-if="!playerID"><PlayerName :id="session.player_id" :name="session.name" /><small class="muted">Slot {{ session.slot }}</small></td><td v-if="!serverID">{{ session.server_name }}</td><td>{{ sessionState(session.state) }}<small class="muted">{{ session.start_kind === 'join' ? 'Join recorded' : session.start_kind === 'quit_only' ? 'Quit only · start unknown' : 'Start not recorded' }}<template v-if="session.end_reason && session.start_kind !== 'quit_only'"> · {{ session.end_reason.replaceAll('_', ' ') }}</template><template v-if="!session.live_source"> · excluded from playtime total</template></small></td><td>{{ session.start_kind === 'quit_only' ? 'Not measured' : sessionDuration(session.duration_seconds) }}</td><td><button v-if="session.match_count" :aria-label="`Show match presence for ${cleanName(session.name)}`" :aria-expanded="selected === session.id" @click="showMatches(session.id)">{{ session.match_count }} {{ session.match_count === 1 ? 'match' : 'matches' }}</button><span v-else class="muted">None observed</span></td><td>{{ session.current_match_id ? mapLabel(session.current_map) : session.end_reason ? '—' : 'Unknown' }}</td><td>{{ time(session.started_at) }}</td><td>{{ time(session.ended_at || session.last_observed_at) }}</td><td v-if="canModerate"><button :aria-label="`Penalise ${cleanName(session.name)}`" @click="emit('moderate', { id: session.player_id, name: session.name })">Penalise</button></td></tr></tbody></table></div>
      <p v-if="!data.items.length" class="empty-state">{{ openOnly ? 'Nobody has an open session.' : 'No sessions recorded yet.' }}</p>
      <nav v-if="data.total_pages > 1" class="connection-pages" aria-label="Connection history pages"><span class="muted">Page {{ page }} of {{ Math.max(1, data.total_pages) }} · {{ data.total }} sessions</span><button v-if="page > 1" @click="changePage(1)">First</button><button :disabled="page <= 1" @click="changePage(page - 1)">Previous</button><button :disabled="!data.has_next" @click="changePage(page + 1)">Next</button></nav>
    </template>
    <div v-if="selected" class="match-history"><div class="panel-heading"><h3>Matches in this session</h3><button @click="closeMatches">Close</button></div><div class="table-container"><table v-stack><thead><tr><th>Map</th><th>Last team</th><th>Time played</th><th>First seen</th><th>Last seen</th></tr></thead><tbody><tr v-for="match in matches" :key="match.match_id"><td>{{ mapLabel(match.map_name) }}</td><td>{{ match.team || 'Unknown' }}</td><td>{{ sessionDuration(match.duration_seconds) }}</td><td>{{ time(match.first_observed_at) }}</td><td>{{ time(match.last_observed_at) }}</td></tr></tbody></table></div><p v-if="matchesLimited" class="muted">Showing the latest 100 matches for this observation.</p></div>
    <p class="table-note">Durations come from the clock in the game log, up to the last line HiveOps read. Dates are when HiveOps read the line. A session is unconfirmed when the log has not moved for a while. Imported logs do not count towards playtime, and gaps in a log are not measured.</p>
  </section>
</template>
<style scoped>
.connection-panel{min-width:0;margin-top:20px}.connection-filter{display:flex;align-items:center;gap:8px;margin:12px 0 20px}.connection-filter input{width:auto}.connection-panel small{display:block;font-size:11px;margin-top:5px}.connection-pages{display:flex;align-items:center;flex-wrap:wrap;gap:12px;margin-top:18px}.connection-panel h3{margin:20px 0 12px}.table-container{max-width:100%}.match-history{border-top:1px solid var(--border);margin-top:20px;padding-top:12px}
</style>
