<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api } from './api'
import ServerBanner from './ServerBanner.vue'
import ServerCommunity from './ServerCommunity.vue'
import type { PublicServer, ServerDetails } from './publicServer'
const props = defineProps<{ server: PublicServer }>()
const root = ref<HTMLElement>(), details = ref<ServerDetails>(), error = ref(''), now = ref(Date.now())
let visible = false, loading = false, mounted = true, observer: IntersectionObserver | undefined, timer: ReturnType<typeof setInterval> | undefined
async function refresh() { if (!visible || loading) return; loading = true; now.value = Date.now(); try { const result = await api<ServerDetails>(`/public/servers/${encodeURIComponent(props.server.id)}`); if (mounted) { details.value = result; error.value = ''; now.value = Date.now() } } catch (e) { if (mounted) { details.value = undefined; error.value = e instanceof Error ? e.message : 'Community feed unavailable.' } } finally { loading = false } }
onMounted(() => { observer = new IntersectionObserver(entries => { visible = entries.some(e => e.isIntersecting); if (visible) void refresh() }, { rootMargin: '150px' }); if (root.value) observer.observe(root.value); timer = setInterval(() => { if (!document.hidden) void refresh() }, 15000) })
onUnmounted(() => { mounted = false; observer?.disconnect(); clearInterval(timer) })
</script>
<template>
  <article ref="root" class="public-server-card">
    <ServerBanner :server="server" />
    <p v-if="error" class="feed-error" role="status">{{ error }}</p>
    <ServerCommunity :server="server" :details="details" :now="now" />
  </article>
</template>
<style scoped>
.public-server-card{background:var(--surface);border:1px solid var(--border);border-radius:10px;overflow:hidden;margin-bottom:28px}.feed-error{font-size:12px;color:var(--danger);padding:10px 18px;margin:0}
</style>
