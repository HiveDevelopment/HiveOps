<script setup lang="ts">
import { computed } from 'vue'
import { adminURL } from './adminRoutes'
import { cleanName } from './events'
import { mayOpenProfiles } from './links'
const props = defineProps<{ id?: string; name?: string }>()
const linked = mayOpenProfiles()
const text = computed(() => cleanName(props.name).trim() || 'Unnamed player')
</script>
<template><a v-if="id && linked" class="player-link" :href="adminURL({ page: 'players', playerID: id })">{{ text }}</a><strong v-else>{{ text }}</strong></template>
