<script setup lang="ts">
import type { Paged } from './api'
defineProps<{ data: Paged<unknown>; busy?: boolean; what: string }>()
defineEmits<{ go: [page: number] }>()
</script>
<template>
  <nav v-if="data.total_pages > 1" class="pager" :aria-label="`Pages of ${what}`"><span class="muted">Page {{ data.page }} of {{ data.total_pages.toLocaleString() }} · {{ data.total.toLocaleString() }} {{ what }}</span><button type="button" :disabled="busy || data.page <= 1" @click="$emit('go', data.page - 1)">Previous</button><button type="button" :disabled="busy || !data.has_next" @click="$emit('go', data.page + 1)">Next</button></nav>
</template>
