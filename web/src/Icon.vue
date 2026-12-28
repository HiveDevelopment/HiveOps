<script setup lang="ts">
import { computed } from 'vue'
const props = withDefaults(defineProps<{ name: string; size?: number }>(), { size: 18 })
const shapes: Record<string, string[]> = {
  dashboard: ['M3 10 12 3l9 7v10a1 1 0 0 1-1 1h-5v-7H9v7H4a1 1 0 0 1-1-1Z'],
  server: ['M4 3h16v7H4zM4 14h16v7H4zM7 6.5h.01M7 17.5h.01'],
  activity: ['M2 12h4l3-9 6 18 3-9h4'],
  users: ['M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2M16 3a4 4 0 0 1 0 8M22 21v-2a4 4 0 0 0-3-3.87','M13 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0'],
  shield: ['M12 3 3 7v6c0 5 9 9 9 9s9-4 9-9V7Z'],
  settings: ['M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8','M9 3h6l1 3 3 1 2 5-2 5-3 1-1 3H9l-1-3-3-1-2-5 2-5 3-1Z'],
  log: ['M6 3h9l4 4v14H6Z M14 3v5h5M9 12h7M9 16h7'],
  sun: ['M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.5 1.5M17.5 17.5 19 19M5 19l1.5-1.5M17.5 6.5 19 5'],
  moon: ['M21 13a9 9 0 1 1-10-10 7 7 0 0 0 10 10'],
  menu: ['M4 4h16v16H4ZM9 4v16'],
  close: ['m6 6 12 12M6 18 18 6'],
  search: ['M10 3a7 7 0 1 0 0 14 7 7 0 0 0 0-14m5 12 6 6'],
  chevron: ['m8 10 4 4 4-4'],
  arrow: ['M5 12h14m-5-5 5 5-5 5'],
  database: ['M20 6c0 2-3.6 3-8 3S4 8 4 6s3.6-3 8-3 8 1 8 3ZM4 6v12c0 2 3.6 3 8 3s8-1 8-3V6M4 12c0 2 3.6 3 8 3s8-1 8-3'],
  check: ['m5 12 4 4L19 6'],
  alert: ['M10.3 3.7 2 18a2 2 0 0 0 1.7 3h16.6a2 2 0 0 0 1.7-3L13.7 3.7a2 2 0 0 0-3.4 0ZM12 9v4M12 17h.01'],
  login: ['M15 3h5v18h-5M3 12h12m-5-5 5 5-5 5'],
  logout: ['M9 3H4v18h5M9 12h12m-5-5 5 5-5 5'],
  chat: ['M4 4h16v12H9l-5 4Z', 'M8 9h8M8 12h5'],
  bell: ['M6 9a6 6 0 0 1 12 0c0 6 2 7 2 8H4c0-1 2-2 2-8M10 21h4'],
  radar: ['M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8M12 12l6-6'],
  trophy: ['M7 4h10v6a5 5 0 0 1-10 0ZM7 6H3v1a4 4 0 0 0 4 4M17 6h4v1a4 4 0 0 1-4 4M12 15v3M8 21h8M9 21c0-2 1-3 3-3s3 1 3 3'],
  skull: ['M12 3a8 8 0 0 0-8 8c0 3 1.5 5 3 6v3h10v-3c1.5-1 3-3 3-6a8 8 0 0 0-8-8M9 11h.01M15 11h.01M10 20v-2M14 20v-2'],
  flame: ['M12 3c1 4 6 6 6 11a6 6 0 0 1-12 0c0-2 1-4 2-5 0 2 1 3 2 3 2-2 0-5 2-9Z'],
  bolt: ['M13 2 5 13h6l-1 9 8-11h-6Z'],
  flag: ['M5 22V3M5 4h13l-3 4 3 4H5'],
  medal: ['M8 3 5 10M16 3l3 7M12 9a6 6 0 1 0 0 12 6 6 0 0 0 0-12M12 13v4'],
  target: ['M12 5a7 7 0 1 0 0 14 7 7 0 0 0 0-14M12 2v6M12 16v6M2 12h6M16 12h6'],
  code: ['m8 7-5 5 5 5M16 7l5 5-5 5M14 4l-4 16'],
  plugin: ['M9 3v5M15 3v5M6 8h12v4a6 6 0 0 1-12 0ZM12 18v3'],
  clock: ['M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M12 7v5l3 2'],
}
const paths = computed(() => shapes[props.name] || shapes.log)
</script>
<template><svg :width="size" :height="size" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path v-for="(path, index) in paths" :key="index" :d="path" /></svg></template>
