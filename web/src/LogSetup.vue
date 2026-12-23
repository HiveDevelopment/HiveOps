<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { GameServer, LogSourceStatus } from './api'
import { logSetup } from './logSetup'
const props = defineProps<{ server: GameServer; source?: LogSourceStatus; owner: boolean }>()
const remote = ref(false), stats = ref(false), path = ref(''), baseURL = ref(''), tokenFile = ref('')
watch(() => props.server.id, () => { path.value = ''; baseURL.value = ''; tokenFile.value = '' })
const draft = computed(() => {
  try { return { config: logSetup(props.server.id, path.value, remote.value, baseURL.value, tokenFile.value, stats.value), error: '' } }
  catch (e) { return { error: (e as Error).message } }
})
const json = (source: unknown) => JSON.stringify({ sources: [source] }, null, 2)
</script>

<template>
  <section class="panel log-setup">
    <div class="panel-heading"><h2>Game log</h2><span class="status-pill" :class="source?.status === 'following' ? 'success' : source?.error ? 'danger' : 'warning'">{{ source?.status || 'Not set up' }}</span></div>
    <p class="muted">Chat, joins and matches come from the log file the game server writes. HiveOps only reads it.</p>
    <p v-if="source?.error" class="alert error" role="alert">{{ source.error }}</p>
    <p v-if="source" class="muted">{{ source.position.toLocaleString() }} bytes read · {{ source.imported_this_run.toLocaleString() }} {{ source.imported_this_run === 1 ? 'record' : 'records' }} since HiveOps started</p>
    <template v-if="source?.stats_file"><p v-if="source.stats_file.error" class="alert error" role="alert">Statistics file: {{ source.stats_file.error }}</p><p v-else class="muted">Statistics file: {{ source.stats_file.status }} · {{ source.stats_file.position.toLocaleString() }} bytes read</p></template>
    <details v-if="owner" class="setup"><summary>Set up local or remote log collection</summary>
      <div class="setup-fields">
        <label>Which file?<select v-model="stats"><option :value="false">Game log</option><option :value="true">Statistics file of the game script</option></select></label>
        <label>Where can HiveOps read it?<select v-model="remote"><option :value="false">Local machine or shared folder</option><option :value="true">Separate machine · read-only log relay</option></select></label>
        <label>{{ remote ? 'File path on the game-server machine' : 'File path accessible to HiveOps' }}<input v-model="path" :placeholder="stats ? 'Full path to stats_28960.log' : 'Full path to your existing game log'" maxlength="2048" /></label>
        <template v-if="remote"><label>Public relay base URL<input v-model="baseURL" placeholder="https://logs.example.com" maxlength="2048" /></label><label>Relay token file on the HiveOps machine<input v-model="tokenFile" placeholder="Full path to the private relay token file" maxlength="2048" /></label></template>
      </div>
      <p class="muted">These fields generate instructions only. They do not save settings, inspect files or contact a server. Merge the entry into your existing sources list; keep the other entries.<template v-if="stats"> The statistics file is only written with <code>hiveops_stats 2</code>, in <code>userraw/scriptdata/hiveops</code> or the same folder of your mod. The game log stays in the list too.</template></p>
      <p v-if="draft.error" class="muted">{{ draft.error }}</p>
      <template v-if="draft.config">
        <h3>On the HiveOps machine</h3><p class="muted">Save or merge this in log-sources.json. Set HIVEOPS_LOG_SOURCES_FILE to that file and restart HiveOps.</p><pre>{{ json(draft.config.central) }}</pre>
        <template v-if="draft.config.relay"><h3>On the game-server machine</h3><p class="muted">Install the matching HiveOps executable. Generate a separate protected token and share that token file privately with the HiveOps host. Save this mapping as relay-sources.json.</p><pre>{{ json(draft.config.relay) }}</pre><pre>hiveops --generate-log-token relay.token
hiveops --log-relay --relay-sources relay-sources.json --relay-token-file relay.token</pre><p class="muted">The relay binds to 127.0.0.1:8090 by default. Publish it through an HTTPS reverse proxy or use a protected loopback tunnel. Remote clients require valid TLS; the token is sent in an Authorization header. Retain rotated files as the original filename followed by a dot and suffix (for example games.log.1).</p></template>
      </template>
    </details>
    <p v-else class="muted">An owner or host operator can configure local/shared logs or a remote read-only relay.</p>
    <p class="table-note">The first time, HiveOps reads the file from its beginning. Times are when it read the line.</p>
  </section>
</template>

<style scoped>
.setup{margin-top:14px}.setup-fields{display:grid;gap:16px;margin-top:20px;max-width:720px}summary{cursor:pointer}pre{white-space:pre-wrap;overflow-wrap:anywhere;background:var(--bg);border:1px solid var(--border);border-radius:8px;padding:16px;font-size:12px;margin:16px 0}h3{margin-top:24px}
</style>
