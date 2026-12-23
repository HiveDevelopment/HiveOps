<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, type GameServer } from './api'
import { rconAction, rconState } from './labels'
const props = defineProps<{ server: GameServer; owner: boolean; console?: boolean }>()
defineEmits<{ edit: [] }>()
const canRead = computed(() => props.owner || !!props.server.permissions?.rcon_read)
const canExecute = computed(() => props.owner || !!props.server.permissions?.rcon_execute)
interface Settings { transport: string; bound_host: string; bound_port: number; peer_ip: string; fingerprint?: string; allow_control: boolean; roster_polling: boolean }
interface Metadata { configured: boolean; key_available: boolean; shadow_mode: boolean; endpoint_matches: boolean; settings?: Settings; queue: { queued: number; running: number } }
interface Command { id: string; action: string; state: string; detail: string; requested_at: number; response?: { state: string; output?: string; detail: string; limited: boolean }; output_expired?: boolean; completion_recorded?: boolean }
const serverID = computed(() => props.server.id), meta = ref<Metadata>(), history = ref<Command[]>([]), selected = ref<Command>()
const error = ref(''), notice = ref(''), busy = ref(false), action = ref('status'), message = ref(''), map = ref(''), command = ref(''), confirm = ref(false)
const all = ref(false), shown = computed(() => all.value ? history.value : history.value.slice(0, 10))
const changing = computed(() => action.value !== 'status')
const ready = computed(() => meta.value?.configured && meta.value.key_available && meta.value.endpoint_matches)
const blocked = computed(() => changing.value && (meta.value?.shadow_mode || !meta.value?.settings?.allow_control))
const active = computed(() => selected.value && !selected.value.response && ['queued', 'running'].includes(selected.value.state))
const path = () => `/servers/${encodeURIComponent(serverID.value)}/rcon`
let timer: ReturnType<typeof setInterval> | undefined, polling = false, mounted = true
function failure(e: unknown) { error.value = e instanceof Error ? e.message : 'RCON request failed.' }
async function refresh() {
  const id = serverID.value; if (!id || !canRead.value) return
  const [configuration, records] = await Promise.all([api<Metadata>(path()), api<Command[]>(`${path()}/commands`)])
  if (!mounted || serverID.value !== id) return
  meta.value = configuration; history.value = records
  const commandID = selected.value?.id
  if (commandID) { const result = await api<Command>(`${path()}/commands/${commandID}`); if (mounted && serverID.value === id && selected.value?.id === commandID) selected.value = result }
}
async function submit() {
  if (!canExecute.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try { selected.value = await api<Command>(`${path()}/commands`, { method: 'POST', body: JSON.stringify({ action: action.value, message: action.value === 'say' ? message.value : '', map: action.value === 'map' ? map.value : '', command: action.value === 'console' ? command.value : '', confirm: confirm.value }) }); confirm.value = false; message.value = ''; command.value = ''; await refresh() }
  catch (e) { failure(e) } finally { busy.value = false }
}
async function cancel() {
  if (!selected.value) return
  busy.value = true; error.value = ''
  try { await api(`${path()}/commands/${selected.value.id}`, { method: 'DELETE' }); notice.value = 'Cancellation requested. A command already transmitted may have executed.'; await refresh() } catch (e) { failure(e) } finally { busy.value = false }
}
async function testConnection() {
  action.value = 'status'; confirm.value = false
  await submit()
}
async function view(record: Command) { error.value = ''; try { selected.value = await api<Command>(`${path()}/commands/${record.id}`) } catch (e) { failure(e) } }
watch(action, () => { confirm.value = false })
onMounted(() => { void refresh().catch(failure); timer = setInterval(async () => { if (polling || busy.value || document.hidden) return; polling = true; try { await refresh() } catch (e) { if (mounted) failure(e) } finally { polling = false } }, 1000) })
onUnmounted(() => { mounted = false; clearInterval(timer) })
</script>

<template>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <p v-if="!canRead" class="alert warning">You have no RCON access on this server. An owner can give it to you.</p><p v-else-if="!canExecute" class="alert">You can see what was sent, but you may not send commands yourself.</p><template v-if="meta">
    <p v-if="meta.shadow_mode" class="alert warning">Shadow mode is on. Only status requests can be sent, and nothing that changes the game.</p>
    <p v-if="!meta.key_available" class="alert warning">Credential storage is locked. Generate a key with <code>hiveops --generate-credential-key &lt;private-file&gt;</code>, set HIVEOPS_CREDENTIAL_KEY_FILE and restart HiveOps. Keep a secure backup of the key.</p>
    <p v-if="meta.configured && !meta.endpoint_matches" class="alert warning">The server's address has changed. An owner must save the RCON credentials again first.</p>
    <section class="panel"><div class="panel-heading"><h2>Send a command</h2></div><form class="rcon-form" @submit.prevent="submit">
      <label>Action<select v-model="action" :disabled="busy"><option value="status">Status, changes nothing</option><option value="say">Announcement to everybody</option><option value="map">Change the map</option><option v-if="console" value="console">Any console command</option></select></label>
      <label v-if="action === 'say'">Announcement<input v-model="message" required maxlength="200" :disabled="blocked || busy" /><small class="muted">200 bytes at most, without command syntax.</small></label>
      <label v-if="action === 'map'">Map name in the game files<input v-model="map" required pattern="[a-z0-9_]{1,64}" placeholder="mp_rust" :disabled="blocked || busy" /></label>
      <label v-if="action === 'console'">Console command<input v-model="command" class="mono" required maxlength="500" autocomplete="off" spellcheck="false" placeholder="g_gametype" :disabled="blocked || busy" /><small class="muted">One command, exactly as typed in the server console. HiveOps cannot tell whether it changes the game. Only its name is kept in the history, not its values. Answers that mention a password are hidden.</small></label>
      <p v-if="blocked" class="alert warning">{{ meta.shadow_mode ? 'Shadow mode blocks this action.' : 'Commands that change the game are turned off for this server.' }}</p>
      <label v-if="changing && !blocked" class="check"><input v-model="confirm" type="checkbox" required />{{ action === 'console' ? 'I know what this command does.' : 'Yes, change the running game.' }}</label>
      <button class="primary" :disabled="busy || !ready || !canExecute || blocked || (changing && !confirm)">{{ action === 'status' ? 'Ask for the status' : 'Send' }}</button>
    </form><p class="table-note">A command is sent once and never repeated. It can still run after you leave this page. No answer does not prove that the game ignored it.</p></section>
    <section v-if="selected" class="panel"><div class="panel-heading"><h2>{{ rconAction(selected.action) }}</h2><span class="answer-state"><span class="status-pill" :class="rconState(selected.response?.state || selected.state).tone">{{ rconState(selected.response?.state || selected.state).label }}</span><button v-if="active" :disabled="busy || !canExecute" @click="cancel">Cancel command</button><button v-else @click="selected = undefined">Close</button></span></div><p class="muted">{{ selected.response?.detail || selected.detail }}</p><p v-if="selected.response && !selected.completion_recorded" class="alert warning">The answer arrived, but HiveOps could not save the result yet. Do not send the command again just because of this.</p><p v-if="selected.output_expired" class="muted">The answer is no longer kept. Answers are deleted after five minutes.</p><p v-if="selected.response?.limited" class="alert warning">The answer was too long, so part of it may be missing.</p><pre v-if="selected.response?.output" class="rcon-output">{{ selected.response.output }}</pre></section>
    <section class="panel"><div class="panel-heading"><div><h2>Recent commands</h2><p class="muted">The latest 50, without what was typed.</p></div></div><div v-if="history.length" class="table-container"><table v-stack><thead><tr><th>Command</th><th>Result</th><th>Date</th><th><span class="sr-only">Actions</span></th></tr></thead><tbody><tr v-for="record in shown" :key="record.id"><td>{{ rconAction(record.action) }}</td><td><span class="status-pill" :class="rconState(record.state).tone">{{ rconState(record.state).label }}</span></td><td>{{ new Date(record.requested_at).toLocaleString() }}</td><td class="actions"><button class="text-button" @click="view(record)">Details</button></td></tr></tbody></table></div><p v-else class="muted">Nothing was sent to this server yet.</p><button v-if="history.length > 10" class="text-button more" @click="all = !all">{{ all ? 'Show fewer' : `Show all ${history.length}` }}</button></section>
    <section class="panel"><div class="panel-heading"><h2>Connection</h2><span class="status-pill" :class="ready ? 'success' : 'warning'">{{ !meta.configured ? 'No password saved' : ready ? 'Set up' : 'Needs attention' }}</span></div>
      <dl v-if="meta.settings" class="diagnostics"><div><dt>Address</dt><dd class="mono">{{ meta.settings.peer_ip }}:{{ meta.settings.bound_port }}</dd></div><div><dt>Protocol</dt><dd>{{ meta.settings.transport === 'safe' ? 'rconSafe, signed commands' : 'Ordinary RCON, password sent as plain text' }}</dd></div><div v-if="meta.settings.fingerprint"><dt>Public key SHA-256</dt><dd class="mono">{{ meta.settings.fingerprint }}</dd></div><div><dt>Commands that change the game</dt><dd>{{ meta.settings.allow_control ? 'Allowed' : 'Not allowed' }}</dd></div><div><dt>Player list on the community website</dt><dd>{{ meta.settings.roster_polling ? 'On' : 'Off' }}</dd></div><div><dt>Waiting to be sent</dt><dd>{{ meta.queue.queued + meta.queue.running }}</dd></div></dl>
      <div class="connection-actions"><button :disabled="busy || !ready || !canExecute" @click="testConnection">Test connection</button><button v-if="owner" @click="$emit('edit')">Change connection</button><span v-else class="muted">Only an owner can change the connection.</span></div>
      <p class="table-note">The test asks for the server status and changes nothing. No answer can mean a firewall, a wrong port or a wrong password.</p></section>
  </template>
</template>

<style scoped>
.rcon-form{display:grid;gap:16px;max-width:720px}.rcon-form>button{justify-self:start}.rcon-output{background:var(--bg);border:1px solid var(--border);border-radius:8px;padding:18px;max-height:420px;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;font-size:13px;margin:14px 0 0}.answer-state,.connection-actions{display:flex;flex-wrap:wrap;align-items:center;gap:12px}.connection-actions{margin-top:18px}.more{margin-top:12px}.panel>.muted{margin-top:0}
</style>
