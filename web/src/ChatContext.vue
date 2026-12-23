<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, type ChatContext } from './api'
import PlayerName from './PlayerName.vue'
const props = defineProps<{ message?: string; penalty?: string }>()
const data = ref<ChatContext>(), error = ref('')
let alive = true
onMounted(async () => { try { const v = await api<ChatContext>(`/chat/context?${new URLSearchParams(props.message ? { message: props.message } : { penalty: props.penalty || '' })}`); if (alive) data.value = v } catch (e) { if (alive) error.value = e instanceof Error ? e.message : 'Chat unavailable.' } })
onUnmounted(() => { alive = false })
</script>
<template>
  <div class="context"><p v-if="error" class="muted">{{ error }}</p><p v-else-if="!data" class="muted" role="status">Loading chat…</p>
    <template v-else><p class="muted">Chat on {{ data.server_name }} around {{ new Date(data.at).toLocaleString() }}. <template v-if="data.messages.some(m => m.imported)">Some of it is from IW4MAdmin, with its original times, and can be team chat.</template><template v-else>Times are when HiveOps read the line.</template></p>
      <ol v-if="data.messages.length"><li v-for="m in data.messages" :key="m.id" :class="{ chosen: m.id === data.message_id }"><time class="muted">{{ new Date(m.observed_at).toLocaleTimeString() }}</time><PlayerName :id="m.player_id" :name="m.name" /><span>{{ m.message }}</span></li></ol><p v-else class="muted">Nobody wrote anything around then.</p></template></div>
</template>
<style scoped>
.context{white-space:normal;padding:12px 0}ol{list-style:none;padding:0;margin:10px 0 0;max-height:360px;overflow:auto}li{display:flex;flex-wrap:wrap;gap:4px 10px;padding:5px 8px;font-size:13px;overflow-wrap:anywhere}li span{min-width:0;flex:1 1 160px}.chosen{background:var(--hover);border-left:2px solid var(--accent)}
</style>
