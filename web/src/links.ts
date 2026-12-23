import { computed, inject, type ComputedRef, type InjectionKey } from 'vue'

// Whether this account may open player profiles. App provides it, so lists do not
// each need to know about permissions. Public pages provide nothing and get no links.
export const profileLinks: InjectionKey<ComputedRef<boolean>> = Symbol('profile links')
export const mayOpenProfiles = () => inject(profileLinks, computed(() => false))
// What this account may do, for pages that are shared with the public site.
export const permissions: InjectionKey<ComputedRef<string[]>> = Symbol('permissions')
export const givenPermissions = () => inject(permissions, computed(() => []))
