<script setup lang="ts">
import { t } from './lang'
import Icon from './Icon.vue'
defineProps<{ label: string }>()
const emit = defineEmits<{ open: [] }>()
const shortcut = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘ K' : 'Ctrl K'
</script>
<template><button type="button" class="search-button" aria-haspopup="dialog" aria-keyshortcuts="Control+K Meta+K /" :aria-label="t('Search')" @click="emit('open')"><Icon name="search" :size="16" /><span>{{ label }}</span><kbd aria-hidden="true">{{ shortcut }}</kbd></button></template>
<style scoped>
.search-button{flex:0 1 320px;min-width:0;justify-content:flex-start;padding:8px 10px 8px 12px;color:var(--muted);font-weight:500}.search-button span{flex:1;min-width:0;text-align:left;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.search-button svg{flex-shrink:0}kbd{flex-shrink:0;font:inherit;font-size:11px;border:1px solid var(--border);border-radius:5px;padding:0 6px}@media(hover:none){kbd{display:none}}
</style>
