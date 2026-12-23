<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, type PublicAnnouncement } from './api'
import { closeAnnouncement, closedAnnouncements, visibleAnnouncements } from './messages'
import Icon from './Icon.vue'
const storage = 'hiveops-closed-announcements'
const list = ref<PublicAnnouncement[]>([]), closed = ref(closedAnnouncements(localStorage.getItem(storage)))
let alive = true
// The page works without this banner, so a failure stays quiet.
async function load() { try { const result = await api<PublicAnnouncement[]>('/public/announcements'); if (alive) list.value = result } catch { /* Shown again at the next try. */ } }
function close(v: PublicAnnouncement) { closed.value = closeAnnouncement(v, closed.value); localStorage.setItem(storage, JSON.stringify(closed.value)) }
const timer = setInterval(() => { if (!document.hidden) void load() }, 60000)
onMounted(load)
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <section v-for="item in visibleAnnouncements(list, closed)" :key="item.id" class="announcement" :aria-label="`Announcement: ${item.title}`"><Icon name="bell" :size="20" /><div><h2>{{ item.title }}<span v-if="item.server_name" class="muted"> · {{ item.server_name }}</span></h2><p>{{ item.content }}</p></div><button class="icon-button" :aria-label="`Close ${item.title}`" @click="close(item)"><Icon name="close" :size="16" /></button></section>
</template>
<style scoped>
.announcement{display:flex;align-items:flex-start;gap:14px;border:1px solid var(--border);border-left:3px solid var(--accent);border-radius:10px;background:var(--surface);padding:16px 18px;margin-bottom:24px}.announcement>svg{color:var(--accent);flex:none;margin-top:2px}.announcement>div{flex:1;min-width:0;overflow-wrap:anywhere}.announcement h2{font-size:15px;margin:0 0 6px}.announcement h2 span{font-weight:400}.announcement p{margin:0;white-space:pre-line}
</style>
