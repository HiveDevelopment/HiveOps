import type { SiteSettings } from './api'

// The parts of Website settings. The first one has no name in the address.
const ids = ['festive', 'about', 'players', 'roles', 'updates', 'file'] as const
export type SitePart = typeof ids[number]
export const isSitePart = (id: string): id is SitePart => (ids as readonly string[]).includes(id)

// `words` are other things people may type to find a part. Only the search uses them.
export const siteParts: { id?: SitePart; label: string; words: string }[] = [
  { id: undefined, label: 'Name and look', words: 'branding title browser tab search results link preview seo tagline logo icon favicon theme colours dark light language translation' },
  { id: 'festive', label: 'Festive look', words: 'christmas snow winter halloween season decoration' },
  { id: 'about', label: 'About page', words: 'description rules links discord' },
  { id: 'players', label: 'Players', words: 'bots banners gravatar profile pictures tags' },
  { id: 'roles', label: 'Staff and roles', words: 'permissions two-factor security access' },
  { id: 'updates', label: 'Updates', words: 'version github release' },
  { id: 'file', label: 'Settings file', words: 'restart allowed addresses allowlist proxies public chat monitoring rcon timeout https host' },
]

// Where each setting is shown. A new setting without a place does not compile.
const places: Record<keyof SiteSettings, SitePart | undefined> = {
  name: undefined, title: undefined, tagline: undefined, preset: undefined, accent: undefined, mode: undefined, lock_theme: undefined, language: undefined, game_language: undefined,
  festive: 'festive',
  about: 'about', description: 'about', links: 'about', show_rules: 'about', public_staff: 'about',
  hide_bots: 'players', banners: 'players', pictures: 'players',
  require_two_factor: 'roles', roles: 'roles',
  update_check: 'updates', update_repository: 'updates',
}
// Changing something and changing it back can leave its keys in another order.
const plain = (value: unknown) => JSON.stringify(value, (_, v) => v && typeof v === 'object' && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => a < b ? -1 : 1)) : v)
/** The parts that hold something other than what is saved. */
export function changedParts(saved: SiteSettings, now: SiteSettings): Set<SitePart | undefined> {
  return new Set((Object.keys(places) as (keyof SiteSettings)[]).filter(k => plain(saved[k]) !== plain(now[k])).map(k => places[k]))
}
