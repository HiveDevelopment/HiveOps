<script setup lang="ts">
import { address, addressChanged, openAddress } from './address'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api } from './api'
import { adminURL } from './adminRoutes'
import { cleanName } from './events'
import Avatar from './Avatar.vue'
import Icon from './Icon.vue'
import { t } from './lang'
import { amount, boardQuery, boardURL, counted, firstBoard, parseBoard, percent, podium, ratio, sortBy, type Board, type LeaderboardPage, type LeaderboardRow, type Sort } from './stats'
const props = defineProps<{ public?: boolean; at?: string; server?: string }>() // server: only this one
const emit = defineEmits<{ error: [error: unknown] }>()
const base = props.at || (props.public ? '/leaderboard' : '/admin/leaderboard')
const board = ref<Board>(firstBoard), data = ref<LeaderboardPage>(), search = ref(''), error = ref(''), loading = ref(true)
const columns = computed(() => ([['kills', t('Kills')], ['deaths', t('Deaths')], ['kd', 'K/D'], ['streak', t('Best streak')], ['wins', t('Wins')], ['losses', t('Losses')], ['accuracy', t('Accuracy')]] as [Sort, string][]).map(([id, label]) => ({ id, label })))
const value = (r: LeaderboardRow, c: Sort) => c === 'kd' ? ratio(r.kd) : c === 'accuracy' ? percent(r.accuracy) : amount(c === 'streak' ? counted(r.best_streak, r.kills) : r[c])
const first = computed(() => props.public && data.value ? podium(data.value, board.value) : undefined)
const sorted = computed(() => columns.value.find(c => c.id === board.value.sort)!)
const others = computed(() => columns.value.filter(c => c.id !== board.value.sort && ['kills', 'kd', 'streak', 'wins'].includes(c.id)).slice(0, 3))
const profile = (id: string) => props.public ? `/players/${id}` : adminURL({ page: 'players', playerID: id, tab: 'stats' })
const link = (change: Partial<Board>) => boardURL(base, { ...board.value, ...change })
function go(change: Partial<Board>) { openAddress(link(change)) }
let current = 0, alive = true
async function load() {
  const mine = ++current
  try {
    const v = await api<LeaderboardPage>(`${props.public ? '/public' : ''}/leaderboard?${boardQuery(props.server ? { ...board.value, server: props.server } : board.value, 25)}`)
    if (alive && mine === current) { data.value = v; error.value = '' }
  } catch (e) { if (alive && mine === current) { data.value = undefined; error.value = e instanceof Error ? e.message : t('Statistics are unavailable.'); if (!props.public) emit('error', e) } }
  finally { if (alive && mine === current) loading.value = false }
}
function route() {
  if (address().split('?')[0] !== base) return
  board.value = parseBoard(address()); search.value = board.value.search; loading.value = true
  void load()
}
const timer = setInterval(() => { if (!document.hidden && !loading.value) void load() }, 30000)
onMounted(() => { window.addEventListener(addressChanged, route); route() })
onUnmounted(() => { alive = false; clearInterval(timer); window.removeEventListener(addressChanged, route) })
</script>
<template>
  <div>
    <div v-if="public && !server" class="community-title"><div><h1>{{ t('Leaderboard') }}</h1><p class="muted">{{ t('Everybody who has fought on these servers. Pick a column to sort by it.') }}</p></div></div>
    <div v-else-if="!public" class="page-heading hero"><span class="hero-icon"><Icon name="trophy" :size="24" /></span><div><h1>{{ t('Leaderboard') }}</h1><p class="muted">Everybody who has fought on the servers you can view. Pick a column to sort by it.</p></div></div>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
    <ol v-if="first" class="podium" :aria-label="t('Top 3')">
      <li v-for="(r, i) in [0, 1, 2].map(n => first![n])" :key="i" v-reveal :class="`place-${i + 1}`"><span class="medal">{{ i + 1 }}</span>
        <template v-if="r"><a :href="profile(r.id)"><Avatar :player="r.id" :name="r.name" public :hex="i ? 76 : 100" /><strong class="name">{{ cleanName(r.name) || r.name }}</strong></a>
          <p class="figure"><strong>{{ value(r, sorted.id) }}</strong><span>{{ sorted.label }}</span></p>
          <dl><div v-for="c in others" :key="c.id"><dt>{{ c.label }}</dt><dd>{{ value(r, c.id) }}</dd></div></dl></template>
        <p v-else class="free">{{ t('This place is still free') }}</p></li>
    </ol>
    <section v-reveal class="panel">
      <form class="filters" role="search" @submit.prevent="go({ search: search.trim(), page: 1 })"><label class="find"><span class="sr-only">{{ t('Player name') }}</span><input v-model="search" type="search" maxlength="128" :placeholder="t('Search for a player…')" /></label><button>{{ t('Search players') }}</button><label v-if="!props.server && ((data?.servers.length || 0) > 1 || board.server)" class="server"><span class="sr-only">{{ t('Server') }}</span><select :value="board.server" @change="go({ server: ($event.target as HTMLSelectElement).value, page: 1 })"><option value="">{{ t('All servers') }}</option><option v-for="s in data?.servers" :key="s.id" :value="s.id">{{ s.name }}</option></select></label></form>
      <p v-if="loading && !data" class="muted" role="status">{{ t('Loading statistics…') }}</p>
      <template v-if="data">
        <div v-if="data.items.length" class="table-container" :aria-busy="loading"><table><thead><tr><th class="n rank">#</th><th class="player">{{ t('Player') }}</th><th v-for="c in columns" :key="c.id" class="n" :aria-sort="board.sort === c.id ? board.ascending ? 'ascending' : 'descending' : undefined"><a :href="boardURL(base, sortBy(board, c.id))" :class="{ on: board.sort === c.id }">{{ c.label }}<Icon v-if="board.sort === c.id" name="chevron" :size="14" :class="{ up: board.ascending }" /></a></th></tr></thead>
          <tbody><tr v-for="r in data.items" :key="r.id"><td class="n rank" :class="{ top: r.rank <= 3 && !board.ascending }">{{ r.rank.toLocaleString() }}</td><td class="player"><a class="player-link" :href="profile(r.id)">{{ cleanName(r.name) || r.name }}</a></td><td v-for="c in columns" :key="c.id" class="n" :class="{ on: board.sort === c.id }">{{ value(r, c.id) }}</td></tr></tbody></table></div>
        <div v-else class="empty-state compact"><Icon name="trophy" :size="24" /><p>{{ board.search ? t('No players matched that name.') : data.total ? t('No players on this page.') : t('No statistics yet') }}</p><p class="muted"><a v-if="board.search || data.total" :href="base">{{ t('Open first page') }}</a><template v-else>{{ t('Players appear here after a match that HiveOps followed.') }}</template></p></div>
        <nav v-if="data.total_pages > 1" class="pager" :aria-label="t('Leaderboard')"><span class="muted">{{ t('Page {0} of {1} · {2} in total', data.page.toLocaleString(), data.total_pages.toLocaleString(), data.total.toLocaleString()) }}</span><a v-if="data.page > 1" :href="link({ page: data.page - 1 })" rel="prev">{{ t('Previous') }}</a><a v-if="data.has_next" :href="link({ page: data.page + 1 })" rel="next">{{ t('Next') }}</a></nav>
        <p v-if="board.sort === 'kd'" class="table-note">{{ t('Players with fewer than 10 kills are listed last.') }}</p>
        <p v-if="board.sort === 'accuracy' && data.has_accuracy" class="table-note">{{ t('Players with fewer than 100 shots are listed last.') }}</p>
        <p v-if="data.items.length && !(data.has_results && data.has_accuracy)" class="table-note">{{ t('A dash means that no server has reported this figure.') }}<template v-if="!public"> Wins, losses and accuracy need the game script with <code>hiveops_stats</code> turned on.</template></p>
      </template>
    </section>
  </div>
</template>
<style scoped>
.community-title{margin-bottom:36px}.community-title h1{font-size:clamp(28px,4vw,42px);letter-spacing:-1.3px;margin:8px 0}
.podium{list-style:none;margin:0 0 28px;padding:0;display:grid;grid-template-columns:1fr 1.15fr 1fr;gap:16px;align-items:end}.podium li{--tone:#b9c0c9;--hex:var(--tone);position:relative;min-width:0;display:flex;flex-direction:column;align-items:center;justify-content:center;min-height:270px;padding:28px 20px 18px;text-align:center;border:1px solid var(--border);border-top:3px solid var(--tone);border-radius:16px;background:radial-gradient(circle at 50% 0,color-mix(in srgb,var(--tone) 16%,transparent),transparent 60%),var(--surface)}.podium li{transition:transform .2s,border-color .2s}.podium li:has(a:hover){transform:translateY(-4px);border-color:var(--tone)}.podium .place-1{--tone:var(--accent-strong);order:2;min-height:326px}.podium .place-2{order:1}.podium .place-3{--tone:#b87447;order:3}
.medal{position:absolute;top:14px;left:18px;font-size:34px;line-height:1;font-weight:750;color:var(--tone);letter-spacing:-1px}.podium a{display:flex;flex-direction:column;align-items:center;gap:12px;max-width:100%;color:var(--text);text-decoration:none}.podium a:hover .name{text-decoration:underline}.name{max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:18px;letter-spacing:-.3px}.place-1 .name{font-size:23px}.figure{margin:8px 0 16px}.figure strong{display:block;font-size:34px;line-height:1.1;font-weight:750;letter-spacing:-1px;font-variant-numeric:tabular-nums}.place-1 .figure strong{font-size:46px}.figure span{color:var(--muted);font-size:13px}.podium dl{display:flex;width:100%;margin:auto 0 0;padding-top:14px;border-top:1px solid var(--border)}.podium dl>div{flex:1;min-width:0}.podium dt{color:var(--muted);font-size:12px}.podium dd{margin:2px 0 0;font-weight:650;font-variant-numeric:tabular-nums}.free{color:var(--muted);font-size:13px}.rank.top{color:var(--accent);font-weight:700}
@media(max-width:700px){.podium{grid-template-columns:repeat(2,minmax(0,1fr));gap:10px;align-items:stretch}.podium li{min-height:0;padding:22px 12px 14px}.podium .place-1{order:0;grid-column:1/-1;min-height:0}.podium li:not(.place-1) dl>div:nth-child(3){display:none}.medal{font-size:26px;left:14px}}
.filters{display:flex;flex-wrap:wrap;gap:12px;margin-bottom:18px}.find{flex:0 1 320px}.server{margin-left:auto;flex:0 1 240px}.n{text-align:right;font-variant-numeric:tabular-nums}.rank{width:64px;color:var(--muted)}.player{width:40%}td.player{max-width:320px;overflow:hidden;text-overflow:ellipsis;font-weight:600}td{padding:13px 16px}td.on{font-weight:650}
th a{display:inline-flex;align-items:center;gap:4px;color:inherit;text-decoration:none}th a:hover,th a.on{color:var(--text)}th a.on:hover{color:var(--accent)}th a:focus-visible,td a:focus-visible,.pager a:focus-visible{outline:2px solid var(--accent);outline-offset:3px;border-radius:3px}.up{transform:rotate(180deg)}td a{color:var(--accent);text-decoration:none}td a:hover{text-decoration:underline}[aria-busy=true]{opacity:.6}
.pager{display:flex;align-items:center;gap:10px;margin-top:16px;font-size:13px}.pager span{margin-right:auto}.pager a{border:1px solid var(--border);border-radius:8px;padding:8px 14px;color:var(--text);text-decoration:none}.pager a:hover{background:var(--hover);border-color:var(--border-hover)}.empty-state a{color:var(--accent)}.empty-state a:hover{text-decoration:underline}
@media(max-width:700px){td,th{padding-left:12px;padding-right:12px}.rank{width:auto}.server{margin-left:0;flex:1 0 100%}.find{flex:1}td.player{max-width:150px}}
</style>
