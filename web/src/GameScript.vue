<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, APIError, type ScriptOverview } from './api'
import { checks } from './detections'
import Icon from './Icon.vue'
const emit = defineEmits<{ error: [error: unknown] }>()
const overview = ref<ScriptOverview>(), changed = ref(false), error = ref(''), notice = ref(''), busy = ref(false)
let alive = true
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'The game script settings are unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
// Unsaved choices stay as they are while the server states refresh.
async function load() {
  try {
    const v = await api<ScriptOverview>('/script-settings')
    if (!alive) return
    if (changed.value && overview.value) { overview.value.health = v.health; overview.value.live_health = v.live_health } else overview.value = v
  } catch (e) { fail(e) }
}
async function save() {
  if (!overview.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try { await api('/script-settings', { method: 'PUT', body: JSON.stringify(overview.value.settings) }); changed.value = false; notice.value = 'Game script settings saved.'; await load() } catch (e) { fail(e) } finally { busy.value = false }
}
function hide(id: string) { const v = overview.value?.settings.live[id]; if (v) v.public = false }
async function undo() { changed.value = false; await load() }
function state(id: string): { label: string; tone: string; text: string } {
  const v = overview.value?.health[id]
  if (overview.value?.shadow_mode) return { label: 'Not asked', tone: '', text: 'Shadow mode sends the script nothing. Whether it runs shows under 3D live match below.' }
  if (!v) return { label: 'Not checked yet', tone: '', text: 'HiveOps looks for the script once a minute.' }
  return v.error ? { label: 'Not working', tone: 'warning', text: v.error } : { label: 'Working', tone: 'success', text: `Last answer ${new Date(v.checked_at).toLocaleTimeString()}` }
}
function liveState(id: string): { label: string; tone: string; text: string } {
  const v = overview.value?.live_health[id]
  if (v?.read_at && Date.now() - v.read_at < 15000) return { label: 'Receiving', tone: 'success', text: 'The match arrives every second.' }
  if (v?.read_at) return { label: 'Paused', tone: 'warning', text: `Last part ${new Date(v.read_at).toLocaleTimeString()}. Nothing arrives while the server changes maps.` }
  return { label: 'Nothing yet', tone: '', text: v?.detail || 'Waiting for the first part of a match.' }
}
const timer = setInterval(() => { if (!document.hidden && !busy.value) void load() }, 5000)
onMounted(load)
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="code" :size="24" /></span><div><h1>Game script</h1><p class="muted">An optional file on the game server for teleporting, the live radar, cheat detection and the log delay.</p></div></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <p v-if="overview?.shadow_mode" class="alert warning">Shadow mode is on. HiveOps sends the script nothing, so teleporting, the plain live radar and the log delay are off. The 3D live match works, because HiveOps only reads it. The cheat checks run too, and only record.</p>
  <section class="panel"><h2>Install it</h2><ol><li>Copy <code>hiveops.gsc</code> from the HiveOps folder <code>game/iw4x/userraw/scripts/mp</code> to <code>userraw/scripts/mp</code> on the game server.</li><li>For cheat detection, add <code>set hiveops_hits "1"</code> to the server's configuration file.</li><li>For the 3D live match, also add <code>set hiveops_live "1"</code>.</li><li>Start a new map, then turn the script on below.</li></ol><p class="muted">The server also needs a live log source. Teleporting, the plain live radar and the log delay need RCON credentials with game control allowed as well; the 3D live match and cheat detection do not.</p></section>
  <form v-if="overview" @submit.prevent="save" @change="changed = true">
    <section class="panel"><h2>Servers</h2>
      <div v-for="server in overview.settings.servers" :key="server.server_id" class="server"><div class="name"><strong>{{ server.name }}</strong><template v-if="server.enabled && !changed"><span class="status-pill" :class="state(server.server_id).tone">{{ state(server.server_id).label }}</span><small class="muted">{{ state(server.server_id).text }}</small></template></div>
        <label class="check"><input v-model="server.enabled" type="checkbox" @change="server.detection = server.enabled && server.detection; server.enabled || hide(server.server_id)" /> The script is installed</label><label class="check"><input v-model="server.detection" type="checkbox" :disabled="!server.enabled" /> Look for cheating</label></div>
      <p v-if="!overview.settings.servers.length" class="muted">Register a server first.</p></section>
    <section class="panel"><h2>3D live match</h2><p class="muted">Staff who may see the live radar can always watch without a delay. Visitors see the match late, so that nobody can use it to find other players.</p>
      <div v-for="server in overview.settings.servers.filter(s => s.enabled && overview?.settings.live[s.server_id])" :key="server.server_id" class="server"><div class="name"><strong>{{ server.name }}</strong><template v-if="!changed"><span class="status-pill" :class="liveState(server.server_id).tone">{{ liveState(server.server_id).label }}</span><small class="muted">{{ liveState(server.server_id).text }}</small></template></div>
        <label class="check"><input v-model="overview.settings.live[server.server_id]!.public" type="checkbox" /> Show it on the public website</label><label class="check">Delay in seconds<input v-model.number="overview.settings.live[server.server_id]!.delay" class="delay" type="number" min="15" max="300" required /></label></div>
      <p v-if="!overview.settings.servers.some(s => s.enabled)" class="muted">Turn the script on for a server first.</p>
      <p class="muted">Visitors find it on the page of the server. The server and its player list must be published too; you can turn on all three where you edit the server. The maps, soldiers and weapons are drawn from your own game files. Run this once on the computer with HiveOps, with your own game folder:</p><p><code>hiveops --map-drawings "D:\Games\IW4x"</code></p></section>
    <section class="panel"><h2>When a player looks suspicious</h2>
      <label class="check"><input v-model="overview.settings.action" type="radio" value="record" /> Only list them under Cheat detection</label>
      <label class="check"><input v-model="overview.settings.action" type="radio" value="flag" /> Also flag them for the staff</label>
      <label class="check"><input v-model="overview.settings.action" type="radio" value="ban" /> Flag them, and ban very suspicious ones permanently</label>
      <p v-if="overview.settings.action === 'ban'" class="alert warning">These checks can be wrong. Use the other choices first and see whom they pick on your servers before letting HiveOps ban on its own.</p>
      <p class="muted">Players ranked Trusted or higher are only ever listed.</p></section>
    <section class="panel"><h2>Checks</h2><p class="muted">The checks and their limits come from IW4MAdmin.</p>
      <label v-for="item in checks" :key="item.id" class="check top"><input v-model="overview.settings.checks[item.id]" type="checkbox" /><span>{{ item.name }}<small class="muted">{{ item.text }}</small></span></label></section>
    <div class="form-actions"><button v-if="changed" type="button" :disabled="busy" @click="undo">Undo changes</button><button class="primary" :disabled="busy || !changed">Save</button></div>
  </form>
</template>
<style scoped>
.panel{margin-top:20px;min-width:0}ol{list-style:decimal;padding-left:20px;margin:12px 0}ol li{margin:8px 0;overflow-wrap:anywhere}code{overflow-wrap:anywhere}.server{display:flex;flex-wrap:wrap;gap:4px 24px;align-items:center;border-top:1px solid var(--border);padding:12px 0}.name{flex:1 1 240px;min-width:0}.name .status-pill{margin-left:10px}.check{display:flex;align-items:center;gap:10px;margin:10px 0}.check.top{align-items:flex-start}input[type="checkbox"],input[type="radio"]{width:18px;height:18px;margin:0;padding:0;flex:none;accent-color:var(--accent)}.delay{width:86px}small{display:block;margin-top:4px;font-size:12px}.form-actions{margin-top:20px}
</style>
