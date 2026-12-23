<script setup lang="ts">
import { computed } from 'vue'
import { adminURL } from './adminRoutes'
import { t } from './lang'
import PlayerStats from './PlayerStats.vue'
import PluginPage from './PluginPage.vue'
import { ownPage, pagesOf } from './pluginPages'
// The statistics of a player from HiveOps, or from a plugin that stands in for them.
const props = defineProps<{ player: string; name?: string; part?: string; public?: boolean }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const pages = computed(() => pagesOf(props.public)), plugin = computed(() => pages.value?.['player-stats'])
const home = computed(() => props.public ? `#/players/${props.player}` : adminURL({ page: 'players', playerID: props.player, tab: 'stats' }))
</script>
<template>
  <p v-if="!pages" class="muted" role="status">{{ t('Loading statistics…') }}</p>
  <PluginPage v-else-if="plugin && part !== ownPage" :key="plugin.files" :plugin="plugin" page="player-stats" :public="public" :player="player" :name="name" :part="part" @error="emit('error', $event)" />
  <template v-else><p v-if="plugin"><a class="back" :href="home">← {{ plugin.name }}</a></p><PlayerStats :key="player" :player="player" :name="name" :public="public" @error="emit('error', $event)" /></template>
</template>
<style scoped>.back{color:var(--accent);text-decoration:none}.back:hover{text-decoration:underline}</style>
