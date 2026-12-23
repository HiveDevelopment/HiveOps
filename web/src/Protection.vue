<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, APIError, type AddressBan, type Exemption, type GameServer, type Paged, type ProtectionEvent, type ProtectionOverview } from './api'
import { ruleLines } from './chat'
import { bansOn, eventState, exemptionNames, ruleNames } from './protection'
import Icon from './Icon.vue'
import PlayerName from './PlayerName.vue'
const props = defineProps<{ role: string; servers: GameServer[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const owner = computed(() => props.role === 'owner'), targets = computed(() => bansOn(props.role, props.servers))
const events = ref<Paged<ProtectionEvent> & { shadow_mode: boolean }>(), page = ref(1), scope = ref('')
const bans = ref<AddressBan[]>([]), exemptions = ref<Exemption[]>([]), overview = ref<ProtectionOverview>(), editing = ref(false), blocked = ref(''), words = ref('')
const all = '*', network = ref(''), reason = ref(''), target = ref(''), confirming = ref(false), lifting = ref('')
const error = ref(''), notice = ref(''), busy = ref(false)
let alive = true, version = 0
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'Protection unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function loadEvents() {
  const current = ++version, params = new URLSearchParams({ page: String(page.value), page_size: '25' })
  if (scope.value) params.set('server_id', scope.value)
  try { const result = await api<Paged<ProtectionEvent> & { shadow_mode: boolean }>(`/protection/events?${params}`); if (alive && current === version) events.value = result }
  catch (e) { if (current === version) fail(e) }
}
async function loadLists() {
  if (!targets.value.length && !owner.value) return
  try { const [a, b] = await Promise.all([api<AddressBan[]>('/address-bans'), api<Exemption[]>('/exemptions')]); if (alive) { bans.value = a; exemptions.value = b } } catch (e) { fail(e) }
}
async function loadOverview() { if (!owner.value || editing.value) return; try { const result = await api<ProtectionOverview>('/protection/settings'); if (alive && !editing.value) overview.value = result } catch (e) { fail(e) } }
async function run(action: () => Promise<unknown>, done: string) {
  busy.value = true; error.value = ''; notice.value = ''
  try { await action(); notice.value = done; await Promise.all([loadLists(), loadOverview()]); return true } catch (e) { fail(e); return false } finally { busy.value = false }
}
async function edit() { await loadOverview(); if (!overview.value) return; blocked.value = overview.value.settings.names.blocked.join('\n'); words.value = overview.value.settings.language.words.join('\n'); notice.value = ''; editing.value = true }
async function save() {
  const v = overview.value?.settings; if (!v) return
  const body = { ...v, names: { ...v.names, blocked: ruleLines(blocked.value) }, language: { ...v.language, words: ruleLines(words.value) } }
  if (await run(() => api('/protection/settings', { method: 'PUT', body: JSON.stringify(body) }), 'Protection settings saved.')) { editing.value = false; await loadOverview() }
}
async function cancel() { editing.value = false; await loadOverview() }
async function addBan() {
  if (!confirming.value) { confirming.value = true; return }
  if (await run(() => api('/address-bans', { method: 'POST', body: JSON.stringify({ server_id: target.value === all ? '' : target.value, all_servers: target.value === all, network: network.value, reason: reason.value }) }), 'Address range banned.')) { network.value = ''; reason.value = '' }
  confirming.value = false
}
async function lift(id: string) { await run(() => api(`/address-bans/${encodeURIComponent(id)}/lift`, { method: 'POST' }), 'Range ban lifted.'); lifting.value = '' }
const removeExemption = (v: Exemption) => run(() => api(`/players/${encodeURIComponent(v.player_id)}/exemptions`, { method: 'PUT', body: JSON.stringify({ server_id: v.server_id, all_servers: v.all_servers, kind: v.kind, exempt: false }) }), 'Exception removed.')
function changePage(value: number) { page.value = value; void loadEvents() }
watch(targets, list => { if (target.value !== all && !list.some(s => s.id === target.value)) target.value = list.length === 1 ? list[0]!.id : '' }, { immediate: true })
watch([network, reason, target], () => { confirming.value = false })
const time = (at: number) => new Date(at).toLocaleString()
const on = computed(() => { const v = overview.value?.settings; if (!v) return []; return [v.addresses.record && 'address history', v.evasion.enabled && 'ban evasion', v.names.enabled && 'names', v.language.enabled && 'word filter', v.vpn !== 'off' && 'VPN blocking', v.announce_bans && 'ban announcements'].filter(Boolean) })
const timer = setInterval(() => { if (!document.hidden && !busy.value) { void loadEvents(); void loadOverview() } }, 5000)
onMounted(() => { void loadEvents(); void loadLists(); void loadOverview() })
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="shield" :size="24" /></span><div><h1>Protection</h1><p class="muted">Automatic checks on names, addresses and language when players join and chat.</p></div><button v-if="owner" class="heading-action" :class="{ primary: !editing }" :disabled="busy" @click="editing ? cancel() : edit()">{{ editing ? 'Close settings' : 'Change settings' }}</button></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <p v-if="events?.shadow_mode" class="alert warning">Shadow mode is on. HiveOps records what it would have done, but removes nobody and sends no messages.</p>

  <form v-if="editing && overview" class="settings" @submit.prevent="save">
    <section class="panel"><h2>Servers</h2><p class="muted">A server needs a live log source and saved RCON credentials. HiveOps then reads its player list every 30 seconds while somebody is connected. Players ranked Trusted or higher are never removed by these checks.</p>
      <div v-for="server in overview.settings.servers" :key="server.server_id" class="server-row"><label class="check"><input v-model="server.enabled" type="checkbox" /> <strong>{{ server.name }}</strong></label><label>Slots kept free for Trusted players and staff<input v-model.number="server.reserved_slots" type="number" min="0" max="32" required /></label></div>
      <p v-if="!overview.settings.servers.length" class="muted">Register a server first.</p></section>
    <section class="panel"><h2>IP addresses</h2><p class="muted">Addresses are personal data. They stay in the HiveOps database and its backups, and are deleted after the time you set.</p>
      <label class="check"><input v-model="overview.settings.addresses.record" type="checkbox" /> Keep a history of player addresses</label>
      <label class="check"><input v-model="overview.settings.evasion.enabled" type="checkbox" :disabled="!overview.settings.addresses.record && !overview.settings.evasion.enabled" /> Remove players who share an address with a banned player</label>
      <div class="fields"><label>Delete addresses after this many days<input v-model.number="overview.settings.addresses.keep_days" type="number" min="1" max="730" required /></label><label>Match a banned player's addresses from the last days<input v-model.number="overview.settings.evasion.match_days" type="number" min="1" max="730" required /></label></div>
      <p class="muted">{{ overview.country_file_loaded ? 'Countries are looked up in your local file.' : 'To show countries, set HIVEOPS_COUNTRY_DATABASE_FILE to a MaxMind-format file and restart HiveOps.' }}</p></section>
    <section class="panel"><h2>VPNs and proxies</h2>
      <label class="check"><input v-model="overview.settings.vpn" type="radio" value="off" /> Allow them</label>
      <label class="check"><input v-model="overview.settings.vpn" type="radio" value="list" :disabled="!overview.vpn_list_loaded" /> Block addresses in my own list file{{ overview.vpn_list_loaded ? '' : ' (set HIVEOPS_VPN_RANGES_FILE first)' }}</label>
      <label class="check"><input v-model="overview.settings.vpn" type="radio" value="xdefcon" /> Ask the xDefcon service</label>
      <p v-if="overview.settings.vpn === 'xdefcon'" class="alert warning">HiveOps will send the IP address of each joining player to api.xdefcon.com, a service outside your control, also in shadow mode. It is free for up to 150 requests an hour, so HiveOps sends at most 140 and checks the remaining players later. If it does not answer, the player is let in.</p></section>
    <section class="panel"><h2>Names</h2>
      <label class="check"><input v-model="overview.settings.names.enabled" type="checkbox" /> Remove players with a blocked, too short or unreadable name</label>
      <div v-if="overview.settings.names.enabled" class="fields"><label>Shortest name, spaces not counted<input v-model.number="overview.settings.names.min_length" type="number" min="1" max="15" required /></label><label class="wide">Blocked names, one per line. Part of a name is enough to match.<textarea v-model="blocked" rows="5"></textarea></label></div></section>
    <section class="panel"><h2>Word filter</h2>
      <label class="check"><input v-model="overview.settings.language.enabled" type="checkbox" /> Warn, then kick players who use filtered words in chat</label>
      <template v-if="overview.settings.language.enabled"><label class="check"><input v-model="overview.settings.language.names" type="checkbox" /> Also remove players with a filtered word in their name</label><div class="fields"><label>Warnings before a kick<input v-model.number="overview.settings.language.warnings" type="number" min="0" max="3" required /></label><label class="wide">Filtered words, one per line. Regular expressions work too.<textarea v-model="words" rows="5"></textarea></label></div></template></section>
    <section class="panel"><h2>Ban announcements</h2>
      <label class="check"><input v-model="overview.settings.announce_bans" type="checkbox" /> Tell every server when somebody is permanently banned</label>
      <div class="form-actions"><button type="button" :disabled="busy" @click="cancel">Cancel</button><button class="primary" :disabled="busy">{{ busy ? 'Saving…' : 'Save settings' }}</button></div></section>
  </form>
  <section v-else-if="owner && overview" class="panel"><h2>What is on</h2>
    <p>{{ on.length ? `On: ${on.join(', ')}.` : 'Every check is off.' }}</p>
    <ul><li v-for="server in overview.settings.servers" :key="server.server_id"><strong>{{ server.name }}</strong><span v-if="!server.enabled" class="muted">Not checked</span><span v-else-if="overview.health[server.server_id]?.error" class="error-text">{{ overview.health[server.server_id]!.error }}</span><span v-else class="muted">{{ overview.health[server.server_id] ? `Last checked ${time(overview.health[server.server_id]!.checked_at)}` : 'Waiting for the first check' }}{{ server.reserved_slots ? ` · ${server.reserved_slots} reserved` : '' }}</span></li></ul></section>

  <section class="panel"><div class="panel-heading"><div><h2>What happened</h2><p class="muted">Each time a check matched a player.</p></div><label>Server<select v-model="scope" @change="changePage(1)"><option value="">All servers I moderate</option><option v-for="server in servers" :key="server.id" :value="server.id">{{ server.name }}</option></select></label></div>
    <div v-if="events?.items.length" class="table-container"><table v-stack><thead><tr><th>Player</th><th>Check</th><th>Result</th><th>Server</th><th>Date</th></tr></thead><tbody><tr v-for="item in events.items" :key="item.id"><td><PlayerName :id="item.player_id" :name="item.name" /></td><td class="wrap">{{ ruleNames[item.rule] || item.rule }}<small class="muted">{{ item.detail }}</small></td><td><span class="status-pill" :class="eventState(item.state).tone">{{ eventState(item.state).label }}</span></td><td>{{ item.server_name || 'Removed server' }}</td><td>{{ time(item.created_at) }}</td></tr></tbody></table></div>
    <p v-else-if="events" class="muted">Nothing recorded.</p>
    <nav v-if="events && events.total_pages > 1" class="pages" aria-label="Protection record pages"><span class="muted">Page {{ page }} of {{ events.total_pages }}</span><button :disabled="page <= 1" @click="changePage(page - 1)">Previous</button><button :disabled="!events.has_next" @click="changePage(page + 1)">Next</button></nav></section>

  <template v-if="targets.length || owner">
    <section class="panel"><h2>Banned address ranges</h2><p class="muted">A range can cover many unrelated people. Ban as few addresses as you can.</p>
      <form @submit.prevent="addBan"><div class="fields"><label>Where<select v-model="target" required><option value="" disabled>Choose a server</option><option v-for="server in targets" :key="server.id" :value="server.id">{{ server.name }}</option><option v-if="owner" :value="all">All servers</option></select></label><label>Address or range<input v-model="network" required maxlength="18" placeholder="203.0.113.0/24" autocomplete="off" /></label><label>Reason, seen by staff only<input v-model="reason" required maxlength="200" autocomplete="off" /></label></div><div class="form-actions"><span v-if="confirming" role="status">Ban {{ network }} from {{ target === all ? 'all servers' : servers.find(s => s.id === target)?.name }}?</span><button v-if="confirming" type="button" @click="confirming = false">Cancel</button><button class="primary" :disabled="busy || !target">{{ confirming ? 'Confirm' : 'Continue' }}</button></div></form>
      <div v-if="bans.length" class="table-container"><table v-stack><thead><tr><th>Range</th><th>Where</th><th>Reason</th><th>By</th><th>Date</th><th></th></tr></thead><tbody><tr v-for="item in bans" :key="item.id"><td class="mono">{{ item.network }}</td><td>{{ item.all_servers ? 'All servers' : item.server_name || 'Removed server' }}</td><td class="wrap">{{ item.reason }}</td><td>{{ item.actor_name }}</td><td>{{ time(item.created_at) }}</td><td><template v-if="lifting === item.id"><button class="text-button" :disabled="busy" @click="lift(item.id)">Lift ban</button><button class="text-button" @click="lifting = ''">Keep</button></template><button v-else-if="item.can_lift" class="text-button" @click="lifting = item.id">Lift</button></td></tr></tbody></table></div><p v-else class="muted">No ranges are banned.</p></section>
    <section class="panel"><h2>Exceptions</h2><p class="muted">Add these from a player's profile or the Cheat detection page.</p>
      <div v-if="exemptions.length" class="table-container"><table v-stack><thead><tr><th>Player</th><th>Exception</th><th>Where</th><th>By</th><th></th></tr></thead><tbody><tr v-for="item in exemptions" :key="item.player_id + item.kind + item.server_id"><td><PlayerName :id="item.player_id" :name="item.name" /></td><td>{{ exemptionNames[item.kind] }}</td><td>{{ item.all_servers ? 'All servers' : item.server_name }}</td><td>{{ item.actor_name }}</td><td><button v-if="item.can_change" class="text-button" :disabled="busy" @click="removeExemption(item)">Remove</button></td></tr></tbody></table></div><p v-else class="muted">No exceptions.</p></section>
  </template>
</template>
<style scoped>
.panel{margin-top:20px;min-width:0}.settings{min-width:0}.settings h2{margin-bottom:12px}.fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:16px;margin:16px 0}.wide{grid-column:1/-1}.check{display:flex;align-items:center;gap:10px;margin:12px 0}input[type="checkbox"],input[type="radio"]{width:18px;height:18px;margin:0;padding:0;flex:none;accent-color:var(--accent)}
.server-row{border-top:1px solid var(--border);padding:8px 0 16px}.server-row input[type="number"]{max-width:120px}textarea{width:100%;resize:vertical;font:inherit;color:inherit;background:var(--bg);border:1px solid var(--border);border-radius:8px;padding:10px}ul{list-style:none;padding:0;margin:0}li{display:flex;flex-wrap:wrap;justify-content:space-between;gap:12px;border-top:1px solid var(--border);padding:10px 0}
.wrap{white-space:normal;min-width:180px;overflow-wrap:anywhere}td small{display:block;margin-top:5px;font-size:11px}.table-container{max-width:100%}.pages{display:flex;align-items:center;gap:12px;margin-top:18px}.form-actions{align-items:center;flex-wrap:wrap;margin-bottom:16px}
</style>
