<script setup lang="ts">
import { ref } from 'vue'
import { loadLook, look } from './look'
import { logoTypes, removeLogo, saveLogo, toPNG, type LogoKind } from './logo'
const props = defineProps<{ kind: LogoKind; title: string; text: string }>()
const emit = defineEmits<{ error: [error: unknown] }>()
const standard = { logo: '/branding/hiveops-logo.png', icon: '/branding/hive-icon.png' }
const input = ref<HTMLInputElement>(), busy = ref(false), notice = ref(''), error = ref('')
async function run(action: () => Promise<unknown>, done: string) {
  busy.value = true; error.value = ''; notice.value = ''
  try { await action(); await loadLook(); notice.value = done }
  catch (e) { error.value = e instanceof Error ? e.message : 'That did not work.'; if ((e as { status?: number }).status === 401) emit('error', e) }
  finally { busy.value = false }
}
function choose(event: Event) {
  const field = event.target as HTMLInputElement, file = field.files?.[0]
  field.value = '' // so the same file can be chosen again
  if (file) void run(async () => saveLogo(props.kind, await toPNG(file, props.kind)), 'Saved. Everybody sees it from now on.')
}
</script>
<template>
  <div class="picker" role="group" :aria-label="title">
    <strong>{{ title }}</strong><small class="muted">{{ text }}</small>
    <div class="previews"><span v-for="mode in ['dark', 'light']" :key="mode" :class="[mode, kind]"><img :src="look[kind] || standard[kind]" :alt="`${title} on a ${mode} background`" /></span></div>
    <div class="buttons"><input ref="input" type="file" :accept="logoTypes" hidden :aria-label="title" @change="choose" /><button type="button" :disabled="busy" @click="input?.click()">{{ busy ? 'Working…' : look[kind] ? 'Replace' : 'Choose a picture' }}</button><button v-if="look[kind]" type="button" class="text-button" :disabled="busy" @click="run(() => removeLogo(kind), 'The HiveOps one is back.')">Use the HiveOps one</button></div>
    <p v-if="error" class="error-text" role="alert">{{ error }}</p><p v-else-if="notice" class="muted" role="status">{{ notice }}</p>
  </div>
</template>
<style scoped>
.picker{display:grid;gap:6px;align-content:start;font-size:13px}.picker small{font-size:12px}.previews{display:flex;flex-wrap:wrap;gap:10px;margin:8px 0}.previews span{display:grid;place-items:center;height:92px;padding:12px 16px;border:1px solid var(--border);border-radius:10px}.previews .logo{flex:1 1 180px}.previews .icon{width:92px}.previews .dark{background:#111315}.previews .light{background:#fff}.previews img{max-width:100%;max-height:62px;object-fit:contain}.buttons{display:flex;flex-wrap:wrap;gap:8px}
</style>
