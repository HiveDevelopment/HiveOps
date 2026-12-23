<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, type PublicAbout } from './api'
import { t } from './lang'
import { look, siteName } from './look'
const data = ref<PublicAbout>(), error = ref('')
onMounted(async () => { try { data.value = await api<PublicAbout>('/public/about') } catch (e) { error.value = e instanceof Error ? e.message : t('Community data is unavailable.') } })
</script>
<template>
  <div class="about">
    <h1>{{ siteName }}</h1><p v-if="look.tagline" class="muted">{{ look.tagline }}</p>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
    <template v-if="data">
      <section v-if="data.description" v-reveal class="panel"><p class="text">{{ data.description }}</p></section>
      <section v-if="data.links.length" v-reveal class="panel"><h2>{{ t('Links') }}</h2><ul><li v-for="link in data.links" :key="link.url"><a class="link" :href="link.url" target="_blank" rel="noopener noreferrer nofollow">{{ link.title }}</a></li></ul></section>
      <section v-for="group in data.rules" :key="group.server" v-reveal class="panel"><h2>{{ group.server ? t('Rules on {0}', group.server) : t('Rules') }}</h2><ol><li v-for="(rule, i) in group.rules" :key="i">{{ rule }}</li></ol></section>
      <section v-if="data.staff.length" v-reveal class="panel"><h2>{{ t('Our staff') }}</h2><ul><li v-for="(person, i) in data.staff" :key="i"><strong>{{ person.name }}</strong> <span class="muted">{{ person.rank_name }} · {{ person.all_servers ? t('All servers') : person.servers.join(', ') }}</span></li></ul></section>
    </template>
  </div>
</template>
<style scoped>
.panel{margin-top:20px}.text{white-space:pre-wrap;overflow-wrap:anywhere}ul,ol{margin:12px 0 0;padding-left:20px;display:grid;gap:8px;overflow-wrap:anywhere}ul{list-style:none;padding:0}ol{list-style:decimal}
</style>
