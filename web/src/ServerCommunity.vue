<script setup lang="ts">
import { cleanName } from './events'
import { t } from './lang'
import Icon from './Icon.vue'
import PopulationGraph from './PopulationGraph.vue'
import MatchRoster from './MatchRoster.vue'
import type { PublicServer, ServerDetails } from './publicServer'
// What happens on a server: chat, players and how busy it was.
defineProps<{ server: PublicServer; details?: ServerDetails; now: number }>()
function time(at: number) { return new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) }
</script>
<template>
  <div>
    <div class="server-community-columns"><section class="chat-feed"><h3>{{ t('RECENT ACTIVITY') }} <span>{{ details?.chat_enabled ? t('Public chat + joins/leaves') : t('Public chat disabled') }}</span></h3><div class="feed-scroll"><div v-for="event in details?.activity" :key="event.id" class="community-line"><a v-if="event.player_id" :href="`/players/${event.player_id}`">{{ cleanName(event.name) || event.name }}</a><strong v-else class="activity-name">{{ cleanName(event.name) || event.name }}</strong><span v-if="event.kind === 'chat'">{{ cleanName(event.message) }}</span><span v-else class="activity-mark" :class="{ left: event.kind !== 'joined' }" role="img" :aria-label="event.kind === 'joined' ? t('joined') : t('left')" :title="event.kind === 'joined' ? t('joined') : t('left')"><Icon :name="event.kind === 'joined' ? 'login' : 'logout'" :size="15" /></span><time :title="new Date(event.observed_at).toLocaleString()">{{ time(event.observed_at) }}</time></div><p v-if="!details?.activity.length" class="feed-empty">{{ !details ? t('Loading community feed…') : details.chat_enabled ? t('No public chat collected yet.') : t('Public chat disabled') }}</p></div></section><MatchRoster :roster="details?.roster" :now="now" /></div>
    <PopulationGraph :samples="details?.history || []" :now="now" />
    <footer class="server-community-footer"><span>{{ server.checked_at ? `Status checked ${time(server.checked_at * 1000)}` : 'Awaiting background monitoring' }} · Counts may include bots</span><span>Chat/activity times show collection time</span><code v-if="server.join_url">{{ server.join_url.replace('iw4x://','') }}</code></footer>
  </div>
</template>
<style scoped>
.server-community-columns{display:grid;grid-template-columns:1fr 1fr}.server-community-columns>section:first-child{border-right:1px solid var(--border)}h3{display:flex;justify-content:space-between;gap:12px;padding:10px 16px;margin:0;border-top:1px solid var(--border);border-bottom:1px solid var(--border);font-size:9px;letter-spacing:1.5px;font-weight:500;color:var(--text)}h3>span{font-size:9px;color:var(--muted);letter-spacing:0}.feed-scroll{height:210px;overflow:auto;padding:6px 16px}.community-line{display:flex;align-items:baseline;gap:8px;font-size:12px;padding:5px 0;overflow-wrap:anywhere}.community-line a,.activity-name{font-weight:600;color:var(--text);text-decoration:none;flex-shrink:0;max-width:35%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.community-line a:hover{color:var(--accent)}.community-line>span:not(.activity-mark){min-width:0}.community-line time{margin-left:auto;flex:none;color:var(--muted);font-size:9px}.feed-empty{font-size:12px;color:var(--muted);padding:20px 0}.activity-mark{display:inline-flex;flex:none;align-self:center;color:var(--success)}.activity-mark.left{color:var(--danger)}.server-community-footer{border-top:1px solid var(--border);padding:14px 18px;display:flex;gap:20px;flex-wrap:wrap;font-size:10px;color:var(--muted)}.server-community-footer code{margin-left:auto;font-size:11px}.feed-error{font-size:12px;color:var(--danger);padding:10px 18px;margin:0}@media(max-width:700px){.server-community-columns{grid-template-columns:1fr}.server-community-columns>section:first-child{border-right:0}.feed-scroll{height:175px}.community-line{font-size:11px}.server-community-footer code{margin-left:0}.server-community-footer{gap:8px;flex-direction:column}h3>span{font-size:8px}}
</style>
