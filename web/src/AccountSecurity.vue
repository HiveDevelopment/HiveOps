<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, type AccountSecurity } from './api'
import { qrPath } from './qr'
const emit = defineEmits<{ error: [error: unknown]; updated: [] }>()
const data = ref<AccountSecurity>(), error = ref(''), notice = ref(''), busy = ref(false)
const step = ref<'' | 'start' | 'scan' | 'remove' | 'key'>(''), password = ref(''), code = ref(''), setup = ref<{ secret: string; address: string }>(), codes = ref<string[]>([]), keyName = ref(''), key = ref(''), email = ref(''), removing = ref('')
const qr = computed(() => setup.value ? qrPath(setup.value.address) : undefined)
const time = (at: number) => at ? new Date(at).toLocaleString() : 'Never'
async function load() { data.value = await api<AccountSecurity>('/account/security') }
async function run(action: () => Promise<unknown>, done = '') {
  busy.value = true; error.value = ''; notice.value = ''
  try { await action(); await load(); notice.value = done; return true }
  catch (e) { error.value = e instanceof Error ? e.message : 'That did not work.'; if ((e as { status?: number }).status === 401) emit('error', e); return false }
  finally { busy.value = false }
}
function reset() { step.value = ''; password.value = ''; code.value = ''; setup.value = undefined; error.value = '' }
const post = <T,>(path: string, body: unknown) => api<T>(path, { method: 'POST', body: JSON.stringify(body) })
async function start() { if (await run(async () => { setup.value = await post('/account/two-factor', { password: password.value }) })) { step.value = 'scan'; code.value = '' } password.value = '' }
async function confirm() { if (await run(async () => { codes.value = (await post<{ backup_codes: string[] }>('/account/two-factor/confirm', { code: code.value })).backup_codes }, 'Two-factor login is on.')) { reset(); emit('updated') } }
async function remove() { if (await run(() => post('/account/two-factor/remove', { password: password.value, code: code.value }), 'Two-factor login is off.')) { reset(); emit('updated') } password.value = '' }
async function addKey() { if (await run(async () => { key.value = (await post<{ key: string }>('/account/keys', { name: keyName.value, password: password.value })).key })) { reset(); keyName.value = '' } password.value = '' }
async function deleteKey(id: string) { await run(() => api(`/account/keys/${encodeURIComponent(id)}`, { method: 'DELETE' }), 'Key removed. Programs that use it stop working.'); removing.value = '' }
async function picture(value: string) { if (await run(() => api('/account/picture', { method: 'PUT', body: JSON.stringify({ email: value }) }), value ? 'Picture saved. It can take an hour to change.' : 'Picture removed.')) email.value = '' }
onMounted(() => { void run(async () => {}) })
onUnmounted(() => { password.value = ''; setup.value = undefined; codes.value = []; key.value = '' })
</script>
<template>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <section v-if="data" class="panel">
    <div class="panel-heading"><div><h2>Two-factor login</h2><p class="muted">Asks for a code from an authenticator app on your phone after your password.</p></div><span class="status-pill" :class="data.two_factor ? 'success' : data.two_factor_required ? 'danger' : ''">{{ data.two_factor ? 'On' : data.two_factor_required ? 'Required' : 'Off' }}</span></div>
    <p v-if="data.two_factor_required && !data.two_factor" class="alert warning">This website requires two-factor login. The other pages open once it is on.</p>
    <p v-if="!data.two_factor_available" class="alert warning">The host needs a credential key first. Set HIVEOPS_CREDENTIAL_KEY_FILE and restart HiveOps.</p>
    <div v-if="codes.length" class="alert"><strong>Save these backup codes now. They are not shown again.</strong><p class="muted">Each one signs you in once if you lose your phone.</p><ul class="codes"><li v-for="c in codes" :key="c" class="mono">{{ c }}</li></ul><button @click="codes = []">I saved them</button></div>
    <form v-if="step === 'start'" class="narrow" @submit.prevent="start"><label>Current password<input v-model="password" type="password" autocomplete="current-password" required maxlength="72" /></label><div class="form-actions"><button type="button" @click="reset">Cancel</button><button class="primary" :disabled="busy">Continue</button></div></form>
    <form v-else-if="step === 'scan' && setup && qr" class="scan" @submit.prevent="confirm">
      <svg :viewBox="`0 0 ${qr.size} ${qr.size}`" role="img" aria-label="QR code for your authenticator app" shape-rendering="crispEdges"><rect :width="qr.size" :height="qr.size" fill="#fff" /><path :d="qr.path" fill="#000" /></svg>
      <div><p>Scan this with an authenticator app, or type this key into it:</p><p class="mono secret">{{ setup.secret.match(/.{1,4}/g)?.join(' ') }}</p><label>Code the app shows<input v-model="code" inputmode="numeric" autocomplete="one-time-code" required maxlength="8" /></label><div class="form-actions"><button type="button" @click="reset">Cancel</button><button class="primary" :disabled="busy">Turn on</button></div></div>
    </form>
    <form v-else-if="step === 'remove'" class="narrow" @submit.prevent="remove"><label>Current password<input v-model="password" type="password" autocomplete="current-password" required maxlength="72" /></label><label>Code from your app, or a backup code<input v-model="code" autocomplete="one-time-code" required maxlength="32" /></label><div class="form-actions"><button type="button" @click="reset">Cancel</button><button class="primary" :disabled="busy">Turn off</button></div></form>
    <template v-else><p v-if="data.two_factor" class="muted">{{ data.backup_codes_left }} backup {{ data.backup_codes_left === 1 ? 'code' : 'codes' }} left. To get new ones, turn it off and on again.</p><button v-if="data.two_factor" @click="step = 'remove'">Turn off</button><button v-else class="primary" :disabled="!data.two_factor_available" @click="step = 'start'; codes = []">Set up</button></template>
  </section>
  <section v-if="data?.pictures && !data.two_factor_required || data?.pictures && data.two_factor" class="panel"><h2>Profile picture</h2>
    <template v-if="data.player_id"><p class="muted">Uses your picture from Gravatar. HiveOps keeps a fingerprint of the address, not the address.</p><form class="fields" @submit.prevent="picture(email)"><label>Email address at Gravatar<input v-model="email" type="email" required maxlength="254" autocomplete="email" /></label><div><button class="primary" :disabled="busy">Save picture</button> <button type="button" :disabled="busy" @click="picture('')">Remove picture</button></div></form></template>
    <p v-else class="muted">An owner has to link this account to your player first, under In-game ranks.</p></section>
  <section v-if="data?.keys_allowed" class="panel"><div class="panel-heading"><div><h2>API keys</h2><p class="muted">Let another program read servers, players, penalties and chat with your access. Keys cannot change anything and never show IP addresses.</p></div><button v-if="step !== 'key'" @click="step = 'key'; key = ''">New key</button></div>
    <div v-if="key" class="alert"><strong>Copy this key now. It is not shown again.</strong><p class="mono secret">{{ key }}</p><button @click="key = ''">I copied it</button></div>
    <form v-if="step === 'key'" class="narrow" @submit.prevent="addKey"><label>What is it for?<input v-model="keyName" required maxlength="64" /></label><label>Current password<input v-model="password" type="password" autocomplete="current-password" required maxlength="72" /></label><div class="form-actions"><button type="button" @click="reset">Cancel</button><button class="primary" :disabled="busy">Create key</button></div></form>
    <ul v-if="data.keys.length" class="keys"><li v-for="k in data.keys" :key="k.id"><div><strong>{{ k.name }}</strong><small class="muted">Created {{ time(k.created_at) }} · last used {{ time(k.last_used_at) }}</small></div><span v-if="removing === k.id"><button class="text-button danger" :disabled="busy" @click="deleteKey(k.id)">Remove for good</button><button class="text-button" @click="removing = ''">Keep</button></span><button v-else class="text-button" @click="removing = k.id">Remove</button></li></ul><p v-else class="muted">No keys.</p></section>
</template>
<style scoped>
.panel{margin-top:20px;min-width:0}.narrow{display:grid;gap:16px;max-width:480px}.scan{display:flex;flex-wrap:wrap;gap:24px}.scan svg{width:220px;height:220px;border-radius:8px;flex:none}.scan>div{flex:1;min-width:min(100%,260px);display:grid;gap:14px;max-width:480px}.secret{font-size:14px;overflow-wrap:anywhere;margin:8px 0}.codes{list-style:none;padding:0;display:grid;grid-template-columns:repeat(auto-fit,minmax(130px,1fr));gap:8px;margin:14px 0}.codes li{font-size:14px}.keys{list-style:none;padding:0;margin:16px 0 0}.keys li{display:flex;flex-wrap:wrap;gap:12px;align-items:center;justify-content:space-between;border-top:1px solid var(--border);padding:12px 0;overflow-wrap:anywhere}.keys small{display:block;margin-top:4px}
</style>
