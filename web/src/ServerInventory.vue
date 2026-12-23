<script setup lang="ts">
import { formatMap } from './maps'
import { computed, ref } from 'vue'
import { api, type GameServer, type ServerState, type LogSourceStatus } from './api'
import Icon from './Icon.vue'
import { adminURL } from './adminRoutes'
const props = defineProps<{ servers: GameServer[]; states: Record<string, ServerState>; sources: Record<string, LogSourceStatus>; canManage: boolean; canCreate: boolean; monitoring: boolean }>()
const emit = defineEmits<{ changed: []; error: [error: unknown] }>()
const serverURL = (serverID: string) => adminURL({ page: 'servers', serverID, mode: 'detail' })
const newServer = adminURL({ page: 'servers', mode: 'new' })
const search = ref('')
const busy = ref(false)
const deleting = ref('')
const notice = ref('')
const filtered = computed(() => props.servers.filter(s => `${s.name} ${s.address} ${s.port}`.toLowerCase().includes(search.value.toLowerCase())))
async function remove(id: string) {
  busy.value = true; notice.value = ''
  try { await api(`/servers/${encodeURIComponent(id)}`, { method: 'DELETE' }); deleting.value = ''; notice.value = 'Server registration removed.'; emit('changed') }
  catch (e) { emit('error', e) } finally { busy.value = false }
}
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="server" :size="24" /></span><div><h1>Game servers</h1><p class="muted">Open a server for its players, penalties, console and game log.</p></div><a v-if="canCreate" class="button primary heading-action" :href="newServer">+ Add server</a></div>
  <p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <section class="panel"><div class="table-toolbar"><label class="search-label"><Icon name="search" :size="16" /><span class="sr-only">Search servers</span><input v-model="search" placeholder="Search servers…" type="search" /></label><span class="muted">{{ filtered.length }} {{ filtered.length === 1 ? 'server' : 'servers' }}</span><button :disabled="busy" @click="emit('changed')">Refresh</button></div>
  <div class="table-container"><table v-stack><thead><tr><th>Server</th><th>Address</th><th>Current map</th><th>Query status</th><th>Game log</th><th><span class="sr-only">Actions</span></th></tr></thead><tbody><tr v-for="server in filtered" :key="server.id"><td><div class="server-name"><span class="server-glyph"><Icon name="server" :size="18" /></span><div><a class="player-link" :href="serverURL(server.id)">{{ server.name }}</a><small class="server-id">{{ server.id }}</small></div></div></td><td class="mono">{{ server.address.includes(':') ? `[${server.address}]` : server.address }}:{{ server.port }}</td><td>{{ formatMap(states[server.id]?.info?.mapname) }}</td><td><span class="status-pill" :class="states[server.id]?.status === 'online' ? 'success' : states[server.id]?.status === 'unreachable' ? 'danger' : ''"><span></span>{{ states[server.id]?.status || (monitoring ? 'Awaiting query' : 'Disabled') }}</span><small v-if="states[server.id]" class="server-id">{{ new Date(states[server.id].checked_at * 1000).toLocaleTimeString() }}</small></td><td><span class="status-pill" :class="sources[server.id]?.status === 'following' ? 'success' : sources[server.id]?.status === 'error' ? 'danger' : ''">{{ sources[server.id]?.status || 'Not configured' }}</span></td><td class="actions"><a class="open" :href="serverURL(server.id)">Open</a><template v-if="canManage"><a v-if="server.permissions?.manage" class="button text-button" :href="adminURL({ page: 'servers', serverID: server.id, mode: 'edit' })">Edit</a><template v-if="server.permissions?.manage && deleting === server.id"><span>Remove?</span><button class="danger" :disabled="busy" @click="remove(server.id)">Confirm</button><button @click="deleting = ''">Cancel</button></template><button v-else-if="server.permissions?.manage" class="text-button" @click="deleting = server.id">Remove</button></template></td></tr></tbody></table></div>
  <div v-if="!filtered.length" class="empty-state"><Icon name="server" :size="32" /><h2>{{ servers.length ? 'No matching servers' : canCreate ? 'Your servers belong here' : 'No servers assigned' }}</h2><p class="muted">{{ servers.length ? 'Try a different name or endpoint.' : canCreate ? 'Add an IW4x server to begin building your community workspace.' : 'An owner can register servers and assign your access.' }}</p><a v-if="!servers.length && canCreate" class="button primary" :href="newServer">+ Add your first server</a></div><p class="table-note">HiveOps only asks servers for their public status here. It changes nothing.</p></section>
</template>
<style scoped>.open{display:inline-block;padding:6px 8px;color:var(--accent);font-size:12px;font-weight:600;text-decoration:none}.open:hover{text-decoration:underline}</style>
