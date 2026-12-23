<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { GameServer, ServerState, LogSourceStatus } from './api'
import { adminURL, type AdminRoute, type ServerTab } from './adminRoutes'
import ServerInventory from './ServerInventory.vue'
import ServerEditor from './ServerEditor.vue'
import ServerHistory from './ServerHistory.vue'
import RconConsole from './RconConsole.vue'
import LogSetup from './LogSetup.vue'
import PlayerSessions from './PlayerSessions.vue'
import Penalties from './Penalties.vue'
import { serverSections } from './navigation'
import { formatMap } from './maps'
import { allowedKinds } from './penalties'
const props = defineProps<{ route: AdminRoute; servers: GameServer[]; states: Record<string, ServerState>; sources: Record<string, LogSourceStatus>; canManage: boolean; owner: boolean; role: string; permissions: string[]; monitoring: boolean }>()
const emit = defineEmits<{ changed: []; navigate: [route: AdminRoute]; error: [error: unknown] }>()
const may = (permission: string) => props.permissions.includes(permission)
const newlySaved = ref<GameServer>()
const target = ref<{ id: string; name: string }>()
watch(() => props.route.serverID, () => { target.value = undefined })
const server = computed(() => props.servers.find(s => s.id === props.route.serverID) || (newlySaved.value?.id === props.route.serverID ? newlySaved.value : undefined))
const canEdit = computed(() => !!server.value && (props.owner || !!server.value.permissions?.manage))
const state = computed(() => server.value && props.states[server.value.id])
const tabs = computed(() => serverSections(server.value, props.permissions, props.owner))
// An address for a tab this account cannot see opens the first one it can.
const current = computed(() => tabs.value.find(t => t.id === props.route.section) || tabs.value[0]!)
const url = (section?: ServerTab) => adminURL({ page: 'servers', serverID: props.route.serverID, mode: 'detail', section })
const editURL = computed(() => adminURL({ page: 'servers', serverID: props.route.serverID, mode: 'edit' }))
function open(id?: string, mode?: 'new' | 'edit' | 'detail', section?: ServerTab) { emit('navigate', { page: 'servers', serverID: id, mode, section }) }
function moderate(player: { id: string; name: string }) { target.value = player; open(props.route.serverID, 'detail', 'penalties') }
function saved(id: string) { emit('changed'); open(id, 'detail', 'console') }
</script>
<template>
  <ServerInventory v-if="!route.mode" :servers="servers" :states="states" :sources="sources" :can-manage="canManage" :can-create="owner" :monitoring="monitoring" @changed="emit('changed')" @error="emit('error', $event)" />
  <template v-else>
    <a class="back" :href="adminURL({ page: 'servers' })">← All servers</a>
    <ServerEditor v-if="(route.mode === 'new' && owner) || (route.mode === 'edit' && server && canEdit)" :key="`${route.mode}:${route.serverID || ''}`" :server="server" :owner="owner" @partial="(id, message) => { open(id, 'edit'); emit('error', new Error(message)) }" @registered="newlySaved = $event; emit('changed')" @saved="saved" @cancel="server ? open(server.id, 'detail') : open()" />
    <template v-else-if="route.mode === 'detail' && server">
      <div class="page-heading hero"><div><h1>{{ server.name }}</h1><p class="muted facts"><span class="mono">{{ server.address.includes(':') ? `[${server.address}]` : server.address }}:{{ server.port }}</span><span class="status-pill" :class="state?.status === 'online' ? 'success' : state?.status === 'unreachable' ? 'danger' : ''">{{ state?.status || (monitoring ? 'Waiting for the first check' : 'Not monitored') }}</span><span v-if="state?.info?.mapname">{{ formatMap(state.info.mapname) }}</span></p></div><a v-if="canEdit" class="button heading-action" :href="editURL">Edit server</a></div>
      <nav class="tabs" aria-label="Server sections"><a v-for="item in tabs" :key="item.label" :href="url(item.id)" :aria-current="item === current ? 'page' : undefined">{{ item.label }}</a></nav>
      <PlayerSessions v-if="current.label === 'Players'" :key="`connections:${server.id}`" :server-i-d="server.id" :can-moderate="allowedKinds(role, server).length > 0 && may('penalties.read')" @moderate="moderate" @error="emit('error', $event)" />
      <Penalties v-else-if="current.id === 'penalties'" :chat="may('chat.read')" :key="`penalties:${server.id}`" :role="role" :servers="[server]" :server-i-d="server.id" :player="target" @closed="target = undefined" @error="emit('error', $event)" />
      <RconConsole v-else-if="current.id === 'console'" :key="server.id" :console="may('rcon.console')" :server="server" :owner="owner" :edit-link="editURL" />
      <template v-else><LogSetup :key="server.id" :server="server" :source="sources[server.id]" :owner="owner" /><ServerHistory v-if="may('activity.read')" :key="`log:${server.id}`" :server-i-d="server.id" @error="emit('error', $event)" /></template>
    </template>
    <section v-else class="panel"><h1>Server unavailable</h1><p class="muted">The server does not exist, or your account cannot access this page.</p></section>
  </template>
</template>
<style scoped>.back{display:inline-block;margin-bottom:16px;color:var(--accent);font-size:13px;text-decoration:none}.back:hover{text-decoration:underline}.facts{display:flex;flex-wrap:wrap;align-items:center;gap:6px 12px}</style>
