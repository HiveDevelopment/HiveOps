<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { api, APIError, type GameServer, type Penalty, type PenaltyKind, type PenaltyPage, type PenaltyReasons } from './api'
import { cleanName } from './events'
import { allowedKinds, deliveryLabel, minutes, penaltyLabels, penaltyStatus, temporary } from './penalties'
import { reasonChoices } from './protection'
import ChatContext from './ChatContext.vue'
import PlayerName from './PlayerName.vue'
const props = defineProps<{ role: string; servers: GameServer[]; chat?: boolean; serverID?: string; player?: { id: string; name: string }; adding?: boolean }>()
const emit = defineEmits<{ error: [error: unknown]; open: []; closed: []; changed: [] }>()
// On a server page the list covers the server; choosing a player only opens the form.
const listsPlayer = computed(() => !props.serverID)
const data = ref<PenaltyPage>(), error = ref(''), notice = ref(''), busy = ref(false), saving = ref(false), page = ref(1), activeOnly = ref(false), filter = ref('')
const all = '*', target = ref(props.serverID || ''), kind = ref<PenaltyKind>('warn'), reason = ref(''), amount = ref(1), unit = ref<'minutes' | 'hours' | 'days'>('days'), confirming = ref(false)
const reasons = ref<PenaltyReasons>(), choices = computed(() => reasonChoices(reasons.value, target.value))
const lengths: [string, number, 'hours' | 'days'][] = [['1 hour', 1, 'hours'], ['6 hours', 6, 'hours'], ['1 day', 1, 'days'], ['2 days', 2, 'days'], ['7 days', 7, 'days'], ['30 days', 30, 'days']]
const around = ref('')
const lifting = ref(''), liftReason = ref('')
let request: AbortController | undefined, version = 0
const targets = computed(() => props.servers.filter(s => (!props.serverID || s.id === props.serverID) && allowedKinds(props.role, s).length))
const canAdd = computed(() => targets.value.length > 0 || props.role === 'owner')
const kinds = computed(() => target.value === all ? (['tempban', 'ban'] as PenaltyKind[]) : allowedKinds(props.role, props.servers.find(s => s.id === target.value)))
const targetName = computed(() => target.value === all ? 'all servers' : props.servers.find(s => s.id === target.value)?.name || 'this server')
function fail(e: unknown) { if (e instanceof Error && e.name === 'AbortError') return; error.value = e instanceof Error ? e.message : 'Penalties unavailable.'; if (e instanceof APIError && e.status === 401) emit('error', e) }
async function load() {
  const current = ++version; request?.abort(); request = new AbortController(); busy.value = true
  const params = new URLSearchParams({ page: String(page.value), page_size: '25' })
  if (props.serverID) params.set('server_id', props.serverID)
  if (props.player && listsPlayer.value) params.set('player_id', props.player.id)
  if (filter.value) params.set('kind', filter.value)
  if (activeOnly.value) params.set('active', 'true')
  try { const result = await api<PenaltyPage>(`/penalties?${params}`, { signal: AbortSignal.any([request.signal, AbortSignal.timeout(10000)]) }); if (current === version) data.value = result }
  catch (e) { if (current === version) { data.value = undefined; fail(e) } }
  finally { if (current === version) busy.value = false }
}
async function issue() {
  if (!props.player || !target.value) return
  if (!confirming.value) { confirming.value = true; return }
  saving.value = true; error.value = ''; notice.value = ''
  try {
    await api('/penalties', { method: 'POST', body: JSON.stringify({ player_id: props.player.id, server_id: target.value === all ? '' : target.value, all_servers: target.value === all, kind: kind.value, reason: reason.value, duration_minutes: temporary(kind.value) ? minutes(amount.value, unit.value) : 0, confirm: true }) })
    notice.value = `${penaltyLabels[kind.value]} recorded for ${cleanName(props.player.name)}.`; reason.value = ''; page.value = 1; if (listsPlayer.value) emit('closed'); emit('changed'); await load()
  } catch (e) { fail(e) } finally { saving.value = false; confirming.value = false }
}
async function lift(item: Penalty) {
  saving.value = true; error.value = ''; notice.value = ''
  try { await api(`/penalties/${encodeURIComponent(item.id)}/lift`, { method: 'POST', body: JSON.stringify({ reason: liftReason.value }) }); notice.value = `${penaltyLabels[item.kind]} ${penaltyStatus({ ...item, lifted_at: 1 }).toLowerCase()}.`; lifting.value = ''; liftReason.value = ''; emit('changed'); await load() }
  catch (e) { fail(e) } finally { saving.value = false }
}
// The form works without the suggestions, so a failure here stays quiet.
watch(() => !!props.player && (targets.value.length > 0 || props.role === 'owner'), async show => { if (show && !reasons.value) reasons.value = await api<PenaltyReasons>('/penalty-reasons').catch(() => undefined) }, { immediate: true })
function changePage(value: number) { page.value = value; void load() }
watch(targets, list => { if (target.value !== all && !list.some(s => s.id === target.value)) target.value = list.length === 1 ? list[0]!.id : '' }, { immediate: true })
watch(kinds, list => { if (!list.includes(kind.value) && list.length) kind.value = list[0]! }, { immediate: true })
watch([target, kind, reason, amount, unit, () => props.player?.id], () => { confirming.value = false })
watch(() => [props.serverID, listsPlayer.value ? props.player?.id : ''], () => { page.value = 1; data.value = undefined; void load() }, { immediate: true })
watch([activeOnly, filter], () => { page.value = 1; void load() })
const timer = setInterval(() => { if (!document.hidden && !busy.value && !saving.value) void load() }, 5000)
onUnmounted(() => { version++; request?.abort(); clearInterval(timer) })
const time = (at: number) => new Date(at).toLocaleString()
const tone = (state: string) => state === 'confirmed' || state === 'sent' || state === 'released' ? 'success' : state === 'failed' ? 'danger' : ['uncertain', 'blocked', 'shadow'].includes(state) ? 'warning' : ''
</script>
<template>
  <section class="panel penalties">
    <div class="panel-heading"><div><h2>{{ !listsPlayer ? 'Penalties on this server' : 'Penalty history' }}</h2><p class="muted">Warnings, kicks, mutes, flags and bans on servers you can view.</p></div><button v-if="listsPlayer && !adding && canAdd" class="primary" @click="emit('open')">Add penalty</button><button v-else :disabled="busy" @click="load">Refresh</button></div>
    <p v-if="data?.shadow_mode" class="alert warning">Shadow mode is on. Penalties are recorded, but nothing is sent to game servers. Active bans and mutes start being enforced when an owner turns shadow mode off.</p>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
    <p v-if="notice" class="alert" role="status">{{ notice }}</p>
    <form v-if="player && canAdd && (!listsPlayer || adding)" class="penalty-form" @submit.prevent="issue">
      <div class="panel-heading"><h3>Penalise {{ cleanName(player.name) }}</h3><button type="button" @click="emit('closed')">Close</button></div>
      <div class="penalty-fields">
        <label>Where<select v-model="target" required><option value="" disabled>Choose a server</option><option v-for="server in targets" :key="server.id" :value="server.id">{{ server.name }}</option><option v-if="role === 'owner'" :value="all">All servers (bans only)</option></select></label>
        <label>Penalty<select v-model="kind" :disabled="!target"><option v-for="item in kinds" :key="item" :value="item">{{ penaltyLabels[item] }}</option></select></label>
        <fieldset v-if="temporary(kind)"><legend>Length (30 days at most)</legend><input v-model.number="amount" type="number" min="1" max="43200" required aria-label="Length" /><select v-model="unit" aria-label="Length unit"><option value="minutes">Minutes</option><option value="hours">Hours</option><option value="days">Days</option></select><div class="lengths"><button v-for="[label, value, of] in lengths" :key="label" type="button" class="text-button" @click="amount = value; unit = of">{{ label }}</button></div></fieldset>
        <label v-if="choices.length">Common reasons<select :value="choices.includes(reason) ? reason : ''" @change="reason = ($event.target as HTMLSelectElement).value"><option value="">Write my own</option><option v-for="item in choices" :key="item" :value="item">{{ item }}</option></select></label>
        <label class="penalty-reason">{{ kind === 'flag' ? 'Reason, seen by staff only' : kind === 'mute' || kind === 'tempmute' ? 'Reason, kept in the history' : 'Reason, shown to the player' }}<input v-model="reason" required maxlength="200" autocomplete="off" /></label>
      </div>
      <div class="form-actions"><span v-if="confirming" role="status">{{ penaltyLabels[kind] }} for {{ cleanName(player.name) }} on {{ targetName }}?</span><button v-if="confirming" type="button" :disabled="saving" @click="confirming = false">Cancel</button><button class="primary" :disabled="saving || !target">{{ saving ? 'Saving…' : confirming ? 'Confirm' : 'Continue' }}</button></div>
    </form>
    <div class="penalty-filters"><label>Kind<select v-model="filter"><option value="">Every kind</option><option v-for="(label, value) in penaltyLabels" :key="value" :value="value">{{ label }}</option></select></label><label class="penalty-filter"><input v-model="activeOnly" type="checkbox" /> Show active bans, mutes and flags only</label></div>
    <template v-if="data">
      <div v-if="data.items.length" class="table-container"><table v-stack><thead><tr><th v-if="!listsPlayer">Player</th><th>Penalty</th><th>Reason</th><th>Status</th><th>On the game server</th><th>By</th><th>Date</th><th><span class="sr-only">Actions</span></th></tr></thead><tbody><template v-for="item in data.items" :key="item.id"><tr>
        <td v-if="!listsPlayer"><PlayerName :id="item.player_id" :name="item.name" /><small v-if="item.connected" class="muted">In the game now</small></td>
        <td>{{ penaltyLabels[item.kind] }}<small class="muted">{{ item.all_servers ? 'All servers' : item.server_name || 'Removed server' }}</small></td>
        <td class="reason">{{ item.reason }}</td>
        <td><span class="status-pill" :class="{ danger: item.active }">{{ penaltyStatus(item) }}</span><small v-if="item.lifted_at" class="muted">{{ item.lifted_name }}: {{ item.lift_reason }}</small><small v-else-if="item.expires_at" class="muted">{{ item.active ? 'Until' : 'Ended' }} {{ time(item.expires_at) }}</small></td>
        <td><span class="status-pill" :class="tone(item.delivery.state)">{{ deliveryLabel(item.delivery.state) }}</span><small v-if="item.delivery.detail" class="muted">{{ item.delivery.detail }}</small></td>
        <td>{{ item.actor_name }}<small v-if="item.automatic" class="muted">Automatic</small></td>
        <td>{{ time(item.created_at) }}</td>
        <td class="actions"><button v-if="chat && lifting !== item.id" class="text-button" :aria-expanded="around === item.id" @click="around = around === item.id ? '' : item.id">{{ around === item.id ? 'Close chat' : 'Chat' }}</button><form v-if="lifting === item.id" class="lift-form" @submit.prevent="lift(item)"><input v-model="liftReason" required maxlength="200" placeholder="Reason" aria-label="Reason for lifting" /><button class="primary" :disabled="saving">Confirm</button><button type="button" @click="lifting = ''">Cancel</button></form><button v-if="lifting !== item.id && item.can_lift" class="text-button" :disabled="saving" @click="lifting = item.id; liftReason = ''">{{ item.kind === 'warn' || item.kind === 'flag' ? 'Withdraw' : 'Lift' }}</button></td>
      </tr><tr v-if="around === item.id"><td colspan="8"><ChatContext :penalty="item.id" /></td></tr></template></tbody></table></div>
      <p v-else class="muted">{{ activeOnly ? 'Nothing active.' : 'No penalties recorded.' }}</p>
      <nav v-if="data.total_pages > 1" class="penalty-pages" aria-label="Penalty pages"><span class="muted">Page {{ page }} of {{ data.total_pages }} · {{ data.total }} penalties</span><button :disabled="page <= 1" @click="changePage(page - 1)">Previous</button><button :disabled="!data.has_next" @click="changePage(page + 1)">Next</button></nav>
    </template>
    <p v-else-if="busy" class="muted" role="status">Loading penalties…</p>
  </section>
</template>
<style scoped>
.lengths{grid-column:1/-1;display:flex;flex-wrap:wrap;gap:4px 12px}
.penalties{min-width:0;margin-top:20px}.penalties small{display:block;font-size:11px;margin-top:5px;max-width:260px;white-space:normal}.penalties h3{margin:0}.reason{max-width:280px;white-space:normal;overflow-wrap:anywhere}
.penalty-form{border:1px solid var(--border);border-radius:10px;padding:18px;margin-bottom:20px}.penalty-fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(190px,1fr));gap:16px}.penalty-reason{grid-column:1/-1}
fieldset{border:0;padding:0;margin:0;min-width:0;display:grid;grid-template-columns:1fr 1fr;gap:8px}legend{padding:0;grid-column:1/-1;margin-bottom:8px;font-size:13px}
.penalty-filters{display:flex;flex-wrap:wrap;align-items:end;gap:12px 20px;margin-bottom:20px}.form-actions{align-items:center;flex-wrap:wrap}.penalty-filter{display:flex;align-items:center;gap:8px;min-height:42px}.penalty-filter input{width:auto}.lift-form{display:flex;gap:8px;min-width:320px}.penalty-pages{display:flex;align-items:center;flex-wrap:wrap;gap:12px;margin-top:18px}.table-container{max-width:100%}
</style>
