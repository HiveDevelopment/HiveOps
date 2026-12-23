<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api, APIError, type Announcement, type GameServer, type MessageOverview } from './api'
import { fromInput, joinBlocks, joinStreaks, messageBlocks, streakLines, toInput, topicNames } from './messages'
import Icon from './Icon.vue'
const props = defineProps<{ servers: GameServer[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const all = '*'
const overview = ref<MessageOverview>(), announcements = ref<Announcement[]>([]), editing = ref(false)
const timed = ref(''), own = ref<Record<string, string>>({}), kills = ref(''), deaths = ref('')
const blank = () => ({ id: '', where: all, title: '', content: '', active: true, starts: '', ends: '' })
const draft = ref<ReturnType<typeof blank>>(), removing = ref('')
const channel = ref({ name: '', where: all, topics: ['servers'], webhook: '' }), addingChannel = ref(false)
const error = ref(''), notice = ref(''), busy = ref(false)
let alive = true
const v = computed(() => overview.value?.settings)
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'Messages unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function load() {
  try {
    const [a, b] = await Promise.all([api<MessageOverview>('/message-settings'), api<Announcement[]>('/announcements')])
    if (!alive) return
    announcements.value = b
    overview.value = editing.value && overview.value ? { ...a, settings: overview.value.settings } : a
  } catch (e) { fail(e) }
}
async function run(action: () => Promise<unknown>, done: string) {
  busy.value = true; error.value = ''; notice.value = ''
  try { await action(); notice.value = done; await load(); return true } catch (e) { fail(e); await load(); return false } finally { busy.value = false }
}
async function edit() {
  await load(); if (!v.value) return
  timed.value = joinBlocks(v.value.timed.messages); kills.value = joinStreaks(v.value.streaks.kills); deaths.value = joinStreaks(v.value.streaks.deaths)
  own.value = Object.fromEntries(v.value.servers.map(s => [s.server_id, joinBlocks(s.messages)]))
  notice.value = ''; editing.value = true
}
async function cancel() { editing.value = false; error.value = ''; await load() }
async function save() {
  const s = v.value; if (!s) return
  const body = { ...s, timed: { ...s.timed, messages: messageBlocks(timed.value) }, streaks: { ...s.streaks, kills: streakLines(kills.value), deaths: streakLines(deaths.value) }, servers: s.servers.map(x => ({ ...x, messages: messageBlocks(own.value[x.server_id] || '') })) }
  if (await run(() => api('/message-settings', { method: 'PUT', body: JSON.stringify(body) }), 'Message settings saved.')) { editing.value = false; await load() }
}
const scope = (where: string) => ({ server_id: where === all ? '' : where, all_servers: where === all })
function open(a?: Announcement) { removing.value = ''; draft.value = a ? { id: a.id, where: a.all_servers ? all : a.server_id, title: a.title, content: a.content, active: a.active, starts: toInput(a.starts_at), ends: toInput(a.ends_at) } : blank() }
async function saveAnnouncement() {
  const d = draft.value; if (!d) return
  const body = JSON.stringify({ ...scope(d.where), title: d.title, content: d.content, active: d.active, starts_at: fromInput(d.starts), ends_at: fromInput(d.ends) })
  if (await run(() => api(`/announcements${d.id ? `/${encodeURIComponent(d.id)}` : ''}`, { method: d.id ? 'PUT' : 'POST', body }), 'Announcement saved.')) draft.value = undefined
}
async function remove(id: string) { await run(() => api(`/announcements/${encodeURIComponent(id)}`, { method: 'DELETE' }), 'Announcement deleted.'); removing.value = '' }
async function addChannel() {
  const c = channel.value
  if (await run(() => api('/discord-channels', { method: 'POST', body: JSON.stringify({ ...scope(c.where), name: c.name, topics: c.topics, webhook: c.webhook }) }), 'Discord channel added. Send a test message to check it.')) { channel.value = { name: '', where: all, topics: ['servers'], webhook: '' }; addingChannel.value = false }
}
const testChannel = (id: string) => run(() => api(`/discord-channels/${encodeURIComponent(id)}/test`, { method: 'POST' }), 'Test message sent.')
async function removeChannel(id: string) { await run(() => api(`/discord-channels/${encodeURIComponent(id)}`, { method: 'DELETE' }), 'Discord channel removed.'); removing.value = '' }
const time = (at: number) => new Date(at).toLocaleString()
function shown(a: Announcement) {
  const now = Date.now()
  if (!a.active) return { label: 'Off', tone: '' }
  if (a.ends_at && a.ends_at <= now) return { label: 'Over', tone: '' }
  if (a.starts_at > now) return { label: `From ${time(a.starts_at)}`, tone: 'warning' }
  if (!a.published) return { label: 'Hidden · server not published', tone: 'warning' }
  return { label: a.ends_at ? `Showing until ${time(a.ends_at)}` : 'Showing', tone: 'success' }
}
const on = computed(() => { const s = v.value; if (!s) return []; return [(s.timed.messages.length || s.servers.some(x => x.enabled && x.messages.length)) && 'timed messages', (s.welcome.player || s.welcome.everyone || s.welcome.staff) && 'welcome messages', s.welcome.flagged && 'flagged player notices', (s.streaks.kills.length || s.streaks.deaths.length || s.streaks.suicide) && 'streak messages'].filter(Boolean) })
const timer = setInterval(() => { if (!document.hidden && !busy.value) void load() }, 5000)
onMounted(load)
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="chat" :size="24" /></span><div><h1>Messages</h1><p class="muted">Automatic game messages, website announcements and Discord.</p></div><button class="heading-action" :class="{ primary: !editing }" :disabled="busy" @click="editing ? cancel() : edit()">{{ editing ? 'Close settings' : 'Change settings' }}</button></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <p v-if="overview?.shadow_mode" class="alert warning">Shadow mode is on, so no message is sent to a game server. Announcements, alerts and Discord still work.</p>

  <form v-if="editing && overview && v" class="settings" @submit.prevent="save">
    <section class="panel"><h2>Servers</h2><p class="muted">A server needs a live log source and saved RCON credentials that allow commands.</p>
      <label v-for="server in v.servers" :key="server.server_id" class="check"><input v-model="server.enabled" type="checkbox" /> <strong>{{ server.name }}</strong></label><p v-if="!v.servers.length" class="muted">Register a server first.</p></section>
    <section class="panel"><h2>Timed messages</h2><p class="muted">Sent in turn while somebody is connected. Leave an empty line between messages. You can use <code v-pre>{{TOTALPLAYERS}}</code> <code v-pre>{{ADMINS}}</code> <code v-pre>{{NEXTMAP}}</code> <code v-pre>{{FEED}}</code> <code v-pre>{{VERSION}}</code>.</p>
      <div class="fields"><label>Seconds between messages<input v-model.number="v.timed.seconds" type="number" min="60" max="86400" required /></label><label class="wide">On every enabled server<textarea v-model="timed" rows="6"></textarea></label><label v-for="server in v.servers.filter(s => s.enabled)" :key="server.server_id" class="wide">Only on {{ server.name }}<textarea v-model="own[server.server_id]" rows="3"></textarea></label></div>
      <div class="fields"><label>News feed address (RSS or Atom)<input v-model="v.timed.feed_url" type="url" maxlength="500" placeholder="https://" /></label><label>Newest items to show, 0 for all<input v-model.number="v.timed.feed_items" type="number" min="0" max="100" required /></label></div></section>
    <section class="panel"><h2>Welcome messages</h2><p class="muted">Empty means off. You can use <code v-pre>{{ClientName}}</code> <code v-pre>{{ClientLevel}}</code> <code v-pre>{{ClientLocation}}</code> <code v-pre>{{TimesConnected}}</code>.<template v-if="!overview.country_file_loaded"> No country file is loaded, so every location is “an unknown location”.</template></p>
      <div class="fields"><label class="wide">To the player who joined<textarea v-model="v.welcome.player" rows="2" placeholder="Welcome {{ClientName}}, this is your {{TimesConnected}} visit"></textarea></label><label class="wide">To everyone, about ordinary players<textarea v-model="v.welcome.everyone" rows="2" placeholder="{{ClientName}} joined from {{ClientLocation}}"></textarea></label><label class="wide">To everyone, about Trusted players and staff<textarea v-model="v.welcome.staff" rows="2" placeholder="{{ClientLevel}} {{ClientName}} joined"></textarea></label></div>
      <label class="check"><input v-model="v.welcome.flagged" type="checkbox" /> Tell online staff when a flagged player joins</label></section>
    <section class="panel"><h2>Streak messages</h2><p class="muted">One per line, as length = message. Only the player sees them. A death ends a killstreak, and a new match ends every streak.</p>
      <div class="fields"><label>Kills in a row<textarea v-model="kills" rows="4" placeholder="5 = You are on a 5 killstreak"></textarea></label><label>Deaths in a row<textarea v-model="deaths" rows="4" placeholder="5 = Hang in there"></textarea></label><label class="wide">After a suicide<input v-model="v.streaks.suicide" maxlength="200" /></label></div></section>
    <section class="panel"><h2>Server alerts</h2>
      <label class="check"><input v-model="v.alerts.connection" type="checkbox" /> Alert staff on the website when a server stops answering</label>
      <div class="fields"><label>Failed checks before the alert, 30 seconds apart<input v-model.number="v.alerts.failed_checks" type="number" min="1" max="20" required /></label><label>Hours without activity before a server counts as frozen, 0 for never<input v-model.number="v.alerts.frozen_hours" type="number" min="0" max="168" required /></label></div>
      <div class="form-actions"><button type="button" :disabled="busy" @click="cancel">Cancel</button><button class="primary" :disabled="busy">{{ busy ? 'Saving…' : 'Save settings' }}</button></div></section>
  </form>
  <section v-else-if="overview && v" class="panel"><h2>In the game</h2>
    <p>{{ on.length ? `Written: ${on.join(', ')}.` : 'No game messages are written yet.' }}</p>
    <p v-if="overview.feed" :class="overview.feed.error ? 'error-text' : 'muted'">{{ overview.feed.error ? `News feed: ${overview.feed.error}` : `News feed: ${overview.feed.items} items read ${time(overview.feed.fetched_at)}` }}</p>
    <ul><li v-for="server in v.servers" :key="server.server_id"><strong>{{ server.name }}</strong><span v-if="!server.enabled" class="muted">Off</span><span v-else-if="overview.health[server.server_id]" class="error-text">{{ overview.health[server.server_id] }}</span><span v-else class="muted">On</span></li></ul></section>

  <section class="panel"><div class="panel-heading"><div><h2>Website announcements</h2><p class="muted">Shown at the top of the community pages until a visitor closes them.</p></div><button v-if="!draft" @click="open()">New announcement</button></div>
    <form v-if="draft" @submit.prevent="saveAnnouncement"><div class="fields"><label>Where<select v-model="draft.where"><option :value="all">All servers</option><option v-for="server in props.servers" :key="server.id" :value="server.id">{{ server.name }}</option></select></label><label>Title<input v-model="draft.title" required maxlength="256" /></label><label class="wide">Text<textarea v-model="draft.content" rows="4" required maxlength="4096"></textarea></label><label>Starts, optional<input v-model="draft.starts" type="datetime-local" /></label><label>Ends, optional<input v-model="draft.ends" type="datetime-local" /></label></div><label class="check"><input v-model="draft.active" type="checkbox" /> Show it</label><p v-if="draft.where !== all" class="muted">Visitors see this only while the server is published.</p><div class="form-actions"><button type="button" @click="draft = undefined">Cancel</button><button class="primary" :disabled="busy">Save announcement</button></div></form>
    <ul v-if="announcements.length"><li v-for="item in announcements" :key="item.id"><div class="grow"><strong>{{ item.title }}</strong><small class="muted">{{ item.all_servers ? 'All servers' : item.server_name || 'Removed server' }} · by {{ item.author_name }}</small></div><span class="status-pill" :class="shown(item).tone">{{ shown(item).label }}</span><template v-if="removing === item.id"><button class="text-button" :disabled="busy" @click="remove(item.id)">Delete for good</button><button class="text-button" @click="removing = ''">Keep</button></template><template v-else><button class="text-button" @click="open(item)">Edit</button><button class="text-button" @click="removing = item.id">Delete</button></template></li></ul><p v-else-if="!draft" class="muted">No announcements.</p></section>

  <section v-if="overview" class="panel"><div class="panel-heading"><div><h2>Discord</h2><p class="muted">HiveOps posts to channels you add here, and nowhere else. Player names and reasons leave HiveOps this way. HiveOps never adds IP addresses.</p></div><button v-if="!addingChannel && overview.key_loaded" @click="addingChannel = true">Add channel</button></div>
    <p v-if="!overview.key_loaded" class="alert warning">Set HIVEOPS_CREDENTIAL_KEY_FILE and restart HiveOps first, so the webhook address can be stored encrypted.</p>
    <form v-if="addingChannel" @submit.prevent="addChannel"><p class="muted">In Discord, open the channel's settings, then Integrations and Webhooks, and copy the webhook URL. Treat it like a password.</p><div class="fields"><label>Name shown here<input v-model="channel.name" required maxlength="64" /></label><label>Servers<select v-model="channel.where"><option :value="all">All servers</option><option v-for="server in props.servers" :key="server.id" :value="server.id">{{ server.name }}</option></select></label><label class="wide">Webhook URL<input v-model="channel.webhook" type="password" required maxlength="400" autocomplete="off" placeholder="https://discord.com/api/webhooks/…" /></label></div><label v-for="(label, topic) in topicNames" :key="topic" class="check"><input v-model="channel.topics" type="checkbox" :value="topic" /> {{ label }}</label><div class="form-actions"><button type="button" @click="addingChannel = false">Cancel</button><button class="primary" :disabled="busy || !channel.topics.length">Add channel</button></div></form>
    <ul v-if="overview.channels.length"><li v-for="item in overview.channels" :key="item.id"><div class="grow"><strong>{{ item.name }}</strong><small class="muted">{{ item.topics.map(t => topicNames[t] || t).join(', ') }} · {{ item.all_servers ? 'All servers' : item.server_name || 'Removed server' }}</small><small v-if="overview.sent[item.id]" :class="overview.sent[item.id]!.error ? 'error-text' : 'muted'">{{ overview.sent[item.id]!.error || `Last sent ${time(overview.sent[item.id]!.at)}` }}</small></div><template v-if="removing === item.id"><button class="text-button" :disabled="busy" @click="removeChannel(item.id)">Remove for good</button><button class="text-button" @click="removing = ''">Keep</button></template><template v-else><button class="text-button" :disabled="busy" @click="testChannel(item.id)">Send test</button><button class="text-button" @click="removing = item.id">Remove</button></template></li></ul><p v-else-if="!addingChannel" class="muted">Discord is off.</p></section>
</template>
<style scoped>
.panel{margin-top:20px;min-width:0}.settings{min-width:0}.settings h2{margin-bottom:12px}.fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,220px),1fr));gap:16px;margin:16px 0}.wide{grid-column:1/-1}.check{display:flex;align-items:center;gap:10px;margin:12px 0}input[type="checkbox"]{width:18px;height:18px;margin:0;padding:0;flex:none;accent-color:var(--accent)}
textarea{width:100%;resize:vertical;font:inherit;color:inherit;background:var(--bg);border:1px solid var(--border);border-radius:8px;padding:10px}ul{list-style:none;padding:0;margin:16px 0 0}.panel-heading button{white-space:nowrap;flex:none}li{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:12px;border-top:1px solid var(--border);padding:12px 0}.grow{flex:1;min-width:180px;overflow-wrap:anywhere}li small{display:block;margin-top:4px;font-size:12px}.form-actions{align-items:center;flex-wrap:wrap;margin-bottom:16px}code{overflow-wrap:anywhere}
</style>
