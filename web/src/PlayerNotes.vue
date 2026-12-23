<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, APIError, type GameServer, type PlayerNote } from './api'
import { moderates } from './protection'
const props = defineProps<{ playerID: string; role: string; servers: GameServer[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const notes = ref<PlayerNote[]>(), error = ref(''), busy = ref(false), text = ref(''), server = ref(''), removing = ref('')
const targets = computed(() => moderates(props.role, props.servers))
let alive = true
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'Notes unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function load() { try { const result = await api<PlayerNote[]>(`/players/${encodeURIComponent(props.playerID)}/notes`); if (alive) notes.value = result } catch (e) { fail(e) } }
async function run(action: () => Promise<unknown>) { busy.value = true; error.value = ''; try { await action(); await load(); return true } catch (e) { fail(e); return false } finally { busy.value = false } }
async function add() { if (await run(() => api(`/players/${encodeURIComponent(props.playerID)}/notes`, { method: 'POST', body: JSON.stringify({ server_id: server.value, note: text.value }) }))) text.value = '' }
async function remove(id: string) { await run(() => api(`/notes/${encodeURIComponent(id)}`, { method: 'DELETE' })); removing.value = '' }
watch(targets, list => { if (!list.some(s => s.id === server.value)) server.value = list.length === 1 ? list[0]!.id : '' }, { immediate: true })
onMounted(load)
onUnmounted(() => { alive = false })
</script>
<template>
  <section class="panel notes">
    <h2>Staff notes</h2><p class="muted">Only staff who can moderate a server see its notes. Players never do.</p>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
    <ul v-if="notes?.length"><li v-for="note in notes" :key="note.id"><p>{{ note.note }}</p><div><small class="muted">{{ note.author_name }} · {{ note.server_name || (note.server_id ? 'Removed server' : 'From IW4MAdmin') }} · {{ new Date(note.created_at).toLocaleString() }}</small><span v-if="removing === note.id"><button class="text-button" :disabled="busy" @click="remove(note.id)">Remove note</button><button class="text-button" @click="removing = ''">Keep</button></span><button v-else class="text-button" :disabled="busy" @click="removing = note.id">Remove</button></div></li></ul>
    <p v-else-if="notes" class="muted">No notes yet.</p>
    <form v-if="targets.length" @submit.prevent="add"><label>Server<select v-model="server" required><option value="" disabled>Choose a server</option><option v-for="item in targets" :key="item.id" :value="item.id">{{ item.name }}</option></select></label><label class="text">New note<textarea v-model="text" rows="2" required maxlength="500"></textarea></label><button class="primary" :disabled="busy || !server">Add note</button></form>
  </section>
</template>
<style scoped>
.notes{margin-top:20px;min-width:0}ul{list-style:none;padding:0;margin:0 0 18px}li{border-top:1px solid var(--border);padding:12px 0}li p{margin:0 0 6px;white-space:pre-wrap;overflow-wrap:anywhere}li div{display:flex;flex-wrap:wrap;align-items:center;gap:12px;justify-content:space-between}
form{display:grid;grid-template-columns:minmax(150px,220px) 1fr auto;gap:16px;align-items:end}textarea{width:100%;resize:vertical;font:inherit;color:inherit;background:var(--bg);border:1px solid var(--border);border-radius:8px;padding:10px}@media(max-width:700px){form{grid-template-columns:1fr}}
</style>
