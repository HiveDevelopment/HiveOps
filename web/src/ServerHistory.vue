<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, APIError, type GameEvent } from './api'
import EventList from './EventList.vue'
const props = defineProps<{ serverID: string }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const events = ref<GameEvent[]>(), busy = ref(false), error = ref('')
let alive = true
async function load() {
  busy.value = true
  try { const v = await api<GameEvent[]>(`/servers/${encodeURIComponent(props.serverID)}/events`); if (alive) { events.value = v; error.value = '' } }
  catch (e) { if (alive) { error.value = e instanceof Error ? e.message : 'Log records unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) } }
  finally { busy.value = false }
}
onMounted(load)
onUnmounted(() => { alive = false })
</script>
<template>
  <section class="panel"><div class="panel-heading"><div><h2>Latest records</h2><p class="muted">The last 100 lines HiveOps read, newest first.</p></div><button :disabled="busy" @click="load">Refresh</button></div>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p><EventList v-if="events" :events="events" details /><p v-else-if="busy" class="muted" role="status">Loading…</p></section>
</template>
