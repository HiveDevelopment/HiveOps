<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, type HostSettings, type SiteOverview, type SiteSettings } from './api'
import { languages } from './lang'
import { loadLook } from './look'
import { listLines, withRole } from './search'
import Icon from './Icon.vue'
defineProps<{ twoFactor: boolean }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const overview = ref<SiteOverview>(), v = ref<SiteSettings>(), host = ref<HostSettings>(), hostError = ref(''), values = ref<Record<string, string | boolean>>({})
const busy = ref(false), error = ref(''), notice = ref(''), tag = ref(''), removing = ref(''), restarting = ref(false)
const roles = ['viewer', 'moderator', 'admin'], roleNames: Record<string, string> = { viewer: 'Viewer', moderator: 'Moderator', admin: 'Admin' }
const presetNames: Record<string, string> = { hive: 'Hive orange', midnight: 'Midnight blue', forest: 'Forest green', crimson: 'Crimson', violet: 'Violet' }
const optionNames: Record<string, [string, string]> = {
  public_web: ['Community pages', 'Pages visitors see without signing in'], public_chat: ['Public chat on community pages', 'Each server also has its own switch'], monitoring: ['Game server monitoring', 'Read-only status checks'],
  web_allowlist: ['Only let these addresses open the website', 'One address or range on each line, such as 203.0.113.7 or 10.0.0.0/8. Empty lets everybody in'],
  trusted_proxies: ['Trusted proxies', 'Only if a reverse proxy stands in front of HiveOps: its address, so HiveOps sees the visitor behind it'],
  import_batch_pause_ms: ['Pause between log import batches (ms)', ''], rcon_timeout_ms: ['RCON answer timeout (ms)', ''], rcon_min_interval_ms: ['Shortest time between RCON commands (ms)', ''], rcon_workers: ['RCON workers', ''], rcon_queue_size: ['RCON queue size', ''],
}
const defaults: Record<string, boolean> = { public_web: false, public_chat: false, monitoring: false }
const text = (value: unknown) => Array.isArray(value) ? value.join('\n') : value === null || value === undefined ? '' : String(value)
const before = computed(() => Object.fromEntries((host.value?.options || []).map(o => [o.name, o.kind === 'bool' ? o.value === null ? defaults[o.name] ?? false : o.value === true : text(o.value)])))
const changed = computed(() => (host.value?.options || []).filter(o => values.value[o.name] !== before.value[o.name]))
async function load() {
  overview.value = await api<SiteOverview>('/site-settings')
  v.value = JSON.parse(JSON.stringify(overview.value.settings))
}
async function loadHost() { try { host.value = await api<HostSettings>('/host-settings'); values.value = { ...before.value }; hostError.value = '' } catch (e) { hostError.value = e instanceof Error ? e.message : 'Host settings unavailable.' } }
async function run(action: () => Promise<unknown>, done: string) {
  busy.value = true; error.value = ''; notice.value = ''
  try { await action(); notice.value = done; return true }
  catch (e) { error.value = e instanceof Error ? e.message : 'That did not work.'; if ((e as { status?: number }).status === 401) emit('error', e); window.scrollTo({ top: 0 }); return false }
  finally { busy.value = false }
}
const save = () => run(async () => { await api('/site-settings', { method: 'PUT', body: JSON.stringify({ ...v.value, links: v.value!.links.filter(l => l.title.trim() || l.url.trim()) }) }); await load(); await loadLook(); window.scrollTo({ top: 0 }) }, 'Website settings saved.')
const allowed = (role: string, choice: { permission: string; default: string[] }) => v.value!.roles[role]?.[choice.permission] ?? choice.default.includes(role)
function setRole(role: string, choice: { permission: string; default: string[] }, on: boolean) { v.value!.roles = withRole(v.value!.roles, role, choice.permission, on, choice.default.includes(role)) }
const refreshTags = async () => { overview.value!.tags = (await api<SiteOverview>('/site-settings')).tags }
async function addTag() { if (await run(async () => { await api('/tags', { method: 'POST', body: JSON.stringify({ name: tag.value }) }); await refreshTags() }, 'Tag added.')) tag.value = '' }
async function deleteTag(id: string) { await run(async () => { await api(`/tags/${encodeURIComponent(id)}`, { method: 'DELETE' }); await refreshTags() }, 'Tag deleted.'); removing.value = '' }
const check = () => run(async () => { overview.value!.update = await api('/site-settings/update-check', { method: 'POST' }) }, '')
const saveHost = () => run(async () => {
  const changes = Object.fromEntries(changed.value.map(o => { const value = values.value[o.name]; return [o.name, o.kind === 'bool' ? value : o.kind === 'list' ? listLines(String(value)) : String(value).trim() === '' ? null : Number(value)] }))
  await api('/host-settings', { method: 'PUT', body: JSON.stringify({ changes }) }); await loadHost()
}, 'Saved to the settings file. It takes effect after a restart.')
async function restart() {
  if (!await run(() => api('/restart', { method: 'POST' }).catch(e => { if (!(e instanceof SyntaxError)) throw e }), 'HiveOps is restarting…')) return
  restarting.value = true
  for (let i = 0; i < 40; i++) { await new Promise(done => setTimeout(done, 1500)); try { if ((await fetch('/healthz')).ok) { window.location.reload(); return } } catch { /* Still starting. */ } }
  restarting.value = false; error.value = 'HiveOps has not come back yet. Check it on the host.'; notice.value = ''
}
onMounted(() => { void run(load, ''); void loadHost() })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="settings" :size="24" /></span><div><h1>Website settings</h1><p class="muted">Name, colours, who sees what, and the settings file.</p></div></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <form v-if="v && overview" @submit.prevent="save">
    <section class="panel"><h2>Name and look</h2>
      <div class="fields"><label>Name of your website<input v-model="v.name" maxlength="40" placeholder="Empty shows the HiveOps logo" /></label><label>Tagline<input v-model="v.tagline" maxlength="120" /></label></div>
      <div class="fields"><label>Theme<select v-model="v.preset"><option v-for="p in overview.presets" :key="p" :value="p">{{ presetNames[p] || p }}</option></select></label><label>New visitors see<select v-model="v.mode"><option value="dark">Dark</option><option value="light">Light</option></select></label><label>Own main colour<span class="colour"><input type="color" :value="v.accent || '#ff9f24'" aria-label="Main colour" @input="v.accent = ($event.target as HTMLInputElement).value" /><button v-if="v.accent" type="button" @click="v.accent = ''">Use the theme's</button><span v-else class="muted">Theme's own</span></span></label></div>
      <label class="check"><input v-model="v.lock_theme" type="checkbox" /> Everybody sees the same mode, without a dark and light button</label>
      <div class="fields"><label>Website language<select v-model="v.language"><option v-for="c in overview.languages" :key="c" :value="c">{{ languages[c] || c }}</option></select></label><label>Language of messages to players in game<select v-model="v.game_language"><option v-for="c in overview.languages" :key="c" :value="c">{{ languages[c] || c }}</option></select></label></div>
      <p class="muted">Community pages, sign-in and navigation are translated. Staff pages stay in English. In-game messages use plain letters without accents, because that is what the game shows reliably.</p></section>
    <section class="panel"><h2>About page</h2><label class="check"><input v-model="v.about" type="checkbox" /> Show an About page on the community website</label>
      <template v-if="v.about"><label>Text<textarea v-model="v.description" rows="5" maxlength="4000"></textarea></label><label class="check"><input v-model="v.show_rules" type="checkbox" /> Show the server rules written under Chat commands</label><label class="check"><input v-model="v.public_staff" type="checkbox" /> Show staff names and ranks to everybody. Staff who hid themselves in game are left out</label>
        <h3>Links, such as Discord</h3><div v-for="(link, i) in v.links" :key="i" class="fields link"><label>Title<input v-model="link.title" maxlength="40" /></label><label>Address<input v-model="link.url" type="url" maxlength="300" placeholder="https://" /></label><button type="button" @click="v.links.splice(i, 1)">Remove</button></div><button v-if="v.links.length < 12" type="button" @click="v.links.push({ title: '', url: '' })">Add a link</button></template></section>
    <section class="panel"><h2>Community and players</h2><label class="check"><input v-model="v.hide_bots" type="checkbox" /> Leave bots out of player lists, counts and searches</label><label class="check"><input v-model="v.banners" type="checkbox" /> Offer server banners for other websites. Published servers only; copy the code from the server's edit page</label><label class="check"><input v-model="v.pictures" type="checkbox" /> Profile pictures from Gravatar. HiveOps asks gravatar.com for each picture, so visitors' browsers do not</label></section>
    <section class="panel"><h2>Staff security</h2><label class="check"><input v-model="v.require_two_factor" type="checkbox" :disabled="!v.require_two_factor && (!twoFactor || !overview.two_factor_available)" /> Require two-factor login for every staff account</label><p v-if="!twoFactor && !v.require_two_factor" class="muted">Turn it on for your own account first, under My account.</p><p v-else class="muted">Staff without it can only open My account until they set it up.</p>
      <h3>What each role can see and do</h3><p class="muted">Owners can do everything. Staff also need access to a server to see anything about it.</p>
      <div class="table-container"><table><thead><tr><th>Permission</th><th v-for="r in roles" :key="r">{{ roleNames[r] }}</th></tr></thead><tbody><tr v-for="c in overview.choices" :key="c.permission"><td class="what"><strong>{{ c.label }}</strong><small class="muted">{{ c.text }}</small></td><td v-for="r in roles" :key="r"><input v-if="c.ceiling.includes(r)" type="checkbox" class="box" :aria-label="`${c.label} for ${roleNames[r]}`" :checked="allowed(r, c)" @change="setRole(r, c, ($event.target as HTMLInputElement).checked)" /><span v-else class="muted">Never</span></td></tr></tbody></table></div></section>
    <section class="panel"><h2>Updates</h2><label class="check"><input v-model="v.update_check" type="checkbox" /> Look for a new version on GitHub once a day</label><div class="fields"><label>GitHub repository<input v-model="v.update_repository" required maxlength="140" /></label></div>
      <p>This is version {{ overview.update.current }}.<template v-if="overview.update.newer"> <strong>Version {{ overview.update.latest }} is available.</strong> <a v-if="overview.update.url" :href="overview.update.url" target="_blank" rel="noopener noreferrer">Release notes</a> Install it on the host with <code>scripts/Update-HiveOps.ps1</code> on Windows or <code>scripts/update-hiveops.sh</code> on Linux.</template></p>
      <p v-if="overview.update.checked_at" :class="overview.update.error ? 'error-text' : 'muted'">{{ overview.update.error || (overview.update.newer ? '' : 'No newer version.') }} Checked {{ new Date(overview.update.checked_at).toLocaleString() }}.</p><button type="button" :disabled="busy" @click="check">Check now</button></section>
    <div class="form-actions save"><button class="primary" :disabled="busy">{{ busy ? 'Working…' : 'Save website settings' }}</button></div>
  </form>
  <section v-if="overview" class="panel"><h2>Player tags</h2><p class="muted">Labels staff can put on players. Allow roles to use them above, under Tag players.</p><form class="fields" @submit.prevent="addTag"><label>New tag<input v-model="tag" required maxlength="32" /></label><div><button :disabled="busy">Add tag</button></div></form>
    <ul v-if="overview.tags.length"><li v-for="item in overview.tags" :key="item.id"><span><span class="tag">{{ item.name }}</span> <small class="muted">{{ item.players }} {{ item.players === 1 ? 'player' : 'players' }}</small></span><span v-if="removing === item.id"><button class="text-button danger" :disabled="busy" @click="deleteTag(item.id)">Delete for good</button><button class="text-button" @click="removing = ''">Keep</button></span><button v-else class="text-button" @click="removing = item.id">Delete</button></li></ul><p v-else class="muted">No tags yet.</p></section>
  <section class="panel"><div class="panel-heading"><div><h2>Settings file</h2><p class="muted">Changes are checked first, and the previous file is kept beside it. They take effect after a restart.</p></div><button v-if="host?.can_restart" :disabled="busy || restarting" @click="restart">{{ restarting ? 'Restarting…' : 'Restart HiveOps' }}</button></div>
    <p v-if="hostError" class="alert error">{{ hostError }}</p>
    <form v-else-if="host?.available" @submit.prevent="saveHost"><div v-for="o in host.options" :key="o.name" class="option">
      <label v-if="o.kind === 'bool'" class="check"><input v-model="values[o.name]" type="checkbox" :disabled="!!o.fixed" /><span>{{ optionNames[o.name]?.[0] || o.name }}<small class="muted">{{ optionNames[o.name]?.[1] }}</small></span></label>
      <label v-else>{{ optionNames[o.name]?.[0] || o.name }}<textarea v-if="o.kind === 'list'" v-model="values[o.name] as string" rows="3" :disabled="!!o.fixed"></textarea><input v-else v-model="values[o.name] as string" inputmode="numeric" pattern="[0-9]*" placeholder="Standard" :disabled="!!o.fixed" /><small v-if="optionNames[o.name]?.[1]" class="muted">{{ optionNames[o.name]![1] }}<template v-if="o.name === 'web_allowlist' && host.your_address">. You are at {{ host.your_address }}</template></small></label>
      <small v-if="o.fixed" class="muted">Set on the host by {{ o.fixed }}.</small></div>
      <div class="form-actions"><button class="primary" :disabled="busy || !changed.length">Save to the settings file</button></div></form>
    <p v-else-if="host" class="muted">HiveOps was started without a settings file. Start it with --config to change these here, or set them on the host.</p>
    <p v-if="host" class="table-note">HTTPS: {{ host.https ? 'on, with a certificate loaded by HiveOps' : 'not handled by HiveOps' }}. Shadow mode: {{ host.shadow ? 'on' : 'off' }}. Those, the database, keys and the listening address can only be changed on the host.</p></section>
</template>
<style scoped>
.panel{margin-top:20px;min-width:0}h3{margin:20px 0 10px;font-size:14px}.colour{display:flex;align-items:center;gap:12px}.colour input{width:56px;height:40px;padding:4px;flex:none}textarea{width:100%;resize:vertical;font:inherit;color:inherit;background:var(--bg);border:1px solid var(--border);border-radius:8px;padding:10px}.what{white-space:normal;min-width:180px}.what small,.check small{display:block;margin-top:4px;font-size:12px}.box{width:18px;height:18px;padding:0;margin:0;accent-color:var(--accent)}ul{list-style:none;padding:0;margin:16px 0 0}li{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:12px;border-top:1px solid var(--border);padding:10px 0}.option{margin:16px 0;max-width:640px}.save{margin:20px 0}.panel-heading button{flex:none}
</style>
