<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, type StaffAccount as User, type GameServer, type ServerAccess } from './api'
import Icon from './Icon.vue'
import { roleName } from './labels'

const staff = ref<User[]>([])
const error = ref('')
const busy = ref(false)
const adding = ref(false)
const deleting = ref(''), resetting = ref('')
const accessTarget = ref<User>()
const servers = ref<GameServer[]>([])
const grants = ref<Record<string, ServerAccess | undefined>>({})
const notice = ref('')
async function editAccess(account: User) {
  busy.value = true; error.value = ''; notice.value = ''; accessTarget.value = undefined
  try {
    const [list, access] = await Promise.all([api<GameServer[]>('/servers'), api<{ servers: ServerAccess[] }>(`/staff/${encodeURIComponent(account.id)}/servers`)])
    servers.value = list; grants.value = Object.fromEntries(access.servers.map(v => [v.server_id, { ...v, moderate: account.role !== 'viewer' && v.moderate, manage: account.role === 'admin' && v.manage, rcon_read: account.role === 'admin' && v.rcon_read, rcon_execute: account.role === 'admin' && v.rcon_execute }]))
    accessTarget.value = account
  } catch (e) { error.value = e instanceof Error ? e.message : 'Could not load access.' }
  finally { busy.value = false }
}
function toggleAccess(id: string, enabled: boolean) { if (enabled) grants.value[id] = { server_id: id, moderate: false, manage: false, rcon_read: false, rcon_execute: false }; else delete grants.value[id] }
async function saveAccess() {
  if (!accessTarget.value) return
  busy.value = true; error.value = ''
  try { await api(`/staff/${encodeURIComponent(accessTarget.value.id)}/servers`, { method: 'PUT', body: JSON.stringify({ servers: Object.values(grants.value).filter(Boolean) }) }); notice.value = `Access updated for ${accessTarget.value.username}. They must sign in again.`; accessTarget.value = undefined }
  catch (e) { error.value = e instanceof Error ? e.message : 'Could not update access.' }
  finally { busy.value = false }
}
const form = ref({ username: '', password: '', role: 'viewer' })
async function load() { staff.value = await api<User[]>('/staff') }
async function save() {
  error.value = ''; busy.value = true
  try { await api('/staff', { method: 'POST', body: JSON.stringify(form.value) }); form.value = { username: '', password: '', role: 'viewer' }; adding.value = false; await load() }
  catch (e) { error.value = e instanceof Error ? e.message : 'Could not save staff account.' }
  finally { busy.value = false }
}
async function resetTwoFactor(account: User) {
  error.value = ''; notice.value = ''; busy.value = true
  try { await api(`/staff/${encodeURIComponent(account.id)}/two-factor`, { method: 'DELETE' }); notice.value = `Two-factor login is off for ${account.username}. They must sign in again.`; resetting.value = ''; await load() }
  catch (e) { error.value = e instanceof Error ? e.message : 'Could not reset two-factor login.' }
  finally { busy.value = false }
}
async function remove(id: string) {
  error.value = ''; busy.value = true
  try { await api(`/staff/${encodeURIComponent(id)}`, { method: 'DELETE' }); deleting.value = ''; await load() }
  catch (e) { error.value = e instanceof Error ? e.message : 'Could not remove staff account.' }
  finally { busy.value = false }
}
onMounted(async () => { busy.value = true; try { await load() } catch (e) { error.value = e instanceof Error ? e.message : 'Staff list unavailable.' } finally { busy.value = false } })
</script>

<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="shield" :size="24" /></span><div><h1>Staff accounts</h1><p class="muted">Give each staff member their own account and access level.</p></div><button class="primary heading-action" @click="adding = !adding; form.password = ''">{{ adding ? 'Close form' : '+ Add account' }}</button></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p>
  <p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <form v-if="accessTarget" class="panel" @submit.prevent="saveAccess">
    <div class="panel-heading"><div><h2>Server access · {{ accessTarget.username }}</h2><p class="muted">Role: {{ accessTarget.role }}. Select View to grant access. New servers are not included automatically.</p></div></div>
    <p class="muted">Moderate lets moderators warn and kick, and lets admins also ban and lift bans. Manage, RCON history and RCON commands require an admin role. Only owners can add servers or change credentials. Saving signs this account out everywhere; shadow mode still blocks game-changing commands.</p>
    <div class="table-container"><table><thead><tr><th>Server</th><th>View</th><th>Moderate</th><th>Manage</th><th>RCON history</th><th>RCON commands</th></tr></thead><tbody><tr v-for="server in servers" :key="server.id"><td><strong>{{ server.name }}</strong><small class="server-id">{{ server.address }}:{{ server.port }}</small></td><td><input type="checkbox" :aria-label="`View ${server.name}`" :checked="!!grants[server.id]" :disabled="busy" @change="toggleAccess(server.id, ($event.target as HTMLInputElement).checked)" /></td><td><input type="checkbox" :aria-label="`Moderate ${server.name}`" :checked="grants[server.id]?.moderate || false" :disabled="busy || !grants[server.id] || accessTarget.role === 'viewer'" @change="grants[server.id]!.moderate = ($event.target as HTMLInputElement).checked" /></td><td><input type="checkbox" :aria-label="`Manage ${server.name}`" :checked="grants[server.id]?.manage || false" :disabled="busy || !grants[server.id] || accessTarget.role !== 'admin'" @change="grants[server.id]!.manage = ($event.target as HTMLInputElement).checked" /></td><td><input type="checkbox" :aria-label="`RCON history for ${server.name}`" :checked="grants[server.id]?.rcon_read || false" :disabled="busy || !grants[server.id] || accessTarget.role !== 'admin'" @change="grants[server.id]!.rcon_read = ($event.target as HTMLInputElement).checked; if (!grants[server.id]!.rcon_read) grants[server.id]!.rcon_execute = false" /></td><td><input type="checkbox" :aria-label="`RCON commands for ${server.name}`" :checked="grants[server.id]?.rcon_execute || false" :disabled="busy || !grants[server.id]?.rcon_read || accessTarget.role !== 'admin'" @change="grants[server.id]!.rcon_execute = ($event.target as HTMLInputElement).checked" /></td></tr></tbody></table></div>
    <p v-if="!servers.length" class="muted">Register a server before assigning access.</p><div class="form-actions"><button type="button" :disabled="busy" @click="accessTarget = undefined">Cancel</button><button class="primary" :disabled="busy">Save access and revoke sessions</button></div>
  </form>
  <div class="development-notice"><strong>Roles and servers</strong><span>A new account sees no servers until you choose some under Server access. The role sets the most an account can do on them. Owners can do everything on every server.</span></div>
  <form v-if="adding" class="panel server-form" @submit.prevent="save"><h2>Add staff account</h2><div class="form-grid"><label>Username<input v-model="form.username" required minlength="3" maxlength="64" pattern="[a-zA-Z0-9_.-]{3,64}" autocomplete="off" /></label><label>Initial password<input v-model="form.password" required type="password" minlength="12" maxlength="72" autocomplete="new-password" /></label><label>Role<select v-model="form.role"><option value="viewer">Viewer</option><option value="moderator">Moderator</option><option value="admin">Admin</option></select></label></div><p class="muted">Use a unique password and share it through a private channel. Staff can change their password from My account.</p><div class="form-actions"><button type="button" @click="adding = false; form.password = ''">Cancel</button><button class="primary" :disabled="busy">{{ busy ? 'Creating…' : 'Create account' }}</button></div></form>
  <p v-if="busy" class="muted" role="status">Updating staff accounts…</p>
  <div class="table-container"><table v-stack><thead><tr><th>Username</th><th>Role</th><th>Two-factor login</th><th><span class="sr-only">Actions</span></th></tr></thead><tbody><tr v-for="account in staff" :key="account.id"><td><strong>{{ account.username }}</strong></td><td>{{ roleName(account.role) }}</td><td>{{ account.two_factor ? 'On' : 'Off' }}</td><td class="actions"><span v-if="account.role === 'owner'" class="muted">Cannot be removed</span><template v-else-if="deleting === account.id"><span>Remove account and sessions?</span><button class="danger" :disabled="busy" @click="remove(account.id)">Confirm</button><button @click="deleting = ''">Cancel</button></template><template v-else-if="resetting === account.id"><span>Turn off their two-factor login?</span><button class="danger" :disabled="busy" @click="resetTwoFactor(account)">Confirm</button><button @click="resetting = ''">Cancel</button></template><template v-else><button v-if="account.two_factor" class="text-button" :disabled="busy" @click="resetting = account.id">Reset two-factor</button><button class="text-button" :disabled="busy" @click="editAccess(account)">Server access</button><button class="text-button" :disabled="busy" @click="deleting = account.id">Remove</button></template></td></tr></tbody></table></div>
</template>

<style scoped>
input[type="checkbox"]{width:18px;height:18px;padding:0;margin:0;accent-color:var(--accent)}
</style>
