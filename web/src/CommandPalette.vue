<script setup lang="ts">
import { openAddress } from './address'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { api, APIError, type GameServer, type User } from './api'
import { t } from './lang'
import { look } from './look'
import { actionItems, allPlayers, foundItems, pageItems, searchable, serverItems, stillMatching, type Found, type Item } from './palette'
import Icon from './Icon.vue'
const props = defineProps<{ user: User | null; servers: GameServer[]; onPublic: boolean }>()
const emit = defineEmits<{ close: []; theme: []; signIn: []; signOut: []; error: [error: unknown] }>()
const dialog = ref<HTMLDialogElement>(), list = ref<HTMLElement>()
const typed = ref(''), found = ref<{ query: string; result: Found }>(), busy = ref(false), error = ref(''), chosen = ref('')
const query = computed(() => typed.value.trim().replace(/\s+/g, ' '))
const context = computed(() => ({ user: props.user, servers: props.servers, onPublic: props.onPublic, about: look.about, canTheme: !look.lock_theme }))
let timer: ReturnType<typeof setTimeout> | undefined, request: AbortController | undefined

const remote = computed(() => {
  if (!found.value || !searchable(query.value)) return []
  const items = foundItems(context.value, found.value.result, found.value.query)
  return found.value.query === query.value ? items : stillMatching(items, query.value)
})
// Players come first for visitors. Their pages wait for the answer, so the row under
// the cursor is not swapped for another one just as somebody presses Enter.
const items = computed(() => {
  const own = [...pageItems(context.value, query.value), ...serverItems(context.value, query.value), ...actionItems(context.value, query.value)]
  return props.user ? [...own, ...remote.value] : [...remote.value, ...(busy.value ? [] : own)]
})
const groups = computed(() => { const result: { name: string; items: Item[] }[] = []; for (const item of items.value) { const group = result.find(g => g.name === item.group); if (group) group.items.push(item); else result.push({ name: item.group, items: [item] }) } return result })
const ordered = computed(() => groups.value.flatMap(g => g.items))
const active = computed(() => ordered.value.find(i => i.key === chosen.value) || ordered.value[0])
const id = (item: Item) => `palette-${ordered.value.indexOf(item)}`

function search() {
  clearTimeout(timer); request?.abort(); error.value = ''
  if (!searchable(query.value)) { busy.value = false; found.value = undefined; return }
  busy.value = true
  timer = setTimeout(async () => {
    const mine = new AbortController(), text = query.value; request = mine
    try {
      const result = await api<Found>(`${props.user ? '' : '/public'}/search?q=${encodeURIComponent(text)}`, { signal: mine.signal })
      if (!mine.signal.aborted) found.value = { query: text, result }
    } catch (e) {
      if (mine.signal.aborted) return
      found.value = undefined
      error.value = e instanceof APIError && e.status === 400 ? e.message : t('Search is unavailable. Try again shortly.')
      if (e instanceof APIError && e.status === 401) emit('error', e)
    } finally { if (!mine.signal.aborted) busy.value = false }
  }, 180)
}
watch(query, () => { chosen.value = ''; search() })
// Another account, or none, may not see what the last one found.
watch(() => `${props.user?.id}:${props.user?.role}:${props.user?.permissions}`, () => { found.value = undefined; search() })

// The browser reports a closed dialog a moment later. Waiting for that would make a
// quick second Ctrl+K close the palette again instead of opening it.
let closed = false
function finished() { if (!closed) { closed = true; emit('close') } }
function close() { dialog.value?.close(); finished() }
function open(item: Item) {
  close()
  if (item.href) openAddress(item.href)
  else if (item.action === 'theme') emit('theme')
  else if (item.action === 'sign-in') emit('signIn')
  else if (item.action === 'sign-out') emit('signOut')
}
function click(event: MouseEvent, item: Item) { if (item.href && (event.ctrlKey || event.metaKey || event.shiftKey)) return; event.preventDefault(); open(item) }
function move(step: number) {
  const all = ordered.value; if (!all.length) return
  chosen.value = all[(all.indexOf(active.value!) + step + all.length) % all.length]!.key
  void nextTick(() => list.value?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }))
}
function enter(event: KeyboardEvent) {
  if (event.isComposing) return
  event.preventDefault()
  if (active.value) open(active.value)
  else if (busy.value) { close(); openAddress(allPlayers(context.value, query.value)) }
}
onMounted(() => dialog.value?.showModal())
onUnmounted(() => { clearTimeout(timer); request?.abort() })
</script>
<template>
  <dialog ref="dialog" class="palette" :aria-label="t('Search')" @close="finished" @click.self="close">
    <div class="palette-body">
      <div class="palette-input"><Icon name="search" :size="18" /><input v-model="typed" type="text" role="combobox" autofocus autocomplete="off" autocapitalize="off" spellcheck="false" enterkeyhint="go" maxlength="128" aria-autocomplete="list" aria-expanded="true" aria-controls="palette-list" :aria-activedescendant="active ? id(active) : undefined" :aria-label="t('Search')" :placeholder="user ? t('Search players, servers, pages and more…') : t('Search for a player…')" @keydown.down.prevent="move(1)" @keydown.up.prevent="move(-1)" @keydown.enter="enter" /><button type="button" class="icon-button" :aria-label="t('Close')" @click="close"><Icon name="close" :size="16" /></button></div>
      <div id="palette-list" ref="list" class="palette-list" role="listbox" :aria-label="t('Search results')" :aria-busy="busy">
        <div v-for="(group, n) in groups" :key="group.name" role="group" :aria-labelledby="`palette-group-${n}`"><div :id="`palette-group-${n}`" class="palette-group">{{ t(group.name) }}</div>
          <a v-for="item in group.items" :id="id(item)" :key="item.key" role="option" tabindex="-1" class="palette-item" :href="item.href" :aria-selected="item === active" @mousemove="chosen = item.key" @click="click($event, item)"><Icon :name="item.icon" :size="16" /><span class="palette-label">{{ item.label }}</span><small v-if="item.detail">{{ item.detail }}</small></a>
        </div>
      </div>
      <p class="palette-status" role="status"><span v-if="error" class="palette-error">{{ error }}</span><template v-else-if="busy">{{ t('Searching…') }}</template><template v-else-if="query && !searchable(query)">{{ t('Type at least 2 characters to search.') }}</template><template v-else-if="found?.result.unavailable.length">{{ t('Some results could not be loaded.') }}</template><template v-else-if="query && !items.length">{{ t('Nothing found for “{0}”.', query) }}</template><template v-else><kbd>↑</kbd><kbd>↓</kbd> {{ t('Move') }} <kbd>Enter</kbd> {{ t('Open') }} <kbd>Esc</kbd> {{ t('Close') }}</template></p>
    </div>
  </dialog>
</template>
<style scoped>
.palette{width:min(640px,calc(100vw - 24px));max-width:none;margin:min(12vh,110px) auto auto;padding:0;border:1px solid var(--border);border-radius:14px;background:var(--surface);color:var(--text);box-shadow:0 24px 70px #0008;overflow:hidden}.palette::backdrop{background:#0009}.palette-body{display:flex;flex-direction:column;max-height:min(70vh,560px)}
.palette-input{display:flex;align-items:center;gap:10px;padding:8px 10px 8px 16px;border-bottom:1px solid var(--border);color:var(--muted)}.palette-input svg{flex-shrink:0}.palette-input input{border:0;background:none;padding:10px 0;font-size:16px;outline:none}
.palette-list{overflow-y:auto;padding:6px 8px;min-height:0}.palette-list:empty{padding:0}.palette-group{color:var(--muted);font-size:11px;font-weight:600;padding:10px 10px 5px}
.palette-item{display:flex;align-items:center;gap:10px;padding:9px 10px;border-radius:8px;color:inherit;text-decoration:none;cursor:pointer;font-size:14px;min-width:0}.palette-item svg{flex-shrink:0;color:var(--muted)}.palette-item[aria-selected=true]{background:var(--subtle);box-shadow:inset 0 0 0 1px var(--border)}.palette-item[aria-selected=true] svg{color:var(--accent)}
.palette-label{flex:0 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-weight:550}.palette-item small{flex:1 1 0;min-width:0;text-align:right;color:var(--muted);font-size:12px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.palette-status{border-top:1px solid var(--border);padding:9px 16px;color:var(--muted);font-size:12px}.palette-error{color:var(--danger)}kbd{font:inherit;font-size:11px;border:1px solid var(--border);border-radius:5px;padding:0 5px;margin:0 2px 0 6px}kbd:first-child{margin-left:0}
@media(max-width:520px){.palette{margin-top:12px}.palette-item{flex-wrap:wrap;gap:2px 10px}.palette-label{flex:1 1 60%}.palette-item small{flex:1 0 100%;text-align:left;padding-left:26px}}@media(hover:none){.palette-status kbd,.palette-status:has(kbd){display:none}}
</style>
