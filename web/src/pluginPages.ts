import { reactive } from 'vue'
import { api } from './api'

// Plugins from a file can stand in for these pages. This says which one does.
export type PageName = 'leaderboard' | 'player-stats'
export interface PagePlugin { id: string; name: string; files: string }
export type Pages = Partial<Record<PageName, PagePlugin>>
/** Undefined until the server has said so. */
export const pluginPages = reactive<{ public?: Pages; staff?: Pages }>({})
export async function loadStaffPages() { try { pluginPages.staff = await api<Pages>('/plugin-pages') } catch { pluginPages.staff ??= {} } }
export async function loadPublicPages() { try { pluginPages.public = (await api<{ pages?: Pages }>('/public')).pages || {} } catch { /* keeps what was known */ } }
export const pagesOf = (open?: boolean) => open ? pluginPages.public : pluginPages.staff
/** The part of an address that shows the page of HiveOps itself while a plugin stands in. */
export const ownPage = 'hiveops'

/** What HiveOps tells the pages of a plugin. It changes while a page is open. */
export interface PageContext {
  page: PageName; public: boolean; player: string; name: string; part: string
  language: string; pictures: boolean; permissions: string[]; profiles: boolean
  error: (e: unknown) => void
  /** The plugin was turned off, so HiveOps has to look again. */
  gone: () => void
}
export interface MountedPage { update: (context: PageContext) => void; unmount: () => void }
/** plugin.js of a plugin exports this as `mount`. */
export type MountPage = (element: HTMLElement, context: PageContext) => MountedPage
