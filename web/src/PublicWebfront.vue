<script setup lang="ts">
import { address, addressChanged, openAddress } from './address'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, type ChatHelp } from './api'
import CommandList from './CommandList.vue'
import DirectoryPagination from './DirectoryPagination.vue'
import { directoryParams, directoryQuery, directoryURL, defaultPageSize, type Directory, type DirectoryPage } from './directoryRoutes'
import { language, languages, setLanguage, t } from './lang'
import { look, pageTitle, siteName } from './look'
import { lessMotion, seasonOf, stopped, toggleMotion } from './festive'
import FestiveArt from './FestiveArt.vue'
import FestiveDrift from './FestiveDrift.vue'
import PublicAbout from './PublicAbout.vue'
import Announcements from './Announcements.vue'
import Brand from './Brand.vue'
import Icon from './Icon.vue'
import { cleanName } from './events'
import BoardPage from './BoardPage.vue'
import { pluginPages, type Pages } from './pluginPages'
import StatsPage from './StatsPage.vue'
import SearchButton from './SearchButton.vue'
import PublicServerCard from './PublicServerCard.vue'
import PublicServerPage from './PublicServerPage.vue'
import type { PublicServer } from './publicServer'
defineProps<{ signedIn: boolean }>()
const emit = defineEmits<{ theme: []; search: []; enabled: [on: boolean] }>()
interface Player { id: string; game: string; name: string; first_observed_at: number; last_observed_at: number; observations: number }
const servers = ref<PublicServer[]>([]), players = ref<Player[]>([]), profile = ref<Player>(), section = ref<Directory>('servers'), profileID = ref(''), profileTab = ref('')
const search = ref(''), appliedSearch = ref(''), error = ref(''), loading = ref(true), enabled = ref(true)
const showCommands = ref(false), showAbout = ref(false), showBoard = ref(false), opened = ref(''), openedPart = ref(''), openedName = ref(''), other = computed(() => showCommands.value || showAbout.value || showBoard.value), help = ref<ChatHelp & { servers: string[] }>()
const wanted = ref('') // a server opened from the search
const page = ref(1), size = ref(5), metadata = ref<DirectoryPage<unknown>>()
const directoryLink = computed(() => directoryURL('players', page.value, size.value, appliedSearch.value))
function profileLink(id: string) { return directoryURL('players', page.value, size.value, appliedSearch.value, id) }
const online = computed(() => servers.value.filter(s => s.status === 'online').length)
let timer: ReturnType<typeof setInterval> | undefined, generation = 0, mounted = true, polling = false
function date(at: number) { return at ? new Date(at).toLocaleString() : t('Not available') }
let controller: AbortController | undefined
function fail(e: unknown) { error.value = e instanceof Error ? e.message : t('Community data is unavailable.') }
async function load(silent = false) {
  const current = ++generation
  controller?.abort(); const request = new AbortController(); controller = request
  if (!silent) { loading.value = true; servers.value = []; players.value = []; metadata.value = undefined; profile.value = undefined }
  error.value = ''
  const targetSection = section.value, targetProfile = profileID.value
  const query = directoryQuery(page.value, size.value, appliedSearch.value)
  try {
    if (targetSection === 'players' && targetProfile) {
      const result = await api<Player>(`/public/players/${encodeURIComponent(targetProfile)}`, { signal: request.signal })
      if (mounted && current === generation) profile.value = result
    } else if (targetSection === 'servers') {
      const result = await api<DirectoryPage<PublicServer>>(`/public/servers?${query}`, { signal: request.signal })
      if (mounted && current === generation) { servers.value = result.items; metadata.value = result; if (!silent && wanted.value) void nextTick(() => document.getElementById(`server-${wanted.value}`)?.scrollIntoView({ block: 'start' })) }
    } else {
      const result = await api<DirectoryPage<Player>>(`/public/players?${query}`, { signal: request.signal })
      if (mounted && current === generation) { players.value = result.items; metadata.value = result }
    }
  } catch (e) {
    if (mounted && current === generation && !request.signal.aborted) { servers.value = []; players.value = []; metadata.value = undefined; profile.value = undefined; fail(e) }
  } finally { if (mounted && current === generation) loading.value = false }
}
function route() {
  if (!enabled.value) return
  const [path, query = ''] = address().split('?'); const parts = (path || '/servers').split('/').filter(Boolean)
  showCommands.value = parts[0] === 'commands'; showAbout.value = parts[0] === 'about' && look.about
  showBoard.value = parts[0] === 'leaderboard'; 
  if (parts[0] === 'live' && parts[1]) { openAddress(`/servers/${parts[1]}`, true); return } // the address before servers had a page
  const server = parts[0] === 'servers' ? parts[1] || '' : ''
  if (server !== opened.value) openedName.value = ''
  opened.value = server; openedPart.value = parts[2] || ''
  if (opened.value) section.value = 'servers'
  if (showAbout.value || showBoard.value || opened.value) { generation++; controller?.abort(); loading.value = false; error.value = ''; return }
  if (showCommands.value) { void loadCommands(); return }
  section.value = parts[0] === 'players' ? 'players' : 'servers'; const before = profileID.value
  profileID.value = section.value === 'players' ? parts[1] || '' : ''; profileTab.value = profileID.value ? parts[2] || '' : ''
  if (profileID.value && before === profileID.value && profile.value?.id === before) { loading.value = false; return } // another part of the same profile
  try {
    const state = directoryParams(section.value, query)
    wanted.value = section.value === 'servers' ? new URLSearchParams(query).get('server') || '' : ''
    page.value = state.page; size.value = state.size; appliedSearch.value = state.search; search.value = state.search
    void load()
  } catch (e) { generation++; controller?.abort(); servers.value = []; players.value = []; profile.value = undefined; metadata.value = undefined; loading.value = false; fail(e) }
}
async function loadCommands() {
  const current = ++generation
  controller?.abort(); loading.value = true; error.value = ''
  try { const result = await api<ChatHelp & { servers: string[] }>('/public/commands'); if (mounted && current === generation) help.value = result }
  catch (e) { if (mounted && current === generation) fail(e) }
  finally { if (mounted && current === generation) loading.value = false }
}
function openFirst() {
  const target = directoryURL(section.value, 1, defaultPageSize(section.value))
  if (address() === target) route(); else openAddress(target)
}
function find() {
  const target = directoryURL('players', 1, size.value, search.value.trim())
  if (address() === target) void load(); else openAddress(target)
}
const heading = computed(() => showBoard.value ? t('Leaderboard') : showCommands.value ? t('Chat commands') : showAbout.value ? t('About') : opened.value ? openedName.value : section.value === 'players' ? profile.value ? cleanName(profile.value.name) || profile.value.name : t('Players') : '')
watch([heading, () => address()], () => pageTitle(heading.value))
onMounted(async () => {
  window.addEventListener(addressChanged, route)
  try { const capabilities = await api<{ enabled: boolean; pages?: Pages }>('/public'); if (!mounted) return; enabled.value = capabilities.enabled; pluginPages.public = capabilities.pages || {}; emit('enabled', enabled.value); if (enabled.value) route(); else loading.value = false } catch (e) { if (mounted) { fail(e); loading.value = false } }
  if (!mounted) return
  timer = setInterval(async () => { if (!enabled.value || other.value || opened.value || profileID.value || document.hidden || loading.value || polling || error.value) return; polling = true; try { await load(true) } finally { polling = false } }, 15000)
})
onUnmounted(() => { mounted = false; generation++; controller?.abort(); clearInterval(timer); window.removeEventListener(addressChanged, route) })
</script>

<template>
  <div class="community-shell" :data-festive="look.festive || undefined" :style="{ '--glow': seasonOf(look.festive)?.glow }">
    <FestiveDrift v-if="look.festive" :season="look.festive" />
    <header class="community-header"><a href="/servers" :aria-label="siteName"><Brand /></a><nav aria-label="Community"><a href="/servers" :class="{ selected: !other && section === 'servers' }" :aria-current="!other && section === 'servers' ? 'page' : undefined"><Icon name="server" :size="17" />{{ t('Servers') }}</a><a href="/players" :class="{ selected: !other && section === 'players' }" :aria-current="!other && section === 'players' ? 'page' : undefined"><Icon name="users" :size="17" />{{ t('Players') }}</a><a href="/leaderboard" :class="{ selected: showBoard }" :aria-current="showBoard ? 'page' : undefined"><Icon name="trophy" :size="17" />{{ t('Leaderboard') }}</a><a href="/commands" :class="{ selected: showCommands }" :aria-current="showCommands ? 'page' : undefined"><Icon name="chat" :size="17" />{{ t('Commands') }}</a><a v-if="look.about" href="/about" :class="{ selected: showAbout }" :aria-current="showAbout ? 'page' : undefined"><Icon name="shield" :size="17" />{{ t('About') }}</a></nav><SearchButton v-if="enabled" class="community-find" :label="t('Search for a player…')" @open="emit('search')" /><div class="community-actions"><button v-if="!look.lock_theme" class="icon-button" :aria-label="t('Toggle theme')" @click="emit('theme')"><Icon name="sun" :size="18" /></button><a class="button" :href="signedIn ? '/admin/dashboard' : '/login'"><Icon name="shield" :size="16" />{{ signedIn ? t('Administration') : t('Staff sign in') }}</a></div><FestiveArt v-if="look.festive" :season="look.festive" kind="garland" /></header>
    <main class="community-main">
      <Announcements v-if="enabled" />
      <p v-if="error" class="alert error" role="alert">{{ error }} <a v-if="!other" :href="directoryURL(section, 1, defaultPageSize(section))" @click.prevent="openFirst">{{ t('Open first page') }}</a></p>
      <section v-if="!enabled" class="panel"><h1>{{ t('Community pages are disabled') }}</h1><p class="muted">{{ t('This installation currently provides staff access only.') }}</p></section>
      <PublicAbout v-else-if="showAbout" />
      <BoardPage v-else-if="showBoard" public />
      <PublicServerPage v-else-if="opened" :id="opened" :part="openedPart" @name="openedName = $event" />
      <template v-else-if="showCommands">
        <div class="community-title"><div><h1>{{ t('Chat commands') }}</h1><p class="muted">{{ t('Type these in game chat.') }}</p></div></div>
        <p v-if="loading" class="muted" role="status">{{ t('Loading commands…') }}</p>
        <section v-else-if="help" v-reveal class="panel"><template v-if="help.servers.length"><p>{{ t('They work on {0}.', help.servers.join(', ')) }}</p><CommandList :help="help" /></template><p v-else class="muted">{{ t('Chat commands are not available on any listed server.') }}</p></section>
      </template>
      <template v-else-if="section === 'servers'">
        <div class="community-title"><div><h1>{{ t('Servers') }}</h1><p class="muted">{{ look.tagline || t('Jump into a game, follow the conversation and see how the community is playing.') }}</p></div><div class="community-count"><strong>{{ metadata?.total ?? '—' }}</strong><span class="muted">{{ t('published · {0} reporting online on this page', online) }}</span></div></div>
        <div class="panel-heading"><h2>{{ t('Game servers') }}</h2><span class="muted">{{ t('Cached status · refreshes every 15 seconds') }}</span></div>
        <p v-if="loading" class="muted" role="status">{{ t('Loading servers…') }}</p>
        <DirectoryPagination v-if="metadata && !loading" section="servers" :page="page" :size="size" :total="metadata.total" :total-pages="metadata.total_pages" :has-next="metadata.has_next" />
        <PublicServerCard v-for="server in servers" v-reveal :id="`server-${server.id}`" :key="server.id" :class="{ found: server.id === wanted }" :server="server" />
        <section v-if="!loading && !error && !servers.length" class="panel"><h2>{{ metadata?.total ? t('No servers on this page') : t('No public servers yet') }}</h2><p class="muted">{{ metadata?.total ? t('The directory has changed. Use First to return to available servers.') : t('The community server directory will appear here once an owner publishes servers.') }}</p></section>
        <DirectoryPagination v-if="metadata && !loading && servers.length" section="servers" :page="page" :size="size" :total="metadata.total" :total-pages="metadata.total_pages" :has-next="metadata.has_next" />
        <p class="table-note">{{ t('Counts may include bots. A stale or unavailable query is never shown as a live population.') }}</p>
      </template>
      <template v-else>
        <div v-if="!profile || loading" class="community-title"><div><h1>{{ profileID ? t('Player profile') : t('Meet the players.') }}</h1><p v-if="!profileID" class="muted">{{ t('Find a player by their current observed name.') }}</p></div><a v-if="profileID" class="community-back" :href="directoryLink">← {{ t('Player directory') }}</a></div>
        <a v-else class="community-back" :href="directoryLink">← {{ t('Player directory') }}</a>
        <form v-if="!profileID" class="panel community-search" @submit.prevent="find"><label>{{ t('Player name') }}<input v-model="search" type="search" maxlength="128" :placeholder="t('Search for a player…')" /></label><button class="primary" :disabled="loading">{{ t('Search players') }}</button></form>
        <p v-if="loading" class="muted" role="status">{{ t('Loading player records…') }}</p>
        <StatsPage v-if="profile && !loading" :player="profile.id" :name="cleanName(profile.name) || profile.name" :part="profileTab" public />
        <section v-if="profile && !loading" class="panel about"><details><summary>{{ t('About this profile') }}</summary><p class="muted">{{ t('Names are observed from game records and are not verified accounts.') }}</p><dl class="diagnostics"><div><dt>{{ t('First collected observation') }}</dt><dd>{{ date(profile.first_observed_at) }}</dd></div><div><dt>{{ t('Latest collected observation') }}</dt><dd>{{ date(profile.last_observed_at) }}</dd></div><div><dt>{{ t('Identity observations') }}</dt><dd>{{ profile.observations.toLocaleString() }}</dd></div></dl><p class="table-note">{{ t('Collection times can include historical imports. Observations are not kills, matches, playtime, rankings or current online presence.') }}</p></details></section>
        <section v-if="!profileID && !loading && !error" v-reveal class="panel"><div class="panel-heading"><h2>{{ appliedSearch ? t('Search results') : t('Recently observed players') }}</h2><span class="muted">{{ t('{0} shown · {1} matching', players.length, metadata?.total ?? 0) }}</span></div><div class="table-scroll"><table><thead><tr><th>{{ t('Player') }}</th><th>{{ t('Game') }}</th><th>{{ t('Latest collected observation') }}</th><th></th></tr></thead><tbody><tr v-for="player in players" :key="player.id"><td><a class="player-link" :href="profileLink(player.id)">{{ cleanName(player.name) || player.name }}</a></td><td>{{ player.game.toUpperCase() }}</td><td class="muted">{{ date(player.last_observed_at) }}</td><td><a :href="profileLink(player.id)" :aria-label="`${t('View profile')}: ${cleanName(player.name)}`">{{ t('View profile') }} →</a></td></tr></tbody></table></div><p v-if="!players.length" class="muted">{{ metadata?.total ? t('No players remain on this page. Use First to return to available results.') : appliedSearch ? t('No players matched that name.') : t('No named player observations have been collected yet.') }}</p></section>
        <DirectoryPagination v-if="!profileID && metadata && !loading" section="players" :page="page" :size="size" :total="metadata.total" :total-pages="metadata.total_pages" :has-next="metadata.has_next" :search="appliedSearch" />
      </template>
    </main><footer class="community-footer"><FestiveArt v-if="look.festive" :season="look.festive" kind="scene" /><span>{{ look.name ? `${look.name} · HiveOps` : 'HiveOps · Modern game server administration.' }}</span><button v-if="seasonOf(look.festive) && !lessMotion" class="text-button motion" @click="toggleMotion">{{ stopped ? t('Play the animation') : t('Stop the animation') }}</button><label class="language"><span class="sr-only">{{ t('Language') }}</span><select :value="language" @change="setLanguage(($event.target as HTMLSelectElement).value)"><option v-for="(name, code) in languages" :key="code" :value="code">{{ name }}</option></select></label></footer>
  </div>
</template>

<style scoped>
.community-find{flex:0 1 280px;margin-left:auto}.community-find+.community-actions{margin-left:0}.found{scroll-margin-top:16px;outline:2px solid var(--accent);outline-offset:3px}@media(max-width:700px){.community-find{order:2;flex:1 0 100%;margin:0}}
.table-scroll{max-width:100%;overflow-x:auto}.community-shell{min-height:100vh;background:var(--bg)}.community-shell[data-festive] .community-main{background:radial-gradient(ellipse 70% 380px at 50% 0,color-mix(in srgb,var(--glow,transparent) 11%,transparent),transparent)}.motion{margin-left:auto;font-size:12px}.community-header{position:relative;display:flex;align-items:center;gap:24px;padding:20px max(24px,calc((100vw - 1440px)/2));border-bottom:1px solid var(--border);background:var(--surface)}.community-header>a{color:inherit;text-decoration:none}.community-header nav{display:flex;flex-wrap:wrap;gap:8px}.about{padding:16px 24px}.about summary{cursor:pointer;font-weight:600}.about summary+p{margin:14px 0}.community-back{display:inline-block;margin-bottom:16px}.community-title .community-back{margin:0}.community-actions button,.community-actions a{white-space:nowrap}.community-header nav a{display:flex;align-items:center;gap:8px;padding:10px 12px;border-radius:8px;color:var(--muted);text-decoration:none}.community-header nav a:hover{color:var(--text);background:var(--hover)}.community-header nav a.selected{color:var(--accent);background:var(--subtle)}.community-actions{margin-left:auto;display:flex;gap:10px}.community-main{max-width:1440px;margin:auto;padding:48px 24px;min-height:calc(100vh - 170px)}.community-title{display:flex;justify-content:space-between;align-items:center;margin-bottom:36px;gap:24px}.community-title h1{font-size:clamp(28px,4vw,42px);letter-spacing:-1.3px;margin:8px 0}.eyebrow{font-size:11px;letter-spacing:1.8px;font-weight:600;color:var(--accent)}.community-count{display:grid;text-align:right;gap:3px}.community-count strong{font-size:34px}.community-server-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,380px),1fr));gap:20px}.community-server{min-width:0;padding:26px}.community-server h2{font-size:23px;overflow-wrap:anywhere;margin:10px 0 22px}.server-mark{color:var(--accent);padding:10px;border:1px solid var(--border);border-radius:10px;display:inline-flex}.server-map{display:flex;gap:12px;align-items:center;padding:18px 0;color:var(--muted)}.server-card-footer{display:flex;gap:20px;align-items:end;justify-content:space-between;border-top:1px solid var(--border);padding-top:20px}.server-card-footer>div{display:grid;gap:2px}.server-card-footer strong{font-size:25px}.server-card-footer>span{font-size:11px;text-align:right;max-width:160px}.community-search{display:flex;gap:16px;align-items:end}.community-search label{flex:1}.community-search button{flex:none}.community-main a{color:var(--accent);text-decoration:none}.community-main a:hover{text-decoration:underline}.language select{padding:6px 10px;font-size:12px}.community-footer{position:relative;gap:16px;align-items:center;max-width:1440px;margin:auto;display:flex;justify-content:space-between;padding:24px;color:var(--muted);font-size:12px;border-top:1px solid var(--border)}@media(max-width:700px){.community-header{flex-wrap:wrap;gap:16px;padding:18px}.community-header nav{order:3;width:100%}.community-actions{gap:4px}.community-actions .button,.community-actions button{padding:9px}.community-main{padding:30px 18px}.community-title{align-items:start}.community-count{display:none}.community-search{align-items:stretch;flex-direction:column}.community-footer{gap:16px;flex-wrap:wrap}.panel-heading{flex-wrap:wrap;gap:12px}}
</style>
