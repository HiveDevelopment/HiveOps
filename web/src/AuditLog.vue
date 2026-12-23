<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { api, type AuditRecord, type Paged } from './api'
import { actionGroups, dayEnd, dayStart } from './search'
import Icon from './Icon.vue'
import Pager from './Pager.vue'
import PlayerName from './PlayerName.vue'
import { auditLabel, isPlayerID } from './labels'
const data = ref<Paged<AuditRecord>>(), busy = ref(false), error = ref('')
const actor = ref(''), action = ref(''), target = ref(''), from = ref(''), to = ref('')
let version = 0
async function load(page = 1) {
  const current = ++version; busy.value = true; error.value = ''
  const query = new URLSearchParams({ page: String(page), page_size: '50' })
  for (const [k, v] of [['actor', actor.value.trim()], ['action', action.value], ['target', target.value.trim()], ['from', dayStart(from.value)], ['to', dayEnd(to.value)]] as const) if (v) query.set(k, String(v))
  try { const v = await api<Paged<AuditRecord>>(`/audit-log?${query}`); if (current === version) data.value = v }
  catch (e) { if (current === version) error.value = e instanceof Error ? e.message : 'Audit log unavailable.' }
  finally { if (current === version) busy.value = false }
}
onMounted(() => load())
onUnmounted(() => { version++ })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="log" :size="24" /></span><div><h1>Audit log</h1><p class="muted">Sign-ins, penalties and changes made by staff.</p></div><button class="heading-action" :disabled="busy" @click="load(data?.page || 1)">Refresh</button></div>
  <section class="panel">
    <form class="fields audit" @submit.prevent="load()"><label>Who<input v-model="actor" type="search" maxlength="64" placeholder="Staff name" /></label><label>What<select v-model="action"><option value="">Everything</option><option v-for="[value, label] in actionGroups" :key="value" :value="value">{{ label }}</option></select></label><label>Player, account or server<input v-model="target" type="search" maxlength="64" placeholder="Name or ID" /></label><label>From<input v-model="from" type="date" /></label><label>To<input v-model="to" type="date" /></label><button class="primary" :disabled="busy">Search</button></form>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
    <div v-if="data?.items.length" class="table-container"><table v-stack><thead><tr><th>Time</th><th>Who</th><th>What</th><th>About</th></tr></thead><tbody><tr v-for="r in data.items" :key="r.id"><td>{{ new Date(r.created_at * 1000).toLocaleString() }}</td><td>{{ r.actor_name }}</td><td class="action" :title="r.action">{{ auditLabel(r.action) }}</td><td><PlayerName v-if="r.target_name && isPlayerID(r.target_id)" :id="r.target_id" :name="r.target_name" /><template v-else-if="r.target_name">{{ r.target_name }}</template><span v-else-if="/^[0-9A-Z]{20,}$/i.test(r.target_id)" class="mono id">{{ r.target_id }}</span><span v-else class="muted">—</span></td></tr></tbody></table></div>
    <p v-else-if="data" class="muted">Nothing found.</p><p v-else-if="busy" class="muted" role="status">Loading…</p>
    <Pager v-if="data" :data="data" :busy="busy" what="records" @go="load" />
    <p class="table-note">Point at an action to see its internal name. Penalties are recorded here under their server. A player's own penalties are on the player's profile.</p>
  </section>
</template>
<style scoped>.audit{grid-template-columns:repeat(auto-fit,minmax(min(100%,150px),1fr))}.action{white-space:normal;min-width:180px}.id{display:inline-block;max-width:220px;overflow:hidden;text-overflow:ellipsis;vertical-align:bottom}</style>
