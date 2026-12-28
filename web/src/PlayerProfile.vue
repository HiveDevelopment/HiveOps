<script setup lang="ts">
import { openAddress } from './address'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, APIError, type GameServer, type Penalty, type PenaltyPage, type PlayerProfile, type SessionPage } from './api'
import { adminURL, type ProfileTab } from './adminRoutes'
import { cleanName } from './events'
import { formatMap } from './maps'
import { allowedKinds, penaltyLabels, penaltyStatus } from './penalties'
import { bansOn, moderates } from './protection'
import { sessionDuration } from './sessionTime'
import Avatar from './Avatar.vue'
import ChatSearch from './ChatSearch.vue'
import Icon from './Icon.vue'
import Penalties from './Penalties.vue'
import PlayerConnections from './PlayerConnections.vue'
import PlayerNotes from './PlayerNotes.vue'
import PlayerSessions from './PlayerSessions.vue'
import StatsPage from './StatsPage.vue'
import PlayerTags from './PlayerTags.vue'
const props = defineProps<{ playerID: string; tab?: ProfileTab; part?: string; servers: GameServer[]; role: string; permissions: string[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const may = (permission: string) => props.permissions.includes(permission)
const profile = ref<PlayerProfile>(), recent = ref<PenaltyPage>(), active = ref<PenaltyPage>(), sessions = ref<SessionPage>(), error = ref(''), adding = ref(false), copied = ref(false)
let alive = true, polling = false
const url = (tab?: ProfileTab) => adminURL({ page: 'players', playerID: props.playerID, tab })
const seenOn = computed(() => props.servers.filter(s => profile.value?.servers.some(v => v.server_id === s.id)))
const tabs = computed(() => ([
  { id: undefined, label: 'Overview', show: true },
  { id: 'stats', label: 'Statistics', show: true },
  { id: 'penalties', label: 'Penalties', show: may('penalties.read'), count: recent.value?.total },
  { id: 'notes', label: 'Staff notes', show: may('notes.read') && moderates(props.role, props.servers).length > 0 },
  { id: 'chat', label: 'Chat', show: may('chat.read') },
  { id: 'sessions', label: 'Sessions', show: may('players.sessions'), count: sessions.value?.total },
  { id: 'addresses', label: 'IP addresses', show: may('players.addresses') && bansOn(props.role, props.servers).length > 0 },
] as { id?: ProfileTab; label: string; show: boolean; count?: number }[]).filter(t => t.show))
const current = computed(() => tabs.value.some(t => t.id === props.tab) ? props.tab : undefined)
const canPenalise = computed(() => may('penalties.read') && (props.role === 'owner' || seenOn.value.some(s => allowedKinds(props.role, s).length)))
const online = computed(() => sessions.value?.items.find(s => s.state === 'observed'))
const measured = computed(() => sessions.value?.servers.filter(s => s.seconds !== null) || [])
const playtime = computed(() => measured.value.length ? sessionDuration(measured.value.reduce((n, s) => n + (s.seconds || 0), 0)) : 'Not measured')
const where = (p: Penalty) => p.all_servers ? 'All servers' : p.server_name || 'Removed server'
const time = (at: number) => new Date(at).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })
const day = (at: number) => new Date(at).toLocaleDateString([], { dateStyle: 'medium' })
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'This profile is unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
// Somebody known only from IW4MAdmin has a profile but no sessions here.
function notSeen(e: unknown): undefined { if (!(e instanceof APIError && e.status === 404)) throw e }
async function load() {
  if (polling) return
  polling = true
  const player = encodeURIComponent(props.playerID)
  try {
    const [who, all, now, seen] = await Promise.all([
      api<PlayerProfile>(`/players/${player}`),
      may('penalties.read') ? api<PenaltyPage>(`/penalties?player_id=${player}&page=1&page_size=5`) : undefined,
      may('penalties.read') ? api<PenaltyPage>(`/penalties?player_id=${player}&page=1&page_size=25&active=true`) : undefined,
      may('players.sessions') ? api<SessionPage>(`/player-sessions?player_id=${player}&page=1&page_size=5`).catch(notSeen) : undefined,
    ])
    if (!alive) return
    profile.value = who; recent.value = all; active.value = now; sessions.value = seen; error.value = ''
  } catch (e) {
    // Withdrawn access clears the page. A failed refresh keeps it, with any penalty being written.
    if (alive && e instanceof APIError && [401, 403, 404].includes(e.status)) { profile.value = undefined; recent.value = active.value = undefined; sessions.value = undefined }
    fail(e)
  } finally { polling = false }
}
function penalise() { adding.value = true; openAddress(url('penalties')) }
const canCopy = !!navigator.clipboard
async function copy() { try { await navigator.clipboard.writeText(profile.value!.player.guid); copied.value = true; setTimeout(() => { copied.value = false }, 2000) } catch { /* The identity stays selectable. */ } }
const timer = setInterval(() => { if (!document.hidden) void load() }, 10000)
onMounted(() => { window.scrollTo(0, 0); void load() })
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <a class="back" :href="adminURL({ page: 'players' })">← Player directory</a>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p>
  <p v-else-if="!profile" class="muted" role="status">Loading profile…</p>
  <template v-if="profile">
    <header class="panel summary">
      <div class="identity">
        <Avatar :player="profile.player.id" :name="cleanName(profile.player.name)" :known="profile.has_picture" />
        <div class="who">
          <div class="name"><h1>{{ cleanName(profile.player.name) }}</h1><span v-if="online" class="status-pill success">On {{ online.server_name }}</span><span v-for="p in active?.items" :key="p.id" class="status-pill danger">{{ p.kind === 'flag' ? 'Flagged' : penaltyLabels[p.kind] }}</span><span v-if="profile.player.classification === 'bot-prefix'" class="status-pill">Bot GUID prefix</span></div>
          <p class="muted ids"><span v-if="profile.rank_name">{{ profile.rank_name }}</span><span>{{ profile.player.game.toUpperCase() }}</span><span class="mono">{{ profile.player.guid }}</span><button v-if="canCopy" class="text-button copy" @click="copy">{{ copied ? 'Copied' : 'Copy GUID' }}</button></p>
          <PlayerTags :player-i-d="profile.player.id" :tags="profile.tags" :can-tag="may('players.tag')" @error="fail" />
        </div>
        <button v-if="canPenalise" class="primary act" @click="penalise">Penalise</button>
      </div>
      <dl class="facts">
        <div v-if="sessions"><dt>Playtime</dt><dd>{{ playtime }}</dd></div>
        <div v-if="recent"><dt>Penalties</dt><dd>{{ recent.total.toLocaleString() }}<small v-if="active?.total" class="danger-text"> {{ active.total }} active</small></dd></div>
        <div><dt>First seen</dt><dd>{{ day(profile.player.first_observed_at) }}</dd></div>
        <div><dt>Last seen</dt><dd>{{ time(profile.player.last_observed_at) }}</dd></div>
      </dl>
    </header>
    <nav class="tabs" aria-label="Profile sections"><a v-for="item in tabs" :key="item.label" :href="url(item.id)" :aria-current="item.id === current ? 'page' : undefined">{{ item.label }}<small v-if="item.count">{{ item.count.toLocaleString() }}</small></a></nav>
    <div v-if="!current" class="overview">
      <div>
        <section v-if="recent" class="panel"><div class="panel-heading"><h2>Recent penalties</h2><a v-if="recent.total" :href="url('penalties')">View all</a></div>
          <ul v-if="recent.items.length" class="rows"><li v-for="p in recent.items" :key="p.id"><div><strong>{{ penaltyLabels[p.kind] }}</strong><p>{{ p.reason }}</p><small class="muted">{{ where(p) }} · by {{ p.actor_name }} · {{ time(p.created_at) }}</small></div><span class="status-pill" :class="{ danger: p.active }">{{ penaltyStatus(p) }}</span></li></ul>
          <p v-else class="muted">No penalties recorded.</p></section>
        <section v-if="sessions" class="panel"><div class="panel-heading"><h2>Recent sessions</h2><a v-if="sessions.total" :href="url('sessions')">View all</a></div>
          <ul v-if="sessions.items.length" class="rows"><li v-for="s in sessions.items" :key="s.id"><div><strong>{{ s.server_name }}</strong><small class="muted">{{ time(s.started_at) }}<template v-if="s.current_map"> · {{ formatMap(s.current_map) }}</template></small></div><span v-if="s.state === 'observed'" class="status-pill success">Online</span><span v-else class="muted">{{ s.start_kind === 'quit_only' ? 'Not measured' : sessionDuration(s.duration_seconds) }}</span></li></ul>
          <p v-else class="muted">No sessions recorded.</p></section>
        <p v-if="!recent && !sessions" class="panel muted">Your account cannot see this player's penalties or sessions.</p>
      </div>
      <div>
        <section class="panel"><h2>Names used</h2><ul class="rows scroll"><li v-for="a in profile.aliases" :key="a.name"><strong>{{ cleanName(a.name) }}</strong><small class="muted">Last seen {{ day(a.last_observed_at) }}</small></li></ul><p v-if="profile.aliases_limited" class="muted">Showing the latest 100.</p></section>
        <section class="panel"><h2>Servers</h2><ul class="rows scroll"><li v-for="s in profile.servers" :key="s.server_id"><div><strong>{{ s.server_name }}</strong><small v-if="cleanName(s.name) !== cleanName(profile.player.name)" class="muted">As {{ cleanName(s.name) }}</small></div><small class="muted">Last seen {{ day(s.last_observed_at) }}</small></li></ul><p v-if="!profile.servers.length" class="muted">Not seen on a server here. Known from IW4MAdmin.</p><p v-if="profile.servers_limited" class="muted">Showing the latest 1,000.</p></section>
        <p class="muted note">Only servers you can view are included. Dates are when HiveOps read the game log.</p>
      </div>
    </div>
    <StatsPage v-else-if="current === 'stats'" :player="playerID" :part="part" @error="emit('error', $event)" />
    <Penalties v-else-if="current === 'penalties'" :chat="may('chat.read')" :role="role" :servers="seenOn" :player="{ id: profile.player.id, name: profile.player.name }" :adding="adding" @open="adding = true" @closed="adding = false" @changed="load" @error="emit('error', $event)" />
    <PlayerNotes v-else-if="current === 'notes'" :player-i-d="playerID" :role="role" :servers="seenOn" @error="emit('error', $event)" />
    <ChatSearch v-else-if="current === 'chat'" :player="playerID" :servers="seenOn" @error="emit('error', $event)" />
    <PlayerSessions v-else-if="current === 'sessions'" :player-i-d="playerID" @error="emit('error', $event)" />
    <PlayerConnections v-else-if="current === 'addresses'" :player-i-d="playerID" :role="role" :servers="seenOn" @error="emit('error', $event)" />
  </template>
</template>
<style scoped>
a:not(.tabs a){color:var(--accent);text-decoration:none;font-size:13px}a:not(.tabs a):hover{text-decoration:underline}a:not(.tabs a):focus-visible{outline:2px solid var(--accent);outline-offset:3px;border-radius:4px}.back{display:inline-block;margin-bottom:16px}
.summary{padding:0}.identity{display:flex;align-items:flex-start;gap:18px;padding:24px}.who{flex:1;min-width:0}.name{display:flex;flex-wrap:wrap;align-items:center;gap:8px 10px}.name h1{font-size:26px;margin:0 4px 0 0;overflow-wrap:anywhere}.ids{display:flex;flex-wrap:wrap;align-items:center;gap:2px 14px;margin-top:6px}.ids .mono{overflow-wrap:anywhere}.copy{padding:2px 6px;font-size:12px}.act{flex:none}
.facts{display:grid;grid-template-columns:repeat(auto-fit,minmax(150px,1fr));margin:0;border-top:1px solid var(--border)}.facts>div{padding:14px 24px}.facts dt{color:var(--muted);font-size:12px}.facts dd{margin:4px 0 0;font-size:15px;font-weight:600}.danger-text{color:var(--danger);font-size:12px;margin-left:4px}
.overview{display:grid;grid-template-columns:minmax(0,1.7fr) minmax(0,1fr);gap:20px;align-items:start}.panel-heading{margin-bottom:10px}
.rows{list-style:none;margin:0;padding:0}.rows li{display:flex;align-items:center;justify-content:space-between;gap:14px;padding:12px 0;border-top:1px solid var(--border);font-size:13px}.rows li:first-child{border-top:0}.rows li:last-child{padding-bottom:0}.rows li>:first-child{min-width:0;overflow-wrap:anywhere}.rows li>:last-child:not(:first-child){flex:none}.rows small{display:block;font-size:12px;margin-top:3px}.rows p{margin-top:2px}.scroll{max-height:290px;overflow-y:auto}.note{font-size:12px}
@media(max-width:1000px){.overview{grid-template-columns:minmax(0,1fr);gap:0}}
@media(max-width:600px){.identity{flex-wrap:wrap;padding:18px;gap:14px}.identity .who{flex-basis:calc(100% - 90px)}.act{width:100%}.facts{grid-template-columns:1fr 1fr}.facts>div{padding:12px 18px}}
</style>
