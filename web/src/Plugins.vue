<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, APIError, type PluginOverview, type PluginState } from './api'
import { emptyRow, pluginStatus } from './plugins'
import Icon from './Icon.vue'
const emit = defineEmits<{ error: [error: unknown] }>()
const overview = ref<PluginOverview>(), editing = ref<PluginState>(), error = ref(''), notice = ref(''), busy = ref(false)
let alive = true
function fail(e: unknown) { if (!alive) return; error.value = e instanceof Error ? e.message : 'Plugins are unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function load() { try { const v = await api<PluginOverview>('/plugins'); if (alive) overview.value = v } catch (e) { fail(e) } }
function edit(plugin: PluginState) { editing.value = JSON.parse(JSON.stringify(plugin)); error.value = ''; notice.value = '' }
async function save() {
  const plugin = editing.value
  if (!plugin) return
  busy.value = true; error.value = ''; notice.value = ''
  try {
    await api(`/plugins/${encodeURIComponent(plugin.id)}`, { method: 'PUT', body: JSON.stringify({ settings: plugin.settings, servers: plugin.servers }) })
    editing.value = undefined; notice.value = `${plugin.name} saved.`; await load()
  } catch (e) { fail(e) } finally { busy.value = false }
}
const serverNames = (plugin: PluginState) => overview.value?.servers.filter(v => plugin.servers.includes(v.id)).map(v => v.name).join(', ')
const timer = setInterval(() => { if (!document.hidden && !busy.value) void load() }, 5000)
onMounted(load)
onUnmounted(() => { alive = false; clearInterval(timer) })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="plugin" :size="24" /></span><div><h1>Plugins</h1><p class="muted">Optional extras that come with HiveOps. Each one is off until you turn it on for a server.</p></div></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p><p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <p v-if="overview?.shadow_mode" class="alert warning">Shadow mode is on. Plugin commands are recorded, but nobody gets an answer.</p>
  <section v-for="plugin in overview?.plugins" :key="plugin.id" class="panel">
    <div class="title"><div class="name"><h2>{{ plugin.name }}<span class="status-pill" :class="pluginStatus(plugin).tone">{{ pluginStatus(plugin).label }}</span></h2><p>{{ plugin.text }}</p><small class="muted">Version {{ plugin.version }} by {{ plugin.author }}<template v-if="plugin.servers.length"> · {{ serverNames(plugin) }}</template></small></div>
      <button v-if="editing?.id !== plugin.id" type="button" :disabled="busy" @click="edit(plugin)">Set up</button></div>
    <p v-if="plugin.problem" class="alert error">{{ plugin.problem }}</p>
    <p v-if="plugin.hidden.length" class="alert warning">These commands do not work, because something else already uses the name: {{ plugin.hidden.join(', ') }}</p>
    <p v-if="plugin.dropped" class="alert warning">{{ plugin.dropped }} log lines came too fast for this plugin and were skipped.</p>
    <form v-if="editing?.id === plugin.id" @submit.prevent="save">
      <fieldset><legend>Servers</legend><label v-for="server in overview?.servers" :key="server.id" class="check"><input v-model="editing.servers" type="checkbox" :value="server.id" /> {{ server.name }}</label><p v-if="!overview?.servers.length" class="muted">Register a server first.</p></fieldset>
      <template v-for="field in editing.fields" :key="field.key">
        <fieldset v-if="field.kind === 'list'"><legend>{{ field.label }}</legend><p v-if="field.help" class="muted">{{ field.help }}</p>
          <div v-for="(row, index) in (editing.settings[field.key] as Record<string, any>[])" :key="index" class="row">
            <label v-for="item in field.fields" :key="item.key" :class="{ check: item.kind === 'switch', wide: item.kind === 'text' && item.max > 40 }">
              <input v-if="item.kind === 'switch'" v-model="row[item.key]" type="checkbox" /><span>{{ item.label }}</span>
              <select v-if="item.kind === 'choice'" v-model="row[item.key]"><option v-for="option in item.options" :key="option.value" :value="option.value">{{ option.label }}</option></select>
              <input v-else-if="item.kind === 'number'" v-model.number="row[item.key]" type="number" :min="item.min" :max="item.max" required />
              <input v-else-if="item.kind === 'text'" v-model="row[item.key]" :maxlength="item.max" :required="item.min > 0" /><small v-if="item.help" class="muted">{{ item.help }}</small></label>
            <button type="button" :aria-label="`Remove row ${index + 1}`" @click="editing.settings[field.key].splice(index, 1)">Remove</button></div>
          <button type="button" :disabled="editing.settings[field.key].length >= field.max" @click="editing.settings[field.key].push(emptyRow(field.fields || []))">Add</button></fieldset>
        <label v-else :class="{ check: field.kind === 'switch' }"><input v-if="field.kind === 'switch'" v-model="editing.settings[field.key]" type="checkbox" /><span>{{ field.label }}</span>
          <select v-if="field.kind === 'choice'" v-model="editing.settings[field.key]"><option v-for="option in field.options" :key="option.value" :value="option.value">{{ option.label }}</option></select>
          <input v-else-if="field.kind === 'number'" v-model.number="editing.settings[field.key]" type="number" :min="field.min" :max="field.max" required />
          <input v-else-if="field.kind === 'text'" v-model="editing.settings[field.key]" :maxlength="field.max" :required="field.min > 0" /><small v-if="field.help" class="muted">{{ field.help }}</small></label>
      </template>
      <div class="form-actions"><button type="button" :disabled="busy" @click="editing = undefined">Cancel</button><button class="primary" :disabled="busy">Save</button></div>
    </form>
  </section>
</template>
<style scoped>
.panel{margin-top:20px;min-width:0}.title{display:flex;gap:16px;align-items:flex-start;justify-content:space-between}.name{min-width:0;overflow-wrap:anywhere}.title button{flex:none}.name p{margin:8px 0}.status-pill{margin-left:10px}fieldset{border:0;border-top:1px solid var(--border);padding:16px 0 0;margin:20px 0 0;min-width:0}legend{float:left;width:100%;font-weight:600;margin-bottom:8px}legend+*{clear:both}.check{display:flex;align-items:center;gap:10px;margin:10px 0}input[type="checkbox"]{width:18px;height:18px;margin:0;padding:0;flex:none;accent-color:var(--accent)}.row{display:flex;flex-wrap:wrap;gap:12px;align-items:flex-start;border-top:1px solid var(--border);padding:12px 0}.row label:not(.check){flex:1 1 150px;min-width:0}.row label.wide{flex:3 1 260px}.row input:not([type="checkbox"]),.row select{width:100%}.row>button{margin-top:22px}small{display:block;margin-top:4px;font-size:12px}.form-actions{margin-top:20px}@media(max-width:600px){.row>button{margin-top:0}}
</style>
