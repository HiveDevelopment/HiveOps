<script setup lang="ts">
import { look } from './look'
</script>
<template><span v-if="look.name" class="brand"><span class="brand-name">{{ look.name }}</span></span><span v-else class="brand" role="img" aria-label="HiveOps"><img class="brand-full" src="/branding/hiveops-logo.png" width="396" height="140" alt="" decoding="async" /><img class="brand-icon" src="/branding/hive-icon.png" width="448" height="500" alt="" decoding="async" /></span></template>
