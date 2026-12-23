<script setup lang="ts">
import { computed, onActivated, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, APIError, type Player, type GameServer, type Paged, type Tag } from './api'
import { adminURL } from './adminRoutes'
import { cleanName } from './events'
import { rankOptions } from './chat'
import { dayEnd, dayStart } from './search'
import Pager from './Pager.vue'
import Icon from './Icon.vue'
import { bansOn } from './protection'
const props = defineProps<{ text?: string; servers: GameServer[]; role: string; permissions: string[] }>()
const may = (permission: string) => props.permissions.includes(permission)
const data = ref<Paged<Player>>(), tags = ref<Tag[]>([]), tag = ref(''), rank = ref(''), address = ref(''), game = ref(''), from = ref(''), to = ref('')
const games = computed(() => [...new Set(props.servers.map(s => s.game))])
const seesAddresses = computed(() => may('players.addresses') && bansOn(props.role, props.servers).length > 0)
const emit = defineEmits<{ error: [error: unknown] }>()
const players = ref<Player[]>([]), query = ref(''), serverID = ref('')
const busy = ref(false), error = ref(''), pending = ref(false)
let listVersion = 0, scroll = 0, retryTimer: ReturnType<typeof setInterval> | undefined
function scope() { const params = new URLSearchParams(); if (serverID.value) params.set('server_id', serverID.value); return params }
function failure(e: unknown) { error.value = e instanceof Error ? e.message : 'Player history unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function load(page = 1) {
  const version = ++listVersion; players.value = []; busy.value = true; error.value = ''; pending.value = false
  const params = scope(); params.set('q', query.value); params.set('page', String(page)); params.set('page_size', '50')
  for (const [k, v] of [['tag', tag.value], ['rank', rank.value], ['game', game.value], ['address', address.value.trim()], ['from', dayStart(from.value)], ['to', dayEnd(to.value)]] as const) if (v) params.set(k, String(v))
  try { const result = await api<Paged<Player>>(`/players?${params}`); if (version === listVersion) { data.value = result; players.value = result.items } }
  catch (e) { if (version === listVersion) { pending.value = e instanceof APIError && e.status === 503; failure(e) } }
  finally { if (version === listVersion) busy.value = false }
}
watch(serverID, () => { void load() })
// A search from elsewhere covers everything, so filters set here earlier do not hide results.
function apply() { if (props.text === undefined) return false; query.value = props.text; tag.value = rank.value = address.value = game.value = from.value = to.value = serverID.value = ''; return true }
watch(() => props.text, () => { if (apply()) void load() })
watch(() => props.servers, list => { if (serverID.value && !list.some(s => s.id === serverID.value)) serverID.value = '' })
onMounted(() => { apply(); void load(); void api<Tag[]>('/tags').then(v => { tags.value = v }).catch(() => {}); retryTimer = setInterval(() => { if (pending.value && !busy.value && !document.hidden) void load() }, 5000) })
// The search stays as it was while a profile is open.
function keepScroll() { scroll = window.scrollY }
onActivated(() => { window.scrollTo(0, scroll) })
onUnmounted(() => { listVersion++; clearInterval(retryTimer) })
const time = (at: number) => new Date(at).toLocaleString()
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="users" :size="24" /></span><div><h1>Player directory</h1><p class="muted">Profiles and aliases observed on servers you can view.</p></div></div>
  <p v-if="error" class="alert" :class="pending ? 'warning' : 'error'" role="alert">{{ error }}<span v-if="pending"> Retrying every five seconds.</span></p>
  <section class="panel">
    <label class="scope-filter">Server scope<select v-model="serverID"><option value="">All servers I can view</option><option v-for="server in servers" :key="server.id" :value="server.id">{{ server.name }}</option></select></label>
    <form class="table-toolbar" @submit.prevent="load()"><label class="search-label"><Icon name="search" :size="16" /><span class="sr-only">Search players</span><input v-model="query" type="search" placeholder="Search name, alias or GUID…" maxlength="128" /></label><button :disabled="busy">{{ busy ? 'Searching…' : 'Search / refresh' }}</button><span v-if="data" class="muted">{{ data.total.toLocaleString() }} {{ data.total === 1 ? 'player' : 'players' }}</span></form>
    <details class="more"><summary>More filters</summary><form class="fields" @submit.prevent="load()"><label>Rank<select v-model="rank"><option value="">Any rank</option><option v-for="r in rankOptions.filter(r => r.value)" :key="r.value" :value="String(r.value)">{{ r.name }}</option></select></label><label v-if="tags.length">Tag<select v-model="tag"><option value="">Any tag</option><option v-for="item in tags" :key="item.id" :value="item.id">{{ item.name }}</option></select></label><label v-if="games.length > 1">Game<select v-model="game"><option value="">Any game</option><option v-for="g in games" :key="g" :value="g">{{ g }}</option></select></label><label v-if="seesAddresses">IP address<input v-model="address" maxlength="45" placeholder="203.0.113." /></label><label>Seen from<input v-model="from" type="date" /></label><label>Seen until<input v-model="to" type="date" /></label><button class="primary" :disabled="busy">Search</button></form></details>
    <div class="table-container"><table v-stack><thead><tr><th>Player</th><th>Game identity</th><th>Identification</th><th>Observations</th><th>Last recorded</th></tr></thead><tbody @click="keepScroll"><tr v-for="player in players" :key="player.id"><td><a class="player-link" :href="adminURL({ page: 'players', playerID: player.id })">{{ cleanName(player.name) }}</a></td><td class="mono">{{ player.guid }}</td><td><span class="status-pill">{{ player.classification === 'bot-prefix' ? 'Bot GUID prefix' : 'Unverified' }}</span></td><td>{{ player.observations.toLocaleString() }}</td><td>{{ time(player.last_observed_at) }}</td></tr></tbody></table></div>
    <Pager v-if="data && players.length" :data="data" :busy="busy" what="players" @go="load" />
    <div v-if="!busy && !error && !players.length" class="empty-state"><Icon name="users" :size="30" /><h2>{{ query ? 'No matching players' : 'No players observed in this scope' }}</h2><p class="muted">{{ query ? 'Try another name, alias or GUID.' : 'An owner can assign server access and configure log collection.' }}</p></div>
    <p class="table-note">Names, aliases, counts and dates come only from this scope. Observations count records, not sessions or kills. Dates are collection times; historical imports do not establish when a player was online.</p>
  </section>
</template>
<style scoped>
.more{margin:-6px 0 20px}.more summary{cursor:pointer;font-size:13px;color:var(--accent)}.scope-filter{max-width:560px;margin-bottom:20px}.table-container{max-width:100%}
</style>
