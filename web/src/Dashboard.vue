<script setup lang="ts">
import type { GameServer, ServerState, Summary, Diagnostics, LogSourceStatus, GameEvent } from './api'
import { computed } from 'vue'
import Icon from './Icon.vue'
import EventList from './EventList.vue'
import StaffBoard from './StaffBoard.vue'
import { adminURL } from './adminRoutes'
import { providerName } from './labels'
const props = defineProps<{ owner: boolean; permissions: string[]; servers: GameServer[]; states: Record<string, ServerState>; summary: Summary | null; diagnostics: Diagnostics | null; sources: Record<string, LogSourceStatus>; activity: GameEvent[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const online = computed(() => props.servers.filter(s => props.states[s.id]?.status === 'online').length)
const sourceList = computed(() => Object.values(props.sources))
function sourceName(id: string) { return props.servers.find(s => s.id === id)?.name || id }
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="dashboard" :size="24" /></span><div><h1>Dashboard</h1><p class="muted">Manage your game servers, player activity, and community.</p></div></div>
  <div v-if="diagnostics?.shadow_mode" class="mode-notice"><Icon name="shield" :size="24" /><div><strong>Shadow mode is enabled</strong><p>HiveOps is observing. Monitoring and log collection do not issue game-changing commands.</p></div></div>
  <div v-reveal class="stats-grid">
    <article class="stat-panel"><Icon name="server" :size="21" /><span>GAME SERVERS</span><strong>{{ servers.length }}</strong><small>Registered in HiveOps</small></article>
    <article class="stat-panel green"><Icon name="activity" :size="21" /><span>REACHABLE SERVERS</span><strong>{{ online }}</strong><small>{{ diagnostics?.game_monitoring ? 'Answered the latest check' : 'Game monitoring is off' }}</small></article>
    <article class="stat-panel yellow"><Icon name="users" :size="21" /><span>PLAYERS SEEN</span><strong>{{ summary?.players?.toLocaleString() ?? '—' }}</strong><small>{{ summary?.players == null ? 'Player history is being prepared' : 'Seen on servers you can view' }}</small></article>
    <article class="stat-panel purple"><Icon name="log" :size="21" /><span>LOG RECORDS</span><strong>{{ summary?.processed.toLocaleString() ?? '—' }}</strong><small>{{ summary?.pending.toLocaleString() ?? '—' }} waiting to be processed</small></article>
  </div>
  <StaffBoard :reports="permissions.includes('reports.read')" @error="emit('error', $event)" />
  <section v-reveal class="panel"><div class="panel-heading"><div><h2>Monitoring health</h2><p class="muted">The database and the game logs HiveOps reads.</p></div></div><div class="health-grid"><div class="storage-tile"><span class="section-label">DATABASE</span><strong class="provider-name">{{ providerName(diagnostics?.database_provider) }}</strong><span class="status-pill success"><span></span>Connected</span><small class="muted">HiveOps {{ diagnostics?.version }}</small></div><div class="sources-tile"><div class="sources-title"><span class="section-label">GAME LOGS</span><span class="muted">{{ sourceList.length }} configured</span></div><div v-if="!sourceList.length" class="source-empty"><Icon name="log" /><div><strong>No live log sources configured</strong><p class="muted">Register a server, then configure its game log to start collecting activity.</p></div><a class="button text-button" :href="adminURL({ page: 'diagnostics' })">View diagnostics <Icon name="arrow" :size="16" /></a></div><div v-for="source in sourceList" :key="source.server_id" class="source-row"><div><strong>{{ sourceName(source.server_id) }}</strong><small class="muted">{{ source.position.toLocaleString() }} bytes read</small></div><span class="status-pill" :class="source.status === 'error' ? 'danger' : 'success'"><span></span>{{ source.status }}</span></div></div></div></section>
  <div class="dashboard-bottom"><div class="quick-list"><section v-reveal class="panel quick-access"><span class="quick-icon"><Icon name="server" :size="22" /></span><h2>Server management</h2><p class="muted">Settings, console and players of each server.</p><a class="button text-button" :href="adminURL({ page: 'servers' })">View game servers <Icon name="arrow" :size="16" /></a></section><section v-if="permissions.includes('players.read')" v-reveal class="panel quick-access"><span class="quick-icon"><Icon name="users" :size="22" /></span><h2>Player directory</h2><p class="muted">Search everybody seen on your servers.</p><a class="button text-button" :href="adminURL({ page: 'players' })">Browse players <Icon name="arrow" :size="16" /></a></section></div><section v-if="permissions.includes('activity.read')" v-reveal class="panel recent-panel"><div class="panel-heading"><h2>Recent activity</h2><a class="button text-button" :href="adminURL({ page: 'activity' })">View all <Icon name="arrow" :size="14" /></a></div><EventList :events="activity.slice(0, 6)" /></section></div>
</template>
