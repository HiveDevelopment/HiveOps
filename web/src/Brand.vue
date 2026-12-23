<script setup lang="ts">
import { computed } from 'vue'
import { look, siteName } from './look'
// Without an own small icon the narrow menu shows the whole logo, scaled down.
const icon = computed(() => look.icon || look.logo || (look.name ? '' : '/branding/hive-icon.png'))
</script>
<template><span class="brand" role="img" :aria-label="siteName"><img v-if="look.logo" class="brand-full brand-own" :src="look.logo" alt="" decoding="async" /><span v-else-if="look.name" class="brand-name">{{ look.name }}</span><img v-else class="brand-full" src="/branding/hiveops-logo.png" width="396" height="140" alt="" decoding="async" /><img v-if="icon" class="brand-icon" :src="icon" alt="" decoding="async" /></span></template>
