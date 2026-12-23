<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { api } from './api'
import Avatar from './Avatar.vue'
import BodyMap from './BodyMap.vue'
import Icon from './Icon.vue'
import StatsChart from './StatsChart.vue'
import WeaponPicture from './WeaponPicture.vue'
import { t } from './lang'
import { formatMap } from './maps'
import { ownPage, pagesOf } from './pluginPages'
import { amount, bodyParts, counted, describeWeapon, gameType, killstreakLines, percent, ratio, usedWeapons, weaponGroups, winRate, type PlayerStats, type Sort } from './stats'
// With a name this is the whole public profile; staff have their own header above it.
const props = defineProps<{ player: string; name?: string; public?: boolean }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const stats = ref<PlayerStats>(), error = ref(''), server = ref(''), part = ref<string>()
const weaponTable = ref(false), allMaps = ref(false), allHits = ref(false), map = ref(''), mode = ref('')
const root = props.public ? '/public' : ''
let current = 0, alive = true
async function load() {
  const mine = ++current
  try {
    const v = await api<PlayerStats>(`${root}/players/${encodeURIComponent(props.player)}/stats${server.value ? `?server_id=${encodeURIComponent(server.value)}` : ''}`)
    if (alive && mine === current) { stats.value = v; error.value = '' }
  } catch (e) { if (alive && mine === current) { error.value = e instanceof Error ? e.message : t('Statistics are unavailable.'); if (!props.public) emit('error', e) } }
}
watch(server, () => { map.value = ''; mode.value = ''; void load() })
const timer = setInterval(() => { if (!document.hidden) void load() }, 30000)
onMounted(load)
onUnmounted(() => { alive = false; clearInterval(timer) })

const picture = (id: string) => ({ backgroundImage: `url("/api${root}/maps/${encodeURIComponent(id)}")` })
const home = computed(() => { const played = new Map<string, number>(); for (const m of stats.value?.maps || []) if (m.map) played.set(m.map, (played.get(m.map) || 0) + m.matches); return [...played].sort((a, b) => b[1] - a[1])[0]?.[0] || [...(stats.value?.recent || [])].reverse().find(m => m.map)?.map })
const wins = computed(() => stats.value ? winRate(stats.value) : null)
const main = computed(() => { const v = stats.value!; return [[t('Kills'), amount(v.kills)], ['K/D', ratio(v.kd)], [t('Best streak'), amount(counted(v.best_streak, v.kills))], wins.value === null ? [t('Matches'), amount(counted(v.matches, v.kills))] : [t('Win rate'), percent(wins.value)]] })
const share = (n: number) => stats.value!.kills ? t('{0} of kills', percent(n / stats.value!.kills * 100)) : ''
// Only what is known and happened: a new player is not met by a column of zeros.
const facts = computed(() => { const v = stats.value!; return ([
  ['skull', t('Deaths'), v.deaths], ['target', t('Accuracy'), v.accuracy === null ? 0 : percent(v.accuracy)], ['bolt', t('Shots fired'), v.shots || 0], ['medal', t('Headshots'), v.headshots, share(v.headshots)], ['flame', t('Damage'), v.damage],
  ['shield', t('Melee kills'), v.melee, share(v.melee)], ['flag', t('Matches'), wins.value === null ? 0 : v.matches], ['alert', t('Suicides'), v.suicides],
] as [string, string, number | string, string?][]).filter(f => f[2]) })
const rankNames = computed<Partial<Record<Sort, string>>>(() => ({ kills: t('Kills'), kd: 'K/D', streak: t('Best streak'), wins: t('Wins'), accuracy: t('Accuracy') }))
const board = (props.public ? '#/leaderboard' : '#/admin/leaderboard') + (pagesOf(props.public)?.leaderboard ? `/${ownPage}` : '')
const ranks = computed(() => stats.value?.ranks || [])
const topRank = computed(() => [...ranks.value].sort((a, b) => a.rank - b.rank)[0])

const groups = computed(() => weaponGroups(stats.value?.weapons || []))
const detailed = computed(() => usedWeapons(stats.value?.weapons || []).map(w => ({ ...w, ...describeWeapon(w.weapon) })))
const streaks = computed(() => stats.value ? killstreakLines(stats.value) : [])
const hits = computed(() => { const list = stats.value?.locations || [], total = list.reduce((n, h) => n + h.hits, 0); return list.map(h => ({ ...h, share: h.hits / Math.max(total, 1) * 100 })) })
const maps = computed(() => [...new Set(stats.value?.maps.map(m => m.map))].sort((a, b) => formatMap(a).localeCompare(formatMap(b))))
const modes = computed(() => [...new Set(stats.value?.maps.map(m => m.game_type).filter(Boolean))].sort())
const bests = computed(() => (stats.value?.maps || []).filter(m => m.best_kills > 0 && (!map.value || m.map === map.value) && (!mode.value || m.game_type === mode.value)))
const shownBests = computed(() => allMaps.value ? bests.value : bests.value.slice(0, 4))
const records = computed(() => (stats.value?.maps || []).reduce((n, m) => n + Number(m.kills_record) + Number(m.streak_record), 0))
const latest = computed(() => [...(stats.value?.recent || [])].reverse().slice(0, 6))
const results = computed<Record<string, string>>(() => ({ win: t('Won'), loss: t('Lost'), draw: t('Draw') }))
const day = (at: number) => new Date(at).toLocaleDateString([], { dateStyle: 'medium' })
const when = (at: number) => new Date(at).toLocaleString([], { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
const young = computed(() => !!stats.value && !stats.value.imported_until && (stats.value.matches < 3 || !stats.value.kills))
</script>
<template>
  <p v-if="error" class="alert error" role="alert">{{ error }}</p>
  <p v-else-if="!stats" class="muted" role="status">{{ t('Loading statistics…') }}</p>
  <div v-if="stats" class="stats">
    <header v-if="name || stats.found" class="hero" :class="{ named: name }">
      <div v-if="home" class="scene" :style="picture(home)"></div><div class="comb"></div>
      <div v-if="name" class="who"><Avatar :player="player" :name="name" public :hex="112" /><div>
        <h1>{{ name }}</h1>
        <p class="chips"><a v-if="topRank" class="chip lead" :href="`${board}?sort=${topRank.sort}`"><Icon name="trophy" :size="14" />{{ t('No. {0} in {1}', topRank.rank.toLocaleString(), rankNames[topRank.sort] || '') }}</a><span v-if="records" class="chip"><Icon name="medal" :size="14" />{{ records === 1 ? t('1 record') : t('{0} records', records.toLocaleString()) }}</span><span v-if="stats.found" class="chip"><Icon name="clock" :size="14" />{{ t('Last played {0}', day(stats.last_at)) }}</span></p>
      </div></div>
      <dl v-if="stats.found"><div v-for="[label, value] in main" :key="label"><dd>{{ value }}</dd><dt>{{ label }}</dt></div></dl>
    </header>
    <label v-if="stats.servers.length > 1 || server" class="where">{{ t('Server') }}<select v-model="server"><option value="">{{ t('All servers') }}</option><option v-for="s in stats.servers" :key="s.id" :value="s.id">{{ s.name }}</option></select></label>
    <section v-if="!stats.found" class="panel"><h2>{{ t('No statistics yet') }}</h2><p class="muted">{{ t('They appear after this player has fought in a match that HiveOps followed.') }}</p></section>
    <div v-else class="layout">
      <aside>
        <section v-if="stats.wins !== null" class="panel"><h2>{{ t('Results') }}</h2>
          <div v-if="wins !== null" class="versus" role="img" :aria-label="t('{0} won · {1} lost', stats.wins, stats.losses || 0)"><i :style="{ flexGrow: stats.wins }"></i><i :style="{ flexGrow: stats.losses || 0 }"></i></div>
          <p class="score"><span><strong>{{ amount(stats.wins) }}</strong> {{ t('Wins') }}</span><span>{{ t('Losses') }} <strong>{{ amount(stats.losses) }}</strong></span></p></section>
        <section class="panel"><h2>{{ t('In combat') }}</h2><dl class="facts"><div v-for="[icon, label, value, note] in facts" :key="label"><dt><Icon :name="icon" :size="17" />{{ label }}</dt><dd>{{ typeof value === 'number' ? amount(value) : value }}<small v-if="note">{{ note }}</small></dd></div></dl>
          <p v-if="!public && (stats.wins === null || stats.accuracy === null)" class="muted note">Wins, losses and accuracy need the game script with <code>hiveops_stats</code> turned on.</p></section>
        <section v-if="ranks.length" class="panel"><h2>{{ t('Leaderboard') }}</h2><p class="muted note">{{ t('Among {0} players', stats.players.toLocaleString()) }}</p><ul class="ranks"><li v-for="r in ranks" :key="r.sort"><a :href="`${board}?sort=${r.sort}`">{{ rankNames[r.sort] }}</a><strong :class="{ top: r.rank <= 3 }">#{{ r.rank.toLocaleString() }}</strong></li></ul></section>
      </aside>
      <div class="sections">
        <p v-if="young" class="hint"><Icon name="activity" :size="18" />{{ t('Just getting started. Weapons, hit locations and personal bests fill in with every match.') }}</p>
        <section v-if="stats.maps.some(m => m.best_kills)" v-reveal><div class="head"><h2>{{ t('Personal bests') }}</h2><label><span class="sr-only">{{ t('Map') }}</span><select v-model="map"><option value="">{{ t('All maps') }}</option><option v-for="m in maps" :key="m" :value="m">{{ formatMap(m) }}</option></select></label><label v-if="modes.length"><span class="sr-only">{{ t('Mode') }}</span><select v-model="mode"><option value="">{{ t('All modes') }}</option><option v-for="m in modes" :key="m" :value="m">{{ gameType(m) }}</option></select></label><button v-if="bests.length > 4" :aria-expanded="allMaps" @click="allMaps = !allMaps">{{ allMaps ? t('Show fewer') : t('Show all {0}', bests.length) }}</button></div>
          <ul class="cards"><li v-for="m in shownBests" :key="`${m.map}/${m.game_type}`" class="card" :class="{ gold: m.kills_record || m.streak_record }"><div class="shot" :style="picture(m.map)"><div><strong>{{ formatMap(m.map) }}</strong><span>{{ m.game_type ? gameType(m.game_type) : t('Unknown mode') }}</span></div></div>
            <div class="two"><p><strong>{{ m.best_kills }}</strong><span>{{ t('Most kills') }}</span><em v-if="m.kills_record" :title="t('Nobody has more here')"><Icon name="trophy" :size="13" />{{ t('Record') }}</em></p><p><strong>{{ m.best_streak }}</strong><span>{{ t('Best streak') }}</span><em v-if="m.streak_record" :title="t('Nobody has more here')"><Icon name="trophy" :size="13" />{{ t('Record') }}</em></p></div>
            <p class="foot muted">{{ m.matches === 1 ? t('1 match') : t('{0} matches', m.matches.toLocaleString()) }}<template v-if="m.wins + m.losses"> · {{ t('{0} won · {1} lost', m.wins, m.losses) }}</template></p></li></ul>
          <p v-if="!bests.length" class="muted">{{ t('No matches recorded.') }}</p></section>
        <section v-if="groups.length" v-reveal><div class="head"><h2>{{ t('Weapons') }}</h2><button v-if="detailed.length > 1" :aria-expanded="weaponTable" @click="weaponTable = !weaponTable">{{ weaponTable ? t('Show fewer') : t('Show all {0}', detailed.length) }}</button></div>
          <ul class="cards"><li v-for="w in groups.slice(0, 4)" :key="w.base" class="card gun"><WeaponPicture :weapon="w.base" :kind="w.kind" :public="public" /><div class="title"><strong>{{ w.name }}</strong><span>{{ t(w.kind) }}</span></div>
            <div class="two"><p><strong>{{ amount(w.kills) }}</strong><span>{{ t('Kills') }}</span></p><p><strong>{{ w.accuracy !== null ? percent(w.accuracy) : amount(w.headshots ?? w.hits) }}</strong><span>{{ w.accuracy !== null ? t('Accuracy') : w.headshots === null ? t('Hits') : t('Headshots') }}</span></p></div>
            <div class="meter"><i :style="{ width: `${w.share}%` }"></i></div><p class="foot muted">{{ share(w.kills) }}<template v-if="w.attachment"><br />{{ w.attachment }}</template></p></li></ul>
          <div v-if="weaponTable" class="table-container"><table><thead><tr><th>{{ t('Weapon') }}</th><th class="n">{{ t('Kills') }}</th><th class="n">{{ t('Headshots') }}</th><th class="n">{{ t('Hits') }}</th><th class="n">{{ t('Damage') }}</th><th class="n">{{ t('Accuracy') }}</th><th class="n">{{ t('Killed by') }}</th></tr></thead><tbody><tr v-for="w in detailed" :key="w.weapon"><td><strong>{{ w.name }}</strong><small v-if="w.attachments.length" class="muted">{{ w.attachments.join(' · ') }}</small></td><td class="n">{{ amount(w.kills) }}</td><td class="n">{{ amount(w.headshots) }}</td><td class="n">{{ amount(w.hits) }}</td><td class="n">{{ amount(w.damage) }}</td><td class="n">{{ percent(w.accuracy) }}</td><td class="n">{{ amount(w.killed_by) }}</td></tr></tbody></table></div></section>
        <section v-if="latest.length" v-reveal><div class="head"><h2>{{ t('Recent matches') }}</h2></div>
          <div v-if="stats.recent.length > 2" class="panel graph"><p class="muted">{{ t('Kills per death, oldest first') }}</p><StatsChart :matches="stats.recent" /></div>
          <ul class="games"><li v-for="(m, i) in latest" :key="i" :class="m.result"><div class="thumb" :style="m.map ? picture(m.map) : undefined"></div><div><strong>{{ m.map ? formatMap(m.map) : t('Unknown map') }}</strong><span v-if="m.game_type" class="muted">{{ gameType(m.game_type) }}</span><span class="muted">{{ when(m.at) }}</span></div><p><strong>{{ m.kills }}–{{ m.deaths }}</strong><span class="result">{{ results[m.result] || 'K/D' }}</span></p></li></ul></section>
        <section v-if="streaks.length" v-reveal><div class="head"><h2>{{ t('Killstreaks') }}</h2></div><ul class="streaks"><li v-for="s in streaks" :key="s.streak"><strong>{{ s.name }}</strong><p><span v-if="s.used"><b>{{ amount(s.used) }}</b> {{ t('Called in') }}</span><span v-if="s.kills"><b>{{ amount(s.kills) }}</b> {{ t('Kills') }}</span></p></li></ul></section>
        <section v-if="hits.length" v-reveal><div class="head"><h2>{{ t('Hit locations') }}</h2><button v-if="hits.length > 8" :aria-expanded="allHits" @click="allHits = !allHits">{{ allHits ? t('Show fewer') : t('Show all {0}', hits.length) }}</button></div>
          <div class="panel body"><BodyMap :hits="stats.locations" :active="part" @active="part = $event" /><ol><li v-for="h in allHits ? hits : hits.slice(0, 8)" :key="h.location" :class="{ on: h.location === part }" @pointerenter="part = h.location" @pointerleave="part = undefined"><span>{{ bodyParts[h.location] ? t(bodyParts[h.location]!) : h.location.replaceAll('_', ' ') }}</span><div class="meter"><i :style="{ width: `${h.share / hits[0]!.share * 100}%` }"></i></div><strong>{{ percent(h.share) }}</strong><small class="muted">{{ t('{0} hits', amount(h.hits)) }}</small></li></ol></div></section>
        <p class="muted note">{{ stats.imported_until ? t('Counted since {0}. Figures up to {1} include those from IW4MAdmin.', day(stats.first_at), day(stats.imported_until)) : t('Counted since {0}, from matches that HiveOps followed.', day(stats.first_at)) }}</p>
      </div>
    </div>
  </div>
</template>
<style scoped>
.stats{container-type:inline-size}dl{margin:0}dd{margin:0;font-variant-numeric:tabular-nums}ul,ol{list-style:none;margin:0;padding:0}.note{font-size:12px}
.hero{position:relative;isolation:isolate;overflow:hidden;display:flex;flex-wrap:wrap;align-items:flex-end;justify-content:space-between;gap:28px 40px;padding:28px 32px;margin-bottom:20px;border:1px solid var(--border);border-radius:16px;background:#111315;color:#f4f4f5}.hero.named{padding:120px 32px 32px}.scene,.comb{position:absolute;inset:0;z-index:-1}.scene{background-size:cover;background-position:center 35%;opacity:.75}.comb{background:linear-gradient(180deg,#0b0d0f33,#0b0d0fb3 55%,#0b0d0ff2)}
.who{display:flex;align-items:center;gap:22px;min-width:0;--hex:#ff9f24}.who>div{min-width:0}.who h1{font-size:clamp(28px,4.4cqi,46px);letter-spacing:-1.2px;margin:0 0 12px;overflow-wrap:anywhere;text-shadow:0 2px 12px #0008}.chips{display:flex;flex-wrap:wrap;gap:8px}.chip{display:inline-flex;align-items:center;gap:7px;padding:5px 11px;border-radius:99px;background:#0b0d0fb3;border:1px solid #ffffff26;font-size:12px;font-weight:550;color:#f4f4f5}.chip.lead{background:#ff9f24;border-color:#ff9f24;color:#17110a;font-weight:650;text-decoration:none}.chip.lead:hover{background:#ffb657;border-color:#ffb657}
.hero dl{display:flex;flex-wrap:wrap;gap:14px 36px}.hero dd{font-size:34px;line-height:1.1;font-weight:700;letter-spacing:-1px}.hero dt{color:#d4d4d8;font-size:12px;margin-top:4px}
.where{display:flex;align-items:center;justify-content:flex-end;gap:12px;margin-bottom:20px}.where select{width:auto;max-width:280px}
.layout{display:grid;grid-template-columns:290px minmax(0,1fr);gap:32px;align-items:start}aside{position:sticky;top:20px}aside .panel{padding:20px}aside h2{font-size:15px}
.versus{display:flex;gap:3px;height:10px;margin:16px 0 12px}.versus i{min-width:4px;border-radius:3px;background:var(--border)}.versus i:first-child{background:var(--accent-strong)}.score{display:flex;justify-content:space-between;color:var(--muted);font-size:13px}.score strong{color:var(--text);font-size:18px;font-variant-numeric:tabular-nums}
.facts>div,.ranks li{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:11px 0;border-top:1px solid var(--border)}.facts{margin-top:8px}.facts>div:first-child,.ranks li:first-child{border-top:0}.facts dt{display:flex;align-items:center;gap:10px;font-size:13px}.facts dt svg{color:var(--accent)}.facts dd{font-size:16px;font-weight:650;text-align:right}.facts small{display:block;color:var(--muted);font-size:11px;font-weight:400}.ranks{margin-top:6px}.ranks a{color:var(--text);text-decoration:none}.ranks a:hover{text-decoration:underline}.ranks strong{font-variant-numeric:tabular-nums}.ranks .top{color:var(--accent)}
.sections>section{margin-bottom:36px}.sections>.note{margin-bottom:24px}.head{display:flex;flex-wrap:wrap;align-items:center;gap:10px;margin-bottom:14px;min-height:40px}.head h2{font-size:21px;letter-spacing:-.5px;margin-right:auto}.head select{width:auto;max-width:200px}
.hint{display:flex;align-items:center;gap:12px;padding:14px 18px;margin-bottom:28px;border-radius:12px;background:var(--subtle);font-size:13px}.hint svg{flex:none;color:var(--accent)}
.cards{display:grid;grid-template-columns:repeat(auto-fill,minmax(210px,1fr));gap:16px}.card{display:flex;flex-direction:column;border:1px solid var(--border);border-radius:14px;overflow:hidden;background:var(--surface)}.card.gold{border-color:color-mix(in srgb,var(--accent) 55%,var(--border))}.shot{height:136px;background:#15181b center/cover;color:#f4f4f5}.shot>div{height:100%;display:flex;flex-direction:column;justify-content:flex-end;padding:12px 16px;background:linear-gradient(#0b0d0f00 30%,#0b0d0fe0)}.shot strong,.title strong{font-size:18px;letter-spacing:-.3px}.shot span{font-size:12px;color:#d4d4d8}.title{padding:14px 16px 0;display:grid}.title span{color:var(--muted);font-size:12px}
.two{display:grid;grid-template-columns:1fr 1fr;gap:12px;padding:14px 16px 10px}.two strong{display:block;font-size:24px;line-height:1.2;letter-spacing:-.5px;font-variant-numeric:tabular-nums}.two span{color:var(--muted);font-size:12px}.two em{display:flex;align-items:center;gap:5px;margin-top:4px;color:var(--accent);font-size:12px;font-style:normal;font-weight:600}.foot{margin-top:auto;padding:0 16px 14px;font-size:12px}
.meter{height:5px;border-radius:3px;background:var(--border);overflow:hidden}.meter i{display:block;height:100%;border-radius:0 3px 3px 0;background:var(--accent-strong)}.gun .meter{margin:2px 16px 10px}.gun .foot{margin-top:0}.table-container{margin-top:16px}.n{text-align:right;font-variant-numeric:tabular-nums}td small{display:block;margin-top:2px;font-size:12px}
.graph{margin-bottom:14px}.graph>p{margin-bottom:14px}.games{display:grid;grid-template-columns:repeat(auto-fill,minmax(330px,1fr));gap:10px}.games li{display:flex;align-items:center;gap:14px;padding:8px 16px 8px 8px;border:1px solid var(--border);border-radius:12px;background:var(--surface)}.games li>div:nth-child(2){flex:1;min-width:0;display:grid}.games .muted{font-size:12px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.thumb{width:96px;height:60px;flex:none;border-radius:7px;background:var(--subtle) center/cover}.games p{text-align:right}.games p strong{display:block;font-size:17px;font-variant-numeric:tabular-nums}.result{color:var(--muted);font-size:12px}.win .result{color:var(--success);font-weight:600}.loss .result{color:var(--danger);font-weight:600}
.streaks{display:grid;grid-template-columns:repeat(auto-fill,minmax(210px,1fr));gap:10px}.streaks li{padding:14px 16px;border:1px solid var(--border);border-radius:12px;background:var(--surface)}.streaks p{display:flex;gap:16px;margin-top:6px;color:var(--muted);font-size:12px}.streaks b{color:var(--text);font-size:16px;font-variant-numeric:tabular-nums}
.body{display:grid;grid-template-columns:200px minmax(0,1fr);gap:32px;align-items:center}.body ol{display:grid;gap:4px}.body li{display:grid;grid-template-columns:130px minmax(0,1fr) 56px 90px;align-items:center;gap:14px;padding:9px 12px;border-radius:8px}.body li.on{background:var(--hover)}.body strong,.body small{text-align:right;font-variant-numeric:tabular-nums}
@container(max-width:900px){.layout{grid-template-columns:minmax(0,1fr);gap:0}aside{position:static;display:grid;grid-template-columns:repeat(auto-fit,minmax(250px,1fr));gap:0 20px;align-items:start}.sections{margin-top:12px}}
@container(max-width:600px){.hero,.hero.named{padding:24px 20px}.hero.named{padding-top:90px}.who{gap:16px}.hero dl{width:100%;display:grid;grid-template-columns:1fr 1fr}.hero dd{font-size:28px}.facts{display:grid;grid-template-columns:1fr 1fr;gap:0 20px}.facts>div:nth-child(2){border-top:0}.facts>div{align-items:start}.cards{grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}.shot{height:100px}.two{gap:8px;padding:12px 12px 8px}.two strong{font-size:20px}.shot>div,.title{padding-left:12px;padding-right:12px}.foot{padding:0 12px 12px}.gun .meter{margin:2px 12px 10px}.shot strong,.title strong{font-size:16px}.games{grid-template-columns:minmax(0,1fr)}.head h2{flex-basis:100%}.body{grid-template-columns:minmax(0,1fr)}.body svg{max-width:150px}.body li{grid-template-columns:110px minmax(0,1fr) 50px;padding:8px 0}.body small{display:none}}
</style>
