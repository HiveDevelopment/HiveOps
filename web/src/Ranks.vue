<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, APIError, type AccountLink, type GameServer, type Player, type PlayerRank, type User } from './api'
import { rankOptions } from './chat'
import { cleanName } from './events'
import Icon from './Icon.vue'
import PlayerName from './PlayerName.vue'
defineProps<{ servers: GameServer[] }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const ranks = ref<PlayerRank[]>([]), links = ref<AccountLink[]>([]), staff = ref<User[]>([]), found = ref<Player[]>()
const query = ref(''), chosen = ref<{ id: string; name: string }>(), scope = ref(''), rank = ref(3), account = ref(''), removing = ref('')
const busy = ref(false), error = ref(''), notice = ref('')
const free = computed(() => staff.value.filter(v => !links.value.some(l => l.user_id === v.id)))
const linked = computed(() => links.value.find(l => l.player_id === chosen.value?.id))
function fail(e: unknown) { error.value = e instanceof Error ? e.message : 'Ranks unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function run(work: () => Promise<unknown>, done = '') { busy.value = true; error.value = ''; notice.value = ''; try { await work(); notice.value = done } catch (e) { fail(e) } finally { busy.value = false } }
async function load() {
  const [list, accounts] = await Promise.all([api<{ ranks: PlayerRank[]; accounts: AccountLink[] }>('/ranks'), api<User[]>('/staff')])
  ranks.value = list.ranks; links.value = list.accounts; staff.value = accounts
}
const find = () => run(async () => { chosen.value = undefined; found.value = (await api<Player[]>(`/players?${new URLSearchParams({ q: query.value })}`)).slice(0, 20) })
const put = async (player: string, server: string, value: number) => { await api('/ranks', { method: 'PUT', body: JSON.stringify({ player_id: player, server_id: server, all_servers: !server, rank: value }) }); await load() }
const save = () => run(() => put(chosen.value!.id, scope.value, rank.value), `Rank saved for ${cleanName(chosen.value!.name)}.`)
const remove = (item: PlayerRank) => run(async () => { await put(item.player_id, item.server_id, 0); removing.value = '' }, `Rank removed from ${cleanName(item.name)}.`)
const link = (user: string, player: string, done: string) => run(async () => { await api(`/staff/${encodeURIComponent(user)}/player`, { method: 'PUT', body: JSON.stringify({ player_id: player }) }); account.value = ''; await load() }, done)
onMounted(() => run(load))
</script>
<template>
  <div class="page-heading hero"><span class="hero-icon"><Icon name="users" :size="24" /></span><div><h1>In-game ranks</h1><p class="muted">Who may use staff commands in game chat. These are separate from website roles.</p></div></div>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p>
  <p v-if="notice" class="alert" role="status">{{ notice }}</p>
  <section class="panel">
    <h2>Give a rank</h2><p class="muted">A rank belongs to the player's game ID, so it follows them through name changes. Anyone who can imitate that ID on your server gets the rank too. Requiring staff to log in protects against that.</p>
    <form class="search" @submit.prevent="find"><label>Find a player<input v-model="query" type="search" maxlength="128" required placeholder="Name or game ID" /></label><button :disabled="busy">Search</button></form>
    <ul v-if="found && !chosen" class="found"><li v-for="player in found" :key="player.id"><span><strong>{{ cleanName(player.name) }}</strong> <span class="mono muted">{{ player.guid }}</span></span><button type="button" @click="chosen = { id: player.id, name: player.name }">Choose</button></li><li v-if="!found.length" class="muted">No player matches.</li></ul>
    <template v-if="chosen">
      <h3>{{ cleanName(chosen.name) }}</h3>
      <form class="search" @submit.prevent="save"><label>Rank<select v-model.number="rank"><option v-for="item in rankOptions.filter(v => v.value)" :key="item.value" :value="item.value">{{ item.name }}</option></select></label><label>Where<select v-model="scope"><option value="">All servers</option><option v-for="server in servers" :key="server.id" :value="server.id">{{ server.name }}</option></select></label><button class="primary" :disabled="busy">Save rank</button></form>
      <p v-if="linked" class="muted">Linked to the website account {{ linked.username }}.</p>
      <form v-else class="search" @submit.prevent="link(account, chosen.id, 'Account linked.')"><label>Website account of this player<select v-model="account" required><option value="" disabled>Choose an account</option><option v-for="item in free" :key="item.id" :value="item.id">{{ item.username }}</option></select></label><button :disabled="busy || !account">Link account</button></form>
    </template>
  </section>
  <section class="panel"><h2>Current ranks</h2>
    <div v-if="ranks.length" class="table-container"><table v-stack><thead><tr><th>Player</th><th>Game ID</th><th>Rank</th><th>Where</th><th>Given by</th><th><span class="sr-only">Actions</span></th></tr></thead><tbody><tr v-for="item in ranks" :key="item.player_id + item.server_id"><td><PlayerName :id="item.player_id" :name="item.name" /><small v-if="item.masked" class="muted">Hidden from the admin list</small></td><td class="mono">{{ item.guid }}</td><td>{{ item.rank_name }}</td><td>{{ item.all_servers ? 'All servers' : item.server_name || 'Removed server' }}</td><td>{{ cleanName(item.updated_name) }}</td><td class="actions"><template v-if="removing === item.player_id + item.server_id"><button class="danger" :disabled="busy" @click="remove(item)">Confirm</button><button @click="removing = ''">Cancel</button></template><button v-else class="text-button" @click="removing = item.player_id + item.server_id">Remove</button></td></tr></tbody></table></div><p v-else class="muted">Nobody has a rank yet.</p>
  </section>
  <section class="panel"><h2>Linked website accounts</h2><p class="muted">A linked account can create a code to log in to game chat.</p>
    <div v-if="links.length" class="table-container"><table v-stack><thead><tr><th>Account</th><th>Player</th><th><span class="sr-only">Actions</span></th></tr></thead><tbody><tr v-for="item in links" :key="item.user_id"><td>{{ item.username }}</td><td><PlayerName :id="item.player_id" :name="item.name" /></td><td class="actions"><button class="text-button" :disabled="busy" @click="link(item.user_id, '', 'Account unlinked.')">Unlink</button></td></tr></tbody></table></div><p v-else class="muted">No accounts are linked.</p>
  </section>
</template>
<style scoped>h2{margin-bottom:12px}.panel{margin-top:20px;min-width:0}.search{display:flex;flex-wrap:wrap;align-items:end;gap:14px;margin:16px 0}.search label{flex:0 1 280px}.found{list-style:none;padding:0;margin:0}.found li{display:flex;justify-content:space-between;align-items:center;gap:12px;padding:8px 0;border-top:1px solid var(--border);overflow-wrap:anywhere}td small{display:block;font-size:11px}.table-container{max-width:100%}</style>
