import { describe, expect, it } from 'vitest'
import type { SiteSettings } from './api'
import { adminURL, parseAdminRoute } from './adminRoutes'
import { withRole } from './search'
import { changedParts, siteParts } from './siteParts'

const saved: SiteSettings = { name: '', title: '', tagline: '', description: '', links: [], about: false, show_rules: true, public_staff: false, preset: 'hive', accent: '', mode: 'dark', lock_theme: false, festive: '', language: 'en', game_language: 'en', require_two_factor: false, roles: { viewer: { a: true }, admin: { b: false, c: true } }, hide_bots: false, banners: false, pictures: false, update_check: false, update_repository: 'a/b' }

describe('parts of the website settings', () => {
  it('have an address each', () => {
    for (const { id } of siteParts) expect(parseAdminRoute(adminURL({ page: 'site', part: id }))).toEqual(id ? { page: 'site', part: id } : { page: 'site' })
    expect(adminURL({ page: 'site' })).toBe('/admin/site')
    for (const hash of ['/admin/site/', '/admin/site/nope', '/admin/site/about/x', '/admin/diagnostics/about']) expect(parseAdminRoute(hash)).toEqual({ page: 'missing' })
  })
  it('say where something is not saved yet', () => {
    expect(changedParts(saved, { ...saved })).toEqual(new Set())
    expect(changedParts(saved, { ...saved, name: 'A', festive: 'auto', links: [{ title: '', url: '' }] })).toEqual(new Set([undefined, 'festive', 'about']))
  })
  it('see a change that was undone as no change', () => {
    const off = withRole(saved.roles, 'viewer', 'a', false, false)
    expect(changedParts(saved, { ...saved, roles: off })).toEqual(new Set(['roles']))
    expect(changedParts(saved, { ...saved, roles: withRole(off, 'viewer', 'a', true, false) })).toEqual(new Set())
  })
})
