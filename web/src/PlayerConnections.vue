<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, APIError, type GameServer, type PlayerConnections } from './api'
import PlayerName from './PlayerName.vue'
import { bansOn, exemptionNames as kinds } from './protection'
const props = defineProps<{ playerID: string; role: string; servers: GameServer[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const data = ref<PlayerConnections>(), error = ref(''), notice = ref(''), busy = ref(false), scope = ref('')
const all = '*', targets = computed(() => bansOn(props.role, props.servers))
let alive = true
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'Connections unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function load() { try { const result = await api<PlayerConnections>(`/players/${encodeURIComponent(props.playerID)}/connections`); if (alive) data.value = result } catch (e) { fail(e) } }
async function exempt(kind: 'link' | 'vpn' | 'cheat', on: boolean, server: string) {
  busy.value = true; error.value = ''; notice.value = ''
  try {
    await api(`/players/${encodeURIComponent(props.playerID)}/exemptions`, { method: 'PUT', body: JSON.stringify({ server_id: server === all ? '' : server, all_servers: server === all, kind, exempt: on }) })
    notice.value = kind === 'link' ? (on ? 'Unlinked. Bans of players with the same address no longer apply to this player.' : 'This player can be linked to banned players again.') : kind === 'cheat' ? 'This player is checked for cheating again.' : (on ? 'This player may now join through a VPN.' : 'VPN permission removed.')
    await load()
  } catch (e) { fail(e) } finally { busy.value = false }
}
watch(targets, list => { if (scope.value !== all && !list.some(s => s.id === scope.value)) scope.value = list.length === 1 ? list[0]!.id : '' }, { immediate: true })
onMounted(load)
onUnmounted(() => { alive = false })
const time = (at: number) => new Date(at).toLocaleString()
</script>
<template>
  <section class="panel connections">
    <h2>IP addresses</h2><p class="muted">IP addresses are personal data. Only owners and admins who can ban on a server see them.</p>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
    <template v-if="data">
      <p v-if="data.linked_bans.length" class="alert warning"><span v-for="ban in data.linked_bans" :key="ban.penalty_id">Caught joining as another identity of <PlayerName :id="ban.player_id" :name="ban.name" />, banned on {{ ban.server_name || 'all servers' }}: {{ ban.reason }}. </span></p>
      <h3>Addresses</h3>
      <div v-if="data.addresses.length" class="table-container"><table v-stack><thead><tr><th>Address</th><th>Country</th><th>Server</th><th>First seen</th><th>Last seen</th></tr></thead><tbody><tr v-for="item in data.addresses" :key="item.server_id + item.address"><td class="mono">{{ item.address }}</td><td>{{ item.country || 'Unknown' }}</td><td>{{ item.server_name || 'Removed server' }}</td><td>{{ time(item.first_seen_at) }}</td><td>{{ time(item.last_seen_at) }}</td></tr></tbody></table></div>
      <p v-else class="muted">{{ data.recording ? 'No addresses recorded.' : 'Address history is off. An owner can turn it on under Protection.' }}</p>
      <template v-if="data.related.length"><h3>Players seen on the same address</h3><p class="muted">Sharing an address does not prove two players are the same person. Families, schools and some providers share one.</p><div class="table-container"><table v-stack><thead><tr><th>Player</th><th>Game identity</th><th>Server</th><th>Last seen</th></tr></thead><tbody><tr v-for="item in data.related" :key="item.player_id + item.server_name"><td><PlayerName :id="item.player_id" :name="item.name" /></td><td class="mono">{{ item.guid }}</td><td>{{ item.server_name }}</td><td>{{ time(item.last_seen_at) }}</td></tr></tbody></table></div></template>
      <h3>Exceptions</h3>
      <ul v-if="data.exemptions.length"><li v-for="item in data.exemptions" :key="item.kind + item.server_id"><span>{{ kinds[item.kind] }} <small class="muted">{{ item.all_servers ? 'All servers' : item.server_name }} · {{ item.actor_name }}</small></span><button v-if="item.can_change" class="text-button" :disabled="busy" @click="exempt(item.kind, false, item.all_servers ? all : item.server_id)">Remove</button></li></ul>
      <p v-else class="muted">None.</p>
      <div v-if="targets.length" class="exception-form"><label>Where<select v-model="scope"><option value="" disabled>Choose a server</option><option v-for="item in targets" :key="item.id" :value="item.id">{{ item.name }}</option><option v-if="role === 'owner'" :value="all">All servers</option></select></label><button :disabled="busy || !scope" @click="exempt('link', true, scope)">Unlink from banned players</button><button :disabled="busy || !scope" @click="exempt('vpn', true, scope)">Allow a VPN</button></div>
    </template>
    <p v-else-if="!error" class="muted" role="status">Loading connections…</p>
  </section>
</template>
<style scoped>
.connections{margin-top:20px;min-width:0}h3{margin:22px 0 12px}.table-container{max-width:100%}ul{list-style:none;padding:0;margin:0}li{display:flex;justify-content:space-between;gap:12px;border-top:1px solid var(--border);padding:10px 0}.exception-form{display:flex;flex-wrap:wrap;align-items:end;gap:12px;margin-top:16px}
</style>
