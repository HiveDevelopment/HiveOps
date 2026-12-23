<script setup lang="ts">
import { computed } from 'vue'
import type { ChatHelp } from './api'
import { rankOptions, usage } from './chat'
import { t } from './lang'
const props = defineProps<{ help: ChatHelp }>()
const groups = computed(() => rankOptions.map(rank => ({ ...rank, commands: props.help.commands.filter(v => v.rank === rank.value) })).filter(v => v.commands.length))
</script>
<template>
  <div v-for="group in groups" :key="group.value" class="command-group">
    <h3>{{ group.value ? `${group.name} and above` : 'Everybody' }}</h3>
    <div class="table-container"><table><thead><tr><th>Type this in chat</th><th>Short form</th><th>What it does</th></tr></thead><tbody><tr v-for="command in group.commands" :key="command.id"><td class="mono">{{ usage(help, command) }}</td><td class="mono">{{ command.alias ? help.prefix + command.alias : '—' }}</td><td class="description">{{ command.description }}<small v-if="command.only" class="muted"> · {{ t('Only on {0}', command.only.join(', ')) }}</small></td></tr></tbody></table></div>
  </div>
</template>
<style scoped>.command-group h3{margin:24px 0 12px}.table-container{max-width:100%}.description{white-space:normal;min-width:220px}</style>
