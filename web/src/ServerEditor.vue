<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, type GameServer, type ScriptOverview } from './api'
import { adminURL } from './adminRoutes'
const props = defineProps<{ server?: GameServer; owner: boolean }>()
const emit = defineEmits<{ saved: [id: string]; registered: [server: GameServer]; cancel: []; partial: [id: string, message: string] }>()
const savedID = ref(props.server?.id || '')
const form = ref({ name: props.server?.name || '', address: props.server?.address || '', port: props.server?.port || 28960, game: props.server?.game || 'iw4x' })
const mode = ref(props.server ? 'keep' : 'off'), configured = ref(false), keyAvailable = ref(false), loading = ref(true)
const transport = ref('legacy'), secret = ref(''), acceptLegacy = ref(false), rosterPolling = ref(false), allowControl = ref(false)
const publication = ref({ published: false, chat: true, roster: true, profiles: true, join: true })
const banners = ref(false), banner = computed(() => `${window.location.origin}/banners/${savedID.value}.svg`)
const bannerCode = computed(() => `<a href="${window.location.origin}/servers/${savedID.value}"><img src="${banner.value}" width="468" height="72" alt="${form.value.name.replace(/[&<>"]/g, '')}"></a>`)
const publicationReady = ref(!props.server)
let publicationBefore = ''
const live = ref<{ public: boolean; delay: number }>(), liveMissing = ref(false) // the 3D live match, once the game script is on for this server
let liveBefore = ''
const busy = ref(false), error = ref(''), notice = ref('')
let mounted = true
onUnmounted(() => { mounted = false; secret.value = '' })
onMounted(async () => {
  try {
    if (props.owner) {
      const capabilities = await api<{ key_available: boolean }>('/rcon')
      if (!mounted) return
      keyAvailable.value = capabilities.key_available
      if (savedID.value) {
        const metadata = await api<{ configured: boolean }>(`/servers/${encodeURIComponent(savedID.value)}/rcon`)
        if (mounted) configured.value = metadata.configured
        const policy = await api<typeof publication.value>(`/servers/${encodeURIComponent(savedID.value)}/publication`)
        if (mounted) { publication.value = policy; publicationBefore = JSON.stringify(policy); publicationReady.value = true }
        try {
          const script = (await api<ScriptOverview>('/script-settings')).settings, own = script.live[savedID.value]
          if (mounted && own && script.servers.some(s => s.server_id === savedID.value && s.enabled)) { live.value = { ...own }; liveBefore = JSON.stringify(live.value) } else if (mounted) liveMissing.value = true
        } catch { /* the rest can be changed without it */ }
      }
    }
    if (props.owner && savedID.value) { const site = await api<{ settings: { banners: boolean } }>('/site-settings'); if (mounted) banners.value = site.settings.banners }
  } catch (e) { if (mounted) error.value = e instanceof Error ? e.message : 'Could not load connection settings.' }
  finally { if (mounted) loading.value = false }
})
async function save() {
  busy.value = true; error.value = ''; notice.value = ''
  let metadataSaved = false
  try {
    const existingID = savedID.value
    const saved = await api<GameServer>(existingID ? `/servers/${encodeURIComponent(existingID)}` : '/servers', { method: existingID ? 'PUT' : 'POST', body: JSON.stringify(form.value) })
    if (!mounted) return
    savedID.value = saved.id; metadataSaved = true
    emit('registered', saved)
    const path = `/servers/${encodeURIComponent(saved.id)}/rcon`
    if (props.owner && mode.value === 'configure') {
      await api(path, { method: 'PUT', body: JSON.stringify({ transport: transport.value, secret: secret.value, accept_legacy: acceptLegacy.value, allow_control: allowControl.value, roster_polling: rosterPolling.value }) })
    } else if (props.owner && mode.value === 'remove') await api(path, { method: 'DELETE' })
    if (props.owner && JSON.stringify(publication.value) !== publicationBefore) await api(`/servers/${encodeURIComponent(saved.id)}/publication`, { method: 'PUT', body: JSON.stringify(publication.value) })
    if (live.value && JSON.stringify(live.value) !== liveBefore) {
      const { settings } = await api<ScriptOverview>('/script-settings') // as they are now, so nothing else changes
      settings.live[saved.id] = live.value
      await api('/script-settings', { method: 'PUT', body: JSON.stringify(settings) })
    }
    if (mounted) emit('saved', saved.id)
  } catch (e) {
    if (mounted) {
      error.value = e instanceof Error ? e.message : 'Could not save the server.'
      if (metadataSaved) emit('partial', savedID.value, `Server details were saved, but a connection or publication change failed: ${error.value} Review the saved settings before retrying; re-enter the credential only when replacing it.`)
    }
  } finally { secret.value = ''; if (mounted) busy.value = false }
}
</script>
<template>
  <form class="panel server-form" @submit.prevent="save">
    <h1>{{ savedID ? 'Edit server' : 'Add server' }}</h1>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
    <div class="form-grid"><label>Server name<input v-model="form.name" required maxlength="120" /></label><label>Hostname or IP address<input v-model="form.address" required maxlength="253" /></label><label>UDP port<input v-model.number="form.port" type="number" min="1" max="65535" required /></label><label>Game<select v-model="form.game"><option value="iw4x">IW4x</option></select></label></div>
    <template v-if="owner">
      <h2>RCON connection</h2>
      <label>RCON setup<select aria-label="RCON setup" v-model="mode" :disabled="busy || loading"><option v-if="savedID" value="keep">Keep current connection {{ configured ? '(credential saved)' : '(not configured)' }}</option><option v-else value="off">No RCON connection</option><option value="configure">Configure or replace RCON</option><option v-if="savedID && configured" value="remove">Remove saved RCON credential</option></select></label>
      <p v-if="!loading && !keyAvailable" class="alert warning">Credential storage is locked. Start HiveOps with its existing credential key, or use the local startup script for a new installation. Server details can still be saved.</p>
      <p v-if="savedID" class="muted">Changing the hostname or port requires saving the credential again before commands can be sent to the new endpoint.</p>
      <div v-if="mode === 'configure'" class="credential-fields">
        <label>Transport<select aria-label="Transport" v-model="transport"><option value="legacy">Legacy RCON · password</option><option value="safe">rconSafe · signed RSA commands</option></select></label>
        <label v-if="transport === 'legacy'">RCON password<input v-model="secret" type="password" autocomplete="new-password" maxlength="128" required :disabled="!keyAvailable || busy" /></label>
        <label v-else>RSA private key (PKCS#1 or PKCS#8 PEM)<textarea v-model="secret" rows="5" autocomplete="off" spellcheck="false" required :disabled="!keyAvailable || busy"></textarea></label>
        <p v-if="transport === 'safe'" class="muted">Install the matching DER public key as rsa-public.key on the game server.</p>
        <label v-if="transport === 'legacy'" class="check-label"><input v-model="acceptLegacy" type="checkbox" required />I accept that legacy RCON sends the password and command without encryption.</label>
        <label class="check-label"><input v-model="rosterPolling" type="checkbox" />Enable read-only roster polling for current-match scores and ping.</label>
        <label class="check-label"><input v-model="allowControl" type="checkbox" />Allow game-changing commands when HiveOps control mode is enabled.</label>
        <p class="muted">Shadow mode remains the default. Credentials are encrypted on disk and are never returned by HiveOps.</p>
      </div>
      <p v-if="mode === 'remove'" class="alert warning">Saving will remove the credential and cancel queued work for this server.</p>
    </template>
    <p v-else class="muted">An owner can configure this server’s RCON connection.</p>
    <section v-if="owner" class="publication-settings">
      <h2>Community webfront</h2>
      <p class="muted">New servers start private. Publishing exposes this server’s name, map, status and population history to visitors without signing in.</p>
      <label class="check-label"><input v-model="publication.published" type="checkbox" />Publish this server on the community webfront</label>
      <div class="publication-options">
        <label class="check-label"><input v-model="publication.join" type="checkbox" :disabled="!publication.published" />Show Join button and game endpoint</label>
        <label class="check-label"><input v-model="publication.chat" type="checkbox" :disabled="!publication.published" />Show public chat (team chat and commands remain excluded)</label>
        <label class="check-label"><input v-model="publication.roster" type="checkbox" :disabled="!publication.published" />Show current-match players, scores and ping</label>
        <label class="check-label"><input v-model="publication.profiles" type="checkbox" :disabled="!publication.published" />Include this server’s observations in public player profiles</label>
        <template v-if="live"><label class="check-label"><input v-model="live.public" type="checkbox" :disabled="!publication.published || !publication.roster" />Show the live match in 3D (needs the current-match players)</label>
          <label v-if="live.public" class="delay">Seconds visitors see it late, so nobody can use it to find other players<input v-model.number="live.delay" type="number" min="15" max="300" required /></label></template>
        <p v-else-if="liveMissing" class="muted">To show the live match in 3D here, first turn on the <a :href="adminURL({ page: 'script' })">game script</a> for this server.</p>
      </div>
      <p class="muted">Chat and roster names have their own switches. Disabling profiles removes profile links and excludes this server’s names and observations from the public player directory. Private staff access and collection continue unchanged.</p>
      <div v-if="savedID && publication.published" class="banner"><h3>Banner for other websites</h3><template v-if="banners"><img :src="banner" width="468" height="72" alt="Banner preview" /><label>Copy this code<textarea :value="bannerCode" rows="3" readonly @focus="($event.target as HTMLTextAreaElement).select()"></textarea></label><p class="muted">It shows the name, map and player count, and works while this server is published. Save first if you only just published it.</p></template><p v-else class="muted">Turn banners on under Website settings to get one.</p></div>
      <p v-if="!publicationReady && !loading" class="alert warning">Publication settings could not be loaded. Reload this page before saving.</p>
    </section>
    <div class="form-actions"><button type="button" :disabled="busy" @click="emit('cancel')">Cancel</button><button class="primary" :disabled="busy || loading || (owner && !publicationReady) || (mode === 'configure' && !keyAvailable)">{{ busy ? 'Saving…' : 'Save server' }}</button></div>
  </form>
</template>
<style scoped>
h2{margin-top:24px}.banner{display:grid;gap:12px;margin:18px 0;max-width:720px}.banner img{max-width:100%;height:auto}.banner h3{margin:0;font-size:14px}.publication-settings{margin-top:24px}.publication-options{display:grid;gap:12px;margin:18px 0}.credential-fields{display:grid;gap:16px;margin-top:18px;max-width:720px}.check-label{display:flex;align-items:flex-start;gap:10px;font-weight:400}.check-label input{width:auto;flex:none;margin-top:3px}p a{color:var(--accent)}.delay input{display:block;width:100px;margin-top:6px}textarea{width:100%;font-family:monospace}
</style>
