<script setup lang="ts">
import { address, addressChanged, openAddress } from './address'
import { computed, nextTick, onMounted, onUnmounted, provide, ref, watch, watchEffect } from 'vue'
import { api, APIError, may, type User, type GameServer, type Diagnostics, type ServerState, type GameEvent, type Summary, type LogSourceStatus, type AlertList } from './api'
import Brand from './Brand.vue'
import Icon from './Icon.vue'
import Dashboard from './Dashboard.vue'
import PlayerDirectory from './PlayerDirectory.vue'
import PlayerProfile from './PlayerProfile.vue'
import BoardPage from './BoardPage.vue'
import { loadStaffPages, pluginPages } from './pluginPages'
import EventList from './EventList.vue'
import Staff from './Staff.vue'
import Account from './Account.vue'
import AuditLog from './AuditLog.vue'
import ChatCommands from './ChatCommands.vue'
import Reports from './Reports.vue'
import Protection from './Protection.vue'
import LiveRadar from './LiveRadar.vue'
import CheatDetection from './CheatDetection.vue'
import GameScript from './GameScript.vue'
import Plugins from './Plugins.vue'
import Alerts from './Alerts.vue'
import Messages from './Messages.vue'
import Ranks from './Ranks.vue'
import ServerWorkspace from './ServerWorkspace.vue'
import CommandPalette from './CommandPalette.vue'
import SearchButton from './SearchButton.vue'
import { groups, menuFor } from './navigation'
import { adminURL, isStaffRoute, parseAdminRoute, type AdminRoute } from './adminRoutes'
import ChatSearch from './ChatSearch.vue'
import StaffList from './StaffList.vue'
import SiteSettings from './SiteSettings.vue'
import { t } from './lang'
import { look, pageTitle, siteName, theme, toggleTheme } from './look'
import FestiveArt from './FestiveArt.vue'
import FestiveDrift from './FestiveDrift.vue'
import PublicWebfront from './PublicWebfront.vue'
import { mergeActivity } from './events'
import { permissions, profileLinks } from './links'
import { isSearchKey } from './palette'
import { providerName } from './labels'

const route = ref(parseAdminRoute(address()))
const publicPage = ref(!isStaffRoute(address()))
function setRoute(to: string) { openAddress(to); syncPublicRoute() }
function showLogin() { setRoute('/login') }
function showAdmin() { setRoute('/admin/dashboard') }
function showCommunity() { setRoute('/servers') }
let shown = address()
function syncPublicRoute() {
  if (shown === address()) return
  shown = address()
  publicPage.value = !isStaffRoute(address())
  route.value = parseAdminRoute(address())
  error.value = ''; mobileOpen.value = false
  if (user.value && !publicPage.value && (page.value === 'activity' || page.value === 'dashboard')) void reload()
}
const user = ref<User | null>(null)
provide(profileLinks, computed(() => !publicPage.value && may(user.value, 'players.read')))
provide(permissions, computed(() => publicPage.value ? [] : user.value?.permissions || []))
const servers = ref<GameServer[]>([])
const diagnostics = ref<Diagnostics | null>(null)
const states = ref<Record<string, ServerState>>({})
const sources = ref<Record<string, LogSourceStatus>>({})
const summary = ref<Summary | null>(null)
const activity = ref<GameEvent[]>([])
const alerts = ref(0)
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const searching = ref(false), publicEnabled = ref(true)
// Visitors search what is public. The sign-in page and disabled community pages offer no search.
const canSearch = computed(() => !loading.value && (user.value ? !user.value.must_enroll || (publicPage.value && publicEnabled.value) : publicPage.value && publicEnabled.value))
function searchKey(event: KeyboardEvent) { if (isSearchKey(event) && canSearch.value) { event.preventDefault(); searching.value = !searching.value || event.key === '/' } }
const page = computed(() => user.value?.must_enroll ? 'account' : route.value.page)
function serverRoute(target: AdminRoute) { setRoute(adminURL(target)) }
const menu = computed(() => menuFor(user.value))
const opened = computed(() => page.value === 'account' || menu.value.some(g => g.entries.some(e => e.page === page.value)))
const count = (target: string) => target === 'servers' ? String(servers.value.length) : target === 'alerts' && alerts.value ? String(alerts.value) : ''
const pageLabel = computed(() => t(page.value === 'account' ? 'My account' : groups.flatMap(g => g.entries).find(e => e.page === page.value)?.label || 'Dashboard'))
watchEffect(() => { if (!publicPage.value) pageTitle(user.value ? pageLabel.value : t('Sign in'), true) })
const username = ref('admin')
const password = ref('')
const withCode = ref(false), second = ref(''), asksSecond = ref(false)
const canManage = computed(() => user.value?.role === 'owner' || user.value?.role === 'admin')
const initials = computed(() => (user.value?.username || '').slice(0, 2).toUpperCase())
const collapsed = ref(localStorage.getItem('hiveops-sidebar') === 'collapsed')
const mobileOpen = ref(false)
const mobileQuery = window.matchMedia('(max-width: 850px)')
const isMobile = ref(mobileQuery.matches)
const sidebarElement = ref<HTMLElement | null>(null)
const navigationExpanded = computed(() => isMobile.value ? mobileOpen.value : !collapsed.value)
function updateBreakpoint() { isMobile.value = mobileQuery.matches; if (!isMobile.value) mobileOpen.value = false }
const refreshedAt = ref<number | null>(null)
const streamState = ref('connecting')
let activitySource: EventSource | undefined
function stopActivity() { const source = activitySource; activitySource = undefined; source?.close(); streamState.value = 'paused' }
function startActivity() {
  if (!may(user.value, 'activity.read') || user.value?.must_enroll || document.hidden || activitySource) return
  const source = new EventSource('/api/activity/stream'); activitySource = source; streamState.value = 'connecting'
  source.onopen = () => { if (activitySource === source) streamState.value = 'live' }
  source.onerror = () => { if (activitySource === source) streamState.value = 'reconnecting' }
  source.addEventListener('reset', event => { if (activitySource !== source) return; try { const records = JSON.parse((event as MessageEvent).data); if (Array.isArray(records)) activity.value = records.slice(0, 100) } catch { streamState.value = 'reconnecting' } })
  source.addEventListener('activity', event => { if (activitySource !== source) return; try { activity.value = mergeActivity(activity.value, JSON.parse((event as MessageEvent).data)) } catch { streamState.value = 'reconnecting' } })
  source.addEventListener('unavailable', () => { if (activitySource !== source) return; stopActivity(); streamState.value = 'reconnecting' })
  source.addEventListener('session-expired', () => { if (activitySource !== source) return; showError(new APIError('Your session expired. Sign in again.', 401)) })
}
function visibilityChanged() { if (document.hidden) stopActivity(); else startActivity() }
async function toggleSidebar() { if (isMobile.value) { mobileOpen.value = !mobileOpen.value; if (mobileOpen.value) { await nextTick(); sidebarElement.value?.querySelector<HTMLElement>('nav a')?.focus() } } else { collapsed.value = !collapsed.value; localStorage.setItem('hiveops-sidebar', collapsed.value ? 'collapsed' : 'expanded') } }

function showError(e: unknown) {
  error.value = e instanceof Error ? e.message : 'Something went wrong.'
  if (e instanceof APIError && e.status === 401) { user.value = null; clearData() }
}
function clearData() { stopActivity(); pluginPages.staff = undefined; servers.value = []; states.value = {}; sources.value = {}; diagnostics.value = null; summary.value = null; activity.value = []; alerts.value = 0 }
function passwordChanged() { user.value = null; clearData(); error.value = ''; notice.value = 'Password updated. Sign in again.'; showLogin() }
async function refresh() {
  const accountId = user.value?.id
  const me = await api<User>('/auth/me')
  if (user.value?.id !== accountId) return
  user.value = me
  if (me.must_enroll) { clearData(); return }
  const [list, health, snapshots, logs, totals, open] = await Promise.all([api<GameServer[]>('/servers'), api<Diagnostics>('/diagnostics'), api<Record<string, ServerState>>('/server-states'), api<Record<string, LogSourceStatus>>('/log-sources'), api<Summary>('/overview'), may(me, 'alerts.read') ? api<AlertList>('/alerts') : undefined])
  if (user.value?.id !== accountId) return
  servers.value = list; diagnostics.value = health; states.value = snapshots; sources.value = logs; summary.value = totals; alerts.value = open?.total || 0; refreshedAt.value = Date.now()
  if (!may(me, 'activity.read')) { stopActivity(); activity.value = []; return }
  if ((page.value === 'dashboard' || page.value === 'activity') && streamState.value !== 'live') { const records = await api<GameEvent[]>('/activity'); if (user.value?.id === accountId) activity.value = records }
  startActivity()
}
// Plugins are turned on and off while people are looking, so this is asked again with each page.
watch([() => user.value?.id, page, () => route.value.playerID], () => { if (user.value && !user.value.must_enroll && may(user.value, 'players.read') && ['leaderboard', 'players'].includes(page.value)) void loadStaffPages() }, { immediate: true })
async function login() {
  busy.value = true; error.value = ''; notice.value = ''
  try {
    const body = { username: username.value, two_factor_code: second.value, ...(withCode.value ? { code: password.value } : { password: password.value }) }
    user.value = await api<User>(withCode.value ? '/auth/game-code' : '/auth/login', { method: 'POST', body: JSON.stringify(body) })
    password.value = ''; second.value = ''; asksSecond.value = false
    if (!address().startsWith('/admin')) showAdmin()
    await refresh()
  } catch (e) {
    showError(e)
    if (e instanceof APIError && e.twoFactor) {
      if (!asksSecond.value) error.value = withCode.value ? 'This account uses two-factor login, and your game code is used up. Ask for a new one in game, then enter both codes.' : ''
      asksSecond.value = true; second.value = ''
      if (withCode.value) password.value = ''
    }
  } finally { busy.value = false }
}
async function logout() {
  busy.value = true; error.value = ''
  try { await api('/auth/logout', { method: 'POST' }); user.value = null; clearData(); showCommunity() }
  catch (e) { showError(e) } finally { busy.value = false }
}
async function reload() { if (busy.value) return; error.value = ''; busy.value = true; try { await refresh() } catch (e) { showError(e) } finally { busy.value = false } }
let refreshTimer: ReturnType<typeof setInterval> | undefined
let polling = false
onUnmounted(() => { window.removeEventListener('keydown', searchKey); clearInterval(refreshTimer); stopActivity(); mobileQuery.removeEventListener('change', updateBreakpoint); document.removeEventListener('visibilitychange', visibilityChanged); window.removeEventListener(addressChanged, syncPublicRoute) })
onMounted(async () => {
  window.addEventListener(addressChanged, syncPublicRoute)
  window.addEventListener('keydown', searchKey)
  mobileQuery.addEventListener('change', updateBreakpoint)
  document.addEventListener('visibilitychange', visibilityChanged)
  try { user.value = await api<User>('/auth/me'); await refresh() }
  catch (e) { if (!(e instanceof APIError && e.status === 401)) showError(e) }
  finally { loading.value = false }
  refreshTimer = setInterval(async () => { if (!user.value || document.hidden || polling || busy.value) return; polling = true; try { await refresh() } catch (e) { showError(e) } finally { polling = false } }, 5000)
})
</script>

<template>
  <div v-if="loading" class="initial-state" role="status"><Brand /></div>
  <PublicWebfront v-else-if="publicPage" :signed-in="!!user" @search="searching = true" @enabled="publicEnabled = $event" @theme="toggleTheme" />
  <main v-else-if="!user" class="login-layout">
    <template v-if="look.festive"><div class="login-garland"><FestiveArt :season="look.festive" kind="garland" /></div><FestiveDrift :season="look.festive" /></template>
    <div class="login-panel">
      <Brand />
      <div class="login-heading"><h1>{{ t('Welcome back') }}</h1><p class="muted">{{ t('Sign in to your {0} workspace.', siteName) }}</p></div>
      <p v-if="error" class="alert error" role="alert">{{ error }}</p>
      <p v-if="notice" class="alert" role="status">{{ notice }}</p>
      <form @submit.prevent="login" class="login-form">
        <label>{{ t('Username') }}<input v-model="username" autocomplete="username" required maxlength="64" /></label>
        <label v-if="withCode">{{ t('Code from game chat') }}<input v-model="password" autocomplete="one-time-code" required maxlength="32" /></label>
        <label v-else>{{ t('Password') }}<input v-model="password" type="password" autocomplete="current-password" required maxlength="72" /></label>
        <label v-if="withCode || asksSecond">{{ t('Code from your authenticator app') }}<input v-model="second" autocomplete="one-time-code" :required="asksSecond" maxlength="32" /><small v-if="withCode && !asksSecond" class="muted">{{ t('Only if two-factor login is on. A backup code also works.') }}</small></label>
        <button class="primary" :disabled="busy">{{ busy ? t('Signing in…') : t('Sign in') }}<Icon name="arrow" :size="16" /></button>
      </form>
      <button class="text-button" @click="withCode = !withCode; password = ''; second = ''; asksSecond = false; error = ''">{{ withCode ? t('Use my password') : t('Use a code from game chat') }}</button>
      <a class="button text-button" href="/servers">← {{ t('Browse community') }}</a>
      <p class="setup-help">First installation? Create your owner account:<br/><code>hiveops --setup-admin --username admin</code></p>
      <p class="setup-help">Forgotten password? On the HiveOps host, run:<br/><code>hiveops --reset-password --username admin</code></p>
      <div class="login-footer"><span>Modern game server administration.</span><button v-if="!look.lock_theme" class="icon-button" :aria-label="theme === 'dark' ? 'Use light theme' : 'Use dark theme'" @click="toggleTheme"><Icon :name="theme === 'dark' ? 'sun' : 'moon'" /></button></div>
    </div>
  </main>
  <div v-else class="workspace" :class="{ 'sidebar-collapsed': collapsed, 'mobile-open': mobileOpen }" @keydown.esc="mobileOpen = false">
    <button v-if="mobileOpen" class="sidebar-backdrop" aria-label="Close navigation" @click="mobileOpen = false"></button>
    <aside ref="sidebarElement" class="sidebar" aria-label="Main navigation" :inert="isMobile && !mobileOpen" :aria-hidden="isMobile && !mobileOpen ? true : undefined">
      <div class="sidebar-brand"><Brand /></div>
      <nav>
        <div v-for="group in menu" :key="group.label" class="nav-group"><span class="nav-group-label">{{ t(group.label) }}</span><a v-for="entry in group.entries" :key="entry.page" :href="adminURL({ page: entry.page })" :class="{ active: page === entry.page }" :aria-current="page === entry.page ? 'page' : undefined" :title="t(entry.label)" @click="mobileOpen = false"><Icon :name="entry.icon" /><span>{{ t(entry.label) }}</span><small v-if="count(entry.page)">{{ count(entry.page) }}</small></a></div>
      </nav>
      <div class="sidebar-footer"><a class="button text-button" href="/servers">{{ t('Community webfront') }}</a><span>HiveSoftware</span><small>HiveOps {{ diagnostics?.version }}</small></div>
    </aside>
    <div class="main-column" :inert="isMobile && mobileOpen">
      <header class="topbar"><button class="icon-button sidebar-toggle" aria-label="Toggle navigation" :aria-expanded="navigationExpanded" @click="toggleSidebar"><Icon name="menu" :size="18" /></button><span class="breadcrumb">{{ pageLabel }}</span><SearchButton v-if="canSearch" :label="t('Search…')" @open="searching = true" /><div class="account"><a v-if="may(user, 'alerts.read') && !user.must_enroll" class="button icon-button bell" :href="adminURL({ page: 'alerts' })" :aria-label="alerts ? `Alerts, ${alerts} new` : 'Alerts'"><Icon name="bell" :size="17" /><span v-if="alerts" aria-hidden="true">{{ alerts > 99 ? '99+' : alerts }}</span></a><button v-if="!look.lock_theme" class="icon-button" :aria-label="theme === 'dark' ? 'Use light theme' : 'Use dark theme'" @click="toggleTheme"><Icon :name="theme === 'dark' ? 'sun' : 'moon'" :size="17" /></button><details class="account-menu"><summary><span class="avatar">{{ initials }}</span><span>{{ user.username }}</span><Icon name="chevron" :size="16" /></summary><div class="account-dropdown"><span class="account-role">{{ user.role }}</span><a class="button text-button" :href="adminURL({ page: 'account' })" @click="($event.currentTarget as HTMLElement).closest('details')?.removeAttribute('open')">{{ t('My account') }}</a><button class="text-button" :disabled="busy" @click="logout"><Icon name="logout" :size="16" />{{ t('Sign out') }}</button></div></details></div><FestiveArt v-if="look.festive" class="quiet" :season="look.festive" kind="garland" /></header>
      <main class="content" id="main-content">
        <p v-if="error" class="alert error" role="alert">{{ error }}</p>
        <section v-if="!opened" class="panel"><h1>Page unavailable</h1><p class="muted">This section does not exist or your account cannot open it.</p><a class="button" :href="adminURL({ page: 'dashboard' })">Open dashboard</a></section>
        <Dashboard v-else-if="page === 'dashboard'" :permissions="user.permissions" :servers="servers" :states="states" :sources="sources" :summary="summary" :diagnostics="diagnostics" :activity="activity" :owner="user.role === 'owner'" @error="showError" />
        <ServerWorkspace v-else-if="page === 'servers'" :route="route" :servers="servers" :states="states" :sources="sources" :can-manage="canManage" :owner="user.role === 'owner'" :role="user.role" :permissions="user.permissions" :monitoring="diagnostics?.game_monitoring || false" @changed="reload" @navigate="serverRoute" @error="showError" />
        <template v-else-if="page === 'players'"><PlayerProfile v-if="route.playerID" :key="route.playerID" :player-i-d="route.playerID" :tab="route.tab" :part="route.part" :permissions="user.permissions" :role="user.role" :servers="servers" @error="showError" /><KeepAlive><PlayerDirectory v-if="!route.playerID" :text="route.search" :permissions="user.permissions" :role="user.role" :servers="servers" @error="showError" /></KeepAlive></template>
        <BoardPage v-else-if="page === 'leaderboard'" @error="showError" />
        <template v-else-if="page === 'activity'"><div class="page-heading hero"><span class="hero-icon"><Icon name="activity" :size="24" /></span><div><h1>Live activity</h1><p class="muted">The latest 100 lines from the game logs of your servers.</p></div><button class="heading-action" :disabled="busy" @click="reload">Refresh</button></div><section class="panel"><div class="panel-heading"><h2>Latest events</h2><span class="live-indicator" :class="{ warning: streamState !== 'live' }"><span></span>{{ streamState === 'live' ? 'Live stream connected' : 'Reconnecting · periodic refresh active' }}</span></div><EventList :events="activity" details /><p class="table-note">Times are when HiveOps read the line, so imported old logs show the import time. Typed commands are not quoted here.</p></section></template>
        <ChatSearch v-else-if="page === 'chat'" :text="route.search" :message="route.message" :servers="servers" @error="showError" />
        <StaffList v-else-if="page === 'team'" @error="showError" />
        <SiteSettings v-else-if="page === 'site'" :part="route.part" :two-factor="user.two_factor" @error="showError" />
        <Staff v-else-if="page === 'staff' && user.role === 'owner'" />
        <ChatCommands v-else-if="page === 'commands'" :owner="user.role === 'owner'" :servers="servers" @error="showError" />
        <Reports v-else-if="page === 'reports'" :servers="servers" @error="showError" />
        <Protection v-else-if="page === 'protection' && user.role !== 'viewer'" :role="user.role" :servers="servers" @error="showError" />
        <LiveRadar v-else-if="page === 'radar'" :part="route.part" :role="user.role" :servers="servers" @error="showError" />
        <CheatDetection v-else-if="page === 'cheats'" :role="user.role" :servers="servers" @error="showError" />
        <GameScript v-else-if="page === 'script' && user.role === 'owner'" @error="showError" />
        <Plugins v-else-if="page === 'plugins' && user.role === 'owner'" @error="showError" />
        <Alerts v-else-if="page === 'alerts'" :servers="servers" :states="states" :monitoring="diagnostics?.game_monitoring || false" @changed="reload" @error="showError" />
        <Messages v-else-if="page === 'messages' && user.role === 'owner'" :servers="servers" @error="showError" />
        <Ranks v-else-if="page === 'ranks' && user.role === 'owner'" :servers="servers" @error="showError" />
        <Account v-else-if="page === 'account'" :user="user" @changed="passwordChanged" @updated="reload" @error="showError" />
        <AuditLog v-else-if="page === 'audit'" />
        <template v-else-if="page === 'diagnostics'"><div class="page-heading hero"><span class="hero-icon"><Icon name="activity" :size="24" /></span><div><h1>Diagnostics</h1><p class="muted">Application health, data processing, and log collection.</p></div><button class="heading-action" :disabled="busy" @click="reload">Refresh</button></div><section class="panel"><h2>Application</h2><dl class="diagnostics"><div><dt>Database provider</dt><dd>{{ providerName(diagnostics?.database_provider) }}</dd></div><div><dt>Uptime at last refresh</dt><dd>{{ diagnostics?.uptime_seconds.toLocaleString() }} seconds</dd></div><div><dt>Operation mode</dt><dd>{{ diagnostics?.shadow_mode ? 'Shadow' : 'Control mode (per-server policy)' }}</dd></div><div><dt>Game monitoring</dt><dd>{{ diagnostics?.game_monitoring ? 'Read-only information queries' : 'Disabled' }}</dd></div><div><dt>Event processing</dt><dd>{{ user.role === 'owner' ? (diagnostics?.event_processing?.error || 'Running') : 'Owner only' }}</dd></div><div v-if="user.role === 'owner'"><dt>Player history preparation</dt><dd>{{ diagnostics?.event_processing?.player_history_error || 'No preparation errors reported' }}</dd></div><div><dt>Pending records</dt><dd>{{ summary?.pending.toLocaleString() ?? '—' }}</dd></div><div><dt>Version</dt><dd>{{ diagnostics?.version }}</dd></div></dl></section><section class="panel log-diagnostics"><div class="panel-heading"><h2>Live log sources</h2><span class="muted">{{ Object.keys(sources).length }} configured</span></div><p v-if="!Object.keys(sources).length" class="muted">Configure a source file with HIVEOPS_LOG_SOURCES_FILE, then restart HiveOps. Each source needs a registered server ID and a readable game log path.</p><div v-for="source in sources" :key="source.server_id" class="log-source"><strong>{{ servers.find(s => s.id === source.server_id)?.name || source.server_id }}</strong><span class="status-pill" :class="source.error ? 'danger' : 'success'">{{ source.status }}</span><p class="muted">{{ source.position.toLocaleString() }} bytes read · {{ source.imported_this_run.toLocaleString() }} {{ source.imported_this_run === 1 ? 'record' : 'records' }} since HiveOps started</p><p v-if="source.error" class="error-text">{{ source.error }}</p></div></section></template>
      </main>
      <footer class="page-footer"><span>{{ look.name ? 'Powered by HiveOps' : 'Modern game server administration.' }}</span><span v-if="refreshedAt">Last refreshed {{ new Date(refreshedAt).toLocaleTimeString() }}</span></footer>
    </div>
  </div>
  <CommandPalette v-if="searching && canSearch" :user="user && !user.must_enroll ? user : null" :servers="servers" :on-public="publicPage" @close="searching = false" @theme="toggleTheme" @sign-in="showLogin" @sign-out="logout" @error="showError" />
</template>
