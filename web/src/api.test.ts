import { afterEach, expect, it, vi } from 'vitest'
import { api, APIError } from './api'

afterEach(() => vi.unstubAllGlobals())
it('sends the CSRF header and same-origin cookies', async () => {
  const fetch = vi.fn().mockResolvedValue(new Response('{"id":"test"}', { status: 201 }))
  vi.stubGlobal('fetch', fetch)
  expect(await api('/servers', { method: 'POST', body: '{}' })).toEqual({ id: 'test' })
  expect(fetch).toHaveBeenCalledWith('/api/servers', expect.objectContaining({ credentials: 'same-origin', headers: expect.objectContaining({ 'X-HiveOps-Request': '1' }) }))
})
it('preserves authentication errors for the interface', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('{"error":"authentication required"}', { status: 401 })))
  await expect(api('/auth/me')).rejects.toEqual(new APIError('authentication required', 401))
})
it('handles empty successful responses', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(null, { status: 204 })))
  expect(await api('/auth/logout', { method: 'POST' })).toBeUndefined()
})
