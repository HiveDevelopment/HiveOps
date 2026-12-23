<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api, type Tag } from './api'
const props = defineProps<{ playerID: string; tags: Tag[]; canTag: boolean }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const own = ref<Tag[]>([]), all = ref<Tag[]>([]), busy = ref(false), choice = ref('')
const free = computed(() => all.value.filter(a => !own.value.some(o => o.id === a.id)))
watch(() => props.tags, v => { own.value = [...v] }, { immediate: true })
onMounted(async () => { if (props.canTag) try { all.value = await api<Tag[]>('/tags') } catch (e) { emit('error', e) } })
async function change(tag: Tag, on: boolean) {
  busy.value = true
  try { await api(`/players/${encodeURIComponent(props.playerID)}/tags/${encodeURIComponent(tag.id)}`, { method: on ? 'PUT' : 'DELETE' }); own.value = on ? [...own.value, tag] : own.value.filter(v => v.id !== tag.id) }
  catch (e) { emit('error', e) } finally { busy.value = false; choice.value = '' }
}
function add() { const tag = all.value.find(v => v.id === choice.value); if (tag) void change(tag, true) }
</script>
<template><div v-if="own.length || (canTag && all.length)" class="tags"><span v-for="tag in own" :key="tag.id" class="tag">{{ tag.name }}<button v-if="canTag" type="button" :disabled="busy" :aria-label="`Remove tag ${tag.name}`" @click="change(tag, false)">×</button></span><select v-if="canTag && free.length" v-model="choice" aria-label="Add a tag" :disabled="busy" @change="add"><option value="">Add a tag…</option><option v-for="tag in free" :key="tag.id" :value="tag.id">{{ tag.name }}</option></select></div></template>
<style scoped>
.tags{display:flex;flex-wrap:wrap;align-items:center;gap:6px;margin-top:10px}.tag{margin:0}.tag button{border:0;background:none;padding:0 0 0 6px;color:inherit;font-size:14px;line-height:1}select{width:auto;padding:4px 8px;font-size:12px}
</style>
