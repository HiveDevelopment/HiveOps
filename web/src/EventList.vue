<script setup lang="ts">
import type { GameEvent } from './api'
import { eventDescription, eventKind } from './events'
withDefaults(defineProps<{ events: GameEvent[]; details?: boolean }>(), { details: false })
function pretty(payload: string) { try { return JSON.stringify(JSON.parse(payload), null, 2) } catch { return payload } }
</script>
<template>
  <div v-if="!events.length" class="empty-state compact"><p>No activity recorded yet.</p><span class="muted">Events will appear as configured logs are collected or imported.</span></div>
  <ol v-else class="activity-list"><li v-for="event in events" :key="event.id"><span class="event-dot" :class="event.kind === 'PlayerConnected' ? 'success' : event.kind === 'LogStreamReset' ? 'warning' : ''"></span><div class="event-body"><p>{{ eventDescription(event) }}</p><div class="event-meta"><span class="event-kind">{{ eventKind(event.kind) }}</span><span v-if="event.server_name">{{ event.server_name }}</span><time :datetime="new Date(event.ingested_at).toISOString()" :title="`Recorded ${new Date(event.ingested_at).toLocaleString()}`">{{ new Date(event.ingested_at).toLocaleTimeString() }}</time></div><details v-if="details" class="record-details"><summary>Original record</summary><p>{{ event.kind }}, byte {{ event.position }}</p><pre>{{ pretty(event.payload) }}</pre></details></div></li></ol>
</template>
