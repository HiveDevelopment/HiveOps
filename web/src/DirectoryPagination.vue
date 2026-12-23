<script setup lang="ts">
import { computed } from 'vue'
import { t } from './lang'
import { directoryURL, nextDirectoryPage, type Directory } from './directoryRoutes'
const props = defineProps<{ section: Directory; page: number; size: number; total: number; totalPages: number; hasNext: boolean; search?: string }>()
const nextPage = computed(() => nextDirectoryPage(props.page, props.hasNext))
function link(page: number) { return directoryURL(props.section, page, props.size, props.search) }
</script>
<template>
  <nav class="directory-pagination" :aria-label="`${section === 'servers' ? 'Server' : 'Player'} directory pages`">
    <span class="muted" role="status">{{ t('Page {0} of {1} · {2} in total', page.toLocaleString(), Math.max(1, totalPages).toLocaleString(), total.toLocaleString()) }}</span>
    <div class="page-links">
      <a v-if="page > 1" :href="link(1)">{{ t('First') }}</a>
      <a v-if="page > 1" :href="link(page - 1)" rel="prev">{{ t('Previous') }}</a><span v-else aria-disabled="true">{{ t('Previous') }}</span>
      <a v-if="nextPage !== null" :href="link(nextPage)" rel="next">{{ t('Next') }}</a><span v-else aria-disabled="true">{{ t('Next') }}</span>
    </div>
    <p v-if="hasNext && nextPage === null" class="muted">Refine your player search to reach more results within the page limit.</p>
  </nav>
</template>
<style scoped>
.directory-pagination{display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:16px;margin:20px 0;font-size:13px}.page-links{display:flex;align-items:center;gap:10px;flex-wrap:wrap}.page-links>a,.page-links>span{border:1px solid var(--border);border-radius:6px;padding:9px 13px}.page-links>a:hover{background:var(--hover);border-color:var(--border-hover)}.page-links>span{color:var(--muted);opacity:.65}
</style>
