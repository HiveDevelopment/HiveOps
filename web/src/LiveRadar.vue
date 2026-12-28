<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, APIError, type GameServer, type Radar } from './api'
import { amount } from './detections'
import { cleanName } from './events'
import { formatMap } from './maps'
import { heading, project, radarSize, teamNames, weaponName, widen, type Extent } from './radar'
import Icon from './Icon.vue'
import { adminURL } from './adminRoutes'
import { mayOpenProfiles } from './links'
const LiveMatch = defineAsyncComponent(() => import('./LiveMatch.vue'))
const props = defineProps<{ part?: string; role: string; servers: GameServer[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const linked = mayOpenProfiles()
const ready = ref<string[]>(), chosen = ref(''), radar = ref<Radar>(), extent = ref<Extent>(), picture = ref(''), error = ref(''), selected = ref(-1)
const choices = computed(() => props.servers.filter(s => ready.value?.includes(s.id)))
let alive = true, version = 0, loading = false
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'The live radar is unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function list() { try { const v = await api<string[]>('/radar'); if (alive) ready.value = v } catch (e) { fail(e) } }
async function load() {
  if (!chosen.value || loading || props.part) return
  const current = version
  loading = true
  try {
    const v = await api<Radar>(`/servers/${encodeURIComponent(chosen.value)}/radar`)
    if (!alive || current !== version) return
    if (v.map !== radar.value?.map) { extent.value = undefined; void look(v.map) }
    extent.value = widen(extent.value, v.players); radar.value = v; error.value = ''
  } catch (e) { if (current === version) fail(e) } finally { loading = false }
}
// The picture is optional, so a missing one is not an error.
async function look(map: string) {
  picture.value = ''
  if (!map || !radar.value && !chosen.value) return
  const url = `/api/radar/maps/${encodeURIComponent(map)}`, image = new Image()
  image.onload = () => { if (alive && radar.value?.map === map) picture.value = url }
  image.src = url
}
watch(choices, v => { if (!v.some(s => s.id === chosen.value)) chosen.value = v[0]?.id || '' })
watch(() => props.part, () => void load())
watch(chosen, () => { version++; loading = false; radar.value = undefined; extent.value = undefined; picture.value = ''; selected.value = -1; void load() })
// Without known edges a picture could not be lined up with the players.
const area = computed(() => radar.value?.area || null), shown = computed(() => picture.value && area.value ? picture.value : '')
const dots = computed(() => (radar.value?.players || []).filter(p => p.alive && p.team !== 'spectator').map(p => ({ ...p, ...project(p.x, p.y, area.value, extent.value), turn: heading(p, area.value, extent.value) })))
const teams = computed(() => ['allies', 'axis', 'none', 'spectator'].map(id => ({ id, name: teamNames[id], players: (radar.value?.players || []).filter(p => p.team === id).sort((a, b) => b.score - a.score) })).filter(t => t.players.length))
const status = computed(() => {
  const v = radar.value
  if (!v) return 'Loading…'
  if (v.state === 'live') return `Updated ${new Date(v.updated_at).toLocaleTimeString()}`
  if (v.state === 'stale') return `No new positions since ${new Date(v.updated_at).toLocaleTimeString()}`
  return v.detail || 'Waiting for the game script to send positions.'
})
const timer = setInterval(() => { if (!document.hidden) void load() }, 2000)
onMounted(list)
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="radar" :size="24" /></span><div><h1>Live radar</h1><p class="muted">Where players are on the map. Positions are never stored.</p></div><label v-if="choices.length > 1" class="heading-action picker">Server<select v-model="chosen"><option v-for="server in choices" :key="server.id" :value="server.id">{{ server.name }}</option></select></label></div>
  <nav class="tabs" aria-label="Live radar views"><a :href="adminURL({ page: 'radar' })" :aria-current="part ? undefined : 'page'">Map</a><a :href="adminURL({ page: 'radar', part: 'match' })" :aria-current="part ? 'page' : undefined">3D view</a></nav>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p>
  <section v-if="ready && !choices.length" class="panel"><h2>No server has a radar yet</h2><p class="muted">The radar needs the HiveOps game script on the game server. {{ role === 'owner' ? 'Install it, then turn it on under Game script.' : 'An owner can turn it on.' }}</p></section>
  <LiveMatch v-else-if="chosen && part" class="three" :server="chosen" :name="choices.find(s => s.id === chosen)?.name" :profile="id => linked ? adminURL({ page: 'players', playerID: id }) : ''" @error="emit('error', $event)" />
  <div v-else-if="chosen" class="layout">
    <section class="panel map"><div class="title"><h2>{{ radar?.map ? formatMap(radar.map) : 'Map' }}</h2><span class="muted" role="status">{{ status }}</span></div>
      <svg :viewBox="`0 0 ${radarSize} ${radarSize}`" role="img" :aria-label="`${dots.length} living players on the map`">
        <image v-if="shown" :href="shown" :width="radarSize" :height="radarSize" preserveAspectRatio="none" />
        <g v-else class="grid"><path v-for="n in 7" :key="n" :d="`M${n * 128} 0V1024M0 ${n * 128}H1024`" /></g>
        <g v-for="p in dots" :key="p.slot" class="dot" :class="[p.team, { chosen: selected === p.slot, old: radar?.state !== 'live' }]" :style="{ transform: `translate(${p.left}px, ${p.top}px)` }" @click="selected = selected === p.slot ? -1 : p.slot">
          <path class="view" d="M0 0-22-58H22Z" :transform="`rotate(${p.turn})`" /><circle r="13" /><text y="-24">{{ cleanName(p.name) }}</text></g>
      </svg>
      <p v-if="radar?.map && !shown" class="muted small">{{ area ? 'No overhead picture is installed for this map.' : 'The edges of this map are not known, so the grid grows as players move around.' }}</p></section>
    <section class="panel players"><h2>Players</h2>
      <div v-for="team in teams" :key="team.id" class="team"><h3><span class="swatch" :class="team.id"></span>{{ team.name }}</h3>
        <template v-for="p in team.players" :key="p.slot"><button class="player" :class="{ chosen: selected === p.slot, dead: !p.alive }" :aria-pressed="selected === p.slot" @click="selected = selected === p.slot ? -1 : p.slot"><strong>{{ cleanName(p.name) }}{{ p.bot ? ' · Bot' : '' }}</strong><span>{{ amount(p.kills, 'kill') }} · {{ amount(p.deaths, 'death') }}</span><small class="muted">{{ team.id === 'spectator' ? '' : p.alive ? weaponName(p.weapon) || 'No weapon' : 'Dead' }}</small></button><a v-if="selected === p.slot && p.player_id && linked" class="link open-profile" :href="adminURL({ page: 'players', playerID: p.player_id })">Open profile</a></template></div>
      <p v-if="!teams.length" class="muted">Nobody to show.</p></section>
  </div>
</template>
<style scoped>
.three{margin-top:20px}.picker{display:grid;gap:4px;min-width:180px;font-size:12px}.layout{display:grid;grid-template-columns:minmax(0,1fr) 300px;gap:20px;margin-top:20px;align-items:start}.panel{margin:0;min-width:0}section.panel:only-of-type{margin-top:20px}.title{display:flex;flex-wrap:wrap;justify-content:space-between;align-items:baseline;gap:8px;margin-bottom:14px}
svg{display:block;width:100%;max-height:76vh;aspect-ratio:1;background:var(--bg);border:1px solid var(--border);border-radius:10px}.grid path{stroke:var(--border);stroke-width:2;fill:none}
.dot{cursor:pointer;color:var(--muted);transition:transform 2s linear}.allies{--team:#3b9ce8;color:var(--team)}.axis{--team:#ef6a5b;color:var(--team)}.dot circle{fill:currentColor;stroke:#fff;stroke-width:3}.dot .view{fill:currentColor;opacity:.35}.dot text{fill:var(--text);stroke:var(--bg);stroke-width:6px;paint-order:stroke;font-size:24px;font-weight:600;text-anchor:middle}.dot.chosen circle{stroke:var(--accent);stroke-width:8}.dot.old{opacity:.45}
.team{margin-top:14px}.team h3{display:flex;align-items:center;gap:8px;margin:0 0 6px;font-size:13px}.swatch{width:10px;height:10px;border-radius:50%;background:currentColor;flex:none}.player{display:grid;grid-template-columns:minmax(0,1fr);justify-items:start;gap:2px;width:100%;padding:8px 10px;margin-top:6px;text-align:left;font-size:12px}.player strong{overflow-wrap:anywhere;font-size:13px}.player.chosen{border-color:var(--accent)}.player.dead{opacity:.6}.open-profile{display:inline-block;margin:6px 0 2px 10px;font-size:12px;font-weight:600}.small{font-size:12px;margin:12px 0 0}
@media(max-width:1000px){.layout{grid-template-columns:minmax(0,1fr)}.dot text{font-size:32px}}
@media(prefers-reduced-motion:reduce){.dot{transition:none}}
</style>
