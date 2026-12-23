import { computed, createApp, h, shallowRef, type Component } from 'vue'
import { addTexts, useLanguage } from './lang'
import { permissions, profileLinks } from './links'
import { look } from './look'
import type { MountPage, PageContext, PageName } from './pluginPages'
import { reveal } from './reveal'

// For the pages of a plugin, which are a bundle of their own with their own copy of
// what they use from HiveOps. The component of a page gets public and emits
// error. The one for player-stats also gets player, name and part.
const now = shallowRef<PageContext>()
/** Asks HiveOps to look again, after the server said that the plugin is not there. */
export const pluginGone = () => now.value?.gone()

export function definePages(pages: Partial<Record<PageName, Component>>, texts: Record<string, Record<string, string>> = {}): MountPage {
  addTexts(texts)
  return (element, first) => {
    const context = shallowRef(first)
    const apply = (v: PageContext) => { context.value = now.value = v; useLanguage(v.language); look.pictures = v.pictures }
    apply(first)
    const app = createApp({ render: () => {
      const v = context.value, page = pages[v.page]
      if (!page) return
      // The leaderboard reads its part from the address.
      return h(page, { public: v.public, onError: v.error, ...(v.page === 'player-stats' ? { key: v.player, player: v.player, name: v.name, part: v.part } : {}) })
    } })
    app.directive('reveal', reveal)
    app.provide(profileLinks, computed(() => context.value.profiles)).provide(permissions, computed(() => context.value.permissions))
    app.mount(element)
    return { update: apply, unmount: () => app.unmount() }
  }
}
