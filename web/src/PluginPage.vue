<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { language, t } from './lang'
import { givenPermissions, mayOpenProfiles } from './links'
import { look } from './look'
import { loadPublicPages, loadStaffPages, type MountedPage, type MountPage, type PageContext, type PageName, type PagePlugin } from './pluginPages'
// Shows a page that a plugin draws. Its script and style come from the plugin file.
const props = defineProps<{ plugin: PagePlugin; page: PageName; public?: boolean; player?: string; name?: string; part?: string }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const place = ref<HTMLElement>(), state = ref<'loading' | 'shown' | 'failed'>('loading')
const profiles = mayOpenProfiles(), given = givenPermissions()
const context = computed<PageContext>(() => ({
  page: props.page, public: !!props.public, player: props.player || '', name: props.name || '', part: props.part || '',
  language: language.value, pictures: look.pictures, permissions: [...given.value], profiles: profiles.value,
  error: e => emit('error', e), gone: () => void (props.public ? loadPublicPages() : loadStaffPages()),
}))
let alive = true, mounted: MountedPage | undefined
function style(url: string) {
  return new Promise<void>(done => {
    if (Array.from(document.querySelectorAll<HTMLLinkElement>('link[data-plugin]')).some(v => v.dataset.plugin === url)) return done()
    const link = document.createElement('link')
    link.rel = 'stylesheet'; link.href = url; link.dataset.plugin = url
    link.onload = link.onerror = () => done()
    document.head.append(link)
  })
}
async function show() {
  const files = props.plugin.files
  try {
    if (!/^\/plugin-files\/[a-z0-9-]+\/[0-9a-f]+\/$/.test(files)) throw new Error('This plugin has no pages.')
    const [script] = await Promise.all([import(/* @vite-ignore */ `${files}plugin.js`) as Promise<{ mount: MountPage }>, style(`${files}plugin.css`)])
    if (!alive || !place.value) return
    mounted = script.mount(place.value, context.value); state.value = 'shown'
  } catch { if (alive) { state.value = 'failed'; context.value.gone() } }
}
watch(context, v => mounted?.update(v))
onMounted(show)
onUnmounted(() => { alive = false; mounted?.unmount() })
</script>
<template>
  <p v-if="state === 'loading'" class="muted" role="status">{{ t('Loading statistics…') }}</p>
  <p v-if="state === 'failed'" class="alert error" role="alert">{{ t('This page of the plugin {0} could not be loaded. Reload the page to try again.', plugin.name) }}</p>
  <div ref="place"></div>
</template>
