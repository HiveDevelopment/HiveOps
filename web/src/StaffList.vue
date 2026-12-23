<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, type StaffMember } from './api'
import Icon from './Icon.vue'
import PlayerName from './PlayerName.vue'
const emit = defineEmits<{ error: [error: unknown] }>()
const staff = ref<StaffMember[]>()
onMounted(async () => { try { staff.value = await api<StaffMember[]>('/staff-list') } catch (e) { emit('error', e) } })
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="users" :size="24" /></span><div><h1>Staff list</h1><p class="muted">Everybody with an in-game rank on servers you can view.</p></div></div>
  <section class="panel"><div v-if="staff?.length" class="table-container"><table v-stack><thead><tr><th>Player</th><th>Rank</th><th>Where</th><th>Last recorded</th></tr></thead><tbody><tr v-for="(p, i) in staff" :key="i"><td><PlayerName :id="p.player_id" :name="p.name" /><small v-if="p.hidden" class="muted"> · hidden in game</small></td><td>{{ p.rank_name }}</td><td>{{ p.all_servers ? 'All servers' : p.servers.join(', ') }}</td><td>{{ p.last_seen_at ? new Date(p.last_seen_at).toLocaleString() : 'Not recorded' }}</td></tr></tbody></table></div><p v-else-if="staff" class="muted">Nobody has a rank yet. An owner gives them under In-game ranks.</p><p v-else class="muted" role="status">Loading…</p></section>
</template>
