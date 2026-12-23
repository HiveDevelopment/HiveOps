<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, APIError, type ChatCommandRecord, type ChatHelp, type ChatSettings, type CommandInfo, type GameServer, type Paged } from './api'
import { changedCommands, commandState, rankOptions, ruleLines } from './chat'
import { cleanName } from './events'
import { presetLines } from './protection'
import CommandList from './CommandList.vue'
import Icon from './Icon.vue'
import PlayerName from './PlayerName.vue'
const props = defineProps<{ owner: boolean; servers: GameServer[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
type Overview = ChatHelp & { servers: string[]; shadow_mode: boolean }
const help = ref<Overview>(), history = ref<Paged<ChatCommandRecord>>(), page = ref(1), scope = ref('')
const settings = ref<ChatSettings>(), commands = ref<CommandInfo[]>([]), original = ref<CommandInfo[]>([]), rules = ref(''), presets = ref(''), serverRules = ref<Record<string, string>>({})
const error = ref(''), notice = ref(''), busy = ref(false), editing = ref(false)
let alive = true, version = 0
const active = computed(() => props.servers.filter(s => help.value?.servers.includes(s.id)).map(s => s.name))
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'Chat commands unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function loadHistory() {
  const current = ++version, params = new URLSearchParams({ page: String(page.value), page_size: '25' })
  if (scope.value) params.set('server_id', scope.value)
  try { const result = await api<Paged<ChatCommandRecord>>(`/chat-commands/history?${params}`); if (alive && current === version) history.value = result }
  catch (e) { if (current === version) fail(e) }
}
async function load() { try { help.value = await api<Overview>('/chat-commands') } catch (e) { fail(e) } await loadHistory() }
async function edit() {
  busy.value = true; error.value = ''; notice.value = ''
  try {
    const result = await api<{ settings: ChatSettings; help: ChatHelp }>('/chat-settings')
    settings.value = result.settings; commands.value = result.help.commands.map(v => ({ ...v })); original.value = result.help.commands
    rules.value = result.settings.rules.join('\n'); presets.value = result.settings.reasons.map(v => `${v.name} = ${v.text}`).join('\n'); serverRules.value = Object.fromEntries(result.settings.servers.map(v => [v.server_id, v.rules.join('\n')])); editing.value = true
  } catch (e) { fail(e) } finally { busy.value = false }
}
async function save() {
  if (!settings.value) return
  busy.value = true; error.value = ''; notice.value = ''
  const body: ChatSettings = { ...settings.value, rules: ruleLines(rules.value), reasons: presetLines(presets.value), commands: { ...settings.value.commands, ...changedCommands(commands.value, original.value) }, servers: settings.value.servers.map(v => ({ ...v, rules: ruleLines(serverRules.value[v.server_id] || '') })) }
  try { await api('/chat-settings', { method: 'PUT', body: JSON.stringify(body) }); editing.value = false; notice.value = 'Chat command settings saved. They apply from the next message.'; await load() }
  catch (e) { fail(e) } finally { busy.value = false }
}
function changePage(value: number) { page.value = value; void loadHistory() }
const time = (at: number) => new Date(at).toLocaleString()
const timer = setInterval(() => { if (!document.hidden && !busy.value) void loadHistory() }, 5000)
onMounted(load)
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="chat" :size="24" /></span><div><h1>Chat commands</h1><p class="muted">What players and staff can type in game chat, and what happened when they did.</p></div><button v-if="owner" class="heading-action" :class="{ primary: !editing }" :disabled="busy" @click="editing ? editing = false : edit()">{{ editing ? 'Close settings' : 'Change settings' }}</button></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p>
  <p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <p v-if="help?.shadow_mode" class="alert warning">Shadow mode is on. Commands are recorded below, but none are carried out and players get no reply.</p>
  <p v-if="help && !active.length" class="alert">Commands are off on every server you can view.{{ owner ? ' Turn them on in the settings.' : ' An owner can turn them on.' }}</p>
  <p v-else-if="help" class="alert">On for {{ active.join(', ') }}.</p>

  <form v-if="editing && settings" class="settings" @submit.prevent="save">
    <section class="panel">
      <h2>Servers</h2><p class="muted">A server needs a live log source and saved RCON credentials that allow control. Commands in old log lines are never run.</p>
      <div v-for="server in settings.servers" :key="server.server_id" class="server-row"><label class="check"><input v-model="server.enabled" type="checkbox" /> <strong>{{ server.name }}</strong></label><label>Extra rules for this server, one per line<textarea v-model="serverRules[server.server_id]" rows="2"></textarea></label></div>
      <p v-if="!settings.servers.length" class="muted">Register a server first.</p>
    </section>
    <section class="panel">
      <h2>General</h2>
      <div class="fields">
        <label>Command prefix<input v-model="settings.prefix" required maxlength="3" /></label>
        <label>Prefix that answers to everybody<input v-model="settings.broadcast_prefix" required maxlength="3" /></label>
        <label class="wide">Rules on every server, one per line (10 at most)<textarea v-model="rules" rows="5"></textarea></label>
        <label class="wide">Preset reasons, one per line, such as afk = Away from keyboard. Staff can type the short form, or rule1 for the first rule.<textarea v-model="presets" rows="4"></textarea></label>
      </div>
      <label class="check"><input v-model="settings.require_login" type="checkbox" /> Staff must log in with a code from the website before using commands above the User rank</label>
      <label class="check"><input v-model="settings.website_codes" type="checkbox" /> Staff can ask for a website sign-in code in game (never for owner accounts)</label>
    </section>
    <section class="panel">
      <h2>Player reports</h2>
      <label class="check"><input v-model="settings.reports.enabled" type="checkbox" /> Ban a player automatically after repeated reports</label>
      <div v-if="settings.reports.enabled" class="fields">
        <label>Different players who must report them<input v-model.number="settings.reports.threshold" type="number" min="2" max="50" required /></label>
        <label>Ban<select v-model="settings.reports.action"><option value="tempban">Temporary</option><option value="ban">Permanent</option></select></label>
        <label v-if="settings.reports.action === 'tempban'">Length in minutes<input v-model.number="settings.reports.minutes" type="number" min="1" max="43200" required /></label>
      </div>
    </section>
    <section class="panel">
      <h2>Commands</h2>
      <div class="table-container"><table><thead><tr><th>Command</th><th>Name</th><th>Short form</th><th>Lowest rank</th><th>On</th></tr></thead><tbody><tr v-for="command in commands" :key="command.id"><td class="description">{{ command.description }}</td><td><input v-model="command.name" :aria-label="`Name for ${command.id}`" required maxlength="24" /></td><td><input v-model="command.alias" :aria-label="`Short form for ${command.id}`" maxlength="24" /></td><td><select v-model.number="command.rank" :aria-label="`Rank for ${command.id}`" :disabled="command.fixed_rank"><option v-for="rank in rankOptions" :key="rank.value" :value="rank.value">{{ rank.name }}</option></select></td><td><input type="checkbox" :aria-label="`Allow ${command.id}`" :checked="!command.disabled" @change="command.disabled = !($event.target as HTMLInputElement).checked" /></td></tr></tbody></table></div>
      <div class="form-actions"><button type="button" :disabled="busy" @click="editing = false">Cancel</button><button class="primary" :disabled="busy">{{ busy ? 'Saving…' : 'Save settings' }}</button></div>
    </section>
  </form>

  <section class="panel">
    <div class="panel-heading"><div><h2>Recently typed</h2><p class="muted">Private messages, codes, notes and address ranges are not stored.</p></div><label>Server<select v-model="scope" @change="changePage(1)"><option value="">All servers I can view</option><option v-for="server in servers" :key="server.id" :value="server.id">{{ server.name }}</option></select></label></div>
    <div v-if="history?.items.length" class="table-container"><table v-stack><thead><tr><th>Player</th><th>Command</th><th>Result</th><th>Server</th><th>Date</th></tr></thead><tbody><tr v-for="item in history.items" :key="item.id"><td><PlayerName :id="item.player_id" :name="item.name" /></td><td class="mono description">{{ item.command }} {{ item.arguments }}</td><td class="description"><span class="status-pill" :class="commandState(item.state).tone">{{ commandState(item.state).label }}</span><small v-if="item.detail" class="muted">{{ cleanName(item.detail) }}</small></td><td>{{ item.server_name || 'Removed server' }}</td><td>{{ time(item.created_at) }}</td></tr></tbody></table></div>
    <p v-else-if="history" class="muted">No commands recorded.</p>
    <nav v-if="history && history.total_pages > 1" class="pages" aria-label="Command history pages"><span class="muted">Page {{ page }} of {{ history.total_pages }}</span><button :disabled="page <= 1" @click="changePage(page - 1)">Previous</button><button :disabled="!history.has_next" @click="changePage(page + 1)">Next</button></nav>
  </section>
  <section v-if="help && !editing" class="panel"><h2>All commands</h2><details class="commands"><summary>Show the {{ help.commands.length }} commands</summary><p class="muted">Use a player's name, part of it, their number from {{ help.prefix }}list as #3, or their game ID as @id.</p><CommandList :help="help" /></details></section>
</template>
<style scoped>
.settings h2{margin-bottom:12px}.panel{margin-top:20px;min-width:0}.settings{min-width:0}.fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:16px;margin:16px 0}.wide{grid-column:1/-1}
.check{display:flex;align-items:center;gap:10px;margin:12px 0}input[type="checkbox"]{width:18px;height:18px;margin:0;padding:0;flex:none;accent-color:var(--accent)}
.server-row{border-top:1px solid var(--border);padding:8px 0 16px}textarea{width:100%;resize:vertical;font:inherit;color:inherit;background:var(--bg);border:1px solid var(--border);border-radius:8px;padding:10px}
.description{white-space:normal;min-width:200px;overflow-wrap:anywhere}td small{display:block;margin-top:5px;font-size:11px}td input:not([type="checkbox"]){min-width:120px}.table-container{max-width:100%}.pages{display:flex;align-items:center;gap:12px;margin-top:18px}
</style>
