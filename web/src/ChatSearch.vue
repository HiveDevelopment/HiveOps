<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from 'vue'
import { api, APIError, type ChatMessage, type GameServer, type Paged } from './api'
import { dayEnd, dayStart } from './search'
import ChatContext from './ChatContext.vue'
import Icon from './Icon.vue'
import PlayerName from './PlayerName.vue'
import Pager from './Pager.vue'
const props = defineProps<{ servers: GameServer[]; player?: string; text?: string; message?: string }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const words = ref(''), server = ref(''), from = ref(''), to = ref(''), data = ref<Paged<ChatMessage>>(), error = ref(''), busy = ref(false), open = ref('')
let version = 0
async function load(page = 1) {
  const current = ++version; busy.value = true; error.value = ''; open.value = ''
  const query = new URLSearchParams({ page: String(page), page_size: '25' })
  for (const [k, v] of [['player_id', props.player], ['q', words.value.trim()], ['server_id', server.value], ['from', dayStart(from.value)], ['to', dayEnd(to.value)]] as const) if (v) query.set(k, String(v))
  try { const v = await api<Paged<ChatMessage>>(`/chat?${query}`); if (current === version) data.value = v }
  catch (e) { if (current === version) { data.value = undefined; error.value = e instanceof Error ? e.message : 'Chat history unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) } }
  finally { if (current === version) busy.value = false }
}
async function start() { if (props.text !== undefined) { words.value = props.text; server.value = from.value = to.value = '' } const message = props.message; await load(); if (message && message === props.message) open.value = message }
onMounted(start)
watch(() => [props.text, props.message], start)
onUnmounted(() => { version++ })
</script>
<template>
  <div v-if="!player" class="page-heading hero"><span class="hero-icon"><Icon name="search" :size="24" /></span><div><h1>Chat search</h1><p class="muted">Public chat on servers you can view. Typed commands are not kept here, and team chat only when it came from IW4MAdmin.</p></div></div>
  <section class="panel chat"><h2 v-if="player">Chat</h2>
    <form class="fields" @submit.prevent="load()"><label>Words<input v-model="words" type="search" maxlength="128" placeholder="All of these words" /></label><label>Server<select v-model="server"><option value="">All servers I can view</option><option v-for="s in servers" :key="s.id" :value="s.id">{{ s.name }}</option></select></label><label>From<input v-model="from" type="date" /></label><label>To<input v-model="to" type="date" /></label><button class="primary" :disabled="busy">Search</button></form>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
    <template v-if="data"><ul v-if="data.items.length"><li v-for="m in data.items" :key="m.id"><div class="line"><time class="muted">{{ new Date(m.observed_at).toLocaleString() }}</time><PlayerName :id="player ? undefined : m.player_id" :name="m.name" /><span class="text">{{ m.message }}</span><small class="muted">{{ m.server_name }}<template v-if="m.imported"> · from IW4MAdmin</template></small><button class="text-button" :aria-expanded="open === m.id" @click="open = open === m.id ? '' : m.id">{{ open === m.id ? 'Close' : 'Around it' }}</button></div><ChatContext v-if="open === m.id" :message="m.id" /></li></ul><p v-else class="muted">Nothing found.</p><Pager :data="data" :busy="busy" what="messages" @go="load" /></template>
    <p v-else-if="busy" class="muted" role="status">Searching…</p>
    <p class="table-note">Times are when HiveOps read the line, so imported old logs show the import time. Messages from IW4MAdmin have their original time and can be team chat.</p></section>
</template>
<style scoped>
.chat{margin-top:20px;min-width:0}ul{list-style:none;padding:0;margin:0}li{border-top:1px solid var(--border)}.line{display:flex;flex-wrap:wrap;align-items:baseline;gap:6px 12px;padding:10px 0;overflow-wrap:anywhere}.line time{font-size:12px}.text{flex:1 1 220px;min-width:0}
</style>
